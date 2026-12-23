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
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/rs/zerolog/log"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
)

const (
	// CallTime is how long the server may take to answer a call.
	callTime = 5 * time.Minute
	// Rounds are how often files the server lost are sent again.
	rounds = 3
	// Links are how often another link is asked for a file whose link the store
	// refused.
	links = 3
	// Chunk is how much of a file one message has.
	chunk = 1 << 20
	// LinkRate is the least a link is to be written at, in bytes a second.
	linkRate = 256 << 10
	// LinkSpare is how long a link has to work still to be used.
	linkSpare = time.Minute
)

// content is what is in one or more files.
type content struct {
	file *snapshot.File
	// lost tells why it was not sent, sent whether it was: the server may have
	// it.
	lost string
	sent bool
}

type contents map[string]*content

// sendStep sends the files of a step and tells the server what became of its
// outputs.
func (w *Workflow) sendStep(s *step) {
	var results []*snapshot.Result
	if s.taken != nil {
		var err error
		if results, err = s.taken.Read(w.ctx); err != nil && w.ctx.Err() != nil {
			w.givenUp(s)
			return
		} else if err != nil {
			w.allFailed(s, s.wanted, err)
			results = nil
		}
		w.mu.Lock()
		s.results = results
		w.mu.Unlock()
	}
	began := time.Now()
	all := make(contents)
	for _, r := range results {
		for _, f := range r.Files {
			all[string(f.SHA256)] = &content{file: f}
		}
	}
	missing := all
	var err error
	for range rounds {
		if err = w.upload(s, missing); err != nil {
			break
		}
		if missing, err = w.publish(w.ctx, s, results, all); err != nil || len(missing) == 0 {
			break
		}
	}
	if err == nil && len(missing) > 0 {
		err = errors.New("the server lost files again and again")
	}
	if err != nil && proto.OutputsReasonOf(err) == "" && w.ctx.Err() == nil {
		// all it was told may be what it does not take: it is told that
		for _, c := range all {
			c.lost = cmp.Or(c.lost, message(err))
		}
		if _, again := w.publish(w.ctx, s, results, all); again == nil {
			err = nil
		}
	}
	if err != nil && w.ctx.Err() != nil {
		w.givenUp(s)
		return
	}
	for _, r := range results {
		w.tell(s, r, all, time.Since(began), err)
	}
}

// givenUp ends the sending of a step before the server was told of it: if the
// agent stops it still is, but not if another agent has the workflow.
func (w *Workflow) givenUp(s *step) {
	if !w.stopped() {
		log.Warn().Err(context.Cause(w.ctx)).Str("workflow_id", w.id).Str("step", s.Name).Msg("outputs: given up")
		return
	}
	for _, o := range s.wanted {
		if !slices.ContainsFunc(s.told, func(r *proto.OutputResult) bool { return r.GetName() == o.Name }) {
			w.failed(s, o.Name, errStopped.Error())
		}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(w.ctx), stopWait)
	defer cancel()
	if _, err := w.publish(ctx, s, nil, nil); err != nil {
		log.Warn().Err(err).Str("workflow_id", w.id).Str("step", s.Name).Msg("outputs: the server was not told that they are not kept")
	}
}

// tell writes to the log what became of an output.
func (w *Workflow) tell(s *step, r *snapshot.Result, all contents, sending time.Duration, err error) {
	name := r.Output.Name
	left := leftText(r)
	reason := lostOf(r, all)
	if err != nil {
		reason = message(err)
	}
	switch {
	case reason != "":
		w.notKept(s, name, reason)
	case len(r.Files) == 0 && left != "":
		w.logf(s, "%s: nothing kept: %s", name, left)
	case len(r.Files) == 0:
		w.logf(s, "%s: nothing matched %s", name, strings.Join(r.Output.Paths, ", "))
	default:
		var sent int64
		for _, f := range r.Files {
			if c := all[string(f.SHA256)]; c.sent {
				sent += c.file.Size
				c.sent = false // told once
			}
		}
		text := fmt.Sprintf("read in %s, sent %s in %s", seconds(s.reading), snapshot.Bytes(sent), seconds(sending))
		if left != "" {
			text += "; " + left
		}
		w.logf(s, "%s: kept %s (%s)", name, filesText(r), text)
	}
}

func filesText(r *snapshot.Result) string {
	noun := "files"
	if len(r.Files) == 1 {
		noun = "file"
	}
	return fmt.Sprintf("%d %s, %s", len(r.Files), noun, snapshot.Bytes(r.Size()))
}

func leftText(r *snapshot.Result) string {
	var left []string
	if r.Links > 0 {
		left = append(left, fmt.Sprintf("symbolic links are not followed: %d, as %s", r.Links, r.FirstLink))
	}
	if r.Others > 0 {
		left = append(left, fmt.Sprintf("left out as no plain files or for their names: %d, as %s", r.Others, r.FirstOther))
	}
	return strings.Join(left, "; ")
}

func seconds(d time.Duration) string {
	if d < 10*time.Second {
		return d.Round(100 * time.Millisecond).String() //nolint:mnd
	}
	return d.Round(time.Second).String()
}

// message is an error for the user.
func message(err error) string {
	if st, ok := status.FromError(err); ok {
		return snapshot.Text(st.Message())
	}
	return snapshot.Text(err.Error())
}

// lostOf tells why an output cannot be kept, "" if it can.
func lostOf(r *snapshot.Result, all contents) string {
	if r.Failed != "" {
		return r.Failed
	}
	for _, f := range r.Files {
		if lost := all[string(f.SHA256)].lost; lost != "" {
			return fmt.Sprintf("%s could not be sent: %s", f.Path, lost)
		}
	}
	return ""
}

// publish tells what became of all outputs of a step. It gives the contents the
// server does not have.
func (w *Workflow) publish(ctx context.Context, s *step, results []*snapshot.Result, all contents) (contents, error) {
	req := &proto.OutputPublishRequest{Step: s.ref, Outputs: append([]*proto.OutputResult(nil), s.told...)}
	for _, r := range results {
		result := &proto.OutputResult{Name: r.Output.Name, State: proto.OutputKept, Reason: lostOf(r, all)}
		switch {
		case result.GetReason() != "":
			result.State = proto.OutputFailed
		case len(r.Files) == 0:
			result.State = proto.OutputEmpty
			result.Reason = leftText(r)
		default:
			result.Reason = leftText(r)
			for _, f := range r.Files {
				result.Files = append(result.Files, &proto.OutputFile{Path: f.Path, Sha256: f.SHA256, Size: f.Size, Mode: int32(f.Mode)}) //nolint:gosec // permission bits
			}
		}
		req.Outputs = append(req.Outputs, result)
	}
	resp, err := call(ctx, "publish", func(ctx context.Context) (*proto.OutputPublishResponse, error) {
		return w.keeper.api.Publish(ctx, req)
	})
	missing := make(contents)
	for _, sum := range resp.GetMissing() {
		if c := all[string(sum)]; c != nil {
			missing[string(sum)] = c
		}
	}
	return missing, err
}

// call makes a call until the server answered it.
func call[T any](ctx context.Context, name string, do func(context.Context) (T, error)) (T, error) {
	var broken tries
	return retry(ctx, name, func() (T, error) {
		ctx, cancel := context.WithTimeout(ctx, callTime)
		defer cancel()
		res, err := do(ctx)
		switch status.Code(err) {
		case codes.OK, codes.Unavailable, codes.Unauthenticated, codes.DeadlineExceeded, codes.Aborted:
			return res, err
		default:
			return res, broken.again(err)
		}
	})
}

// tries counts the answers of a server that something in it failed, as its
// database: it may work a while later.
type tries int

const internalTries = 3

// again gives the error as one that ends the tries if it is no such, or there
// were enough.
func (t *tries) again(err error) error {
	if status.Code(err) == codes.Internal && int(*t) < internalTries {
		*t++
		return err
	}
	return backoff.Permanent(err)
}

// retryPause is about the longest time between two tries; chance makes one half
// as long again at most.
const retryPause = 30 * time.Second

// retry does what may work a while later until it does, or ctx is done.
func retry[T any](ctx context.Context, name string, do func() (T, error)) (T, error) {
	wait := backoff.NewExponentialBackOff()
	wait.InitialInterval, wait.MaxInterval = time.Second, retryPause
	res, err := backoff.Retry(ctx, do, backoff.WithBackOff(wait), backoff.WithMaxElapsedTime(0),
		backoff.WithNotify(func(err error, next time.Duration) {
			log.Debug().Err(err).Dur("retry_in", next).Msgf("outputs: %s", name)
		}))
	if last := backoff.AsRetryError(err); last != nil && errors.Is(last.Cause, backoff.ErrPermanent) {
		err = last.LastErr
	}
	return res, err
}

// upload sends the contents the server does not have. Those it cannot send are
// lost, others are sent on; an error is of all.
func (w *Workflow) upload(s *step, all contents) error {
	group := new(errgroup.Group)
	group.SetLimit(2 * linksAtOnce) //nolint:mnd // some are asked for while others are sent
	defer group.Wait()              //nolint:errcheck
	most := int(max(w.keeper.known().GetMaxContents(), 1))
	var some []*content
	send := func() error {
		uploads, err := w.where(s, some)
		if stop(err) || w.ctx.Err() != nil {
			return err
		}
		for i, c := range some {
			switch {
			case err != nil:
				c.lost = message(err)
			case !uploads[i].GetHave():
				group.Go(func() error { return w.sendContent(s, c, uploads[i]) })
			}
		}
		some = some[:0:0]
		return nil
	}
	for _, c := range all {
		if some = append(some, c); len(some) == most {
			if err := send(); err != nil {
				return err
			}
		}
	}
	if len(some) > 0 {
		if err := send(); err != nil {
			return err
		}
	}
	return group.Wait()
}

func (k *Keeper) known() *proto.OutputLimitsResponse {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.limits == nil {
		return &defaultLimits
	}
	return k.limits
}

// stop tells whether the server takes nothing more of the step.
func stop(err error) bool {
	reason := proto.OutputsReasonOf(err)
	return reason == proto.OutputsOver || reason == proto.OutputsSettled
}

// where asks what to do with contents.
func (w *Workflow) where(s *step, some []*content) ([]*proto.OutputUpload, error) {
	req := &proto.OutputUploadRequest{Step: s.ref}
	for _, c := range some {
		req.Contents = append(req.Contents, &proto.OutputContent{Sha256: c.file.SHA256, Size: c.file.Size})
	}
	resp, err := call(w.ctx, "upload", func(ctx context.Context) (*proto.OutputUploadResponse, error) {
		return w.keeper.api.Upload(ctx, req)
	})
	if err == nil && len(resp.GetUploads()) != len(some) {
		err = errors.New("the server answered for other files")
	}
	return resp.GetUploads(), err
}

// errAgain is a content the server is to be asked about once more.
var errAgain = errors.New("the store refused the file")

// sendContent sends one content. The error is of the whole step.
func (w *Workflow) sendContent(s *step, c *content, to *proto.OutputUpload) error {
	for try := 0; ; try++ {
		var err error
		if to.GetLink() != nil {
			err = w.putLink(c.file, to.GetLink())
		} else {
			err = w.put(s, c.file, to.GetBlobId())
		}
		switch {
		case err == nil:
			c.sent = true
			return nil
		case stop(err) || w.ctx.Err() != nil:
			return err
		case !errors.Is(err, errAgain) && proto.OutputsReasonOf(err) != proto.OutputsBlobGone, try == links:
			c.lost = message(err)
			return nil
		}
		uploads, err := w.where(s, []*content{c})
		switch {
		case stop(err) || w.ctx.Err() != nil:
			return err
		case err != nil:
			c.lost = message(err)
			return nil
		case uploads[0].GetHave():
			return nil
		}
		to = uploads[0]
	}
}

// put sends a content through the server.
func (w *Workflow) put(s *step, file *snapshot.File, blobID int64) error {
	var broken tries
	_, err := retry(w.ctx, "put", func() (struct{}, error) {
		turns := w.keeper.putTurns()
		select {
		case turns <- struct{}{}:
			defer func() { <-turns }()
		case <-w.ctx.Done():
			return struct{}{}, w.ctx.Err()
		}
		err := w.putOnce(s, file, blobID)
		switch status.Code(err) {
		case codes.OK, codes.Unavailable, codes.Unauthenticated:
			return struct{}{}, err
		default:
			return struct{}{}, broken.again(err)
		}
	})
	return err
}

func (w *Workflow) putOnce(s *step, file *snapshot.File, blobID int64) error {
	ctx, cancel := context.WithCancelCause(w.ctx)
	defer cancel(nil)
	stream, err := w.keeper.api.Put(ctx)
	if err != nil {
		return err
	}
	err = stream.Send(&proto.OutputPutRequest{Part: &proto.OutputPutRequest_Start_{
		Start: &proto.OutputPutRequest_Start{Step: s.ref, BlobId: blobID},
	}})
	from := file.Open()
	for left := file.Size; left > 0 && err == nil; {
		data := make([]byte, min(chunk, left)) // the message has it until it is gone
		if _, err := io.ReadFull(from, data); err != nil {
			return fmt.Errorf("the agent cannot read it: %w", err)
		}
		left -= int64(len(data))
		err = stream.Send(&proto.OutputPutRequest{Part: &proto.OutputPutRequest_Data{Data: data}})
	}
	if err == nil || errors.Is(err, io.EOF) { // the server ended it, and tells why
		_, err = stream.CloseAndRecv()
	}
	return err
}

// linkClient makes the client files are written by links with.
func linkClient() *http.Client {
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return &http.Client{}
	}
	transport = transport.Clone()
	transport.MaxIdleConnsPerHost = linksAtOnce
	return &http.Client{Transport: transport}
}

// putLink writes a content by a link.
func (w *Workflow) putLink(file *snapshot.File, link *proto.OutputLink) error {
	_, err := retry(w.ctx, "put by a link", func() (struct{}, error) {
		select {
		case w.keeper.links <- struct{}{}:
			defer func() { <-w.keeper.links }()
		case <-w.ctx.Done():
			return struct{}{}, w.ctx.Err()
		}
		if time.Until(time.Unix(link.GetExpires(), 0)) < linkSpare {
			return struct{}{}, backoff.Permanent(errAgain)
		}
		return struct{}{}, w.putLinkOnce(file, link)
	})
	return err
}

func (w *Workflow) putLinkOnce(file *snapshot.File, link *proto.OutputLink) error {
	ctx, cancel := context.WithTimeout(w.ctx, time.Minute+time.Duration(file.Size/linkRate)*time.Second)
	defer cancel()
	var body io.Reader = file.Open()
	if file.Size == 0 {
		body = http.NoBody
	}
	req, err := http.NewRequestWithContext(ctx, link.GetMethod(), link.GetUrl(), body)
	if err != nil {
		return backoff.Permanent(errors.New("the server gave a link that is none"))
	}
	req.ContentLength = file.Size
	for name, value := range link.GetHeader() {
		req.Header.Set(name, value)
	}
	began := time.Now()
	resp, err := w.keeper.http.Do(req)
	if err != nil {
		// without the link: who has it may write
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			err = urlErr.Err
		}
		if w.ctx.Err() != nil {
			return err
		}
		return w.keeper.stores.failed(req.URL.Host, began, fmt.Errorf("the store does not answer: %w", err))
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10)) //nolint:mnd
	switch {
	case resp.StatusCode >= http.StatusInternalServerError, resp.StatusCode == http.StatusRequestTimeout,
		resp.StatusCode == http.StatusConflict, resp.StatusCode == http.StatusTooManyRequests:
		return w.keeper.stores.failed(req.URL.Host, began, fmt.Errorf("the store answered %s", resp.Status))
	}
	w.keeper.stores.answered(req.URL.Host)
	if resp.StatusCode < http.StatusMultipleChoices || resp.StatusCode == http.StatusPreconditionFailed {
		return nil
	}
	log.Warn().Int("status", resp.StatusCode).Bytes("answer", answer).Msg("outputs: the store refused a file")
	return backoff.Permanent(fmt.Errorf("%w: %s", errAgain, resp.Status))
}

// stores tells for how long those that links are of failed, by their host.
type stores struct {
	wait time.Duration

	mu      sync.Mutex
	failing map[string]*failing
}

// failing is a store since it failed first and last without working between.
type failing struct{ first, last time.Time }

func (s *stores) answered(host string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.failing, host)
}

// failed gives the error of a try as one that ends them if the store failed for
// too long, or as long as nobody changes a setting.
func (s *stores) failed(host string, began time.Time, err error) error {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.failing[host]
	if f == nil || began.Sub(f.last) > s.wait+2*retryPause { // nobody asked it for long, a pause between tries is none
		if s.failing == nil {
			s.failing = make(map[string]*failing)
		}
		f = &failing{first: now}
		s.failing[host] = f
		log.Warn().Err(err).Str("host", host).Msg("outputs: files cannot be sent to the blob store by links")
	}
	f.last = now
	if _, untrusted := errors.AsType[*tls.CertificateVerificationError](err); untrusted || now.Sub(f.first) >= s.wait {
		return backoff.Permanent(err)
	}
	return err
}
