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

package pulls

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/storetest"
)

// freeFacts are those of a green pull request nobody was asked to review, in a
// repo that asks for no review.
func freeFacts() Facts {
	return Facts{
		Author: "anna", CI: CIGreen, HeadFinished: now - 3*day, HeadCreated: now - 3*day - 60,
		Mergeable: model.PullMergeableYes, MergeState: model.PullMergeStateReady, Updated: now - hour, Opened: now - 5*day,
		Reviews: ReviewsRead, LastPush: now - 4*day, LastAuthor: now - 4*day, ReviewNotRequired: true,
	}
}

func TestReviewNotRequired(t *testing.T) {
	t.Parallel()
	bert := func(r Reviewer) []Reviewer {
		r.Login = "bert"
		return []Reviewer{r}
	}
	for name, tt := range map[string]struct {
		with       func(*Facts)
		group      model.PullGroup
		since      int64
		unreviewed bool
	}{
		"nobody asked":     {func(*Facts) {}, model.PullGroupApprovedMerge, now - 3*day, true},
		"required":         {func(f *Facts) { f.ReviewNotRequired = false }, model.PullGroupNoReviewer, now - 4*day, false},
		"ready only later": {func(f *Facts) { f.ReadySince = now - 2*day }, model.PullGroupApprovedMerge, now - 2*day, true},
		"no push known":    {func(f *Facts) { f.LastPush = 0 }, model.PullGroupApprovedMerge, now - 3*day, true},
		"behind its base": {func(f *Facts) {
			f.MergeState, f.BehindSince = model.PullMergeStateBehind, now-day
		}, model.PullGroupApprovedBehind, now - day, true},
		"behind before it was pushed": {func(f *Facts) {
			f.MergeState, f.BehindSince = model.PullMergeStateBehind, now-9*day
		}, model.PullGroupApprovedBehind, now - 4*day, true},
		"the forge wants more":   {func(f *Facts) { f.MergeState = model.PullMergeStateBlocked }, model.PullGroupApprovedBlocked, now - 3*day, true},
		"not known if it merges": {func(f *Facts) { f.MergeState = model.PullMergeStateUnknown }, model.PullGroupInProgress, now - hour, false},
		"CI runs":                {func(f *Facts) { f.CI, f.HeadCreated = CIRunning, now-60 }, model.PullGroupInProgress, now - 60, false},
		"red":                    {func(f *Facts) { f.CI = CIRed }, model.PullGroupReadyRed, now - 3*day, false},
		"draft":                  {func(f *Facts) { f.Draft = true }, model.PullGroupDraftGreen, now - 3*day, false},
		"marked":                 {func(f *Facts) { f.DNM = true }, model.PullGroupDNM, now - hour, false},
		"conflicts": {func(f *Facts) {
			f.Mergeable, f.ConflictSince = model.PullMergeableNo, now-day
		}, model.PullGroupConflicts, now - day, false},
		"no reviews told": {func(f *Facts) { f.Reviews = ReviewsUnsupported }, model.PullGroupCIOnly, now - 3*day, false},
		"asked": {func(f *Facts) {
			f.Reviewers = bert(Reviewer{Requested: true, RequestedAt: now - day})
		}, model.PullGroupAwaitingReview, now - day, false},
		"a team is asked": {func(f *Facts) { f.TeamAsked = true }, model.PullGroupNoReviewer, now - 4*day, false},
		"approved": {func(f *Facts) {
			f.Reviewers = bert(Reviewer{State: model.PullReviewApproved, StateAt: now - 2*day, ReviewedAt: now - 2*day})
		}, model.PullGroupApprovedMerge, now - 2*day, false},
		"changes requested": {func(f *Facts) {
			f.Reviewers = bert(Reviewer{State: model.PullReviewChangesRequested, StateAt: now - day, ReviewedAt: now - day, UnansweredSince: now - day})
		}, model.PullGroupAwaitingAuthor, now - day, false},
		"changes requested, and answered": {func(f *Facts) {
			f.Reviewers = bert(Reviewer{State: model.PullReviewChangesRequested, StateAt: now - 2*day, ReviewedAt: now - 2*day, AnsweredAt: now - day})
		}, model.PullGroupAwaitingReview, now - day, false},
		"a comment not answered": {func(f *Facts) {
			f.Reviewers = bert(Reviewer{State: model.PullReviewCommented, StateAt: now - day, ReviewedAt: now - day, UnansweredSince: now - day})
		}, model.PullGroupAwaitingAuthor, now - day, false},
		"a comment answered": {func(f *Facts) {
			f.Reviewers = bert(Reviewer{State: model.PullReviewCommented, StateAt: now - 2*day, ReviewedAt: now - 2*day, AnsweredAt: now - day})
		}, model.PullGroupApprovedMerge, now - 2*day, true},
		"asked, commented and answered": {func(f *Facts) {
			f.Reviewers = bert(Reviewer{RequestedAt: now - 3*day, State: model.PullReviewCommented, StateAt: now - 2*day, ReviewedAt: now - 2*day, AnsweredAt: now - day})
		}, model.PullGroupAwaitingReview, now - day, false},
		"asked, and the approval dismissed": {func(f *Facts) {
			f.Reviewers = bert(Reviewer{RequestedAt: now - 3*day, State: model.PullReviewDismissed, StateAt: now - 2*day, ReviewedAt: now - 2*day, AnsweredAt: now - day})
		}, model.PullGroupAwaitingReview, now - day, false},
		"asked, commented and withdrawn": {func(f *Facts) {
			f.Reviewers = bert(Reviewer{WithdrawnAt: now - day, State: model.PullReviewCommented, StateAt: now - 2*day, ReviewedAt: now - 2*day, AnsweredAt: now - 2*day})
		}, model.PullGroupApprovedMerge, now - 2*day, true},
		"no pipeline at all": {func(f *Facts) {
			f.CI, f.NoRun, f.HeadFinished, f.HeadCreated = CINone, true, now-4*day, 0
		}, model.PullGroupApprovedMerge, now - 4*day, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := freeFacts()
			tt.with(&f)
			v := classifyAt(f, now)
			assert.Equal(t, tt.group, v.Group)
			assert.Equal(t, time.Unix(tt.since, 0), time.Unix(v.Since, 0))
			assert.Equal(t, tt.unreviewed, v.Unreviewed)
			if tt.unreviewed {
				assert.Equal(t, []string{"anna"}, v.Movers)
			}
			if strings.HasPrefix(name, "asked, ") && !tt.unreviewed {
				assert.Equal(t, []string{"bert"}, v.Movers)
				if assert.Len(t, v.Tasks, 1) {
					assert.Equal(t, model.PullTaskReReview, v.Tasks[0].Kind)
				}
			}
			if f.ReviewNotRequired {
				assert.NotContains(t, v.Also, model.PullTagNoReviewer)
			}
		})
	}
}

func setReview(t *testing.T, st store.Store, level model.SettingsLevel, id int64, value string) {
	t.Helper()
	_, _, err := st.SettingsPatch(model.SettingsOf{Level: level, ID: id}, model.SettingsPatch{model.ReviewBeforeMerge.Key(): []byte(value)}, "", false, model.ChangedBy{})
	require.NoError(t, err)
}

// judged runs the jobs that judge until none is left, and tells how many.
func (fx *fixture) judged(t *testing.T) (ran int) {
	t.Helper()
	at := fx.at.UnixMilli()
	for {
		claimed, err := fx.store.JobsClaim([]string{JudgeJobKind}, at, at+60_000, 10, false)
		require.NoError(t, err)
		if len(claimed) == 0 {
			return ran
		}
		for _, job := range claimed {
			require.NoError(t, fx.runJudge(t.Context(), jobs.Job{Kind: job.Kind, Key: job.Key, Payload: job.Payload}))
			_, err := fx.store.JobDone(job)
			require.NoError(t, err)
			ran++
		}
	}
}

// TestJudge: a setting changed has the open pull requests of the repo wait for
// what follows from it, told once, and since when they do, not since the change.
func TestJudge(t *testing.T) {
	fx, f := newReviewFixture(t)
	hub := events.NewHub(events.Options{})
	fx.writer = NewWriter(fx.store, fx.itsForge, hub, nil)
	fx.writer.now = fx.now
	f.told(1, 1000).HeadCommittedAt = fx.at.Unix()
	fx.read(t)
	fx.ran(t, model.StatusSuccess)
	green := fx.at.Unix()
	fx.after(t, 0)
	require.Equal(t, model.PullGroupNoReviewer, fx.group(t))
	sub, _ := hub.Subscribe(events.Filter{}, events.Cursor{})
	defer sub.Close()
	told := func() (groups []string) {
		for {
			r, ok, err := sub.TryNext()
			require.NoError(t, err)
			if !ok {
				return groups
			}
			groups = append(groups, r.Event.Group)
		}
	}
	of := model.SettingsOf{Level: model.SettingsRepo, ID: fx.repo.ID}

	fx.at = fx.at.Add(5 * 24 * time.Hour)
	setReview(t, fx.store, of.Level, of.ID, `"not_required"`)
	require.NoError(t, fx.Judge(of))
	assert.Equal(t, 1, fx.judged(t))
	row := fx.pull(t, 1)
	assert.Equal(t, model.PullGroupApprovedMerge, row.Group)
	assert.True(t, row.Unreviewed)
	assert.Equal(t, []string{"anna"}, row.Movers)
	assert.Equal(t, green, row.WaitingSince, "not since it was changed")
	assert.Equal(t, []string{"approved_merge"}, told())

	require.NoError(t, fx.Judge(of))
	fx.judged(t)
	assert.Equal(t, row.Rev, fx.pull(t, 1).Rev)
	assert.Empty(t, told(), "nothing new")

	setReview(t, fx.store, of.Level, of.ID, "null")
	require.NoError(t, fx.Judge(of))
	fx.judged(t)
	row = fx.pull(t, 1)
	assert.Equal(t, model.PullGroupNoReviewer, row.Group)
	assert.False(t, row.Unreviewed)
	assert.Equal(t, []string{"no_reviewer"}, told())
}

// TestJudgeTickets: the tickets of a pull request are those of the trackers that
// hold, told anew as these change.
func TestJudgeTickets(t *testing.T) {
	fx, _ := newReviewFixture(t)
	hub := events.NewHub(events.Options{})
	fx.writer.hub = hub
	apply := func(change func(row *model.Pull) bool) {
		_, err := fx.writer.Apply(fx.repo, 1, nil, change)
		require.NoError(t, err)
	}
	apply(func(row *model.Pull) bool {
		row.State, row.Title, row.HeadRef = model.PullOpen, "ABC-12 Sort", "abc-13"
		return true
	})
	sub, _ := hub.Subscribe(events.Filter{}, events.Cursor{})
	defer sub.Close()
	of := model.SettingsOf{Level: model.SettingsRepo, ID: fx.repo.ID}
	set := func(value string) ([]model.Ticket, bool) {
		_, _, err := fx.store.SettingsPatch(of, model.SettingsPatch{model.SettingTrackers: []byte(value)}, "", false, model.ChangedBy{})
		require.NoError(t, err)
		require.NoError(t, fx.Judge(of))
		fx.judged(t)
		_, told, err := sub.TryNext()
		require.NoError(t, err)
		return fx.pull(t, 1).Tickets, told
	}

	tickets, told := set(`{"ABC":{"url":"https://a.b/{key}"}}`)
	assert.Equal(t, []model.Ticket{{Key: "ABC-12", URL: "https://a.b/ABC-12"}, {Key: "ABC-13", URL: "https://a.b/ABC-13"}}, tickets)
	assert.True(t, told)
	_, told = set(`{"DOC":{"url":"https://a.b/{key}"}}`)
	assert.False(t, told, "nothing of it changed")
	apply(func(row *model.Pull) bool {
		row.Title = "Sort"
		return true
	})
	assert.Equal(t, []model.Ticket{{Key: "ABC-13", URL: "https://a.b/ABC-13"}}, fx.pull(t, 1).Tickets, "as it is written")
	_, _, err := sub.TryNext()
	require.NoError(t, err)
	tickets, told = set(`null`)
	assert.Empty(t, tickets)
	assert.True(t, told)
}

// TestJudgeLevels: a setting of an organization holds of its repos that do
// not set it, each judged by a job of its own.
func TestJudgeLevels(t *testing.T) {
	fx, _ := newReviewFixture(t)
	fx.writer.changed = nil
	org, another := &model.Org{Name: "o", ForgeID: 1}, &model.Org{Name: "p", ForgeID: 1}
	require.NoError(t, fx.store.OrgCreate(org))
	require.NoError(t, fx.store.OrgCreate(another))
	add := func(name string, orgID int64, active bool) *model.Repo {
		repo := fx.addRepo(t, name, fx.repo.UserID)
		repo.OrgID, repo.IsActive = orgID, active
		storetest.SetPlace(t, fx.store, repo)
		require.NoError(t, fx.store.UpdateRepo(repo))
		require.NoError(t, savePull(fx.store, repo, &model.Pull{
			Number: 1, State: model.PullOpen, Author: "anna", HeadSHA: "h", LastPushAt: fx.at.Unix(), ReviewOf: 1,
			Mergeable: model.PullMergeableYes, MergeState: model.PullMergeStateReady,
		}))
		require.NoError(t, fx.store.CreatePipeline(&model.Pipeline{
			RepoID: repo.ID, Event: model.EventPull, PullRequest: "1", Commit: "h", Status: model.StatusSuccess, Finished: fx.at.Unix(),
		}))
		return repo
	}
	inherits, sets := add("inherits", org.ID, true), add("sets", org.ID, true)
	off, foreign := add("off", org.ID, false), add("foreign", another.ID, true)
	setReview(t, fx.store, model.SettingsRepo, sets.ID, `"required"`)
	groups := func() (groups []model.PullGroup) {
		for _, repo := range []*model.Repo{inherits, sets, off, foreign} {
			row, err := fx.store.PullFind(repo.ID, 1)
			require.NoError(t, err)
			groups = append(groups, row.Group)
		}
		return groups
	}
	const free, asks = model.PullGroupApprovedMerge, model.PullGroupNoReviewer

	setReview(t, fx.store, model.SettingsOrg, org.ID, `"not_required"`)
	require.NoError(t, fx.Judge(model.SettingsOf{Level: model.SettingsOrg, ID: org.ID}))
	assert.Equal(t, 3, fx.judged(t), "the organization, and its active repos")
	assert.Equal(t, []model.PullGroup{free, asks, "", ""}, groups())

	setReview(t, fx.store, model.SettingsOrg, another.ID, `"not_required"`)
	require.NoError(t, fx.Judge(model.SettingsOf{Level: model.SettingsOrg, ID: another.ID}))
	assert.Equal(t, 2, fx.judged(t), "the other organization, and its repo")
	assert.Equal(t, []model.PullGroup{free, asks, "", free}, groups())

	setReview(t, fx.store, model.SettingsOrg, org.ID, "null")
	require.NoError(t, fx.Judge(model.SettingsOf{Level: model.SettingsOrg, ID: org.ID}))
	fx.judged(t)
	assert.Equal(t, []model.PullGroup{asks, asks, "", free}, groups(), "the default")

	// one that was turned off since its job was queued stays as it was
	require.NoError(t, fx.Judge(model.SettingsOf{Level: model.SettingsRepo, ID: off.ID}))
	assert.Equal(t, 1, fx.judged(t))
	assert.Empty(t, groups()[2])

	// in another organization it inherits from that; any write tells
	inherits.OrgID = another.ID
	storetest.SetPlace(t, fx.store, inherits)
	require.NoError(t, fx.store.UpdateRepo(inherits))
	_, err := fx.writer.Apply(inherits, 1, nil, unchanged)
	require.NoError(t, err)
	assert.Equal(t, []model.PullGroup{free, asks, "", free}, groups())
}

// TestJudgeTwice: a change made while the jobs of the one before run has jobs of
// its own.
func TestJudgeTwice(t *testing.T) {
	fx, _ := newReviewFixture(t)
	of := model.SettingsOf{Level: model.SettingsRepo, ID: fx.repo.ID}
	require.NoError(t, fx.Judge(of))
	running, err := fx.store.JobsClaim([]string{JudgeJobKind}, fx.at.UnixMilli(), fx.at.UnixMilli()+60_000, 10, false)
	require.NoError(t, err)
	require.Len(t, running, 1)
	require.NoError(t, fx.Judge(of))
	assert.Equal(t, 1, fx.judged(t))
}

// TestJudgeGone: of a repo that is deleted there is nothing to judge.
func TestJudgeGone(t *testing.T) {
	fx, _ := newReviewFixture(t)
	require.NoError(t, fx.Judge(model.SettingsOf{Level: model.SettingsRepo, ID: fx.repo.ID + 100}))
	assert.Equal(t, 1, fx.judged(t))
}

// orderStore tells the order of what is read of it.
type orderStore struct {
	store.Store
	read []string
}

func (s *orderStore) PullSettings(repo *model.Repo) (model.SettingsInForce, error) {
	s.read = append(s.read, "settings")
	return s.Store.PullSettings(repo)
}

func (s *orderStore) PullsOpen(repoID int64) ([]*model.Pull, error) {
	s.read = append(s.read, "rows")
	return s.Store.PullsOpen(repoID)
}

// TestJudgeReadsSettingsFirst: a row written by older settings after the rows were
// read would stay as it is.
func TestJudgeReadsSettingsFirst(t *testing.T) {
	fx, _ := newReviewFixture(t)
	order := &orderStore{Store: fx.store}
	fx.store = order
	require.NoError(t, fx.refold(t.Context(), fx.repo))
	assert.Equal(t, []string{"settings", "rows"}, order.read)
}
