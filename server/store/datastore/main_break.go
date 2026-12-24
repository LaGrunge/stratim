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
	was, err := s.MainBreaks(repo.ID)
	if err != nil {
		return nil, err
	}
	return main, s.keepBreaks(repo, was, is, builder.NewCond())
}

// PullMainJudgeOf is PullMainJudge of the default branch alone, or of the one cron,
// whatever the pipeline is a run of.
func (s storage) PullMainJudgeOf(repo *model.Repo, run *model.Pipeline) error {
	var is *model.MainBreak
	of := builder.Eq{"kind": model.MainBreakBranch}
	switch {
	case run.Event == model.EventPush && run.Branch == repo.Branch:
		b, err := s.judgeBreak(repo.ID, model.MainBreakBranch, repo.Branch, repo.Branch)
		if err != nil {
			return err
		}
		is = b
	case run.Event == model.EventCron:
		crons, err := s.CronList(repo, &model.ListOptionsWithAll{All: true})
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(crons, func(c *model.Cron) bool { return c.Name == run.Cron && c.Enabled }); i >= 0 {
			if is, err = s.judgeCron(repo, crons[i]); err != nil {
				return err
			}
		}
		of = builder.Eq{"kind": model.MainBreakCron, "name": run.Cron}
	default:
		return nil
	}
	var was []*model.MainBreak
	if err := s.engine.Where(builder.Eq{"repo_id": repo.ID}.And(of)).Find(&was); err != nil {
		return err
	}
	var kept []*model.MainBreak
	if is != nil {
		kept = append(kept, is)
	}
	return s.keepBreaks(repo, was, kept, of)
}

// keepBreaks writes those of the repo of which the condition is true, as they are,
// when they were others.
func (s storage) keepBreaks(repo *model.Repo, was, is []*model.MainBreak, of builder.Cond) error {
	if len(was) == 0 && len(is) == 0 || reflect.DeepEqual(is, was) {
		return nil
	}
	return retryWrite(func() error {
		return s.ofRepo(repo.ID, repo.ForgeRemoteID, func(sess *xorm.Session) error {
			if _, err := sess.Where(builder.Eq{"repo_id": repo.ID}.And(of)).Delete(new(model.MainBreak)); err != nil {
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
	main, err := s.judgeBreak(repo.ID, model.MainBreakBranch, repo.Branch, repo.Branch)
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
		b, err := s.judgeCron(repo, cron)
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

// judgeCron is judgeBreak of a cron: its runs of another branch, before it was
// changed, tell nothing of the one it runs of.
func (s storage) judgeCron(repo *model.Repo, cron *model.Cron) (*model.MainBreak, error) {
	return s.judgeBreak(repo.ID, model.MainBreakCron, cron.Name, cmp.Or(cron.Branch, repo.Branch))
}

// lastRuns reads the last pipelines of a default branch or a cron of which the
// condition is true, the newest by id first, limit at most.
type lastRuns func(limit int, cond builder.Cond, cols ...string) ([]*model.Pipeline, error)

// judgeBreak tells how the default branch, or the cron with the name that runs of
// the branch, is broken by its last runs that ended green or red; nil when it is
// not.
func (s storage) judgeBreak(repoID int64, kind model.MainBreakKind, name, branch string) (*model.MainBreak, error) {
	of := &model.Repo{ID: repoID, Branch: branch}
	read := func(limit int, cond builder.Cond, cols ...string) ([]*model.Pipeline, error) {
		if kind == model.MainBreakCron {
			return s.cronRuns(of, name, limit, cond, cols...)
		}
		return s.mainPushes(of, limit, anyID+" DESC", cond, cols...)
	}
	var (
		last, red []*model.Pipeline
		green     *model.Pipeline
		origins   map[int64]int64
		whole     bool
		upTo      int64
	)
	failed := make(model.FailedSteps)
	looked := make(map[int64]bool)
	// further back only while the last ones do not tell all. Each read is judged
	// by itself: runs end between them
	for _, limit := range []int{model.MainBreakRuns, model.MainBreakLook} {
		runs, err := read(limit, builder.In("status", ranStatuses), breakRunCols...)
		if err != nil || len(runs) == 0 {
			return nil, err
		}
		upTo, whole = runs[0].ID, len(runs) < limit
		if origins, err = s.PipelineOrigins(repoID, runs); err != nil {
			return nil, err
		}
		ordered, sure := model.InOrder(runs, origins)
		last = ordered
		if !whole && sure == 0 && limit < model.MainBreakLook {
			continue // restarts of one push, say
		}
		if !whole && sure > 0 {
			last = last[:sure]
		}
		if red, green = model.RedRuns(last), nil; len(red) == 0 {
			return nil, nil
		}
		if len(red) < len(last) {
			green = last[len(red)]
		}
		ids := make([]int64, 0, len(red))
		for _, p := range red {
			if !looked[p.ID] {
				looked[p.ID] = true
				ids = append(ids, p.ID)
			}
		}
		more, err := s.PullFailedSteps(ids...)
		if err != nil {
			return nil, err
		}
		maps.Copy(failed, more)
		if green != nil || whole || model.BreakStart(red, failed) < len(red)-1 && model.BreakConfirmed(red, failed) {
			break
		}
	}
	since := int64(0)
	if green == nil && !whole {
		var origin int64
		var err error
		if green, origin, since, err = s.lastGreen(read, repoID, upTo); err != nil {
			return nil, err
		}
		if green != nil {
			// it may have ended since the red ones were read, and be of what is
			// newer than some of them, or one of them, green by now
			origins[green.ID] = origin
			others := slices.DeleteFunc(slices.Clone(red), func(p *model.Pipeline) bool { return p.ID == green.ID })
			last, _ = model.InOrder(append(others, green), origins)
			red = model.RedRuns(last)
		}
	}
	b := model.NewMainBreak(kind, red, green, failed)
	if b == nil {
		return nil, nil
	}
	b.Name, b.Owner = name, model.BreakOwner(last)
	if green == nil {
		b.GreenAt = since
	}
	if kind == model.MainBreakCron {
		// it is for who pushed to its branch last, whatever became of the run
		pushes, err := s.mainPushes(of, model.MainBreakRuns, anyID+" DESC", builder.Eq{"parent": 0}, "id", "sender", "author", "parent")
		if err != nil {
			return nil, err
		}
		b.Owner = model.LastPusher(pushes)
	}
	if green == nil || green.Commit == b.Red.Commit {
		return b, nil
	}
	return b, s.suspect(b, green, red[model.BreakStart(red, failed)], origins)
}

// lastGreen is the last green run, InOrder, of those with ids up to upTo, with the
// number of its origin; nil when none of the last MainGreenRuns pipelines is green,
// and then since is when the oldest of these was made, 0 when there are no more.
func (s storage) lastGreen(read lastRuns, repoID, upTo int64) (green *model.Pipeline, origin, since int64, err error) {
	among, err := read(model.MainGreenRuns, builder.Lte{"id": upTo}, "id")
	if err != nil {
		return nil, 0, 0, err
	}
	from := int64(0)
	if len(among) == model.MainGreenRuns {
		from = among[len(among)-1].ID
	}
	is := builder.Eq{"status": model.StatusSuccess}.And(builder.Lte{"id": upTo})
	greens, err := read(1, is.And(builder.Eq{"parent": 0}, builder.Gte{"id": from}), breakRunCols...)
	if err != nil {
		return nil, 0, 0, err
	}
	// a restart of a later push is later
	after := from - 1
	if len(greens) > 0 {
		after = greens[0].ID
	}
	restarts, err := read(model.MainBreakLook, is.And(builder.Neq{"parent": 0}, builder.Gt{"id": after}), breakRunCols...)
	if err != nil {
		return nil, 0, 0, err
	}
	if greens = append(greens, restarts...); len(greens) == 0 {
		if from == 0 {
			return nil, 0, 0, nil
		}
		var oldest model.Pipeline
		_, err := s.engine.ID(from).Cols("created").Get(&oldest)
		return nil, 0, oldest.Created, err
	}
	origins, err := s.PipelineOrigins(repoID, greens)
	if err != nil {
		return nil, 0, 0, err
	}
	greens, _ = model.InOrder(greens, origins)
	return greens[0], origins[greens[0].ID], 0, nil
}

// suspect tells the pushes to the branch of the break after the green run up to
// the first red one, whatever became of their runs: the commits of those that were
// stopped are in the next ones. A push that made no pipeline is not among them.
func (s storage) suspect(b *model.MainBreak, green, red *model.Pipeline, origins map[int64]int64) error {
	after, err := s.originID(b.RepoID, green, origins)
	if err != nil {
		return err
	}
	upTo, err := s.originID(b.RepoID, red, origins)
	if err != nil {
		return err
	}
	pushes := func() *xorm.Session {
		sess := s.engine.Where(builder.Eq{"repo_id": b.RepoID, "event": model.EventPush, "branch": b.Branch, "parent": 0}.
			And(builder.Gt{"id": after}, builder.Lte{"id": upTo}))
		if s.engine.Dialect().URI().DBType == schemas.MYSQL {
			// as in mainPushes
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

// originID is the id of the pipeline the run is a restart of at first, its own when
// it is none; of one deleted that of the last before it that is no restart of failed
// workflows, which may be stored after later pushes. The restart is made after later
// pushes, and has none of them.
func (s storage) originID(repoID int64, run *model.Pipeline, origins map[int64]int64) (int64, error) {
	if run.Parent == 0 {
		return run.ID, nil
	}
	var first model.Pipeline
	_, err := s.engine.Cols("id").Where(builder.Eq{"repo_id": repoID}.And(builder.Lte{"number": origins[run.ID]}, builder.Eq{"partial_restart": false})).Desc("number").Get(&first)
	return first.ID, err
}

// PipelineOrigins are the numbers of the pipelines that the restarts among the runs
// of the repo are of at first, by the ids of the restarts: a restart may be of a
// restart. Of one deleted what it restarted is not known: it is the first then.
func (s storage) PipelineOrigins(repoID int64, runs []*model.Pipeline) (map[int64]int64, error) {
	const numbersAtOnce = 500
	origins := make(map[int64]int64)
	parents := make(map[int64]int64, len(runs)) // by number
	for _, p := range runs {
		parents[p.Number] = p.Parent
		if p.Parent != 0 {
			origins[p.ID] = p.Parent
		}
	}
	for {
		unknown := make(map[int64]bool)
		for id, number := range origins {
			for {
				parent, known := parents[number]
				if !known {
					unknown[number] = true
				}
				if parent == 0 || parent >= number {
					break
				}
				number = parent
			}
			origins[id] = number
		}
		if len(unknown) == 0 {
			return origins, nil
		}
		for numbers := range slices.Chunk(slices.Sorted(maps.Keys(unknown)), numbersAtOnce) {
			var found []*model.Pipeline
			if err := s.engine.Cols("number", "parent").Where(builder.Eq{"repo_id": repoID}.And(builder.In("number", numbers))).Find(&found); err != nil {
				return nil, err
			}
			for _, number := range numbers {
				parents[number] = 0
			}
			for _, p := range found {
				parents[p.Number] = p.Parent
			}
		}
	}
}

// cronRuns are the last pipelines of the cron of the repo with the name that ran of
// its branch and of which the condition is true, the newest first, limit at most.
func (s storage) cronRuns(repo *model.Repo, name string, limit int, cond builder.Cond, cols ...string) ([]*model.Pipeline, error) {
	sess := s.engine.Cols(cols...).
		Where(builder.Eq{"repo_id": repo.ID, "event": model.EventCron, "cron": name, "branch": repo.Branch}.And(cond))
	order := "id DESC"
	switch s.engine.Dialect().URI().DBType {
	case schemas.MYSQL:
		// as in mainPushes
		sess = sess.IndexHint("FORCE", "", "IDX_pipelines_pipelines_repo_cron").
			And("cron = CAST(? AS BINARY)", name).And("branch = CAST(? AS BINARY)", repo.Branch)
	case schemas.POSTGRES:
		order = anyID + " DESC"
	}
	var runs []*model.Pipeline
	return runs, sess.OrderBy(order).Limit(limit).Find(&runs)
}
