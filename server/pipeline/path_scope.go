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

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// scopesPaths tells whether the path filters of the pipeline count the pushes
// before it.
func scopesPaths(repo *model.Repo, p *model.Pipeline) bool {
	return p.Event == model.EventPush && repo.Branch != "" && p.Branch == repo.Branch
}

// settlePathScope finds and stores the path scope of the pipeline of a new push,
// which is stored with an empty one, and reads its changes. It is of the
// pipelines before it: of two pushes at once, the later sees the earlier.
func settlePathScope(_store store.Store, repo *model.Repo, p *model.Pipeline) error {
	if p.PathScope == nil {
		return nil
	}
	before, err := _store.PushesBefore(repo, p.ID, model.MaxOpenPushes+1)
	if err != nil {
		return fmt.Errorf("cannot read the pushes before %s#%d: %w", repo.FullName, p.Number, err)
	}
	p.PathScope = model.ScopePaths(p.PathScope.FilesUnknown, before)
	if err := LoadOpenPushes(_store, p); err != nil {
		return err
	}
	if err := _store.PipelinePathScopeUpdate(p); err != nil {
		return fmt.Errorf("cannot store which pushes %s#%d counts: %w", repo.FullName, p.Number, err)
	}
	return nil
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
	// the scope of a pipeline read from elsewhere is shared
	scope := *p.PathScope
	p.OpenPushes = scope.Open(pushes)
	p.PathScope = &scope
	return nil
}

// restartedScope is the path scope of a restart of the pipeline: what that one
// counted, so that the same runs and the same is told by its end.
func restartedScope(old *model.Pipeline) *model.PathScope {
	if old.PathScope == nil {
		return nil
	}
	scope := *old.PathScope
	scope.Push = old.PushOf()
	return &scope
}
