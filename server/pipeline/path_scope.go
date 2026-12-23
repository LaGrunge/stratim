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
	"fmt"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// scopesPaths tells whether the path filters of the pipeline count the pushes
// before it.
func scopesPaths(repo *model.Repo, p *model.Pipeline) bool {
	return p.Event == model.EventPush && repo.Branch != "" && p.Branch == repo.Branch
}

// unsettledScope is the scope a pipeline is stored with until settlePathScope: a
// restart of one that never got further runs everything.
func unsettledScope(p *model.Pipeline) *model.PathScope {
	return &model.PathScope{Before: p.Before, FilesUnknown: p.FilesUnknown, Everything: model.PathsFilesUnknown}
}

// settlePathScope finds and stores the path scope of the pipeline of a new push,
// and reads its changes. It is of the pushes stored: of two at once, one not
// stored yet is not known.
func settlePathScope(_store store.Store, repo *model.Repo, p *model.Pipeline) error {
	if p.PathScope == nil {
		return nil
	}
	before, err := _store.PushesBefore(repo, p, model.MaxOpenPushes+1)
	if err != nil {
		return fmt.Errorf("cannot read the pushes before %s#%d: %w", repo.FullName, p.Number, err)
	}
	unrun, err := _store.UnrunPushes(repo)
	if err != nil {
		return fmt.Errorf("cannot read the pushes without a pipeline before %s#%d: %w", repo.FullName, p.Number, err)
	}
	p.PathScope = model.ScopePaths(*p.PathScope, before, unrun)
	if err := LoadOpenPushes(_store, p); err != nil {
		return err
	}
	return storePathScope(_store, repo, p)
}

func storePathScope(_store store.Store, repo *model.Repo, p *model.Pipeline) error {
	if err := _store.PipelinePathScopeUpdate(p); err != nil {
		return fmt.Errorf("cannot store which pushes %s#%d counts: %w", repo.FullName, p.Number, err)
	}
	return nil
}

// keepUnrun keeps the push of a pipeline that is not made, or about to be
// deleted, for the pushes after it; passed if none of its filters matched. It is
// kept first: a push that is neither here nor there has all of the next run.
func keepUnrun(_store store.Store, repo *model.Repo, p *model.Pipeline, passed bool) {
	if !scopesPaths(repo, p) {
		return
	}
	if err := _store.UnrunPushCreate(&model.UnrunPush{
		RepoID: repo.ID, Branch: p.Branch, Commit: p.Commit, Before: p.Before, Passed: passed,
		FilesUnknown: p.FilesUnknown, ChangedFiles: p.ChangedFiles, Message: p.Message,
	}); err != nil {
		log.Error().Err(err).Str("repo", repo.FullName).Msg("cannot keep a push without a pipeline: everything runs for the next")
	}
}

// LoadOpenPushes reads the changes of the path scope of the pipeline, if it has
// one. Pushes deleted since have the filters match whatever changed.
func LoadOpenPushes(_store store.Store, p *model.Pipeline) error {
	if p.Event != model.EventPush {
		p.PathScope = nil // the push is being deployed: path filters do not apply
	}
	if p.PathScope == nil || p.OpenPushes != nil {
		return nil
	}
	pushes, err := _store.PushesChanges(p.RepoID, p.PathScope.Since...)
	if err != nil {
		return fmt.Errorf("cannot read the changes of the pushes before #%d: %w", p.Number, err)
	}
	unrun, err := _store.UnrunPushesByID(p.PathScope.Unrun...)
	if err != nil {
		return fmt.Errorf("cannot read the changes of the pushes without a pipeline before #%d: %w", p.Number, err)
	}
	// the scope of a pipeline read from elsewhere is shared
	scope := *p.PathScope
	p.OpenPushes = scope.Open(pushes, unrun)
	p.PathScope = &scope
	return nil
}

// reloadOpenPushes is LoadOpenPushes of a pipeline that waited: it tells why the
// filters match, if that turned out only now.
func reloadOpenPushes(_store store.Store, repo *model.Repo, p *model.Pipeline) error {
	was := p.PathScope
	if err := LoadOpenPushes(_store, p); err != nil || was == nil || p.PathScope.Everything == was.Everything {
		return err
	}
	return storePathScope(_store, repo, p)
}
