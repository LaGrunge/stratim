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

package api

// The one place crons are made, changed and deleted by who asks for it, over
// each version of the API and MCP. Those of the config are the business of
// server/cronconfig.

import (
	"errors"
	"time"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/builder"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// createCron makes a cron of the repo as the user of the request.
func createCron(c *gin.Context, repo *model.Repo, in *model.CronPatch) (*model.Cron, error) {
	cron := newCron(repo)
	if err := checkCron(c, repo, cron, in); err != nil {
		return nil, err
	}
	cron.CreatorID, cron.Created = session.User(c).ID, time.Now().Unix()
	if err := store.FromContext(c).CronCreate(cron, changedBy(c)); err != nil {
		return nil, cronSaveError(cron, err)
	}
	cronsChanged(repo)
	return cron, nil
}

func newCron(repo *model.Repo) *model.Cron { return &model.Cron{RepoID: repo.ID, Enabled: true} }

// changeCron changes a cron of the repo as the user of the request.
func changeCron(c *gin.Context, repo *model.Repo, id int64, in *model.CronPatch) (*model.Cron, error) {
	_store := store.FromContext(c)
	cron, err := _store.CronFind(repo, id)
	if err != nil {
		return nil, notFoundOr(err)
	}
	if err := cron.CheckPatch(in); err != nil {
		return nil, view.Errorf(view.Conflict, "%s: %s", cron.Name, err)
	}
	if err := checkCron(c, repo, cron, in); err != nil {
		return nil, err
	}
	if cron.Managed && in.Enabled == nil {
		return cron, nil // nothing of its own to save
	}
	// another change may have been saved while the forge was asked
	err = _store.CronUpdate(repo, id, changedBy(c), func(now *model.Cron) error {
		if err := now.CheckPatch(in); err != nil {
			return view.Errorf(view.Conflict, "%s: %s", now.Name, err)
		}
		was := *now
		problems := patchCron(now, in)
		if err := runsHidden(c, &was, now, in); err != nil {
			return err
		}
		if len(problems) > 0 {
			return badRequest("%s", problems[0])
		}
		now.CreatorID = session.User(c).ID
		cron = now
		return nil
	})
	if err != nil {
		return nil, cronSaveError(cron, err)
	}
	cronsChanged(repo)
	return cron, nil
}

// runsHidden refuses a change of what a cron runs, as its name, branch, workflow and
// variables tell it, while it keeps variables whose values the login of the request is not
// told: what runs then might tell them.
func runsHidden(c *gin.Context, was, is *model.Cron, in *model.CronPatch) error {
	if v2Access(c).TellsValues() || was.Name == is.Name && was.Branch == is.Branch && was.Workflow == is.Workflow && len(in.Variables) == 0 {
		return nil
	}
	for name := range was.Variables {
		if _, given := in.Variables[name]; !given {
			return &view.Error{
				Kind: view.MissingScope, Scope: string(model.BotScopeRestart),
				Msg: "missing scope: restart: the cron has variables whose values the token is not told: its name, branch, workflow and variables change only with each of them given anew, or removed",
			}
		}
	}
	return nil
}

// deleteCron deletes a cron of the repo that was made in its settings.
func deleteCron(c *gin.Context, repo *model.Repo, id int64) error {
	_store := store.FromContext(c)
	cron, err := _store.CronFind(repo, id)
	if err != nil {
		return notFoundOr(err)
	}
	if cron.Managed {
		return view.Errorf(view.Conflict, "%s: %s", cron.Name, model.ErrManagedCron)
	}
	if err := _store.CronDelete(repo, id, changedBy(c)); err != nil {
		return notFoundOr(err)
	}
	cronsChanged(repo)
	return nil
}

// checkCron changes the cron, not stored, and tells the first thing wrong with
// it. A branch is looked for when it is another one: one that is gone does not
// keep the rest from being changed.
func checkCron(c *gin.Context, repo *model.Repo, cron *model.Cron, in *model.CronPatch) error {
	branch := cron.Branch
	was := *cron
	problems := patchCron(cron, in)
	if err := runsHidden(c, &was, cron, in); err != nil {
		return err
	}
	if len(problems) > 0 {
		return badRequest("%s", problems[0])
	}
	if cron.Branch == "" || cron.Branch == branch {
		return nil
	}
	_forge, err := server.Config.Services.Manager.ForgeFromRepo(repo)
	if err != nil {
		return err
	}
	ctx, cancel := forgeContext(c)
	defer cancel()
	_, err = _forge.BranchHead(ctx, session.User(c), repo, cron.Branch)
	switch {
	case errors.Is(err, forge_types.ErrBranchNotFound):
		return badRequest("branch: there is no %s, or you may not read it", cron.Branch)
	case err != nil:
		return forgeOutage(ctx, repo, err, "a cron")
	}
	return nil
}

// patchCron changes the cron, not stored, and tells what is wrong with it. A
// workflow may be named by its file.
func patchCron(cron *model.Cron, in *model.CronPatch) []model.CronProblem {
	problems := cron.Change(in, time.Now())
	if cron.Workflow != "" && !cron.Managed {
		cron.Workflow = builder.SanitizePath(cron.Workflow)
	}
	return problems
}

func cronSaveError(cron *model.Cron, err error) error {
	if errors.Is(err, types.ErrInsertDuplicateDetected) {
		return view.Errorf(view.Conflict, "there is a cron %s already", cron.Name)
	}
	return notFoundOr(err)
}

// cronsChanged has the rows of the crons of the repo read again at once, and how
// they are broken judged again soon.
func cronsChanged(repo *model.Repo) {
	server.Config.Services.Board.HeadsChanged(repo.ID)
	if reader := server.Config.Services.Pulls; reader != nil {
		reader.CronsChanged(repo.ID)
	}
}
