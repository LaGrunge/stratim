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

package datastore

import (
	"maps"
	"slices"

	"xorm.io/builder"
	"xorm.io/xorm"
	"xorm.io/xorm/schemas"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// PullsFlipping gives the open pull requests that wait for something else at
// now (unix seconds) though nothing changed, of the active repos, the longest
// due first, limit at most: their repos, numbers and nothing else.
func (s storage) PullsFlipping(now int64, limit int) ([]*model.Pull, error) {
	rows := []*model.Pull{}
	err := s.engine.Table("pulls").Select("pulls.repo_id, pulls.number").Join("INNER", "repos", "repos.id = pulls.repo_id").
		Where("pulls.state = ? AND pulls.flip_at > 0 AND pulls.flip_at <= ?", model.PullOpen, now).And(builder.Eq{"repos.active": true}).
		Asc("pulls.flip_at", "pulls.id").Limit(limit).Find(&rows)
	return rows, err
}

// PullOrphans counts the open pull requests of the active repos that nobody
// will move, by why.
func (s storage) PullOrphans() (map[model.PullOrphan]int64, error) {
	var rows []struct {
		Orphan model.PullOrphan `xorm:"'orphan'"`
		N      int64            `xorm:"'n'"`
	}
	err := s.engine.Table("pulls").Select("pulls.orphan, COUNT(*) AS n").Join("INNER", "repos", "repos.id = pulls.repo_id").
		Where("pulls.state = ? AND pulls.orphan <> ''", model.PullOpen).And(builder.Eq{"repos.active": true}).GroupBy("pulls.orphan").Find(&rows)
	counts := make(map[model.PullOrphan]int64, len(rows))
	for _, row := range rows {
		counts[row.Orphan] = row.N
	}
	return counts, err
}

// PullMainJudge tells how the default branch of the repo is broken by its last
// runs, nil when it is not, and keeps that for the writes of its pull requests.
// The runs are read before the transaction: of two at once the last wins.
func (s storage) PullMainJudge(repo *model.Repo) (*model.MainBreak, error) {
	is, err := s.mainBreak(repo)
	if err != nil {
		return nil, err
	}
	sess := s.engine.NewSession()
	defer sess.Close()
	if was, err := keptBreak(sess, repo.ID); err != nil || is.Equal(was) {
		return is, err
	}
	return is, retryWrite(func() error {
		return s.ofRepo(repo.ID, repo.ForgeRemoteID, func(sess *xorm.Session) error {
			if _, err := sess.Where("repo_id = ?", repo.ID).Delete(new(model.MainBreak)); err != nil || is == nil {
				return lockErr(err)
			}
			_, err := sess.Insert(is)
			return wrapInsert(0, err)
		})
	})
}

// keptBreak is how the default branch of the repo was last told to be broken,
// nil when it was not. The repo may have another default branch since.
func keptBreak(sess *xorm.Session, repoID int64) (*model.MainBreak, error) {
	b := new(model.MainBreak)
	if broken, err := sess.Where("repo_id = ?", repoID).Get(b); err != nil || !broken {
		return nil, err
	}
	return b, nil
}

// mainOwner is who is to repair the default branch of the repo for the pull
// request to pass, else empty.
func mainOwner(sess *xorm.Session, repo *model.Repo, row *model.Pull) (string, error) {
	if !row.MayBlameMain(repo) {
		return "", nil
	}
	b, err := keptBreak(sess, repo.ID)
	if err != nil || b == nil || b.Branch != repo.Branch {
		return "", err
	}
	failed, err := failedSteps(sess, row.HeadPipelineID)
	if err != nil {
		return "", err
	}
	return b.OwnerFor(row, failed[row.HeadPipelineID]), nil
}

func (s storage) mainBreak(repo *model.Repo) (*model.MainBreak, error) {
	runs, err := s.mainRuns(repo, model.MainBreakRuns, ranStatuses...)
	if err != nil {
		return nil, err
	}
	red := model.RedRuns(runs)
	if len(red) < 2 { //nolint:mnd // one may be a flake
		return nil, nil
	}
	ids := make([]int64, len(red))
	for i, r := range red {
		ids[i] = r.ID
	}
	failed, err := s.PullFailedSteps(ids...)
	if err != nil {
		return nil, err
	}
	b := model.NewMainBreak(runs, failed)
	if b == nil || len(red) < model.MainBreakRuns {
		return b, nil
	}
	if runs, err = s.mainRuns(repo, model.MainGreenRuns, ranStatuses...); err != nil {
		return nil, err
	}
	if red = model.RedRuns(runs); len(red) < len(runs) {
		b.GreenAt = runs[len(red)].Created
	} else if len(runs) == model.MainGreenRuns {
		b.GreenAt = runs[len(runs)-1].Created
	}
	return b, nil
}

// mainRuns are the last runs of the default branch of the repo that ended so,
// the newest first, limit at most.
func (s storage) mainRuns(repo *model.Repo, limit int, statuses ...model.StatusValue) ([]*model.Pipeline, error) {
	return s.mainPushes(repo, limit, anyID+" DESC", builder.In("status", statuses), "id", "repo_id", "branch", "status", "created", "sender", "author", "parent")
}

// mainPushes are the last pipelines of pushes to the default branch of the repo
// of which the condition is true, the newest first, limit at most; on Postgres in
// the order given.
func (s storage) mainPushes(repo *model.Repo, limit int, postgresOrder string, cond builder.Cond, cols ...string) ([]*model.Pipeline, error) {
	if repo.Branch == "" {
		return nil, nil
	}
	sess := s.engine.Cols(cols...).
		Where(builder.Eq{"repo_id": repo.ID, "event": model.EventPush, "branch": repo.Branch}.And(cond))
	order := "id DESC"
	switch s.engine.Dialect().URI().DBType {
	case schemas.MYSQL:
		// the index has them ordered by id. Its statistics may have it read the
		// pipelines of all repos by id instead, and its collation finds Main for
		// main
		sess = sess.IndexHint("FORCE", "", "IDX_pipelines_pipelines_repo_event_branch").And("branch = CAST(? AS BINARY)", repo.Branch)
	case schemas.POSTGRES:
		// so would it, whose index has no order by id: all of the branch are
		// read then, and sorted
		order = postgresOrder
	}
	var runs []*model.Pipeline
	return runs, sess.OrderBy(order).Limit(limit).Find(&runs)
}

// PullFailedSteps are the steps the pipelines failed, but for those whose
// failure is ignored.
func (s storage) PullFailedSteps(pipelineIDs ...int64) (model.FailedSteps, error) {
	sess := s.engine.NewSession()
	defer sess.Close()
	return failedSteps(sess, pipelineIDs...)
}

// failedSteps is PullFailedSteps in a session. Those of a restart are also those
// of the workflows it took over, wherever they ran. The steps and the workflows
// are read each by the pipelines alone: joined, a database may read all steps of
// a pipeline for each of its workflows.
func failedSteps(sess *xorm.Session, pipelineIDs ...int64) (model.FailedSteps, error) {
	const idsAtOnce = 100
	failed := make(model.FailedSteps)
	for ids := range slices.Chunk(pipelineIDs, idsAtOnce) {
		takenBy, ran, err := takenOver(sess, ids)
		if err != nil {
			return nil, err
		}
		all := slices.Clone(ids)
		for _, w := range ran {
			all = append(all, w.PipelineID)
		}
		slices.Sort(all)
		all = slices.Compact(all)
		var steps []*model.Step
		if err := sess.Cols("pipeline_id", "ppid", "name").
			Where(builder.In("pipeline_id", all).And(builder.In("state", failedStatuses)).And(builder.Expr("COALESCE(failure, '') <> ?", model.FailureIgnore))).
			Find(&steps); err != nil {
			return nil, err
		}
		if len(steps) == 0 {
			continue
		}
		var workflows []*model.Workflow
		if err := sess.Cols("id", "pipeline_id", "pid", "name", "environ").In("pipeline_id", ids).Find(&workflows); err != nil {
			return nil, err
		}
		type key struct {
			pipelineID int64
			pid        int
		}
		of := make(map[key]*model.Workflow, len(workflows)+len(ran))
		for _, w := range slices.Concat(ran, workflows) {
			of[key{w.PipelineID, w.PID}] = w
		}
		for _, step := range steps {
			w := of[key{step.PipelineID, step.PPID}]
			if w == nil {
				continue
			}
			counts := takenBy[w.ID]
			if slices.Contains(ids, step.PipelineID) {
				counts = append(slices.Clone(counts), step.PipelineID)
			}
			for _, id := range counts {
				failed.Add(&model.FailedStep{PipelineID: id, Workflow: w.Name, Environ: w.Environ, Step: step.Name})
			}
		}
	}
	return failed, nil
}

// takenOver are the workflows the pipelines took over from others, and which of
// the pipelines took each, by its id.
func takenOver(sess *xorm.Session, pipelineIDs []int64) (takenBy map[int64][]int64, ran []*model.Workflow, err error) {
	var restarts []*model.Pipeline
	if err := sess.Cols("id", "reused_workflows").In("id", pipelineIDs).And(builder.Eq{"partial_restart": true}).Find(&restarts); err != nil {
		return nil, nil, err
	}
	takenBy = make(map[int64][]int64)
	for _, p := range restarts {
		for _, r := range p.ReusedWorkflows {
			// one that awaits its rerun is not counted with
			if r != nil && r.WorkflowID != 0 && !r.AwaitsRerun {
				takenBy[r.WorkflowID] = append(takenBy[r.WorkflowID], p.ID)
			}
		}
	}
	const idsAtOnce = 1000
	for ids := range slices.Chunk(slices.Sorted(maps.Keys(takenBy)), idsAtOnce) {
		if err := sess.Cols("id", "pipeline_id", "pid", "name", "environ").In("id", ids).Find(&ran); err != nil {
			return nil, nil, err
		}
	}
	return takenBy, ran, nil
}

var (
	failedStatuses = []model.StatusValue{model.StatusFailure, model.StatusTimeout, model.StatusError}
	// Those of the pipelines that ended green or red.
	ranStatuses = append([]model.StatusValue{model.StatusSuccess}, failedStatuses...)
)
