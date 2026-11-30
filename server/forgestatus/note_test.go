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

package forgestatus

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

type describedForge struct {
	*forge_mocks.MockForge
	caps forge.Capabilities
}

func (f describedForge) Capabilities() forge.Capabilities { return f.caps }

// lockedBuffer is a log written by senders and read by the test.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureLog sends the log to a buffer until the test ends.
func captureLog(t *testing.T) *lockedBuffer {
	t.Helper()
	buf := &lockedBuffer{}
	orig := log.Logger
	log.Logger = zerolog.New(buf)
	t.Cleanup(func() { log.Logger = orig })
	return buf
}

// startNoteSender starts a sender whose forge shows notes up to limit
// characters, none and not telling with limit -1.
func startNoteSender(t *testing.T, st *fakeStore, ff *fakeForge, limit int) *Sender {
	t.Helper()
	m := forge_mocks.NewMockForge(t)
	m.On("Status", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(ff.status).Maybe()
	m.On("URL").Return("https://forge.example.test").Maybe()
	var f forge.Forge = m
	if limit >= 0 {
		f = describedForge{MockForge: m, caps: forge.Capabilities{StatusDescriptionMax: limit}}
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	s := New(ctx, st, func(*model.Repo) (forge.Forge, error) { return f, nil },
		func(context.Context, forge.Forge, *model.User) {}, fastPolicy)
	t.Cleanup(func() {
		cancel(nil)
		s.Wait()
	})
	return s
}

// TestNoteChangeSentAgain: a status the forge took is sent again when the
// note of its workflow changes, once, whether the forge shows notes or not;
// a forge that shows none is said to, once.
func TestNoteChangeSentAgain(t *testing.T) {
	for _, tt := range []struct {
		name   string
		limit  int
		noNote bool // the log says the forge shows no notes
	}{
		{name: "forge shows notes", limit: 140},
		{name: "forge shows none", limit: 0, noNote: true},
		{name: "forge does not tell", limit: -1, noNote: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			logged := captureLog(t)
			st, ff := newFakeStore(), &fakeForge{}
			s := startNoteSender(t, st, ff, tt.limit)
			st.set(1, model.StatusFailure, model.StatusFailure)
			send := func() {
				s.Workflow(1, 100)
				idle(t, s)
			}

			send()
			assert.Equal(t, 1, ff.Calls(), "the status")
			send()
			assert.Equal(t, 1, ff.Calls(), "no change: not again")

			st.note("3 tests failed")
			send()
			assert.Equal(t, 2, ff.Calls(), "a note given: again")
			send()
			assert.Equal(t, 2, ff.Calls(), "the same note: not again")
			assert.Equal(t, model.ForgeStatusValue(model.EventPush, model.StatusFailure, model.StatusFailure, "3 tests failed"), st.recorded(100))

			st.note("4 tests failed")
			send()
			assert.Equal(t, 3, ff.Calls(), "the note changed: again")
			assert.Equal(t, []model.StatusValue{model.StatusFailure, model.StatusFailure, model.StatusFailure}, ff.Taken(100))

			told := strings.Count(logged.String(), "shows no status notes")
			if tt.noNote {
				assert.Equal(t, 1, told, "said once: %s", logged)
			} else {
				assert.Zero(t, told, "%s", logged)
			}
		})
	}
}

// TestNoteTakenNotResent: a status taken with its note is not sent again
// by a start.
func TestNoteTakenNotResent(t *testing.T) {
	captureLog(t)
	st, ff := newFakeStore(), &fakeForge{}
	st.set(1, model.StatusFailure, model.StatusFailure)
	st.note("3 tests failed")
	s := startNoteSender(t, st, ff, 140)
	s.Workflow(1, 100)
	idle(t, s)
	assert.Equal(t, 1, ff.Calls())

	restarted := startNoteSender(t, st, ff, 140)
	restarted.Resend(t.Context())
	idle(t, restarted)
	assert.Equal(t, 1, ff.Calls(), "taken with the note")

	st.note("4 tests failed")
	again := startNoteSender(t, st, ff, 140)
	again.Resend(t.Context())
	idle(t, again)
	assert.Equal(t, 2, ff.Calls(), "the note changed while the server was away")
}

// TestNoNotesWarnedPerForge: of two forges, only the one that shows no
// notes is warned of, once, and only for a workflow with a note.
func TestNoNotesWarnedPerForge(t *testing.T) {
	logged := captureLog(t)
	st, ff := newFakeStore(), &fakeForge{}
	forges := make(map[int64]forge.Forge)
	for id, limit := range map[int64]int{1: 0, 2: 140} {
		m := forge_mocks.NewMockForge(t)
		m.On("Status", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(ff.status).Maybe()
		m.On("URL").Return("https://forge-" + strconv.FormatInt(id, 10) + ".example.test").Maybe()
		forges[id] = describedForge{MockForge: m, caps: forge.Capabilities{StatusDescriptionMax: limit}}
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	s := New(ctx, st, func(r *model.Repo) (forge.Forge, error) { return forges[r.ForgeID], nil },
		func(context.Context, forge.Forge, *model.User) {}, fastPolicy)
	t.Cleanup(func() {
		cancel(nil)
		s.Wait()
	})

	// pipeline 1 of repository 1 on forge 1, pipeline 2 of repository 2 on forge 2
	st.set(1, model.StatusFailure, model.StatusFailure)
	st.set(2, model.StatusFailure, model.StatusFailure)
	st.mu.Lock()
	st.pipelines[2].RepoID = 2
	st.mu.Unlock()

	s.Pipeline(1)
	s.Pipeline(2)
	idle(t, s)
	assert.NotContains(t, logged.String(), "shows no status notes", "no note, no warning")

	for _, note := range []string{"3 tests failed", "4 tests failed"} {
		st.mu.Lock()
		for _, p := range []int64{1, 2} {
			for _, w := range st.workflows[p] {
				w.StatusNote = note
			}
		}
		st.mu.Unlock()
		s.Pipeline(1)
		s.Pipeline(2)
		idle(t, s)
	}
	assert.Equal(t, 6, ff.Calls(), "each status, then each note")
	assert.Equal(t, 1, strings.Count(logged.String(), "shows no status notes"), "%s", logged)
	assert.Contains(t, logged.String(), "forge https://forge-1.example.test shows no status notes")
}
