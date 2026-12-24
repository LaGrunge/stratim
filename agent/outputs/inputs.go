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

package outputs

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/rs/zerolog/log"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/delivery"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
)

const (
	// AskFor is how long the server may take to tell where the files of a step
	// are: it waits itself for those still sent.
	askFor = proto.InputWait + 5*time.Minute
	// AskPause is at least between two questions.
	askPause = time.Second
	// GetFor and getRate are how long getting files takes at most: that, and what
	// they need at so many bytes a second.
	getFor  = 10 * time.Minute
	getRate = 1 << 20
	// ListFor is how long the server may take to tell which files an input has.
	listFor = 5 * time.Minute
	// RoomFor is how long room on the disk is waited for, looked for each
	// roomPause.
	roomFor   = 5 * time.Minute
	roomPause = 2 * time.Second
	// WrongTries are how often a content that is not the right one is read.
	wrongTries = 3
)

// ErrWrong is a content that is not what its hash tells.
var errWrong = errors.New("its content is not the one that was kept")

// input is one whose files are got.
type input struct {
	*proto.StepInput
	files []*inputFile
	// failed is why it is not there, "" if it is.
	failed string
}

// toGet tells whether it has files to get.
func (in *input) toGet() bool {
	return in.GetState() != proto.InputLocal && in.GetState() != proto.InputAbsent
}

type inputFile struct {
	*proto.OutputFile
	at      string // relative to the base of the workspace
	page    *page
	content *incoming
}

// page are files of an input that are told of at once, with links that work for a
// few minutes.
type page struct {
	input *input
	after int64

	mu    sync.Mutex
	links map[string]string // by the path
	asked int
}

// incoming is a content to get, for one file or more.
type incoming struct {
	of *inputFile // the first
	// offset is where it is in the room.
	offset int64
}

// within gives the ctx with a limit, and what makes an error that tells which
// limit it was.
func within(ctx context.Context, limit time.Duration, what string) (context.Context, func(error) error, context.CancelFunc) {
	over := fmt.Errorf("%s within %s", what, limitText(limit))
	limited, cancel := context.WithTimeoutCause(ctx, limit, over)
	return limited, tellOver(ctx, limited, over), cancel
}

// tellOver makes the errors of what ran with the limited context tell that its time
// was over, if it was.
func tellOver(ctx, limited context.Context, over error) func(error) error {
	return func(err error) error {
		switch {
		case err == nil:
			return nil
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(context.Cause(limited), over) && (errors.Is(err, over) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)):
			return over
		case errors.Is(context.Cause(limited), over):
			return fmt.Errorf("%w: %s", over, message(err))
		}
		return err
	}
}

// watch is a limit whose time goes on only while someone is at work.
type watch struct {
	mu    sync.Mutex
	left  time.Duration
	since time.Time
	busy  int
	timer *time.Timer
}

// withinWork is within, but that the limit is of the time the watch goes.
func withinWork(ctx context.Context, limit time.Duration, what string) (context.Context, *watch, func(error) error, context.CancelFunc) {
	over := fmt.Errorf("%s within %s", what, limitText(limit))
	limited, cancel := context.WithCancelCause(ctx)
	w := &watch{left: limit, timer: time.AfterFunc(limit, func() { cancel(over) })}
	w.timer.Stop()
	return limited, w, tellOver(ctx, limited, over), func() {
		w.timer.Stop()
		cancel(nil)
	}
}

// work is told when someone begins, and with false when they end or wait for a turn.
func (w *watch) work(on bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if on {
		if w.busy++; w.busy == 1 {
			w.since = time.Now()
			w.timer.Reset(w.left)
		}
		return
	}
	if w.busy--; w.busy == 0 {
		w.timer.Stop()
		w.left -= time.Since(w.since)
	}
}

// turn waits for one of so many turns, and gives what gives it back. The watch does
// not go meanwhile: others have them.
func (w *watch) turn(ctx context.Context, turns chan struct{}) (func(), error) {
	w.work(false)
	defer w.work(true)
	select {
	case turns <- struct{}{}:
		return func() { <-turns }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Bring implements runtime.InputBringer: the files wait on the disk of the agent
// until all are there and checked.
func (w *Workflow) Bring(ctx context.Context, of *backend_types.Step, start func([]delivery.File, func()) error) error {
	s := w.step(of)
	if !slices.ContainsFunc(of.Inputs, func(in *backend_types.Input) bool { return !in.InWorkspace() }) {
		// nothing to wait for: the server is asked so that it tells of them
		w.sending.Go(func() {
			if _, err := w.askInputs(w.ctx, s, false); err != nil {
				log.Debug().Err(err).Str("workflow_id", w.id).Str("step", of.Name).Msg("inputs: the server does not tell of them")
			}
		})
		return start(nil, func() {})
	}

	inputs, err := w.askInputs(ctx, s, true)
	if err != nil {
		return w.notBrought(ctx, s, nil, err)
	}
	if err := failures(inputs); err != nil {
		return w.notBrought(ctx, s, inputs, err)
	}
	began := time.Now()
	files, room, err := w.getInputs(ctx, s, inputs)
	if err != nil {
		return w.notBrought(ctx, s, inputs, err)
	}
	if room != nil {
		defer room.Close()
	}
	var got, took time.Duration
	got = time.Since(began)
	err = start(files, func() {
		took = time.Since(began)
		w.brought(s, inputs, got, took)
	})
	if err != nil {
		if _, ok := errors.AsType[*delivery.PlaceError](err); ok {
			return w.notBrought(ctx, s, inputs, err)
		}
		w.tellInputs(s, inputs, fmt.Errorf("the step did not start: %w", err), took)
		return err
	}
	w.tellInputs(s, inputs, nil, took)
	return nil
}

// brought tells the log of the step that its files are in place, and how long that
// took, of which getting them.
func (w *Workflow) brought(s *step, inputs []*input, got, took time.Duration) {
	for _, in := range inputs {
		switch in.GetState() {
		case proto.InputLocal:
			w.linef(s, "%s: in the workspace", in.GetName())
		case proto.InputAbsent:
			w.linef(s, "%s: not there, and optional: %s", in.GetName(), in.GetReason())
		default:
			w.linef(s, "%s: %s of pipeline #%d (got in %s, in place after %s)", in.GetName(), countText(int(in.GetFiles()), in.GetSize()), in.GetPipeline(), seconds(got), seconds(took))
		}
	}
}

// notBrought ends a step that does not start as its inputs are not there. It tells
// its log, the server and the user why.
func (w *Workflow) notBrought(ctx context.Context, s *step, inputs []*input, err error) error {
	if ctx.Err() != nil {
		return err // it was stopped
	}
	err = errors.New(message(err))
	log.Warn().Err(err).Str("workflow_id", w.id).Str("step", s.Name).Msg("inputs: not brought")
	w.linef(s, "%s", err)
	w.linef(s, "the step does not start")
	w.tellInputs(s, inputs, err, 0)
	return fmt.Errorf("the step did not start, for its inputs: %w", err)
}

// failures are what the server or the agent told of inputs that are not there, as
// one error.
func failures(inputs []*input) error {
	var failed []string
	for _, in := range inputs {
		if reason := cmp.Or(in.failed, in.GetReason()); in.GetState() == proto.InputFailed || in.failed != "" {
			failed = append(failed, fmt.Sprintf("%s: %s", in.GetName(), reason))
		}
	}
	if len(failed) == 0 {
		return nil
	}
	return errors.New(strings.Join(failed, "; "))
}

func (w *Workflow) linef(s *step, format string, args ...any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.line(s.Step, "inputs: "+snapshot.Text(fmt.Sprintf(format, args...)))
	w.wrote = true
}

// tellInputs tells the server what became of the inputs it had the agent get,
// beside the step.
func (w *Workflow) tellInputs(s *step, inputs []*input, err error, took time.Duration) {
	req := &proto.InputsDoneRequest{Step: s.ref}
	for _, in := range inputs {
		if in.GetState() != proto.InputPending {
			continue
		}
		result := &proto.InputResult{Input: in.GetInput(), State: proto.InputDelivered, TookMs: took.Milliseconds()}
		if reason := in.failed; reason != "" || err != nil {
			if reason == "" {
				reason = message(err)
			}
			result.State, result.Reason = proto.InputFailed, reason
		}
		req.Inputs = append(req.Inputs, result)
	}
	if len(req.Inputs) == 0 {
		return
	}
	w.sending.Go(func() {
		if _, err := call(w.ctx, "tell of inputs", func(ctx context.Context) (*proto.InputsDoneResponse, error) {
			return w.keeper.api.InputsDone(ctx, req)
		}); err != nil {
			log.Warn().Err(err).Str("workflow_id", w.id).Str("step", s.Name).Msg("inputs: the server was not told of them")
		}
	})
}

// askInputs asks the server where the inputs of a step are from, and waits for
// those still sent.
func (w *Workflow) askInputs(ctx context.Context, s *step, log bool) ([]*input, error) {
	ctx, errOf, cancel := within(ctx, askFor, "the server did not tell where the files are")
	defer cancel()
	waited := ""
	for {
		resp, err := call(ctx, "ask for inputs", func(ctx context.Context) (*proto.InputsResponse, error) {
			return w.keeper.api.Inputs(ctx, &proto.InputsRequest{Step: s.ref})
		})
		if err != nil {
			return nil, errOf(err)
		}
		if resp.GetWaitsFor() == "" {
			inputs := make([]*input, len(resp.GetInputs()))
			for i, in := range resp.GetInputs() {
				inputs[i] = &input{StepInput: in}
			}
			if len(inputs) != len(s.Inputs) {
				return nil, fmt.Errorf("the server told of %d inputs, and the step has %d", len(inputs), len(s.Inputs))
			}
			w.keeper.setGets(int(resp.GetMaxGets()))
			return inputs, nil
		}
		if waited != resp.GetWaitsFor() && log {
			waited = resp.GetWaitsFor()
			w.linef(s, "waiting for %s, which is still being sent, until %s after the end of its step at most", waited, limitText(proto.InputWait))
		}
		select {
		case <-time.After(askPause):
		case <-ctx.Done():
			return nil, errOf(ctx.Err())
		}
	}
}

func (k *Keeper) setGets(most int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if most = max(most, 1); k.gets == nil || cap(k.gets) != most {
		k.gets = make(chan struct{}, most)
	}
}

func (k *Keeper) getTurns() chan struct{} {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.gets
}

// getInputs gets the files of the inputs. The room they are in is to be closed
// once they were used.
func (w *Workflow) getInputs(ctx context.Context, s *step, inputs []*input) (files []delivery.File, room *snapshot.Room, err error) {
	var size int64
	for _, in := range inputs {
		if in.toGet() {
			size += in.GetSize()
		}
	}
	if !slices.ContainsFunc(inputs, (*input).toGet) {
		return nil, nil, nil
	}
	limit := w.keeper.getFor + time.Duration(size/getRate)*time.Second
	for _, in := range inputs {
		if !in.toGet() {
			continue
		}
		w.linef(s, "%s: getting %s, for %s at most", in.GetName(), countText(int(in.GetFiles()), in.GetSize()), limitText(limit))
		in.failed = w.list(ctx, s, in)
	}
	if err := failures(inputs); err != nil {
		return nil, nil, err
	}
	all, err := layOut(inputs)
	if err != nil {
		return nil, nil, err
	}
	contents, size := contentsOf(all)
	if room, err = w.room(ctx, s, size); err != nil {
		return nil, nil, err
	}
	// not of the wait for room, or for others: it is told as the time of getting them
	ctx, watch, errOf, cancel := withinWork(ctx, limit, "the files could not be got")
	defer cancel()
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(linksAtOnce)
	for _, c := range contents {
		group.Go(func() error {
			if err := w.getContent(groupCtx, s, c, room, watch); err != nil {
				if s, ok := status.FromError(err); ok && s.Code() != codes.Canceled && s.Code() != codes.DeadlineExceeded {
					err = errors.New(s.Message())
				}
				return fmt.Errorf("%s: %s: %w", c.of.page.input.GetName(), snapshot.Text(c.of.GetPath()), err)
			}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		_ = room.Close()
		return nil, nil, errOf(err)
	}
	for _, f := range all {
		files = append(files, delivery.File{
			Path: f.at, From: f.page.input.GetName(), Mode: fs.FileMode(f.GetMode()).Perm(), Size: f.GetSize(), Sum: string(f.GetSha256()), //nolint:gosec // permission bits
			Open: func() io.Reader { return io.NewSectionReader(room, f.content.offset, f.GetSize()) },
		})
	}
	return files, room, nil
}

// list is listInput with a limit of its own. It gives why the files are not known.
func (w *Workflow) list(ctx context.Context, s *step, in *input) string {
	ctx, errOf, cancel := within(ctx, listFor, "the server did not tell which files there are")
	defer cancel()
	if err := errOf(w.listInput(ctx, s, in)); err != nil {
		return message(err)
	}
	return ""
}

// room waits for room on the disk, which others give back when their files are
// sent or in place.
func (w *Workflow) room(ctx context.Context, s *step, size int64) (*snapshot.Room, error) {
	for began, told := time.Now(), false; ; {
		room, later, err := w.keeper.disk.Room(size)
		if err == nil || !later || time.Since(began) > roomFor {
			return room, err
		}
		if !told {
			w.linef(s, "waiting for room on the agent, for %s at most: %s", limitText(roomFor), err)
			told = true
		}
		select {
		case <-time.After(roomPause):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// listInput gets which files an input has, and checks that they are all of them.
func (w *Workflow) listInput(ctx context.Context, s *step, in *input) error {
	digest := sha256.New()
	var size int64
	for after := int64(0); ; {
		p := &page{input: in, after: after}
		resp, err := w.askPage(ctx, s, p)
		if err != nil {
			return err
		}
		for _, f := range resp.GetFiles() {
			file := f.GetFile()
			if !snapshot.CheckPath(file.GetPath()) || len(file.GetSha256()) != sha256.Size || file.GetSize() < 0 {
				return fmt.Errorf("the server told of a file %q that is none to be kept", snapshot.Text(file.GetPath()))
			}
			mode := fs.FileMode(file.GetMode()) //nolint:gosec // permission bits
			_, _ = io.WriteString(digest, snapshot.DigestLine(hex.EncodeToString(file.GetSha256()), file.GetSize(), mode, file.GetPath()))
			size += file.GetSize()
			in.files = append(in.files, &inputFile{OutputFile: file, at: path.Join(in.GetDir(), file.GetPath()), page: p})
		}
		if len(in.files) > int(in.GetFiles()) {
			break
		}
		if resp.GetNext() == 0 {
			break
		}
		after = resp.GetNext()
	}
	switch {
	case len(in.files) != int(in.GetFiles()):
		return fmt.Errorf("it has %d files, and not the %d that were kept", len(in.files), in.GetFiles())
	case size != in.GetSize(), hex.EncodeToString(digest.Sum(nil)) != in.GetDigest():
		return errors.New("its files are not the ones that were kept")
	}
	return nil
}

// askPage gets the files of a page with new links.
func (w *Workflow) askPage(ctx context.Context, s *step, p *page) (*proto.InputFilesResponse, error) {
	resp, err := call(ctx, "ask for the files of an input", func(ctx context.Context) (*proto.InputFilesResponse, error) {
		return w.keeper.api.InputFiles(ctx, &proto.InputFilesRequest{Step: s.ref, Input: p.input.GetInput(), After: p.after})
	})
	if err != nil {
		return nil, err
	}
	p.links = make(map[string]string)
	for _, f := range resp.GetFiles() {
		p.links[f.GetFile().GetPath()] = f.GetLink()
	}
	p.asked++
	return resp, nil
}

// link gives the link of a file, "" if it has none, and which one it is. A new
// one is asked for if the refused is still the last.
func (w *Workflow) link(ctx context.Context, s *step, f *inputFile, refused int) (string, int, error) {
	f.page.mu.Lock()
	defer f.page.mu.Unlock()
	if refused == f.page.asked {
		if _, err := w.askPage(ctx, s, f.page); err != nil {
			return "", 0, err
		}
	}
	return f.page.links[f.GetPath()], f.page.asked, nil
}

// layOut checks that all files have a place of their own.
func layOut(inputs []*input) ([]*inputFile, error) {
	var all []*inputFile
	there := make(map[string]*inputFile)
	for _, in := range inputs {
		for _, f := range in.files {
			other := there[f.at]
			switch {
			case !fs.ValidPath(f.at):
				return nil, fmt.Errorf("%s: %s is not in the workspace", in.GetName(), snapshot.Text(f.at))
			case other == nil:
				there[f.at] = f
				all = append(all, f)
			case string(other.GetSha256()) != string(f.GetSha256()):
				return nil, fmt.Errorf("%s and %s both have a file %s, which are not the same", other.page.input.GetName(), in.GetName(), snapshot.Text(f.at))
			default: // one of two that may be run is, whichever comes first
				other.Mode |= f.GetMode()
			}
		}
	}
	for _, f := range all {
		for dir := path.Dir(f.at); dir != "."; dir = path.Dir(dir) {
			if other := there[dir]; other != nil {
				return nil, fmt.Errorf("%s has a file %s where %s has a directory", other.page.input.GetName(), snapshot.Text(dir), f.page.input.GetName())
			}
		}
	}
	return all, nil
}

// contentsOf are the contents of the files, each once, and the size of them.
func contentsOf(files []*inputFile) (contents []*incoming, size int64) {
	by := make(map[string]*incoming)
	for _, f := range files {
		sum := string(f.GetSha256())
		if by[sum] == nil {
			by[sum] = &incoming{of: f, offset: size}
			contents = append(contents, by[sum])
			size += f.GetSize()
		}
		f.content = by[sum]
	}
	return contents, size
}

// getting is a content that is being read, from where the try before left off.
type getting struct {
	*incoming
	watch *watch
	to    io.WriterAt
	hash  hash.Hash
	at    int64
}

func (g *getting) again() { g.hash, g.at = sha256.New(), 0 }

// read takes what is in r from where it is.
func (g *getting) read(r io.Reader) error {
	size := g.of.GetSize()
	n, err := io.Copy(io.MultiWriter(io.NewOffsetWriter(g.to, g.offset+g.at), g.hash), io.LimitReader(r, size-g.at))
	g.at += n
	if err != nil {
		return err
	}
	if g.at < size {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// getContent gets a content and checks it.
func (w *Workflow) getContent(ctx context.Context, s *step, c *incoming, to io.WriterAt, watch *watch) error {
	watch.work(true)
	defer watch.work(false)
	g := &getting{incoming: c, to: to, watch: watch}
	g.again()
	var broken tries
	refused, refusals, wrong := 0, 0, 0
	var last error // of the tries, for when their time is over
	_, err := retry(ctx, "get", func() (_ struct{}, err error) {
		defer func() {
			if err != nil && ctx.Err() == nil {
				last = err
				if errors.Is(err, errSilent) {
					w.linef(s, "%s: %s; going on from %s of %s", c.of.GetPath(), err, snapshot.Bytes(g.at), snapshot.Bytes(c.of.GetSize()))
				}
			}
		}()
		if g.at < c.of.GetSize() {
			link, asked, err := w.link(ctx, s, c.of, refused)
			if err != nil {
				return struct{}{}, backoff.Permanent(err) // it was tried again already
			}
			if link != "" {
				err = w.getLink(ctx, g, link)
			} else {
				err = w.getServer(ctx, s, g)
			}
			switch {
			case errors.Is(err, errAgain):
				if refused = asked; refusals == links {
					return struct{}{}, backoff.Permanent(err)
				}
				refusals++
				return struct{}{}, err
			case err != nil && link == "":
				return struct{}{}, serverError(err, &broken)
			case err != nil:
				return struct{}{}, err
			}
		}
		if string(g.hash.Sum(nil)) == string(c.of.GetSha256()) {
			return struct{}{}, nil
		}
		g.again()
		if wrong++; wrong == wrongTries {
			return struct{}{}, backoff.Permanent(errWrong)
		}
		return struct{}{}, errWrong
	})
	if err != nil && ctx.Err() != nil && last != nil {
		return last
	}
	return err
}

// serverError gives the error of a try through the server as one that ends the
// tries if a later one is of no use.
func serverError(err error, broken *tries) error {
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, errSilent) {
		return err
	}
	switch status.Code(err) {
	case codes.Unavailable, codes.Unauthenticated, codes.DeadlineExceeded, codes.Aborted:
		return err
	}
	return broken.again(err)
}

// getServer reads a content through the server.
func (w *Workflow) getServer(ctx context.Context, s *step, g *getting) error {
	done, err := g.watch.turn(ctx, w.keeper.getTurns())
	if err != nil {
		return err
	}
	defer done()
	ctx, silence, errOf, cancel := w.untilSilent(ctx)
	defer cancel()
	stream, err := w.keeper.api.InputGet(ctx, &proto.InputGetRequest{Step: s.ref, Input: g.of.page.input.GetInput(), Path: g.of.GetPath(), Offset: g.at})
	if err != nil {
		return errOf(err)
	}
	silence.r = &messages{next: func() ([]byte, error) {
		m, err := stream.Recv()
		return m.GetData(), err
	}}
	return errOf(g.read(silence))
}

// messages reads what comes in parts.
type messages struct {
	next func() ([]byte, error)
	left []byte
}

func (m *messages) Read(p []byte) (int, error) {
	for len(m.left) == 0 {
		var err error
		if m.left, err = m.next(); err != nil {
			return 0, err
		}
	}
	n := copy(p, m.left)
	m.left = m.left[n:]
	return n, nil
}

// errSilent ends a try nothing comes of.
var errSilent = errors.New("nothing came")

// watchful is a try that ends once nothing came for a while.
type watchful struct {
	r     io.Reader
	timer *time.Timer
	idle  time.Duration
}

// untilSilent gives a context that ends if the try is silent for too long, what
// watches what it reads, and what gives its error.
func (w *Workflow) untilSilent(ctx context.Context) (context.Context, *watchful, func(error) error, context.CancelFunc) {
	idle := w.keeper.silence
	silent := fmt.Errorf("%w for %s", errSilent, idle)
	limited, cancel := context.WithCancelCause(ctx)
	r := &watchful{idle: idle, timer: time.AfterFunc(idle, func() { cancel(silent) })}
	return limited, r, func(err error) error {
			if err != nil && ctx.Err() == nil && errors.Is(context.Cause(limited), errSilent) {
				return silent
			}
			return err
		}, func() {
			r.timer.Stop()
			cancel(nil)
		}
}

func (r *watchful) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.timer.Reset(r.idle)
	}
	return n, err
}

// getLink reads a content by a link.
func (w *Workflow) getLink(ctx context.Context, g *getting, link string) error {
	done, err := g.watch.turn(ctx, w.keeper.getLinks)
	if err != nil {
		return err
	}
	defer done()
	ctx, silence, errOf, cancel := w.untilSilent(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return backoff.Permanent(errors.New("the server gave a link that is none"))
	}
	if g.at > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", g.at))
	}
	began := time.Now()
	resp, err := w.keeper.http.Do(req)
	if err != nil {
		// without the link: who has it may read
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			err = urlErr.Err
		}
		return w.keeper.stores.failed(req.URL.Host, began, fmt.Errorf("the store does not answer: %w", errOf(err)))
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= http.StatusInternalServerError, resp.StatusCode == http.StatusRequestTimeout, resp.StatusCode == http.StatusTooManyRequests:
		return w.keeper.stores.failed(req.URL.Host, began, fmt.Errorf("the store answered %s", resp.Status))
	}
	w.keeper.stores.answered(req.URL.Host)
	switch {
	case resp.StatusCode == http.StatusOK:
		g.again() // all of it, whatever was asked for
	case resp.StatusCode == http.StatusPartialContent && strings.HasPrefix(resp.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", g.at)):
	case resp.StatusCode == http.StatusPartialContent:
		g.again()
		return errors.New("the store answered with another part of the file")
	default:
		return fmt.Errorf("%w: %s", errAgain, resp.Status)
	}
	silence.r = resp.Body
	if err := errOf(g.read(silence)); err != nil {
		return fmt.Errorf("the store broke off: %w", err)
	}
	return nil
}

func limitText(limit time.Duration) string {
	if limit < time.Minute {
		return limit.Round(time.Second).String()
	}
	return fmt.Sprintf("%.0f min", math.Ceil(limit.Minutes()))
}

func countText(files int, size int64) string {
	noun := "files"
	if files == 1 {
		noun = "file"
	}
	return fmt.Sprintf("%d %s, %s", files, noun, snapshot.Bytes(size))
}
