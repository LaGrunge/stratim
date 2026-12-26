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

package view

import (
	"encoding/json"
	"flag"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
)

var updateMoves = flag.Bool("update-moves", false, "write the pull requests the web UI counts the moves of")

// judgedPulls are pull requests in every group, as they are judged at now.
func judgedPulls(now time.Time) []*model.Pull {
	const hour, day = 3600, 24 * 3600
	at := now.Unix()
	reviewed := func(login string, state model.PullReviewState) model.PullReviewer {
		r := model.PullReviewer{Login: login, State: state, StateAt: at - 2*hour, ReviewedAt: at - 2*hour}
		if state == model.PullReviewChangesRequested {
			r.UnansweredSince = at - 2*hour
		}
		return r
	}
	asked := func(login string, ago int64) model.PullReviewer {
		return model.PullReviewer{Login: login, Requested: true, RequestedAt: at - ago}
	}
	approved := reviewed("anna", model.PullReviewApproved)
	rows := []func(p *model.Pull){
		func(p *model.Pull) { p.HeadStatus = model.StatusFailure },
		func(p *model.Pull) { p.HeadStatus, p.Title = model.StatusFailure, "DNM: red" },
		func(p *model.Pull) { p.HeadStatus, p.Draft = model.StatusFailure, true },
		func(p *model.Pull) { p.HeadStatus, p.MainOwner = model.StatusFailure, "me" },
		// who broke the branch is asked for a review of it too
		func(p *model.Pull) {
			p.HeadStatus, p.MainOwner = model.StatusFailure, "me"
			p.Author, p.Reviewers = "anna", []model.PullReviewer{asked("me", hour)}
		},
		func(p *model.Pull) { p.HeadStatus = model.StatusBlocked },
		func(p *model.Pull) { p.HeadStatus = model.StatusKilled },
		func(p *model.Pull) { p.HeadStatus, p.Draft = model.StatusKilled, true },
		func(p *model.Pull) { p.Draft = true },
		func(p *model.Pull) { p.LastPushAt, p.LastAuthorAt = at-30*day, at-30*day },
		func(p *model.Pull) { p.Title, p.Reviewers = "WIP: a parser", []model.PullReviewer{asked("bert", hour)} },
		func(p *model.Pull) { p.ReviewOf = 0 },
		func(p *model.Pull) { p.ReviewOf, p.Reviews = 0, model.PullReviewsUnsupported },
		func(p *model.Pull) { p.BaseGoneSince = at - hour },
		func(p *model.Pull) { p.Mergeable = model.PullMergeableNo },
		func(p *model.Pull) { p.Reviewers = []model.PullReviewer{approved} },
		func(p *model.Pull) {
			p.Reviewers, p.MergeState = []model.PullReviewer{approved}, model.PullMergeStateBehind
		},
		func(p *model.Pull) {
			p.Reviewers, p.MergeState = []model.PullReviewer{approved}, model.PullMergeStateBlocked
		},
		func(p *model.Pull) { p.Reviewers = []model.PullReviewer{approved, asked("bert", hour)} },
		func(p *model.Pull) {
			p.Reviewers = []model.PullReviewer{reviewed("bert", model.PullReviewChangesRequested)}
		},
		func(p *model.Pull) {},
		func(p *model.Pull) {
			p.Reviewers = []model.PullReviewer{asked("bert", 8*day)}
			p.LastAuthorAt = at - 8*day
		},
		func(p *model.Pull) { p.Reviewers = []model.PullReviewer{asked("anna", hour), asked("Bert", 3*hour)} },
		func(p *model.Pull) {
			p.Reviewers = []model.PullReviewer{{Login: "me/team", Team: true, Requested: true}}
		},
		func(p *model.Pull) { p.HeadStatus = model.StatusRunning },
		func(p *model.Pull) { p.HeadStatus, p.Reviewers = model.StatusRunning, []model.PullReviewer{approved} },
		func(p *model.Pull) { p.Author, p.Reviewers = "bert", []model.PullReviewer{asked("ME", hour)} },
		func(p *model.Pull) { p.Author, p.AuthorBot = "dep[bot]", true },
		func(p *model.Pull) { p.Author = "" },
		// marked as not to be merged, by who will not take the mark away
		func(p *model.Pull) { p.Author, p.AuthorBot, p.Title = "dep[bot]", true, "WIP: a parser" },
		func(p *model.Pull) { p.Author, p.Title = "", "WIP: a parser" },
		func(p *model.Pull) {
			p.Title, p.ReviewOf, p.Reviews = "WIP: a parser", 0, model.PullReviewsUnsupported
		},
		func(p *model.Pull) {
			p.Author, p.AuthorBot, p.ReviewOf, p.Reviews = "dep[bot]", true, 0, model.PullReviewsUnsupported
		},
		// others in which somebody has to do something about a red CI, or nobody
		func(p *model.Pull) { p.Author, p.HeadStatus, p.MainOwner = "anna", model.StatusFailure, "bert" },
		func(p *model.Pull) { p.Author, p.HeadStatus = "bert", model.StatusBlocked },
	}
	all := make([]*model.Pull, 0, len(rows))
	for i, change := range rows {
		p := &model.Pull{
			Number: int64(i + 1), State: model.PullOpen, Title: "A change", Author: "me", BaseRef: "main", HeadSHA: "c1",
			CreatedAt: at - 40*day, ForgeUpdatedAt: at - 5*hour, LastPushAt: at - 5*hour, LastAuthorAt: at - 5*hour, ReviewOf: at, ReviewReadAt: at,
			HeadPipelineID: 1, HeadStatus: model.StatusSuccess, HeadCreatedAt: at - 5*hour, HeadFinishedAt: at - 4*hour,
			Mergeable: model.PullMergeableYes, MergeState: model.PullMergeStateReady,
		}
		change(p)
		f := pulls.FactsOf(p, p.Reviews != model.PullReviewsUnsupported)
		v := pulls.Classify(f, now)
		p.PullTurn = model.PullTurn{
			Group: v.Group, MoverRole: v.Role, Movers: v.Movers, Orphan: v.Orphan, WaitingSince: v.Since,
			Also: v.Also, Tasks: v.Tasks, Reviews: f.Reviews, Unreviewed: v.Unreviewed,
		}
		all = append(all, p)
	}
	return all
}

// TestMovesOfTheUI: the web UI lists the moves of a person from the same pull
// requests the server counts them in. Its tests read this file, so that the two
// numbers are one.
func TestMovesOfTheUI(t *testing.T) {
	const file = "../../web-next/fixtures/moves.json"
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	repo := &model.Repo{ID: 1, FullName: "me/mine", IsActive: true}
	told := struct {
		Now   string         `json:"now"`
		Moves map[string]int `json:"moves"`
		// Nobody are those nobody will move.
		Nobody int `json:"nobody"`
		// Words are all that a verdict is told in, as the model declares them: one
		// that is new there fails the tests here and in the web UI until it is known.
		Words map[string][]string `json:"words"`
		Pulls []PullView          `json:"pulls"`
	}{Now: TimeAt(now.Unix()), Moves: map[string]int{"me": 0, "anna": 0, "bert": 0, "dep[bot]": 0, "nobody": 0}, Words: make(map[string][]string)}
	source, err := os.ReadFile("../model/pull_verdict.go")
	require.NoError(t, err)
	for _, word := range regexp.MustCompile(`(?m)^\tPull\w+\s+Pull(Group|Role|Tag|TaskKind|Reviews|Orphan)\s+= "(\w+)"`).FindAllSubmatch(source, -1) {
		told.Words[string(word[1])] = append(told.Words[string(word[1])], string(word[2]))
	}
	assert.Len(t, told.Words, 6)
	assert.Len(t, told.Words["Group"], len(pulls.Groups()))
	assert.Len(t, told.Words["Orphan"], len(model.PullOrphans()))
	groups := make(map[model.PullGroup]bool)
	for _, p := range judgedPulls(now) {
		groups[p.Group] = true
		for login := range told.Moves {
			if pulls.HasMove(p, login) {
				told.Moves[login]++
			}
		}
		assert.False(t, pulls.HasMove(p, ""))
		if p.Orphan != "" {
			told.Nobody++
		}
		v := newPullView(repo, p, nil)
		v.Bucket, v.Workflows = bucketOf(p, &model.Pipeline{Status: p.HeadStatus}), []WorkflowChip{}
		told.Pulls = append(told.Pulls, v)
	}
	for _, g := range pulls.Groups() {
		assert.True(t, groups[g], "none is in %s", g)
	}
	is, err := json.MarshalIndent(told, "", "  ")
	require.NoError(t, err)
	if *updateMoves {
		require.NoError(t, os.WriteFile(file, append(is, '\n'), 0o644))
	}
	was, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.JSONEq(t, string(is), string(was), "run the test with -update-moves, then prettier, and commit "+file)
}
