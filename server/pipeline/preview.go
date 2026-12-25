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
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/config"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// Preview is what a pipeline would run, were it created now.
type Preview struct {
	// Items are the workflows that would run, one for each axis of a matrix.
	// None if Errors has one that is not a warning.
	Items []*builder.Item
	// Outlines are all the workflows of the config, whether they run or not;
	// none if NoConfig, or if the config as a whole cannot be read.
	Outlines []*builder.Outline
	Errors   []*pipeline_errors.PipelineError
	// NoConfig: the commit has no config.
	NoConfig bool
	// Cancels are the pipelines it would cancel, as those before it.
	Cancels []*model.Pipeline
}

// Previewer tells what a pipeline would run. It keeps the configs it read for
// a while: a form asks again with each change of a parameter.
type Previewer struct {
	now func() time.Time

	mu      sync.Mutex
	configs map[previewKey]*previewConfig
}

const (
	// A config read is kept for previewTTL: the same commit has the same
	// files, but an extension may answer with others.
	previewTTL = 2 * time.Minute
	// At most previewKept configs are kept.
	previewKept = 32
)

type previewKey struct {
	repoID int64
	// restarted is the pipeline whose stored config it is, 0 for that of the commit.
	restarted           int64
	config, ref, commit string
	// asked is what an extension that gives the config is told of the pipeline.
	asked string
}

type previewConfig struct {
	files []*forge_types.FileMeta
	// checkout are the revisions of other repositories resolved for it
	checkout []*model.CheckoutRepo
	read     time.Time
}

func NewPreviewer() *Previewer { return newPreviewer(time.Now) }

func newPreviewer(now func() time.Time) *Previewer {
	return &Previewer{now: now, configs: make(map[previewKey]*previewConfig)}
}

// Preview builds the workflows of the pipeline as Create does, and stores
// nothing; it builds in its turn, unless that is nil. The error is one of reading
// what it needs, an *ErrUnavailable if that may succeed another time; what is
// wrong with the config is told in the preview.
func (p *Previewer) Preview(ctx context.Context, turn Turn, _forge forge.Forge, _store store.Store, owner *model.User, repo *model.Repo, pl *model.Pipeline) (*Preview, error) {
	return p.preview(ctx, turn, _forge, _store, owner, repo, pl, 0)
}

// PreviewRestart is Preview of what Restart makes out of the pipeline, by the config
// stored with that.
func (p *Previewer) PreviewRestart(ctx context.Context, turn Turn, _forge forge.Forge, _store store.Store, owner *model.User, repo *model.Repo, of *model.Pipeline) (*Preview, error) {
	if err := LoadOpenPushes(_store, of); err != nil {
		return nil, err
	}
	return p.preview(ctx, turn, _forge, _store, owner, repo, newRestart(of, of.AdditionalVariables), of.ID)
}

func (p *Previewer) preview(ctx context.Context, turn Turn, _forge forge.Forge, _store store.Store, owner *model.User, repo *model.Repo, pl *model.Pipeline, restarted int64) (*Preview, error) {
	pl.RepoID = repo.ID
	is, err := store.SettingsOf(_store, repo)
	if err != nil {
		return nil, err
	}
	last, err := _store.GetPipelineList(repo, &model.ListOptionsWithAll{ListOptions: &model.ListOptions{Page: 1, PerPage: 1}}, nil)
	if err != nil {
		return nil, err
	}
	// what the config may read of the run is as it will be
	pl.Number = 1
	if len(last) > 0 {
		pl.Number = last[0].Number + 1
	}

	service := server.Config.Services.Manager.ConfigServiceOf(is)
	path := model.ConfigFile.In(is)
	key := keyOf(service, repo.ID, path, pl)
	key.restarted = restarted
	config, err := p.config(ctx, key, service, _forge, _store, owner, repo, path, pl)
	switch {
	case errors.Is(err, &forge_types.ErrConfigNotFound{}):
		return &Preview{NoConfig: true}, nil
	case err != nil:
		if out := ctx.Err(); out != nil {
			return nil, out
		}
		log.Error().Err(err).Str("repo", repo.FullName).Msg("cannot get the config of a preview")
		return nil, configUnavailable(repo, err)
	}

	if restarted == 0 || len(config.checkout) > 0 {
		pl.Checkout = config.checkout // a restart begins with those of the pipeline
	}
	preview := &Preview{}
	var outlineErr error
	items, err := parseInTurn(ctx, turn, _forge, _store, pl, owner, repo, is, config.files, nil, func(b *builder.PipelineBuilder) error {
		preview.Outlines, outlineErr = b.Outline()
		return nil
	})
	p.keepCheckout(key, pl.Checkout)
	if out := notBuilt(ctx, repo, err); out != nil {
		return nil, out
	}
	preview.Items = items
	preview.Errors = previewErrors(preview.Outlines, pl.SelectedWorkflow, outlineErr, err)
	if len(items) > 0 {
		if preview.Cancels, err = previousToCancel(_store, repo, is, pl); err != nil {
			return nil, err
		}
	}
	return preview, nil
}

// previewErrors are what is wrong with the config: the files that cannot be read,
// each named, or else what the build tells.
func previewErrors(outlines []*builder.Outline, selected string, outlineErr, buildErr error) []*pipeline_errors.PipelineError {
	if outlineErr != nil {
		return pipeline_errors.GetPipelineErrors(outlineErr)
	}
	var unread []*pipeline_errors.PipelineError
	for _, o := range outlines {
		if o.Err == nil {
			continue
		}
		for _, e := range pipeline_errors.GetPipelineErrors(o.Err) {
			unread = append(unread, &pipeline_errors.PipelineError{
				Type: e.Type, Message: e.Message, IsWarning: e.IsWarning,
				Data: &pipeline_errors.LinterErrorData{File: o.File},
			})
		}
	}
	// a workflow selected runs though a file it does not need cannot be read
	if len(unread) > 0 && pipeline_errors.HasBlockingErrors(buildErr) {
		return unread
	}
	// the selected workflow is left out: its outline tells why
	if selected != "" && pipeline_errors.HasBlockingErrors(buildErr) && leftOut(outlines, selected) {
		return nil
	}
	return pipeline_errors.GetPipelineErrors(buildErr)
}

// leftOut tells whether the named workflow, or one it cannot run without, does
// not run on what starts the pipeline.
func leftOut(outlines []*builder.Outline, name string) bool {
	seen := make(map[string]bool)
	var out func(name string) bool
	out = func(name string) bool {
		if seen[name] {
			return false
		}
		seen[name] = true
		i := slices.IndexFunc(outlines, func(o *builder.Outline) bool { return o.Name == name })
		return i >= 0 && (outlines[i].Unmet != nil || slices.ContainsFunc(outlines[i].DependsOn, out))
	}
	return out(name)
}

// keyOf tells apart the configs the service gives. The forge has one for a
// commit; an extension may answer each pipeline with another.
func keyOf(service config.Service, repoID int64, path string, pl *model.Pipeline) previewKey {
	key := previewKey{repoID: repoID, config: path, ref: pl.Ref, commit: pl.Commit}
	if config.Extended(service) {
		told := *pl
		told.Number, told.Timestamp = 0, 0 // other ones each time
		data, err := json.Marshal(told)
		if err != nil {
			log.Error().Err(err).Msg("preview: cannot tell pipelines apart")
		}
		key.asked = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	return key
}

// config reads the config of the pipeline's commit, or gives the one read
// before.
func (p *Previewer) config(ctx context.Context, key previewKey, service config.Service, _forge forge.Forge, _store store.Store, owner *model.User, repo *model.Repo, path string, pl *model.Pipeline) (previewConfig, error) {
	if kept, ok := p.kept(key); ok {
		return kept, nil
	}
	restarts := key.restarted != 0
	var stored []*forge_types.FileMeta
	if restarts {
		var err error
		if stored, err = pipelineConfigs(_store, key.restarted); err != nil {
			return previewConfig{}, err
		}
	}
	files, err := service.Fetch(ctx, _forge, owner, repo, path, pl, stored, restarts)
	if err != nil {
		if files == nil || restarts || ctx.Err() != nil {
			return previewConfig{}, err
		}
		// as Create goes on with it
		log.Warn().Err(err).Str("repo", repo.FullName).Msg("preview: the config extension failed, the config of the forge is taken")
		return previewConfig{files: files}, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	for k, c := range p.configs {
		if now.Sub(c.read) >= previewTTL {
			delete(p.configs, k)
		}
	}
	if len(p.configs) >= previewKept {
		var oldest *previewKey
		for k, c := range p.configs {
			if oldest == nil || c.read.Before(p.configs[*oldest].read) {
				oldest = &k
			}
		}
		delete(p.configs, *oldest)
	}
	p.configs[key] = &previewConfig{files: files, read: now}
	return *p.configs[key], nil
}

func (p *Previewer) kept(key previewKey) (previewConfig, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c, ok := p.configs[key]
	if !ok || p.now().Sub(c.read) >= previewTTL {
		return previewConfig{}, false
	}
	return *c, true
}

// keepCheckout has the next preview of the config not resolve the revisions
// again.
func (p *Previewer) keepCheckout(key previewKey, checkout []*model.CheckoutRepo) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if c, ok := p.configs[key]; ok {
		c.checkout = checkout
	}
}
