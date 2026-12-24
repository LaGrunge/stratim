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
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"golang.org/x/sync/errgroup"

	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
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
	writableFor = 12 * time.Hour
	// How long after a blob was created it is deleted if nothing refers to it,
	// and its key forgotten if it is deleted. Nobody writes it by then: that is
	// writableFor, writeExpiry and the longest write, with time to spare for one
	// by a link, which ends when it wants.
	abandonAfter = 24 * time.Hour

	// PutsOfAgent are the most Puts of an agent at a time: others wait.
	PutsOfAgent = 3
	// The most Puts at a time, on the whole server, of the agents of the system
	// and of those of an organization, and how long one waits for its turn.
	putsAtOnce   = 8
	putsOfSystem = 6
	putsOfOrg    = 4
	putWait      = time.Minute
	putLeastRate = 512 << 10 // bytes a second
	putLeast     = time.Minute
	putLongest   = 6 * time.Hour
	// How often a Put looks whether its blob is still to be written.
	putLooks = time.Minute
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
	// ErrBusy is a Put, or an OpenInput, whose turn did not come: it is tried
	// again later.
	ErrBusy = errors.New("too many files are being sent or read")
	// ErrSlow is a Put that took too long for its size.
	ErrSlow = errors.New("the file came too slowly")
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

	puts    *turns
	gets    *turns
	room    room
	metrics metrics
	// putLinks tells that the links of the store to write are what they
	// should be: until it was tried the server moves the bytes.
	putLinks atomic.Bool
	// storeID is blob.ID of blobs, once it was read.
	storeID atomic.Pointer[string]
}

// Steps gives the workflows of a pipeline and the steps of one.
type Steps interface {
	WorkflowList(pipeline *model.Pipeline) ([]*model.Workflow, error)
	WorkflowLoad(id int64) (*model.Workflow, error)
	StepListFromWorkflowFind(workflow *model.Workflow) ([]*model.Step, error)
}

// New makes the service; Run is to be run for it.
func New(s store.OutputStore, steps Steps, blobs blob.Store, opts Options) (*Service, error) {
	if err := opts.Check(); err != nil {
		return nil, fmt.Errorf("the limits of outputs: %w", err)
	}
	return &Service{
		store: s, steps: steps, blobs: blobs, opts: opts, now: time.Now,
		puts: newTurns(), gets: newTurns(), metrics: newMetrics(),
	}, nil
}

// id gives which store the blobs are in.
func (s *Service) id(ctx context.Context) (string, error) {
	if id := s.storeID.Load(); id != nil {
		return *id, nil
	}
	id, err := blob.ID(ctx, s.blobs)
	if err != nil {
		return "", fmt.Errorf("the ID of the blob store: %w", err)
	}
	s.storeID.Store(&id)
	return id, nil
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
	if err := s.hasRoom(0); err != nil {
		l.Refused = err.Error() // for the user: nothing of the server in it
	}
	return l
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
	// When is the outcome of the step its files are kept after, any if empty.
	When string
	// FromBase tells what the paths of its files are relative to, see
	// model.StepOutput.
	FromBase bool
	// Keep is for how long its files are kept, the server's default if 0.
	Keep time.Duration
}

// Step is the step a call of an agent is about.
type Step struct {
	*model.Step
	Workflow *model.Workflow
	// RepoID is the step's repo. AnyRepo lets its agent use what the server has
	// of any other without writing it.
	RepoID  int64
	AnyRepo bool
	// AgentID is the agent that calls, OrgID whose it is, model.IDNotSet if it is
	// the system's.
	AgentID, OrgID int64
	// Declared gives what the config of the workflow declares, for when that
	// was not kept as the workflow was handed out.
	Declared func() ([]Declaration, error)
	// Pipeline is that of the Workflow. Inputs gives the inputs the config of the
	// workflow has for the step.
	Pipeline *model.Pipeline
	Inputs   func() ([]*Input, error)
}

// scope has the blobs the step may use.
func (s Step) scope(storeID string) model.BlobScope {
	return model.BlobScope{StoreID: storeID, RepoID: s.RepoID, StepID: s.ID, Attempt: s.Attempt, AnyRepo: s.AnyRepo}
}

// Declare keeps the outputs steps of the workflow declare, as it is handed to
// an agent; those of one not able to keep them are failed at once. Handed to
// another agent it is declared again, for what that one is able to.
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
				PipelineID: step.PipelineID, StepID: step.ID, Attempt: step.Attempt, Name: o.Name, When: cmp.Or(o.When, yaml_types.OutputAlways),
				FromBase: o.FromBase, State: model.OutputPending, Keep: int64(min(keep, maxKeep).Seconds()), Created: now, Updated: now,
			}
			if !able {
				row.State, row.Reason = model.OutputFailed, model.OutputAgentTooOld
			}
			rows = append(rows, row)
		}
	}
	return s.store.OutputsDeclare(rows)
}

// outputsOf gives the outputs of the step's current attempt, if its agent may
// still tell of them.
func (s *Service) outputsOf(step Step) ([]*model.StepOutput, error) {
	if !step.Workflow.Running() && s.now().After(time.Unix(step.Workflow.Finished, 0).Add(lateFor)) {
		return nil, fmt.Errorf("%w: its workflow ended more than %s ago", ErrOver, lateFor)
	}
	find := func() ([]*model.StepOutput, error) {
		all, err := s.store.OutputsOfStep(step.ID)
		return slices.DeleteFunc(all, func(o *model.StepOutput) bool { return o.Attempt != step.Attempt }), err
	}
	all, err := find()
	if err != nil {
		return nil, err
	}
	// not kept as the workflow was handed to this agent, which is able to
	lost := slices.ContainsFunc(all, func(o *model.StepOutput) bool {
		return o.State == model.OutputFailed && o.Reason == model.OutputAgentTooOld
	})
	if (len(all) == 0 || lost) && step.Declared != nil {
		declared, err := step.Declared()
		if err != nil {
			return nil, err
		}
		if len(declared) > 0 {
			if err := s.Declare(step.Workflow, declared, true); err != nil {
				return nil, err
			}
			if all, err = find(); err != nil {
				return nil, err
			}
		}
	}
	if len(all) == 0 {
		return nil, fmt.Errorf("%w: it has none", ErrOver)
	}
	return all, nil
}

// open is outputsOf for a step that has something to write: with an output not
// told of yet.
func (s *Service) open(step Step) ([]*model.StepOutput, error) {
	all, err := s.outputsOf(step)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(all, func(o *model.StepOutput) bool { return o.State == model.OutputPending }) {
		return nil, fmt.Errorf("%w: all are told of", ErrOver)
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
	declared, err := s.open(step)
	if err != nil {
		return nil, err
	}
	id, err := s.id(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	found, err := s.find(step.scope(id), contents, now.Add(-writableFor))
	if err != nil {
		return nil, err
	}
	blobs := make(map[Content]*model.Blob, len(contents))
	var created []*model.Blob
	for _, c := range contents {
		if blobs[c] != nil {
			continue
		}
		if len(found[c]) > 0 {
			blobs[c] = found[c][0]
			continue
		}
		blobs[c] = &model.Blob{
			Key: "outputs/" + strings.ToLower(rand.Text()), SHA256: c.SHA256, Size: c.Size, StoreID: id,
			RepoID: step.RepoID, StepID: step.ID, Attempt: step.Attempt, State: model.BlobPending, Created: now.Unix(),
		}
		created = append(created, blobs[c])
	}
	if err := s.create(ctx, declared, created); err != nil {
		return nil, err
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

// create keeps the blobs a step is given to write, if there is room for them.
func (s *Service) create(ctx context.Context, declared []*model.StepOutput, blobs []*model.Blob) error {
	if len(blobs) == 0 {
		return nil
	}
	limit := model.BlobLimit{Since: s.now().Add(-writableFor).Unix(), Files: s.opts.MaxFiles, Size: s.opts.MaxStep}
	for _, o := range declared { // those kept already
		limit.Files, limit.Size = limit.Files-o.Files, limit.Size-o.Size
	}
	var size int64
	for _, b := range blobs {
		size += b.Size
	}
	if err := s.reserve(ctx, size, func() error {
		// the rows first: an object without one would stay for ever
		return s.store.BlobsCreate(blobs, limit)
	}); err != nil {
		switch {
		case errors.Is(err, types.ErrBlobLimit):
			return fmt.Errorf("%w: a step may have %d files of %s in all", ErrInvalid, s.opts.MaxFiles, bytesText(s.opts.MaxStep))
		case errors.Is(err, types.ErrRecordNotExist):
			return fmt.Errorf("%w: it was deleted", ErrOver)
		case errors.Is(err, types.ErrStepAttemptOver):
			return fmt.Errorf("%w: %w", ErrOver, err)
		}
		return err
	}
	return nil
}

// find gives the blobs in scope of each content, the best first.
func (s *Service) find(scope model.BlobScope, contents []Content, since time.Time) (map[Content][]*model.Blob, error) {
	sums := make([]string, len(contents))
	for i, c := range contents {
		sums[i] = c.SHA256
	}
	slices.Sort(sums)
	found, err := s.store.BlobsFind(scope, slices.Compact(sums), since.Unix())
	if err != nil {
		return nil, err
	}
	blobs := make(map[Content][]*model.Blob, len(contents))
	for _, b := range found {
		c := Content{b.SHA256, b.Size}
		blobs[c] = append(blobs[c], b)
	}
	return blobs, nil
}

// putFor is how long the write of a file of size bytes may take.
func putFor(size int64) time.Duration {
	return min(putLeast+time.Duration(size/putLeastRate)*time.Second, putLongest)
}

// Put writes the blob Upload gave the id of, from r. There are putsAtOnce at
// a time, the others wait for a while.
func (s *Service) Put(ctx context.Context, step Step, blobID int64, r io.Reader) error {
	if _, err := s.open(step); err != nil {
		return err
	}
	if b, err := s.writable(step, blobID); err != nil || b == nil {
		return err
	}
	done, err := s.puts.take(ctx, step.AgentID, step.OrgID)
	if err != nil {
		return err
	}
	defer done()
	// again: it may have waited long
	b, err := s.writable(step, blobID)
	if err != nil || b == nil {
		return err
	}
	if err := s.hasRoom(0); err != nil {
		return err
	}
	arriving := &arrival{r: r, room: &s.room}
	defer arriving.end()
	writing, cancel := context.WithTimeoutCause(ctx, putFor(b.Size), ErrSlow)
	defer cancel()
	writing, giveUp := context.WithCancelCause(writing)
	defer giveUp(nil)
	go s.look(writing, b.ID, giveUp)
	// one that exists has the content: nothing else is ever written to the key
	if _, err := s.blobs.Put(writing, b.Key, arriving, b.Size, blob.PutOptions{SHA256: b.SHA256, IfAbsent: true}); err != nil && !errors.Is(err, blob.ErrExists) {
		switch cause := context.Cause(writing); {
		case ctx.Err() != nil:
			return err
		case errors.Is(cause, errNotPending):
			_, err := s.writable(step, blobID)
			return err
		case errors.Is(cause, ErrSlow) && arriving.all(b.Size):
			// all of it came: it is the store that does not answer
			return fmt.Errorf("%w: %w", blob.ErrTemporary, err)
		case errors.Is(cause, ErrSlow):
			return fmt.Errorf("%w: %s in more than %s", ErrSlow, bytesText(b.Size), putFor(b.Size))
		}
		return err
	}
	if stored, err := s.stored([]*model.Blob{b}); err != nil || stored > 0 {
		return err
	}
	// another one wrote it meanwhile, or it was given up
	_, err = s.writable(step, blobID)
	return err
}

// errNotPending ends a Put whose blob another one wrote, or that was given up.
var errNotPending = errors.New("the blob is not pending any more")

// look calls giveUp once the blob is not pending any more, until ctx is done:
// the room does not count on what is written of it then, and nobody needs it.
func (s *Service) look(ctx context.Context, blobID int64, giveUp context.CancelCauseFunc) {
	ticker := time.NewTicker(putLooks)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		b, err := s.store.BlobGet(blobID)
		if errors.Is(err, types.ErrRecordNotExist) || (err == nil && b.State != model.BlobPending) {
			giveUp(errNotPending)
			return
		}
	}
}

// writable gives the blob that the step was given to write, nil if it is
// written already.
func (s *Service) writable(step Step, blobID int64) (*model.Blob, error) {
	b, err := s.store.BlobGet(blobID)
	switch {
	case errors.Is(err, types.ErrRecordNotExist):
		return nil, ErrGone
	case err != nil:
		return nil, err
	case b.StepID != step.ID:
		return nil, fmt.Errorf("%w: blob %d", ErrInvalid, blobID)
	case b.State == model.BlobStored || b.State == model.BlobReady:
		return nil, nil // by an earlier one, its answer lost
	case b.Attempt != step.Attempt:
		return nil, ErrGone // of an earlier run
	case b.State != model.BlobPending || s.now().After(time.Unix(b.Created, 0).Add(writableFor+writeExpiry)):
		return nil, ErrGone
	}
	return b, nil
}

// stored tells that the blobs are written, and gives how many were not known
// to be.
func (s *Service) stored(blobs []*model.Blob) (int, error) {
	sizes, ids := make(map[int64]int64, len(blobs)), make([]int64, len(blobs))
	for i, b := range blobs {
		ids[i], sizes[b.ID] = b.ID, b.Size
	}
	return s.room.written(func() ([]int64, error) { return s.store.BlobsStored(ids) }, sizes)
}

// Publish tells what became of outputs of the step, all of them or none. It
// gives the SHA-256 of the files whose content was not written: then nothing
// is told. The same told again is well.
func (s *Service) Publish(ctx context.Context, step Step, results []*model.OutputResult) ([]string, error) {
	declared, err := s.outputsOf(step)
	if err != nil {
		return nil, err
	}
	if err := s.check(results, declared); err != nil {
		return nil, err
	}
	// what has no files is told also while the store of blobs does not work
	var id string
	if slices.ContainsFunc(results, func(r *model.OutputResult) bool { return len(r.Files) > 0 }) {
		if id, err = s.id(ctx); err != nil {
			return nil, err
		}
		if err := s.seeWritten(ctx, step.scope(id), results); err != nil {
			return nil, err
		}
	}
	missing, err := s.store.OutputsPublish(ctx, step.scope(id), step.ID, step.Attempt, results, s.now().Unix())
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil, fmt.Errorf("%w: it was deleted", ErrOver)
	}
	if errors.Is(err, types.ErrStepAttemptOver) {
		return nil, fmt.Errorf("%w: %w", ErrOver, err)
	}
	if err == nil && len(missing) == 0 {
		for _, r := range results {
			s.metrics.published.WithLabelValues(string(r.State)).Inc()
		}
	}
	return missing, err
}

// check checks what an agent told, completes it and puts it in order.
func (s *Service) check(results []*model.OutputResult, declared []*model.StepOutput) error {
	files, paths, size := 0, 0, int64(0)
	contents := make(map[string]struct{}) // each counts once, as it is kept
	told := make(map[string]struct{}, len(results))
	for _, r := range results {
		if _, twice := told[r.Name]; twice {
			return fmt.Errorf("%w: %q twice", ErrInvalid, r.Name)
		}
		told[r.Name] = struct{}{}
		if !slices.ContainsFunc(declared, func(o *model.StepOutput) bool { return o.Name == r.Name }) {
			return fmt.Errorf("%w: the step declares no %q", ErrInvalid, r.Name)
		}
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
		r.Reason = cleanReason(r.Reason)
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
			if _, again := contents[f.SHA256]; !again {
				contents[f.SHA256] = struct{}{}
				size += f.Size
			}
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
	found, err := s.find(scope, contents, s.now().Add(-abandonAfter))
	if err != nil {
		return err
	}
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(statsAtOnce)
	var mu sync.Mutex
	var seen []*model.Blob
	for _, blobs := range found {
		if blobs[0].State != model.BlobPending {
			continue
		}
		// all of them: a step asked for a content again long after may have
		// written only the last
		for _, b := range blobs {
			group.Go(func() error {
				info, err := s.blobs.Stat(ctx, b.Key)
				switch {
				case errors.Is(err, blob.ErrNotFound):
					return nil
				case err == nil && info.Size == b.Size:
					mu.Lock()
					defer mu.Unlock()
					seen = append(seen, b)
				}
				return err
			})
		}
	}
	if err := group.Wait(); err != nil {
		return err
	}
	_, err = s.stored(seen)
	return err
}

// cleanReason makes text of a reason, short enough, that any database takes and
// a page can show.
func cleanReason(reason string) string {
	reason = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, strings.ToValidUTF8(reason, "�"))
	if len(reason) > maxReason {
		reason = strings.ToValidUTF8(reason[:maxReason], "")
	}
	return reason
}

// CheckPath tells whether a file of an output may have the path: a relative
// one, split by slashes, without "." or "..", of text that can be shown.
func CheckPath(p string) error {
	switch {
	case p == "" || len(p) > MaxPath:
		return fmt.Errorf("%w: a path of %d bytes, want 1 to %d", ErrInvalid, len(p), MaxPath)
	case !snapshot.CheckPath(p):
		return fmt.Errorf("%w: path %q", ErrInvalid, p)
	}
	return nil
}

// Digest is the SHA-256 of a set of files, which are in the order of their
// paths: of a line "<sha256> <size> <mode in octal> <path>" of each.
func Digest(files []model.OutputFile) string {
	h := sha256.New()
	for _, f := range files {
		_, _ = io.WriteString(h, snapshot.DigestLine(f.SHA256, f.Size, fs.FileMode(f.Mode), f.Path)) //nolint:gosec // permission bits
	}
	return hex.EncodeToString(h.Sum(nil))
}
