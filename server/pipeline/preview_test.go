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

package pipeline

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/config"
	config_service_mocks "go.woodpecker-ci.org/woodpecker/v3/server/services/config/mocks"
)

// A config read is kept for a while and only so many of them; one that failed is
// not.
func TestPreviewerKeepsConfigs(t *testing.T) {
	configs := config_service_mocks.NewMockService(t)

	now := time.Unix(1000, 0)
	p := newPreviewer(func() time.Time { return now })
	repo := &model.Repo{ID: 1, FullName: "a/b"}
	read := func(commit string) error {
		_, err := p.config(t.Context(), previewKey{repoID: 1, commit: commit}, configs, nil, nil, nil, repo, "", &model.Pipeline{Commit: commit})
		return err
	}
	fetch := func(err error) {
		var files []*forge_types.FileMeta
		if err == nil {
			files = []*forge_types.FileMeta{{Name: "a"}}
		}
		configs.On("Fetch", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(files, err).Once()
	}

	fetch(errors.New("away"))
	require.Error(t, read("c"))
	fetch(nil)
	require.NoError(t, read("c"), "asked again")
	now = now.Add(previewTTL - time.Second)
	require.NoError(t, read("c"), "kept")
	p.keepCheckout(previewKey{repoID: 1, commit: "c"}, []*model.CheckoutRepo{{Name: "X"}})
	kept, ok := p.kept(previewKey{repoID: 1, commit: "c"})
	assert.True(t, ok)
	assert.Len(t, kept.checkout, 1)
	now = now.Add(time.Second)
	fetch(nil)
	require.NoError(t, read("c"), "read anew")

	for i := range previewKept {
		now = now.Add(time.Millisecond)
		fetch(nil)
		require.NoError(t, read(fmt.Sprint(i)))
	}
	assert.Len(t, p.configs, previewKept)
	_, ok = p.kept(previewKey{repoID: 1, commit: "c"})
	assert.False(t, ok, "the oldest made room")
}

// An extension is told of the pipeline, and may answer each with another config;
// the forge gives a commit the same one.
func TestPreviewerAsksExtension(t *testing.T) {
	run := func() *model.Pipeline {
		return &model.Pipeline{Event: model.EventCron, Cron: "nightly", Commit: "c", Number: 1, Timestamp: 1, AdditionalVariables: map[string]string{"A": "1", "B": "2"}}
	}
	forged := config_service_mocks.NewMockService(t)
	extended := config.NewCombined(forged)
	again := run()
	again.Number, again.Timestamp = 2, 2
	assert.Equal(t, keyOf(extended, 1, "", run()), keyOf(extended, 1, "", again), "asked again, later")

	assert.NotEqual(t, keyOf(forged, 1, "", run()), keyOf(forged, 1, "ci/", run()), "another file is set")

	for name, change := range map[string]func(*model.Pipeline){
		"event":     func(p *model.Pipeline) { p.Event = model.EventManual },
		"cron":      func(p *model.Pipeline) { p.Cron = "weekly" },
		"workflow":  func(p *model.Pipeline) { p.SelectedWorkflow = "build" },
		"variables": func(p *model.Pipeline) { p.AdditionalVariables["A"] = "2" },
	} {
		other := run()
		change(other)
		assert.NotEqual(t, keyOf(extended, 1, "", run()), keyOf(extended, 1, "", other), name)
		assert.Equal(t, keyOf(forged, 1, "", run()), keyOf(forged, 1, "", other), name)
	}
}

// previewed is a repo with a config that checks out another one, and its services.
func previewed(t *testing.T) (p *planned, preview func(context.Context) (*Preview, error)) {
	t.Helper()
	p = newPlanned(t)
	p.files = []*forge_types.FileMeta{{Name: "build.yaml", Data: []byte("when: {event: manual}\ncheckout: [{repo: o/other, path: other}]\nsteps: [{name: build, image: alpine, commands: make}]\n")}}
	p.other = &model.Repo{FullName: "o/other", Branch: "main", Clone: "https://github.com/o/other.git"}
	was := server.Config.Pipeline.DefaultClonePlugin
	server.Config.Pipeline.DefaultClonePlugin = "clone"
	t.Cleanup(func() { server.Config.Pipeline.DefaultClonePlugin = was })
	return p, func(ctx context.Context) (*Preview, error) {
		t.Helper()
		p.services(t)
		_forge, err := server.Config.Services.Manager.ForgeFromRepo(p.repo)
		require.NoError(t, err)
		pl := &model.Pipeline{Event: model.EventManual, Branch: "main", Commit: "c"}
		return NewPreviewer().Preview(ctx, p.turn, _forge, p.store, &model.User{ID: 1}, p.repo, pl)
	}
}

// An outage is no fault of the config, and is told as a restart tells it.
func TestPreviewDuringAnOutage(t *testing.T) {
	reset := time.Now().Add(20 * time.Minute)
	limited := &forge_types.RateLimitError{Reset: reset}
	until := "the forge limits the calls until " + reset.UTC().Format(time.RFC3339) + ": ask again after it"
	for name, tt := range map[string]struct {
		fail func(*planned)
		want string
	}{
		"config":             {func(p *planned) { p.configErr = errors.New("dial tcp 10.0.0.7:8000") }, "the service of the config did not answer: try again"},
		"config, limited":    {func(p *planned) { p.configErr = limited }, until},
		"secrets":            {func(p *planned) { p.secretsErr = errors.New("502") }, "the service of the secrets did not answer: try again"},
		"checkout, limited":  {func(p *planned) { p.repoErr = limited }, "o/other: " + until},
		"checkout, no route": {func(p *planned) { p.repoErr = errors.New("no route") }, "o/other: no route"},
	} {
		t.Run(name, func(t *testing.T) {
			p, preview := previewed(t)
			tt.fail(p)
			_, err := preview(t.Context())
			away, ok := errors.AsType[*ErrUnavailable](err)
			require.True(t, ok, err)
			assert.Equal(t, tt.want, away.Msg)
			assert.Positive(t, away.RetryAfter)
		})
	}

	t.Run("out of time in any service", func(t *testing.T) {
		for _, service := range []string{"config", "secrets", "registries", "forge"} {
			p, preview := previewed(t)
			ctx, cancel := context.WithCancelCause(t.Context())
			p.asked = func(asked string) {
				if asked == service {
					cancel(nil)
				}
			}
			_, err := preview(ctx)
			assert.Equal(t, context.Canceled, err, service)
			cancel(nil)
		}
	})
}

// The config is built in its turn, and nothing is asked for in it.
func TestPreviewTakesTurnsToBuild(t *testing.T) {
	p, preview := previewed(t)
	held, turns := false, 0
	asked := make(map[string]int)
	p.asked = func(service string) {
		assert.False(t, held, "asks the %s in its turn", service)
		asked[service]++
	}
	p.turn = func(context.Context) (func(), error) {
		assert.False(t, held)
		held = true
		turns++
		return func() { held = false }, nil
	}
	got, err := preview(t.Context())
	require.NoError(t, err)
	require.Empty(t, got.Errors)
	assert.Len(t, got.Items, 1)
	assert.False(t, held)
	assert.Equal(t, 2, turns, "before the checkout and after it")
	for _, service := range []string{"config", "secrets", "registries", "forge"} {
		assert.Positive(t, asked[service], service)
	}

	busy := errors.New("others are being built")
	for refused := range turns {
		n := 0
		p.turn = func(context.Context) (func(), error) {
			if n++; n > refused {
				return nil, busy
			}
			return func() {}, nil
		}
		_, err := preview(t.Context())
		assert.Equal(t, busy, err, "turn %d", refused)
	}
}

// What the forge answers is told only as far as it helps the one who asks.
func TestForgeUnavailable(t *testing.T) {
	repo := &model.Repo{FullName: "o/r"}
	for want, err := range map[string]error{
		"the forge did not answer as it should: try again": errors.New("dial tcp 10.0.0.7:443"),
		"the forge did not answer in time":                 fmt.Errorf("head: %w", context.DeadlineExceeded),
		"the forge limits the calls: ask again later":      forge_types.ErrRateLimited,
	} {
		away := ForgeUnavailable(repo, err)
		assert.Equal(t, want, away.Msg)
		assert.Equal(t, askAgainAfter, away.RetryAfter)
		assert.ErrorIs(t, away, err)
	}
}
