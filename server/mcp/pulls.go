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

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// pullsListed are the pull requests ci_pulls lists.
const pullsListed = 30

var pullsTool = &Tool{
	Name:        "ci_pulls",
	Title:       "Whose move",
	Description: "Open PRs, longest waiting first: what each waits for, whose move it is and since when, reviews owed.",
	Props: []Prop{
		{Name: "repo", Type: "string", Desc: "owner/name", Default: repoDefault},
		{Name: "person", Type: "string", Desc: "login: only PRs they wrote, are to move, owe a review or await an answer in"},
		{Name: "pr", Type: "integer", Desc: "PR number"},
	},
	ReadOnly: true,
	Call:     callPulls,
}

func callPulls(_ context.Context, env *Env, args json.RawMessage) (string, error) {
	var a struct {
		Repo   string `json:"repo"`
		Person Str    `json:"person"`
		PR     *Int   `json:"pr"`
	}
	if err := decode(args, &a); err != nil {
		return "", err
	}
	a.Repo = cmp.Or(a.Repo, env.Defaults().Repo)
	q := view.PullQuery{Person: string(a.Person)}
	if a.Repo != "" {
		q.Repos = []string{a.Repo}
	}
	if a.PR != nil {
		if *a.PR <= 0 {
			return "", view.InvalidError("pr: want a number above 0")
		}
		if a.Repo == "" {
			return "", noRepo(env.Defaults())
		}
		q.Numbers = []int64{int64(*a.PR)}
	}
	list, err := env.Backend.Pulls(q)
	if err != nil {
		return "", err
	}
	// as they are listed by CI: here the longest waiting are first, those of
	// which that is not known last
	slices.SortStableFunc(list.Items, func(x, y view.PullView) int {
		if (x.WaitingSince == "") != (y.WaitingSince == "") {
			return cmp.Compare(len(y.WaitingSince), len(x.WaitingSince))
		}
		return cmp.Compare(x.WaitingSince, y.WaitingSince)
	})
	var o out
	// more are not looked at
	where := fmt.Sprintf("your repos, the %d most recently active at most", view.MaxRepos)
	if a.Repo != "" {
		where = oneLine(a.Repo)
	}
	o.linef("%s · %d of %d open PRs", where, len(list.Items), list.Counts.Total)
	for _, e := range list.Errors {
		o.linef("%s: %s, may be incomplete or outdated", oneLine(e.Repo), e.Code)
	}
	runs := false
	for i := range list.Items[:min(len(list.Items), pullsListed)] {
		env.pullLine(&o, &list.Items[i], a.Repo == "")
		runs = runs || slices.Contains(list.Items[i].Also, string(model.PullTagCIRunning))
	}
	if runs {
		// not in the description, which every session pays for
		o.linef("ci_running: the head pipeline still runs, more may fail; what failed can be restarted now")
	}
	if more := len(list.Items) - pullsListed; more > 0 {
		o.linef("not listed, waiting for less: %d", more)
	}
	return o.text(), nil
}

// pullLine is a pull request with what it waits for; its title is last, text of
// whoever wrote it.
func (env *Env) pullLine(o *out, p *view.PullView, named bool) {
	var b strings.Builder
	if named {
		b.WriteString(oneLine(p.Repo) + " ")
	}
	b.WriteString(cmp.Or(p.Group, "not judged yet"))
	switch {
	case p.Orphan != "":
		b.WriteString(" · nobody will move it: " + p.Orphan)
	case len(p.Movers) > 0:
		b.WriteString(" · move of " + p.MoverRole + " " + oneLine(strings.Join(p.Movers, ", ")))
	case p.MoverRole == string(model.PullRoleNone):
		b.WriteString(" · nobody's move")
	case p.MoverRole != "":
		b.WriteString(" · move of " + p.MoverRole)
	}
	if p.Unreviewed {
		b.WriteString(" · nobody reviewed it, none is required here")
	}
	if p.WaitingSince != "" {
		b.WriteString(" · for " + lasts(p.WaitingSince, env.Now))
	}
	if len(p.Also) > 0 {
		b.WriteString(" · also " + strings.Join(p.Also, ", "))
	}
	if p.Author != "" {
		b.WriteString(" · by " + oneLine(p.Author))
	}
	for _, r := range p.Reviewers {
		if r.Task != "" {
			b.WriteString(" · " + r.Task + " owed by " + oneLine(r.Login))
			if r.TaskSince != "" {
				b.WriteString(" for " + lasts(r.TaskSince, env.Now))
			}
		}
	}
	for _, u := range p.Unanswered {
		b.WriteString(" · " + oneLine(u.Login) + " awaits an answer for " + lasts(u.Since, env.Now))
	}
	if p.ReviewsStale {
		b.WriteString(" · reviews outdated")
	}
	if len(p.Tickets) > 0 {
		b.WriteString(" · " + ticketsText(p.Tickets))
	}
	o.linef("#%d %s | %s", p.Number, b.String(), oneLine(p.Title))
}

// ticketsText is the keys of tickets with their addresses, which this server made.
func ticketsText(tickets []view.TicketView) string {
	told := make([]string, len(tickets))
	for i, t := range tickets {
		told[i] = t.Key + " " + t.URL
	}
	return "tickets " + strings.Join(told, ", ")
}

// lasts is how long ago the time was.
func lasts(at string, now time.Time) string { return strings.TrimSuffix(ago(at, now), " ago") }
