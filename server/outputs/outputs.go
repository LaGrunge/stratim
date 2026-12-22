// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package outputs keeps the files steps leave: an agent tells what became of
// each output its step declares, the files of one kept are blobs (server/blob)
// and the store has which those are.
//
// The rows of the outputs are there from when an agent takes the workflow
// (Declare). It asks which of the contents it has are to be written (Upload),
// writes those, by links or through the server (Put), and then tells all
// outputs of the step at once (Publish): from then on they are kept. A job
// (Register) deletes what expired and what nobody came to refer to.
package outputs

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sync/errgroup"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

const (
	// MaxUpload are the most contents one Upload asks for.
	MaxUpload = 100
	// MaxPath is how many bytes the path of a file may have, MaxPaths those
	// of all files told at once: they are one message.
	MaxPath  = 1000
	MaxPaths = 2 << 20
	// MaxFilesLimit is as many files as Options.MaxFiles may allow, for the
	// same reason.
	MaxFilesLimit = 15000

	// How long after the end of its workflow a step's agent may still tell of
	// its outputs.
	lateFor = time.Hour
	// How long a link to write works.
	writeExpiry = time.Hour
	// How long a link to read works.
	readExpiry = 5 * time.Minute
	// How long a blob not written yet is given to write.
	// Together with the longest write it is less than abandonAfter.
	writableFor = 12 * time.Hour
	// How long after a blob was created it is deleted if nothing refers to it.
	abandonAfter = 24 * time.Hour

	// The most Puts at a time, on the whole server.
	putsAtOnce = 8
	// The most blobs one Publish looks for at a time.
	statsAtOnce = 16
	maxReason   = 1000
	maxKeep     = 365 * 24 * time.Hour
)

var (
	// ErrInvalid is what an agent told that is not allowed.
	ErrInvalid = errors.New("invalid outputs")
	// ErrRefused is what the server does not keep for now; its message tells
	// the user why.
	ErrRefused = errors.New("the server keeps no more outputs")
	// ErrOver is an agent too late, or a step without outputs to tell of.
	ErrOver = errors.New("the outputs of the step are not taken any more")
	// ErrGone is a blob that cannot be written: another is to be asked for.
	ErrGone = errors.New("the blob is not to be written any more")
)

// Options are the limits, all of them set.
type Options struct {
	// MaxStep is how many bytes the outputs of a step may have, MaxFile a file
	// of them, and MaxFiles how many files.
	MaxStep, MaxFile int64
	MaxFiles         int
	// MaxTotal is how many bytes all blobs may have, MinFree how many the disk
	// of the blobs, if there is one, has to have left; no limit if 0.
	MaxTotal, MinFree int64
	// Keep is for how long outputs are kept that do not tell.
	Keep time.Duration
	// ReadTimeout is how long an agent may take to read the files of a step.
	ReadTimeout time.Duration
}

// Check tells what is wrong with the options.
func (o Options) Check() error {
	switch {
	case o.MaxStep <= 0 || o.MaxFile <= 0 || o.MaxTotal < 0 || o.MinFree < 0:
		return errors.New("a size below the least one")
	case o.MaxFiles <= 0 || o.MaxFiles > MaxFilesLimit:
		return fmt.Errorf("%d files of a step, want 1 to %d", o.MaxFiles, MaxFilesLimit)
	case o.Keep < time.Hour || o.Keep > maxKeep:
		return fmt.Errorf("kept for %s, want 1h to %s", o.Keep, maxKeep)
	case o.ReadTimeout < time.Second:
		return fmt.Errorf("%s to read files, want 1s at least", o.ReadTimeout)
	}
	return nil
}

// Service keeps outputs.
type Service struct {
	store store.OutputStore
	steps Steps
	blobs blob.Store
	opts  Options
	now   func() time.Time

	puts chan struct{}
	// putLinks tells that the links of the store to write are what they
	// should be: until it was tried the server moves the bytes.
	putLinks atomic.Bool
	// used is what the blobs take: as last counted, with those created since.
	used atomic.Int64
}

// Steps gives the steps of a workflow.
type Steps interface {
	StepListFromWorkflowFind(workflow *model.Workflow) ([]*model.Step, error)
}

// New makes the service; Run is to be run for it.
func New(s store.OutputStore, steps Steps, blobs blob.Store, opts Options) (*Service, error) {
	if err := opts.Check(); err != nil {
		return nil, fmt.Errorf("the limits of outputs: %w", err)
	}
	return &Service{store: s, steps: steps, blobs: blobs, opts: opts, now: time.Now, puts: make(chan struct{}, putsAtOnce)}, nil
}

// Limits is what an agent has to know before it reads files.
type Limits struct {
	Options
	// Refused tells why the server keeps none now, if it does not.
	Refused string
}

// Limits gives the limits.
func (s *Service) Limits() Limits {
	l := Limits{Options: s.opts}
	if err := s.room(0); err != nil {
		l.Refused = err.Error()
	}
	return l
}

// room tells whether there is room for size bytes more.
func (s *Service) room(size int64) error {
	if s.opts.MaxTotal > 0 && s.used.Load()+size > s.opts.MaxTotal {
		return fmt.Errorf("%w: they may take %s in all", ErrRefused, bytesText(s.opts.MaxTotal))
	}
	free, err := blob.Free(s.blobs)
	switch {
	case errors.Is(err, blob.ErrUnsupported):
	case err != nil:
		return err
	case s.opts.MinFree > 0 && free-size < s.opts.MinFree:
		return fmt.Errorf("%w: its disk has to have %s left", ErrRefused, bytesText(s.opts.MinFree))
	}
	return nil
}

func bytesText(n int64) string {
	const mib, gib = 1 << 20, 1 << 30
	if n >= gib {
		return fmt.Sprintf("%.1f GiB", float64(n)/gib)
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/mib)
}

// Declaration is an output the config of a step declares.
type Declaration struct {
	StepUUID, Name string
	// Keep is for how long its files are kept, the server's default if 0.
	Keep time.Duration
}

// Step is the step a call of an agent is about.
type Step struct {
	*model.Step
	Workflow *model.Workflow
	// Scope has the blobs its agent may use without writing them.
	Scope model.BlobScope
}

// Declare keeps the outputs steps of the workflow declare, as it is handed to
// an agent; those of one not able to keep them are failed at once.
func (s *Service) Declare(workflow *model.Workflow, declared []Declaration, able bool) error {
	steps, err := s.steps.StepListFromWorkflowFind(workflow)
	if err != nil {
		return err
	}
	now := s.now().Unix()
	var rows []*model.StepOutput
	for _, step := range steps {
		for _, o := range declared {
			if o.StepUUID != step.UUID {
				continue
			}
			keep := o.Keep
			if keep <= 0 {
				keep = s.opts.Keep
			}
			row := &model.StepOutput{
				PipelineID: step.PipelineID, StepID: step.ID, Attempt: Attempt(step), Name: o.Name,
				State: model.OutputPending, Keep: int64(min(keep, maxKeep).Seconds()), Created: now, Updated: now,
			}
			if !able {
				row.State, row.Reason = model.OutputFailed, "the agent is of a version that keeps no outputs"
			}
			rows = append(rows, row)
		}
	}
	return s.store.OutputsDeclare(rows)
}

// Attempt is which run of the step is the current one: there is only one.
func Attempt(*model.Step) int { return 1 }

// open tells whether the step has an output its agent may tell of, by the
// outputs of the step's current attempt, which it gives.
func (s *Service) open(step Step) ([]*model.StepOutput, error) {
	if !step.Workflow.Running() && s.now().After(time.Unix(step.Workflow.Finished, 0).Add(lateFor)) {
		return nil, fmt.Errorf("%w: its workflow ended more than %s ago", ErrOver, lateFor)
	}
	all, err := s.store.OutputsOfStep(step.ID)
	if err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(o *model.StepOutput) bool { return o.Attempt != Attempt(step.Step) })
	if len(all) == 0 {
		return nil, fmt.Errorf("%w: it has none", ErrOver)
	}
	return all, nil
}

// Content is the content of a file.
type Content struct {
	SHA256 string
	Size   int64
}

func (s *Service) checkContent(c Content) error {
	if len(c.SHA256) != sha256.Size*2 || strings.Trim(c.SHA256, "0123456789abcdef") != "" {
		return fmt.Errorf("%w: SHA-256 %q", ErrInvalid, c.SHA256)
	}
	if c.Size < 0 || c.Size > s.opts.MaxFile {
		return fmt.Errorf("%w: a file of %s, at most %s", ErrInvalid, bytesText(c.Size), bytesText(s.opts.MaxFile))
	}
	return nil
}

// Upload tells what to do with a content.
type Upload struct {
	// Have tells that nothing is to be done.
	Have bool
	// Link is where to write it, if not nil; else it is to be given to Put
	// with BlobID.
	Link   *blob.SignedURL
	BlobID int64
}

// Upload tells where to write each of the contents.
func (s *Service) Upload(ctx context.Context, step Step, contents []Content) ([]Upload, error) {
	if len(contents) > MaxUpload {
		return nil, fmt.Errorf("%w: %d contents at once, at most %d", ErrInvalid, len(contents), MaxUpload)
	}
	for _, c := range contents {
		if err := s.checkContent(c); err != nil {
			return nil, err
		}
	}
	if _, err := s.open(step); err != nil {
		return nil, err
	}
	now := s.now()
	blobs, err := s.find(step.Scope, contents, now.Add(-writableFor))
	if err != nil {
		return nil, err
	}
	var created []*model.Blob
	var size int64
	for _, c := range contents {
		if blobs[c] == nil {
			b := &model.Blob{
				Key: "outputs/" + strings.ToLower(rand.Text()), SHA256: c.SHA256, Size: c.Size,
				RepoID: step.Scope.RepoID, State: model.BlobPending, Created: now.Unix(),
			}
			blobs[c] = b
			created = append(created, b)
			size += c.Size
		}
	}
	if len(created) > 0 {
		if err := s.room(size); err != nil {
			return nil, err
		}
		// the rows first: an object without one would stay for ever
		if err := s.store.BlobsCreate(created); err != nil {
			return nil, err
		}
		s.used.Add(size)
	}
	uploads := make([]Upload, len(contents))
	for i, c := range contents {
		b := blobs[c]
		if b.State != model.BlobPending {
			uploads[i].Have = true
			continue
		}
		uploads[i].BlobID = b.ID
		if !s.putLinks.Load() {
			continue
		}
		link, err := s.blobs.SignPut(ctx, b.Key, blob.SignPutOptions{Expires: writeExpiry, Size: b.Size, SHA256: b.SHA256, IfAbsent: true})
		switch {
		case err == nil:
			uploads[i].Link = &link
		case !errors.Is(err, blob.ErrUnsupported):
			return nil, err
		}
	}
	return uploads, nil
}

// find gives the best blob in scope of each content that has one.
func (s *Service) find(scope model.BlobScope, contents []Content, since time.Time) (map[Content]*model.Blob, error) {
	sums := make([]string, len(contents))
	for i, c := range contents {
		sums[i] = c.SHA256
	}
	slices.Sort(sums)
	found, err := s.store.BlobsFind(scope, slices.Compact(sums), since.Unix())
	if err != nil {
		return nil, err
	}
	blobs := make(map[Content]*model.Blob, len(contents))
	for _, b := range found { // the best first
		c := Content{b.SHA256, b.Size}
		if blobs[c] == nil {
			blobs[c] = b
		}
	}
	return blobs, nil
}

// Put writes the blob Upload gave the id of, from r. There are putsAtOnce at
// a time, the others wait.
func (s *Service) Put(ctx context.Context, step Step, blobID int64, r io.Reader) error {
	if _, err := s.open(step); err != nil {
		return err
	}
	b, err := s.store.BlobGet(blobID)
	if err != nil {
		return err
	}
	if b.RepoID != step.Scope.RepoID {
		return fmt.Errorf("%w: blob %d", ErrInvalid, blobID)
	}
	switch {
	case b.State == model.BlobStored || b.State == model.BlobReady:
		return nil // by an earlier one, its answer lost
	case b.State == model.BlobDead || s.now().After(time.Unix(b.Created, 0).Add(writableFor+writeExpiry)):
		return ErrGone
	}
	select {
	case s.puts <- struct{}{}:
		defer func() { <-s.puts }()
	case <-ctx.Done():
		return ctx.Err()
	}
	// one that exists has the content: nothing else is ever written to the key
	if _, err := s.blobs.Put(ctx, b.Key, r, b.Size, blob.PutOptions{SHA256: b.SHA256, IfAbsent: true}); err != nil && !errors.Is(err, blob.ErrExists) {
		return err
	}
	return s.store.BlobsStored([]int64{b.ID})
}

// Publish tells what became of outputs of the step, all of them or none. It
// gives the SHA-256 of the files whose content was not written: then nothing
// is told. The same told again is well.
func (s *Service) Publish(ctx context.Context, step Step, results []*model.OutputResult) ([]string, error) {
	declared, err := s.open(step)
	if err != nil {
		return nil, err
	}
	if err := s.check(results, declared); err != nil {
		return nil, err
	}
	if err := s.seeWritten(ctx, step.Scope, results); err != nil {
		return nil, err
	}
	return s.store.OutputsPublish(ctx, step.Scope, step.ID, Attempt(step.Step), results, s.now().Unix())
}

// check checks what an agent told, completes it and puts it in order.
func (s *Service) check(results []*model.OutputResult, declared []*model.StepOutput) error {
	files, paths, size := 0, 0, int64(0)
	told := make(map[string]struct{}, len(results))
	for _, r := range results {
		if _, twice := told[r.Name]; twice {
			return fmt.Errorf("%w: %q twice", ErrInvalid, r.Name)
		}
		told[r.Name] = struct{}{}
		switch r.State {
		case model.OutputKept:
			if len(r.Files) == 0 {
				return fmt.Errorf("%w: %q kept without a file", ErrInvalid, r.Name)
			}
		case model.OutputEmpty, model.OutputSkipped, model.OutputFailed:
			if len(r.Files) > 0 {
				return fmt.Errorf("%w: %q is %s and has files", ErrInvalid, r.Name, r.State)
			}
		default:
			return fmt.Errorf("%w: %q is %q", ErrInvalid, r.Name, r.State)
		}
		r.Reason = strings.ToValidUTF8(r.Reason, "�")
		if len(r.Reason) > maxReason {
			r.Reason = strings.ToValidUTF8(r.Reason[:maxReason], "")
		}
		slices.SortFunc(r.Files, func(a, b model.OutputFile) int { return strings.Compare(a.Path, b.Path) })
		for i := range r.Files {
			f := &r.Files[i]
			if err := CheckPath(f.Path); err != nil {
				return err
			}
			if i > 0 && r.Files[i-1].Path == f.Path {
				return fmt.Errorf("%w: %q twice in %q", ErrInvalid, f.Path, r.Name)
			}
			if err := s.checkContent(Content{f.SHA256, f.Size}); err != nil {
				return err
			}
			f.Mode &= 0o777
			paths += len(f.Path)
			size += f.Size
		}
		files += len(r.Files)
		r.Digest = ""
		if r.State == model.OutputKept {
			r.Digest = Digest(r.Files)
		}
	}
	for _, o := range declared {
		if _, again := told[o.Name]; !again {
			files, size = files+o.Files, size+o.Size
		}
	}
	switch {
	case files > s.opts.MaxFiles:
		return fmt.Errorf("%w: %d files of a step, at most %d", ErrInvalid, files, s.opts.MaxFiles)
	case size > s.opts.MaxStep:
		return fmt.Errorf("%w: %s of a step, at most %s", ErrInvalid, bytesText(size), bytesText(s.opts.MaxStep))
	case paths > MaxPaths:
		return fmt.Errorf("%w: %d bytes of paths, at most %d", ErrInvalid, paths, MaxPaths)
	}
	return nil
}

// seeWritten looks for the blobs written by links, which nobody told of.
func (s *Service) seeWritten(ctx context.Context, scope model.BlobScope, results []*model.OutputResult) error {
	var contents []Content
	for _, r := range results {
		for _, f := range r.Files {
			contents = append(contents, Content{f.SHA256, f.Size})
		}
	}
	if len(contents) == 0 {
		return nil
	}
	blobs, err := s.find(scope, contents, s.now().Add(-abandonAfter))
	if err != nil {
		return err
	}
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(statsAtOnce)
	seen := make(chan int64, len(blobs))
	for _, b := range blobs {
		if b.State != model.BlobPending {
			continue
		}
		group.Go(func() error {
			info, err := s.blobs.Stat(ctx, b.Key)
			if errors.Is(err, blob.ErrNotFound) {
				return nil
			}
			if err == nil && info.Size == b.Size {
				seen <- b.ID
			}
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return err
	}
	close(seen)
	var ids []int64
	for id := range seen {
		ids = append(ids, id)
	}
	return s.store.BlobsStored(ids)
}

// CheckPath tells whether a file of an output may have the path: a relative
// one, split by slashes, without "." or "..", of text that can be shown.
func CheckPath(p string) error {
	switch {
	case p == "" || len(p) > MaxPath:
		return fmt.Errorf("%w: a path of %d bytes, want 1 to %d", ErrInvalid, len(p), MaxPath)
	case !utf8.ValidString(p) || strings.ContainsFunc(p, unicode.IsControl) || strings.Contains(p, `\`),
		p == ".", p == "..", strings.HasPrefix(p, "/"), strings.HasPrefix(p, "../"), path.Clean(p) != p:
		return fmt.Errorf("%w: path %q", ErrInvalid, p)
	}
	return nil
}

// Digest is the SHA-256 of a set of files, which are in the order of their
// paths: of a line "<sha256> <size> <mode in octal> <path>" of each.
func Digest(files []model.OutputFile) string {
	h := sha256.New()
	for _, f := range files {
		fmt.Fprintf(h, "%s %d %o %s\n", f.SHA256, f.Size, f.Mode, f.Path)
	}
	return hex.EncodeToString(h.Sum(nil))
}
