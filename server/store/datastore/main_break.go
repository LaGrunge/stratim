// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package datastore

import (
	"cmp"
	"maps"
	"reflect"
	"slices"

	"xorm.io/builder"
	"xorm.io/xorm"
	"xorm.io/xorm/schemas"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// breakRunCols are what is read of a run to tell of a break.
var breakRunCols = []string{"id", "number", "repo_id", "branch", "commit", "status", "created", "finished", "sender", "author", "parent"}

// MainBreaks are how the default branch and the crons of the repo are broken, as
// last judged: the branch first, then the crons by name.
func (s storage) MainBreaks(repoID int64) ([]*model.MainBreak, error) {
	sess := s.engine.NewSession()
	defer sess.Close()
	return keptBreaks(sess, repoID)
}

func keptBreaks(sess *xorm.Session, repoID int64) ([]*model.MainBreak, error) {
	var breaks []*model.MainBreak
	err := sess.Where("repo_id = ?", repoID).Find(&breaks)
	sortBreaks(breaks)
	return breaks, err
}

func sortBreaks(breaks []*model.MainBreak) {
	slices.SortFunc(breaks, func(a, b *model.MainBreak) int {
		// "branch" is before "cron"
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name))
	})
}

// PullMainJudge tells how the default branch and the enabled crons of the repo
// are broken by their last runs, and keeps that. It gives that of the branch, nil
// when it is not red. The runs are read before the transaction: of two at once
// the last wins.
func (s storage) PullMainJudge(repo *model.Repo) (*model.MainBreak, error) {
	is, err := s.judgeBreaks(repo)
	if err != nil {
		return nil, err
	}
	var main *model.MainBreak
	if len(is) > 0 && is[0].Kind == model.MainBreakBranch {
		main = is[0]
	}
	if was, err := s.MainBreaks(repo.ID); err != nil || reflect.DeepEqual(is, was) {
		return main, err
	}
	return main, retryWrite(func() error {
		return s.ofRepo(repo.ID, repo.ForgeRemoteID, func(sess *xorm.Session) error {
			if _, err := sess.Where("repo_id = ?", repo.ID).Delete(new(model.MainBreak)); err != nil {
				return lockErr(err)
			}
			for _, b := range is {
				if _, err := sess.Insert(b); err != nil {
					return wrapInsert(0, err)
				}
			}
			return nil
		})
	})
}

func (s storage) judgeBreaks(repo *model.Repo) ([]*model.MainBreak, error) {
	var breaks []*model.MainBreak
	main, err := s.judgeBreak(repo.ID, model.MainBreakBranch, repo.Branch, func(limit int) ([]*model.Pipeline, error) {
		return s.mainRuns(repo, limit, ranStatuses...)
	})
	if err != nil {
		return nil, err
	}
	if main != nil {
		breaks = append(breaks, main)
	}
	crons, err := s.CronList(repo, &model.ListOptionsWithAll{All: true})
	if err != nil {
		return nil, err
	}
	for _, cron := range crons {
		if !cron.Enabled {
			continue
		}
		b, err := s.judgeBreak(repo.ID, model.MainBreakCron, cron.Name, func(limit int) ([]*model.Pipeline, error) {
			runs, err := s.cronRuns(repo.ID, cron.Name, limit)
			// those of another branch, before the cron was changed, tell nothing of this one
			if i := slices.IndexFunc(runs, func(p *model.Pipeline) bool { return p.Branch != runs[0].Branch }); i > 0 {
				runs = runs[:i]
			}
			return runs, err
		})
		if err != nil {
			return nil, err
		}
		if b != nil {
			breaks = append(breaks, b)
		}
	}
	sortBreaks(breaks)
	return breaks, nil
}

// judgeBreak tells how the default branch or the cron with the name is broken by
// its last runs that ended green or red, that runs gives, the newest first.
func (s storage) judgeBreak(repoID int64, kind model.MainBreakKind, name string, runs func(limit int) ([]*model.Pipeline, error)) (*model.MainBreak, error) {
	last, err := runs(model.MainBreakRuns)
	if err != nil {
		return nil, err
	}
	red := model.RedRuns(last)
	if len(red) == 0 {
		return nil, nil
	}
	if len(red) == model.MainBreakRuns {
		if last, err = runs(model.MainGreenRuns); err != nil {
			return nil, err
		}
		red = model.RedRuns(last)
	}
	var green *model.Pipeline
	if len(red) < len(last) {
		green = last[len(red)]
	}
	// further back only while all are of the same break
	failed := make(model.FailedSteps)
	for looked, upTo := 0, model.MainBreakRuns; ; upTo = model.MainBreakLook {
		upTo = min(len(red), upTo)
		ids := make([]int64, 0, upTo-looked)
		for _, p := range red[looked:upTo] {
			ids = append(ids, p.ID)
		}
		more, err := s.PullFailedSteps(ids...)
		if err != nil {
			return nil, err
		}
		maps.Copy(failed, more)
		if upTo == min(len(red), model.MainBreakLook) || model.BreakStart(red[:upTo], failed) < upTo-1 {
			red = red[:upTo]
			break
		}
		looked = upTo
	}
	b := model.NewMainBreak(kind, red, green, failed)
	b.Name = name
	if green == nil && len(last) == model.MainGreenRuns {
		b.GreenAt = last[len(last)-1].Created
	}
	b.Owner = model.BreakOwner(last)
	if kind == model.MainBreakCron {
		// it is for who pushed to its branch last
		pushes, err := s.mainRuns(&model.Repo{ID: repoID, Branch: b.Branch}, model.MainBreakRuns, ranStatuses...)
		if err != nil {
			return nil, err
		}
		b.Owner = model.LastPusher(pushes)
	}
	if green == nil || green.Commit == b.Red.Commit {
		return b, nil
	}
	return b, s.suspect(b, green, red[model.BreakStart(red, failed)])
}

// suspect tells the pushes to the branch of the break after the green run up to
// the first red one, whatever became of their runs: the commits of those that were
// stopped are in the next ones. A push that made no pipeline is not among them.
func (s storage) suspect(b *model.MainBreak, green, red *model.Pipeline) error {
	after, err := s.firstRun(b, green)
	if err != nil {
		return err
	}
	upTo, err := s.firstRun(b, red)
	if err != nil {
		return err
	}
	pushes := func() *xorm.Session {
		sess := s.engine.Where(builder.Eq{"repo_id": b.RepoID, "event": model.EventPush, "branch": b.Branch, "parent": 0}.
			And(builder.Gt{"id": after}, builder.Lte{"id": upTo}))
		if s.engine.Dialect().URI().DBType == schemas.MYSQL {
			// as in mainRuns
			sess = sess.IndexHint("FORCE", "", "IDX_pipelines_pipelines_repo_event_branch").And("branch = CAST(? AS BINARY)", b.Branch)
		}
		return sess
	}
	var found []*model.Pipeline
	if err := pushes().Cols("id", "number", "commit", "author", "sender", "message", "created").Desc("id").Limit(model.MaxSuspects).Find(&found); err != nil {
		return err
	}
	for _, p := range found {
		b.Suspects = append(b.Suspects, model.NewSuspect(p))
	}
	b.SuspectsTotal = int64(len(found))
	if len(found) == model.MaxSuspects {
		b.SuspectsTotal, err = pushes().Count(new(model.Pipeline))
	}
	return err
}

// firstRun is the id of the first run of what the break is of on the commit of
// the run, a restart or not: a restart is made after later pushes, and has none of
// them.
func (s storage) firstRun(b *model.MainBreak, run *model.Pipeline) (int64, error) {
	if run.Parent == 0 {
		return run.ID, nil
	}
	commit := s.engine.Dialect().Quoter().Quote("commit")
	of := builder.Eq{"repo_id": b.RepoID, commit: run.Commit, "event": model.EventPush, "branch": b.Branch}
	if b.Kind == model.MainBreakCron {
		of = builder.Eq{"repo_id": b.RepoID, commit: run.Commit, "event": model.EventCron, "cron": b.Name}
	}
	var first model.Pipeline
	found, err := s.engine.Cols("id").Where(of).OrderBy(anyID).Get(&first)
	if err != nil || !found {
		return run.ID, err
	}
	return first.ID, nil
}

// cronRuns are the last runs of the cron that ended green or red, the newest
// first, limit at most.
func (s storage) cronRuns(repoID int64, name string, limit int) ([]*model.Pipeline, error) {
	sess := s.engine.Cols(breakRunCols...).
		Where(builder.Eq{"repo_id": repoID, "event": model.EventCron, "cron": name}.And(builder.In("status", ranStatuses)))
	order := "id DESC"
	switch s.engine.Dialect().URI().DBType {
	case schemas.MYSQL:
		// as in mainRuns
		sess = sess.IndexHint("FORCE", "", "IDX_pipelines_pipelines_repo_cron")
	case schemas.POSTGRES:
		order = anyID + " DESC"
	}
	var runs []*model.Pipeline
	return runs, sess.OrderBy(order).Limit(limit).Find(&runs)
}
