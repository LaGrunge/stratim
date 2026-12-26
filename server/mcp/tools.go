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
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/shared/verdict"
)

var (
	// CauseBudget is how long ci_status and ci_wait look for the first
	// cause of a failure; one not found by then is a hint to ci_explain.
	CauseBudget = 2 * time.Second
	// The window of a wait: WaitDefault unless asked, WaitMax at most.
	WaitDefault = 50 * time.Second
	WaitMax     = 25 * time.Minute
	// RestartDedup is how long a restart of a pipeline is not made again by
	// another call of the same user.
	RestartDedup = 2 * time.Minute
)

const (
	// The lines of a log window: LogLines unless asked; LogBytes the bytes.
	LogLines = 50
	LogBytes = 4 << 10
	// A list has PipelinesLimit pipelines unless asked, MaxPipelines at most.
	PipelinesLimit = 5
	MaxPipelines   = 20
	// An answer tells of MaxCauses causes, each with at most ExcerptLines of
	// its excerpt; the first cause of ci_status with StatusExcerpt.
	MaxCauses     = 3
	ExcerptLines  = 8
	StatusExcerpt = 5
	// It tells of MaxOutputs outputs of a step; one whose file has an address
	// longer than maxAddress, cut in a line, is told without the file.
	MaxOutputs = 6
	maxAddress = 200
)

// Tools are the tools of the server.
func Tools() []*Tool {
	return []*Tool{statusTool, pipelinesTool, waitTool, explainTool, configTool, testsTool, flakesTool, pullsTool, mainTool, cronsTool, settingsTool, logTool, restartTool, cancelTool, cronSetTool, settingsSetTool, reposTool, healthTool}
}

func repoDefault(d Defaults) string   { return d.Repo }
func branchDefault(d Defaults) string { return d.Branch }

var (
	propRepo     = Prop{Name: "repo", Type: "string", Desc: "owner/name", Required: true, Default: repoDefault}
	propPipeline = Prop{Name: "pipeline", Type: "integer", Desc: "pipeline id", Required: true}
	propStep     = Prop{Name: "step", Type: "integer", Desc: "step id", Required: true}
)

var statusTool = &Tool{
	Name:  "ci_status",
	Title: "CI status",
	Description: "Status of the newest pipeline of a PR, branch or commit (or of an id): failed steps, first cause. " +
		"Call first; by default the checkout's HEAD. If HEAD has none yet, the first line says NOT the " +
		"pipeline of HEAD, and the newest of its branch follows.",
	Props: []Prop{
		{Name: "repo", Type: "string", Desc: "owner/name", Default: repoDefault},
		{Name: "pr", Type: "string", Desc: "pull request number"},
		{Name: "branch", Type: "string", Desc: "its pushes and PRs from it", Default: branchDefault},
		{Name: "commit", Type: "string", Desc: "sha or its start"},
		{Name: "pipeline", Type: "integer", Desc: "pipeline id; then no other argument"},
	},
	ReadOnly: true,
	Call:     callStatus,
}

type selector struct {
	Pipeline *Int   `json:"pipeline"`
	Repo     Str    `json:"repo"`
	PR       Number `json:"pr"`
	Branch   Str    `json:"branch"`
	Commit   Str    `json:"commit"`
}

func callStatus(ctx context.Context, env *Env, args json.RawMessage) (string, error) {
	var a selector
	if err := decode(args, &a); err != nil {
		return "", err
	}
	var o out
	if a.Pipeline != nil {
		switch {
		case *a.Pipeline <= 0:
			return "", view.InvalidError("pipeline: want a pipeline id")
		case a.Repo != "" || a.PR != "" || a.Branch != "" || a.Commit != "":
			return "", view.InvalidError("pipeline: not with repo, pr, branch or commit")
		}
		sum, err := env.Backend.Pipeline(int64(*a.Pipeline))
		if err != nil {
			return "", err
		}
		env.Target(sum.ID, 0)
		env.status(ctx, &o, &sum.PipelineView, sum, true, "")
		return o.text(), nil
	}
	q, desc, err := env.query(a)
	if err != nil {
		return "", err
	}
	q.Limit = 2 // and the one before
	page, err := env.Backend.Pipelines(q)
	if err != nil {
		return "", err
	}
	head, waitCall := "", ""
	if len(page.Items) == 0 && a.PR == "" && a.Commit == "" && a.Branch == "" && q.Commit != "" {
		// HEAD may not be pushed yet, or its pipeline not made yet: the
		// newest of its branch, or of the repo, which is of another commit
		head, waitCall = q.Commit, verdict.WaitTool+" commit="+q.Commit
		q.Commit, desc = "", "the repo"
		if env.Defaults().Branch != "" {
			q.HeadBranch, desc = env.Defaults().Branch, "branch "+oneLine(env.Defaults().Branch)
		}
		if page, err = env.Backend.Pipelines(q); err != nil {
			return "", err
		}
	}
	if len(page.Items) == 0 {
		repo := q.Repos[0]
		if head != "" {
			return "", view.Errorf(view.NotFound, "no pipeline of HEAD %s nor of %s in %s; %s waits for the one of HEAD", short(head), desc, repo, waitCall)
		}
		return "", view.Errorf(view.NotFound, "no pipeline of %s in %s; ci_pipelines repo=%s lists the newest", desc, repo, repo)
	}
	p := &page.Items[0]
	if head != "" {
		o.linef("NOT the pipeline of HEAD %s: HEAD has none yet (not pushed, or not made yet); below is the newest of %s, of commit %s — %s waits for the one of HEAD",
			short(head), desc, short(p.Commit), waitCall)
	}
	env.Target(p.ID, 0)
	p, sum, note := env.withWorkflows(p)
	env.status(ctx, &o, p, sum, true, waitCall)
	if note != "" {
		o.linef("%s", note)
	}
	if len(page.Items) > 1 && running(p) {
		before := &page.Items[1]
		if model.StatusValue(before.Status).IsFailure() {
			o.linef("the one before failed: pipeline %d #%d %s, %s — ci_status pipeline=%d",
				before.ID, before.Number, before.Status, when(before, env.Now), before.ID)
		}
	}
	return o.text(), nil
}

// query is the query of the pipelines a selector selects, with the
// defaults of the call, and what it selects in words.
func (env *Env) query(a selector) (view.PipelineQuery, string, error) {
	repo := string(a.Repo)
	if repo == "" {
		repo = env.Defaults().Repo
	}
	if repo == "" {
		return view.PipelineQuery{}, "", noRepo(env.Defaults())
	}
	q := view.PipelineQuery{Repos: []string{repo}}
	switch {
	case a.PR != "":
		q.PullRequest = string(a.PR)
		return q, "PR " + q.PullRequest, nil
	case a.Commit != "":
		q.Commit = string(a.Commit)
		return q, "commit " + q.Commit, nil
	case a.Branch != "":
		q.HeadBranch = string(a.Branch)
		return q, "branch " + q.HeadBranch, nil
	case env.Defaults().Commit != "" && a.Repo == "":
		q.Commit = env.Defaults().Commit
		return q, "HEAD " + short(q.Commit), nil
	case env.Defaults().Branch != "" && a.Repo == "":
		q.HeadBranch = env.Defaults().Branch
		return q, "branch " + q.HeadBranch, nil
	}
	return q, "the repo", nil
}

// noRepo is the error of a call that names no repo, and has none by default.
func noRepo(d Defaults) error {
	if len(d.Candidates) > 0 {
		return view.InvalidError("repo: the checkout's repos (%s) are not on this server, or not yours to read; give owner/name", strings.Join(d.Candidates, ", "))
	}
	return view.InvalidError("repo: give owner/name (woodpecker-cli mcp finds it from git)")
}

// withWorkflows is a pipeline of a page read again with its workflows, which
// a page does not tell, if some may not have ended: it runs, or was canceled.
// Both are of one read, so that they agree. The note tells when they cannot be
// read, or no answer would tell a workflow still stopping from one ended.
func (env *Env) withWorkflows(p *view.PipelineView) (_ *view.PipelineView, sum *view.PipelineSummary, note string) {
	status := model.StatusValue(p.Status)
	if status != model.StatusRunning && !view.Canceled(status) {
		return p, nil, ""
	}
	sum, err := env.Backend.Pipeline(p.ID)
	if err != nil {
		log.Warn().Err(err).Int64("pipeline", p.ID).Msg("mcp: cannot read the workflows of a pipeline")
		return p, nil, fmt.Sprintf("its workflows could not be read, some may not have ended: ci_status pipeline=%d", p.ID)
	}
	return &sum.PipelineView, sum, ""
}

// status tells a pipeline, of its summary (nil when not read) the agents of
// the workflows that have not ended and what it shares with other pipelines,
// its failed steps and, with cause, the first
// cause of the first of them; of one that runs, waitCall is the call that
// waits for it, if not ci_wait of its id.
func (env *Env) status(ctx context.Context, o *out, p *view.PipelineView, sum *view.PipelineSummary, cause bool, waitCall string) {
	var first *firstCause
	if cause && len(p.FailedSteps) > 0 {
		first = env.findFirstCause(ctx, &p.FailedSteps[0])
	}
	o.linef("%s", header(p, env.Now))
	o.linef("%s · %s · %s", p.Repo, counts(p), p.URL)
	if len(p.Tickets) > 0 {
		o.linef("%s", ticketsText(p.Tickets))
	}
	for _, line := range []string{approvalLine(p), canceledLine(p.Canceled)} {
		if line != "" {
			o.linef("%s", line)
		}
	}
	if p.SupersededBy != 0 {
		o.linef("superseded: all that did not pass here was restarted, go on with pipeline %d #%d", p.SupersededByID, p.SupersededBy)
	}
	if sum == nil && p.Status == string(model.StatusFailure) && len(p.FailedSteps) == 0 {
		// what failed may be a workflow it took over
		if read, err := env.Backend.Pipeline(p.ID); err != nil {
			log.Warn().Err(err).Int64("pipeline", p.ID).Msg("mcp: cannot read the workflows of a pipeline")
		} else {
			sum = read
		}
	}
	if sum != nil {
		for _, line := range slices.Concat(agentLines(sum.Workflows, env.Now), afterLines(sum, ""), restartLines(sum), waitingLines(sum.Workflows), inputLines(sum)) {
			o.linef("%s", line)
		}
		writeTries(o, sum.Restart)
	}
	if p.Error != "" {
		// the server's text, which may quote the config: told as data
		o.linef("pipeline error (%s):", DataNote)
		o.dataLine("", 0, p.Error)
	}
	if p.Warnings > 0 {
		o.linef("config warnings: %d, listed on the pipeline's page; their lines: ci_config pipeline=%d", p.Warnings, p.ID)
	}
	if line := pathScopeLine(p); line != "" {
		o.linef("%s", line)
	}
	if line := checkoutLine(p.Checkout); line != "" {
		o.linef("%s", line)
	}
	if len(p.FailedSteps) > 0 {
		o.linef("failed:")
		for i := range p.FailedSteps {
			line := stepLine(&p.FailedSteps[i])
			if c := p.FailedSteps[i].Cause; c != nil && (i > 0 || first == nil) {
				// the cause found before, of a step whose first cause is not
				// told below; its kind is the name of a rule, not text of the
				// log
				line += " · cause " + oneLine(c.Kind)
			}
			o.linef("  %s", line)
		}
		if more := p.StepsFailed - len(p.FailedSteps); more > 0 {
			o.linef("  and %d more", more)
		}
	}
	var next []string
	if p.SupersededBy != 0 {
		next = append(next, fmt.Sprintf("ci_wait pipeline=%d", p.SupersededByID))
	}
	if first != nil {
		first.write(o)
		if n := first.next(); n != "" {
			next = append(next, n)
		}
	}
	if len(p.FailedSteps) > 0 {
		for _, s := range p.FailedSteps[1:] {
			next = append(next, fmt.Sprintf("ci_explain step=%d", s.ID))
		}
	}
	if running(p) {
		if waitCall == "" {
			waitCall = fmt.Sprintf("ci_wait pipeline=%d", p.ID)
		}
		next = append(next, waitCall)
	}
	if len(next) > 0 {
		o.linef("next: %s", strings.Join(next, " · "))
	}
}

// firstCause is the first cause of a step that failed as a status tells
// it: found now in its log, or else the one the server found before in the
// background, or none.
type firstCause struct {
	stepID int64
	// live is what was found now, with a cause.
	live *explain.Result
	// stored is the cause found before, when none could be found now.
	stored *view.CauseView
	// none tells why there is no cause, when there is none.
	none string
}

// findFirstCause looks for the first cause of the step in its log for
// CauseBudget at most; of one not found then, or of a log not read through
// then, it is the one found before, if the server found one: it had longer.
func (env *Env) findFirstCause(ctx context.Context, step *view.StepView) *firstCause {
	ctx, cancel := context.WithTimeout(ctx, CauseBudget)
	defer cancel()
	f := &firstCause{stepID: step.ID}
	r, err := env.Backend.Explain(ctx, step.ID)
	switch {
	case step.Cause != nil && (err != nil || !r.Whole):
		f.stored = step.Cause
	case err != nil:
		f.none = fmt.Sprintf("not found now (%s)", strings.SplitN(ErrorText(err), ":", 2)[0])
	case len(r.Causes) == 0:
		f.none = fmt.Sprintf("none found in its %d lines", r.LineCount)
	default:
		f.live = r
	}
	return f
}

// write tells the first cause.
func (f *firstCause) write(o *out) {
	switch {
	case f.live != nil:
		c := f.live.Causes[0]
		o.linef("first cause, step %d%s · %s · %s (%s):", f.stepID, lineOf(c.Line, f.live.LineCount), c.Kind, c.Confidence, DataNote)
		writeCause(o, c, StatusExcerpt)
		if f.live.Deleted {
			o.linef("  %s", f.live.Gone)
		}
	case f.stored != nil:
		c := f.stored
		o.linef("first cause, step %d%s · %s · %s (%s):", f.stepID, lineAt(c.Line), c.Kind, c.Confidence, DataNote)
		o.dataLine("title", 0, c.Title)
	default:
		o.linef("first cause: %s", f.none)
	}
}

// next is the call to make next about the step: to read its log around its
// cause, or to look for one; "" if its log is gone.
func (f *firstCause) next() string {
	if f.live != nil && f.live.Deleted {
		return ""
	}
	if f.none != "" {
		return fmt.Sprintf("ci_explain step=%d", f.stepID)
	}
	return fmt.Sprintf("ci_log step=%d around=cause", f.stepID)
}

func lineAt(n int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf(" line %d", n)
}

func lineOf(n, count int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf(" line %d of %d", n, count)
}

// writeCause writes the title of a cause and at most limit lines of its
// excerpt, those around its line.
func writeCause(o *out, c explain.Cause, limit int) {
	o.dataLine("title", 0, c.Title)
	lines := c.Excerpt
	if len(lines) > limit {
		at := 0
		for i, l := range lines {
			if l.N <= c.Line {
				at = i
			}
		}
		start := min(max(at-(limit-1)/2, 0), len(lines)-limit)
		lines = lines[start : start+limit]
	}
	for _, l := range lines {
		o.dataLine("", l.N, l.Text)
	}
}

var pipelinesTool = &Tool{
	Name:        "ci_pipelines",
	Title:       "CI pipelines",
	Description: "The newest pipelines of a repo, one line each, filtered by PR, branch, commit or status.",
	Props: []Prop{
		propRepo,
		{Name: "pr", Type: "string", Desc: "pull request number"},
		{Name: "branch", Type: "string", Desc: "its pushes and PRs from it"},
		{Name: "commit", Type: "string", Desc: "sha or its start"},
		{Name: "status", Type: "string", Desc: "e.g. failure, running, success"},
		{Name: "limit", Type: "integer", Desc: "at most 20", Default: func(Defaults) string { return strconv.Itoa(PipelinesLimit) }},
		{Name: "cursor", Type: "string", Desc: "from more: of the answer before"},
	},
	ReadOnly: true,
	Call:     callPipelines,
}

func callPipelines(_ context.Context, env *Env, args json.RawMessage) (string, error) {
	var a struct {
		Repo   Str    `json:"repo"`
		PR     Number `json:"pr"`
		Branch Str    `json:"branch"`
		Commit Str    `json:"commit"`
		Status Str    `json:"status"`
		Limit  Int    `json:"limit"`
		Cursor Str    `json:"cursor"`
	}
	if err := decode(args, &a); err != nil {
		return "", err
	}
	repo := string(a.Repo)
	if repo == "" {
		repo = env.Defaults().Repo
	}
	if repo == "" {
		return "", noRepo(env.Defaults())
	}
	q := view.PipelineQuery{
		Repos: []string{repo}, PullRequest: string(a.PR), HeadBranch: string(a.Branch), Commit: string(a.Commit),
		Cursor: string(a.Cursor), Limit: int(a.Limit),
	}
	if a.Status != "" {
		q.Statuses = strings.Split(string(a.Status), ",")
	}
	switch {
	case q.Limit == 0:
		q.Limit = PipelinesLimit
	case q.Limit < 0 || q.Limit > MaxPipelines:
		return "", view.InvalidError("limit: want 1 to %d", MaxPipelines)
	}
	page, err := env.Backend.Pipelines(q)
	if err != nil {
		return "", err
	}
	var o out
	if len(page.Items) == 0 {
		o.linef("no pipeline of %s matches", repo)
		return o.text(), nil
	}
	o.linef("%s, newest first:", repo)
	for i := range page.Items {
		p := &page.Items[i]
		line := fmt.Sprintf("%d #%d %s · %s · %s · %s", p.ID, p.Number, p.Status, what(p), short(p.Commit), when(p, env.Now))
		if p.StepsFailed > 0 {
			line += fmt.Sprintf(" · %d failed", p.StepsFailed)
		}
		o.linef("%s", line)
	}
	if page.NextCursor != "" {
		o.linef("more: cursor=%s", page.NextCursor)
	}
	return o.text(), nil
}

var waitTool = &Tool{
	Name:  verdict.WaitTool,
	Title: "Wait for CI",
	Description: "Wait until a pipeline finished (or failed, stalled, a step ended), then tell it as ci_status does. " +
		"Use after a push instead of polling, with commit=<full sha of HEAD> (git rev-parse HEAD): it waits for " +
		"every pipeline of the commit (push and PR), from before they appear. " +
		"First line, the verdict: END <status> all ended, the worst status; " +
		"MET <until> the condition is met; NEVER <until> it can no longer be, or no pipeline came " +
		verdict.Duration(view.NoPipelineAfter) + " after the first call for the commit (CI skipped, or its webhook lost); " +
		"all final. WAIT means not yet: call " + verdict.WaitTool + " again, until the first line is no longer WAIT. " +
		"The next lines name the pipelines.",
	Props: []Prop{
		{Name: "pipeline", Type: "integer", Desc: "pipeline id; or commit"},
		{Name: "commit", Type: "string", Desc: "full sha: every pipeline of it"},
		{Name: "repo", Type: "string", Desc: "owner/name, with commit", Default: repoDefault},
		{Name: "until", Type: "string", Desc: "finished|failed|stalled|step:<name>", Default: func(Defaults) string { return "finished" }},
		{Name: "timeout_s", Type: "integer", Desc: "at most 1500; clients mostly cut a call at about 60", Default: func(Defaults) string { return strconv.Itoa(int(WaitDefault / time.Second)) }},
	},
	ReadOnly: true,
	Lasts: func(args json.RawMessage) time.Duration {
		var a waitArgs
		if decode(args, &a) != nil || a.TimeoutS > Int(WaitMax/time.Second) {
			return 0 // refused at once
		}
		return a.timeout()
	},
	Call: callWait,
}

type waitArgs struct {
	Pipeline Int `json:"pipeline"`
	Commit   Str `json:"commit"`
	Repo     Str `json:"repo"`
	Until    Str `json:"until"`
	TimeoutS Int `json:"timeout_s"`
}

func (a waitArgs) timeout() time.Duration {
	if a.TimeoutS <= 0 || a.TimeoutS > Int(WaitMax/time.Second) {
		return WaitDefault
	}
	return time.Duration(a.TimeoutS) * time.Second
}

func callWait(ctx context.Context, env *Env, args json.RawMessage) (string, error) {
	var a waitArgs
	if err := decode(args, &a); err != nil {
		return "", err
	}
	switch {
	case a.Pipeline != 0 && a.Commit != "":
		return "", view.InvalidError("pipeline: not with commit; give one of them")
	case a.Pipeline < 0 || a.Pipeline == 0 && a.Commit == "":
		return "", view.InvalidError("pipeline: give a pipeline id, e.g. from ci_status, or commit=<full sha> (git rev-parse HEAD)")
	}
	if a.TimeoutS < 0 || a.TimeoutS > Int(WaitMax/time.Second) {
		return "", view.InvalidError("timeout_s: want 1 to %d", int(WaitMax/time.Second))
	}
	until, err := events.ParseUntil(string(a.Until))
	if err != nil {
		return "", view.InvalidError("until: %v", err)
	}
	window := a.timeout()
	if a.Commit != "" {
		return env.waitCommit(ctx, a, until, window)
	}
	env.Target(int64(a.Pipeline), 0)
	r, err := env.Backend.Wait(ctx, int64(a.Pipeline), until, window)
	if stopping(err) {
		line := waitAgain("", verdict.ServerAway(0))
		env.wait = pipelineAnswer(int64(a.Pipeline), until.String(), line, nil, true)
		return line, nil
	}
	if err != nil {
		return "", err
	}
	var o out
	line := waitLine(r, until, window)
	env.wait = pipelineAnswer(int64(a.Pipeline), until.String(), line, r, r.Reason == view.WaitStopping)
	o.linef("%s", line)
	env.status(ctx, &o, &r.Pipeline, nil, r.Done, "")
	return o.text(), nil
}

// stopping tells the error of a server that stops before it read what the
// wait is for: as one that stops while it waits, not decided.
func stopping(err error) bool {
	e, ok := errors.AsType[*view.Error](err)
	return ok && e.Kind == view.Stopping
}

// waitAgain is the verdict of every wait that is not decided: WAIT, why,
// with the note of a blocked pipeline, and to call again.
func waitAgain(status, why string) string {
	return verdict.WaitLine(status, why, verdict.CallWaitAgain)
}

// waitCommit waits for the pipelines of a commit, and tells them: the
// verdict, a line for each when there are several, then the one that
// decided it, or the one waited for, as ci_status does.
func (env *Env) waitCommit(ctx context.Context, a waitArgs, until events.Until, window time.Duration) (string, error) {
	repo := string(a.Repo)
	if repo == "" {
		repo = env.Defaults().Repo
	}
	if repo == "" {
		return "", noRepo(env.Defaults())
	}
	r, err := env.Backend.WaitCommit(ctx, repo, string(a.Commit), until, window)
	if stopping(err) {
		line := waitAgain("", verdict.ServerAway(0))
		env.wait = commitAnswer(repo, string(a.Commit), until.String(), line, nil, true)
		return line, nil
	}
	if err != nil {
		return "", err
	}
	var o out
	line := commitWaitLine(r, until, window)
	env.wait = commitAnswer(cmp.Or(r.Repo, repo), string(a.Commit), until.String(), line, r, r.Reason == view.WaitStopping)
	o.linef("%s", line)
	focus := focusOf(r)
	if focus == nil {
		if !r.Done {
			o.linef("none comes if CI is skipped for it (path filters, a skip marker in its message) or its webhook is lost; "+
				"%s after the first call for it with none the answer is NEVER", verdict.Duration(time.Duration(r.NoPipelineAfterS)*time.Second))
		}
		o.linef("next: ci_pipelines repo=%s lists the newest", oneLine(r.Repo))
		return o.text(), nil
	}
	if len(r.Pipelines) > 1 {
		o.linef("%d pipelines of commit %s, each waited for:", len(r.Pipelines), short(r.Commit))
		for i := range r.Pipelines {
			line := header(&r.Pipelines[i].Pipeline, env.Now)
			if by := r.Pipelines[i].Pipeline.SupersededBy; by != 0 {
				line += fmt.Sprintf(" · superseded by #%d, not counted", by)
			}
			o.linef("  %s", line)
		}
	}
	env.Target(focus.Pipeline.ID, 0)
	env.status(ctx, &o, &focus.Pipeline, nil, r.Done, fmt.Sprintf("%s commit=%s", verdict.WaitTool, r.Commit))
	return o.text(), nil
}

// focusOf is the pipeline of a commit a wait tells in full: the one that met
// the condition, else one with the status of the end, else the newest not
// ended, else the newest; nil when the commit has none.
func focusOf(r *view.CommitWaitResult) *view.WaitResult {
	if len(r.Pipelines) == 0 {
		return nil
	}
	for _, match := range []func(*view.WaitResult) bool{
		func(p *view.WaitResult) bool { return r.MetBy != 0 && p.Pipeline.ID == r.MetBy },
		func(p *view.WaitResult) bool {
			return r.Status != "" && p.Pipeline.Status == r.Status && p.Pipeline.SupersededBy == 0
		},
	} {
		for i := range r.Pipelines {
			if match(&r.Pipelines[i]) {
				return &r.Pipelines[i]
			}
		}
	}
	for i := len(r.Pipelines) - 1; i >= 0; i-- {
		if !verdict.Ended(r.Pipelines[i].Pipeline.Status) {
			return &r.Pipelines[i]
		}
	}
	return &r.Pipelines[len(r.Pipelines)-1]
}

// commitWaitLine is the first line of a wait for the pipelines of a commit:
// END every one ended, with the worst status of theirs; MET one met the
// condition, and which; NEVER it can be met by none, or no pipeline came;
// WAIT not yet.
func commitWaitLine(r *view.CommitWaitResult, until events.Until, window time.Duration) string {
	var more []string
	if r.MetBy != 0 {
		for i := range r.Pipelines {
			if p := &r.Pipelines[i]; p.Pipeline.ID == r.MetBy && p.StepStatus != "" {
				more = append(more, "step "+p.StepStatus)
			}
		}
		more = append(more, fmt.Sprintf("by pipeline %d", r.MetBy))
	}
	sha := short(r.Commit)
	switch {
	case r.Done && r.Reason == view.ReasonNoPipeline:
		return verdict.Line(verdict.Never, "pipeline", fmt.Sprintf("none for commit %s in %s: CI was skipped for it, or its webhook was lost",
			sha, verdict.Duration(time.Duration(r.NoPipelineAfterS)*time.Second)))
	case r.Done && r.Status != "":
		return verdict.EndLine(r.Status, until.String(), r.Met, more...)
	case r.Done && r.Met:
		return verdict.Line(verdict.Met, r.Until, append([]string{r.Reason}, more...)...)
	case r.Done:
		return verdict.Line(verdict.Never, r.Until, r.Reason)
	}
	status, open := "", 0
	for i := range r.Pipelines {
		if p := &r.Pipelines[i].Pipeline; !verdict.Ended(p.Status) {
			open++
			if p.Status == verdict.Blocked {
				status = verdict.Blocked
			}
		}
	}
	switch {
	case r.Reason == view.WaitStopping:
		return waitAgain(status, verdict.ServerAway(0))
	case len(r.Pipelines) == 0:
		return waitAgain("", "no pipeline of commit "+sha+" yet")
	case len(r.Pipelines) > 1:
		return waitAgain(status, fmt.Sprintf("%d of %d pipelines not ended after %s", open, len(r.Pipelines), duration(window)))
	default:
		return waitAgain(status, "not ended after "+duration(window))
	}
}

// waitLine is the first line of a wait, its verdict as package verdict words
// it: END the pipeline ended, by its status as the wait decides it, whatever
// was waited for; MET the condition is met before the end; NEVER it can no
// longer be met; WAIT the window passed or the server restarts.
func waitLine(r *view.WaitResult, until events.Until, window time.Duration) string {
	var step string
	if r.StepStatus != "" {
		step = "step " + r.StepStatus
	}
	switch {
	case verdict.Ended(r.Pipeline.Status):
		return verdict.EndLine(r.Pipeline.Status, until.String(), r.Met, step)
	case r.Done && r.Met:
		return verdict.Line(verdict.Met, r.Until, r.Reason, step)
	case r.Done:
		return verdict.Line(verdict.Never, r.Until, r.Reason)
	case r.Reason == view.WaitStopping:
		return waitAgain(r.Pipeline.Status, verdict.ServerAway(0))
	default:
		return waitAgain(r.Pipeline.Status, "not ended after "+duration(window))
	}
}

var explainTool = &Tool{
	Name:        "ci_explain",
	Title:       "Why a step failed",
	Description: "The causes a failed step's log shows (compiler, test, OOM, timeout...), each with its line and excerpt, and the files it kept.",
	Props:       []Prop{propStep},
	ReadOnly:    true,
	Call:        callExplain,
}

func callExplain(ctx context.Context, env *Env, args json.RawMessage) (string, error) {
	var a struct {
		Step Int `json:"step"`
	}
	if err := decode(args, &a); err != nil {
		return "", err
	}
	if a.Step <= 0 {
		return "", view.InvalidError("step: give a step id, e.g. from ci_status")
	}
	env.Target(0, int64(a.Step))
	r, err := env.Backend.Explain(ctx, int64(a.Step))
	if err != nil {
		return "", err
	}
	var o out
	head := fmt.Sprintf("step %d %s", r.StepID, r.StepStatus)
	if r.ExitCode != nil {
		head += fmt.Sprintf(" exit %d", *r.ExitCode)
	}
	if r.Deleted {
		head += " · " + r.String()
	} else {
		head += fmt.Sprintf(" · %d lines", r.LineCount)
	}
	if len(r.Causes) == 0 {
		o.linef("%s · no cause found — ci_log step=%d", head, r.StepID)
		env.writeFiles(ctx, &o, r.StepID)
		return o.text(), nil
	}
	o.linef("%s (%s)", head, DataNote)
	if !r.Whole {
		o.linef("the log was too long to look through in time: its end only")
	}
	for i, c := range r.Causes {
		if i == MaxCauses {
			o.linef("and %d more causes", len(r.Causes)-MaxCauses)
			break
		}
		o.linef("cause %d%s · %s · %s", i+1, lineOf(c.Line, r.LineCount), c.Kind, c.Confidence)
		writeCause(&o, c, ExcerptLines)
	}
	env.writeFiles(ctx, &o, r.StepID)
	if c := r.Causes[0]; c.Line > 0 {
		o.linef("next: ci_log step=%d around=line:%d", r.StepID, c.Line)
	}
	return o.text(), nil
}

// writeFiles tells of the outputs kept of a step, a line each: those kept
// only as it failed, as a core, first.
func (env *Env) writeFiles(ctx context.Context, o *out, stepID int64) {
	outputs, pending := env.currentOutputs(ctx, stepID)
	defer writePending(o, pending)
	for i, s := range outputs {
		if i == MaxOutputs {
			o.linef("and %d more outputs", len(outputs)-MaxOutputs)
			break
		}
		if len(s.Address()) > maxAddress {
			s.Path = ""
		}
		files := "1 file"
		if s.Count != 1 {
			files = fmt.Sprintf("%d files", s.Count)
		}
		// the step chose the names of its files
		o.dataLine("kept ", 0, fmt.Sprintf("%s, %s, %s: GET %s", s.Name, files, bytesText(s.Size), s.Address()))
	}
	if len(outputs) > 0 {
		o.linef("read a text file of them: ci_log step=%d file=<output>/<path>; file=<output> lists its files", stepID)
	}
}

// currentOutputs are the outputs of the current attempt of a step that have files,
// those kept only as it failed first, and the names of those being sent.
func (env *Env) currentOutputs(ctx context.Context, stepID int64) (kept []view.OutputSummary, pending []string) {
	outputs, attempt, err := env.Backend.Outputs(ctx, stepID)
	if err != nil {
		log.Warn().Err(err).Int64("step", stepID).Msg("mcp: cannot read the outputs of a step")
		return nil, nil
	}
	for _, s := range outputs {
		switch {
		case s.Attempt != attempt:
		case s.State == string(model.OutputKept):
			kept = append(kept, s)
		case s.State == string(model.OutputPending):
			pending = append(pending, s.Name)
		}
	}
	slices.SortStableFunc(kept, func(a, b view.OutputSummary) int {
		return cmp.Compare(rankOf(a), rankOf(b))
	})
	return kept, pending
}

// rankOf is the place of an output among those of a step that failed.
func rankOf(s view.OutputSummary) int {
	if s.When == yaml_types.OutputFailure {
		return 0
	}
	return 1
}

var testsTool = &Tool{
	Name:        "ci_tests",
	Title:       "Tests of a pipeline",
	Description: "Tests a pipeline's steps ran, from their logs: counts, failed and flaky tests with step and line.",
	Props: []Prop{
		{Name: "pipeline", Type: "integer", Desc: "pipeline id, or step"},
		{Name: "step", Type: "integer", Desc: "step id"},
		{Name: "status", Type: "string", Desc: "all, or failed,flaky,skipped,disabled"},
		{Name: "limit", Type: "integer", Desc: "at most 1000", Default: func(Defaults) string { return strconv.Itoa(TestsListed) }},
	},
	ReadOnly: true,
	Call:     callTests,
}

// TestsListed are the tests ci_tests lists by default.
const TestsListed = 20

func callTests(_ context.Context, env *Env, args json.RawMessage) (string, error) {
	var a struct {
		Pipeline Int    `json:"pipeline"`
		Step     Int    `json:"step"`
		Status   string `json:"status"`
		Limit    Int    `json:"limit"`
	}
	if err := decode(args, &a); err != nil {
		return "", err
	}
	if a.Pipeline <= 0 && a.Step <= 0 {
		return "", view.InvalidError("pipeline: give a pipeline id, or step a step id, e.g. from ci_status")
	}
	q := view.TestsQuery{PipelineID: int64(a.Pipeline), StepID: int64(a.Step), Limit: TestsListed}
	if a.Limit < 0 {
		return "", view.InvalidError("limit: at least 1")
	}
	if a.Limit > 0 {
		q.Limit = int(min(a.Limit, view.MaxTests))
	}
	var err error
	if q.Statuses, err = view.ParseTestStatuses(a.Status); err != nil {
		return "", err
	}
	if q.StepID != 0 {
		q.PipelineID = 0
	}
	env.Target(q.PipelineID, q.StepID)
	page, err := env.Backend.Tests(q)
	if err != nil {
		return "", err
	}
	var o out
	what := fmt.Sprintf("pipeline %d", page.PipelineID)
	if q.StepID != 0 {
		what = fmt.Sprintf("step %d", q.StepID)
	}
	if len(page.Steps) == 0 {
		o.linef("%s · no tests read: no step ran tests its log tells, or its log is read in a few seconds after it ends", what)
		return o.text(), nil
	}
	o.linef("%s · %s (%s)", what, testCounts(page.Total), DataNote)
	if len(page.Steps) > 1 {
		for _, st := range page.Steps {
			o.linef("step %d %s · %s", st.StepID, st.Framework, testCounts(view.TestCounts{
				Total: st.Total, Passed: st.Passed, Failed: st.Failed, Flaky: st.Flaky, Skipped: st.Skipped, Disabled: st.Disabled,
				PassedUnlisted: st.PassedUnlisted,
			}))
		}
	}
	for _, st := range page.Steps {
		if st.Truncated {
			o.linef("step %d printed more tests than are kept: some are not counted", st.StepID)
		}
	}
	for _, r := range page.Results {
		head := fmt.Sprintf("%s · step %d line %d", r.Status, r.StepID, r.Line)
		if r.Runs > 1 {
			head += fmt.Sprintf(" · runs %d", r.Runs)
		}
		text := r.Name
		if r.Message != "" {
			text += " · " + r.Message
		}
		o.dataLine(head, 0, text)
	}
	switch {
	case page.More && q.Limit < view.MaxTests:
		o.linef("more: limit=%d, or status= to narrow", view.MaxTests)
	case page.More:
		o.linef("more: status= or step= to narrow")
	}
	if len(page.Results) > 0 {
		r := page.Results[0]
		o.linef("next: ci_log step=%d around=line:%d", r.StepID, r.Line)
	}
	return o.text(), nil
}

// testCounts tells the counts of tests, those that are none left out. Of a
// log that does not list all that passed there is no total to tell.
func testCounts(t view.TestCounts) string {
	parts := []string{fmt.Sprintf("%d tests", t.Total), fmt.Sprintf("%d passed", t.Passed)}
	if t.PassedUnlisted {
		parts = parts[:0]
		if t.Passed > 0 {
			parts = append(parts, fmt.Sprintf("%d listed as passed", t.Passed))
		}
		if t.Failed == 0 {
			parts = append(parts, "none failed")
		}
	}
	for _, c := range []struct {
		n    int
		name string
	}{{t.Failed, "failed"}, {t.Flaky, "flaky"}, {t.Skipped, "skipped"}, {t.Disabled, "disabled"}} {
		if c.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", c.n, c.name))
		}
	}
	if t.PassedUnlisted {
		parts = append(parts, "the log does not list the tests that passed or were skipped")
	}
	return strings.Join(parts, " · ")
}

var logTool = &Tool{
	Name:  "ci_log",
	Title: "Read a step's log",
	Description: "A window of a step's log, numbered lines. Without arguments, around the first cause of a failed " +
		"step, else the end; with file, of a text file it kept. Filter with grep/regex rather than paging.",
	Props: []Prop{
		propStep,
		{Name: "file", Type: "string", Desc: "output/path; output/ lists its files"},
		{Name: "attempt", Type: "integer", Desc: "for file"},
		{Name: "from", Type: "integer", Desc: "first line; negative: from the end"},
		{Name: "to", Type: "integer", Desc: "last line"},
		{Name: "lines", Type: "integer", Desc: "at most 500", Default: func(Defaults) string { return strconv.Itoa(LogLines) }},
		{Name: "grep", Type: "string", Desc: "text"},
		{Name: "regex", Type: "string", Desc: "RE2"},
		{Name: "ignore_case", Type: "boolean", Desc: "for grep/regex"},
		{Name: "context", Type: "integer", Desc: "lines around a match, at most 20"},
		{Name: "around", Type: "string", Desc: "cause or line:N"},
		{Name: "part", Type: "string", Desc: "commands or after"},
		{Name: "max_bytes", Type: "integer", Desc: "of text", Default: func(Defaults) string { return strconv.Itoa(LogBytes) }},
	},
	ReadOnly: true,
	Call:     callLog,
}

type logArgs struct {
	Step       Int  `json:"step"`
	File       Str  `json:"file"`
	Attempt    Int  `json:"attempt"`
	From       Int  `json:"from"`
	To         Int  `json:"to"`
	Lines      Int  `json:"lines"`
	Grep       Str  `json:"grep"`
	Regex      Str  `json:"regex"`
	IgnoreCase bool `json:"ignore_case"`
	Context    Int  `json:"context"`
	Around     Str  `json:"around"`
	Part       Str  `json:"part"`
	MaxBytes   Int  `json:"max_bytes"`
}

// window is the query of the window the arguments ask for; plain when they
// ask for none in particular.
func (a logArgs) window() (q explain.WindowQuery, plain bool, err error) {
	q = explain.WindowQuery{
		From: int(a.From), To: int(a.To), Lines: int(a.Lines), MaxBytes: int(a.MaxBytes), Grep: string(a.Grep),
		IgnoreCase: a.IgnoreCase, Context: int(a.Context),
	}
	if q.Lines == 0 {
		q.Lines = LogLines
	}
	if q.MaxBytes == 0 {
		q.MaxBytes = LogBytes
	}
	switch {
	case q.Lines < 1 || q.Lines > explain.MaxWindowLines:
		return q, false, view.InvalidError("lines: want 1 to %d", explain.MaxWindowLines)
	case q.MaxBytes < explain.MinWindowBytes || q.MaxBytes > explain.MaxWindowBytes:
		return q, false, view.InvalidError("max_bytes: want %d to %d", explain.MinWindowBytes, explain.MaxWindowBytes)
	case q.Context < 0 || q.Context > explain.MaxWindowContext:
		return q, false, view.InvalidError("context: want 0 to %d", explain.MaxWindowContext)
	case len(q.Grep) > explain.MaxGrepBytes:
		return q, false, view.InvalidError("grep: at most %d bytes", explain.MaxGrepBytes)
	}
	if a.Regex != "" {
		if q.Grep != "" {
			return q, false, view.InvalidError("regex: not with grep")
		}
		if q.Regex, err = explain.CompileRegex(string(a.Regex), a.IgnoreCase); err != nil {
			return q, false, view.InvalidError("regex: %v", err)
		}
	}
	if q.Part, err = view.StepPartOf(string(a.Part)); err != nil {
		return q, false, err
	}
	if q.Part != "" && a.File != "" {
		return q, false, view.InvalidError("part: not with file")
	}
	filtered := q.Grep != "" || q.Regex != nil
	if q.Context > 0 && !filtered {
		return q, false, view.InvalidError("context: only with grep or regex")
	}
	if a.Around != "" {
		if a.From != 0 || filtered {
			return q, false, view.InvalidError("around: not with from, grep or regex")
		}
		around := strings.TrimPrefix(string(a.Around), "line:")
		n, err := strconv.Atoi(around)
		switch {
		case around == "cause" && a.File == "":
			q.AroundCause = true
		case err == nil && (n > 0 || n < 0 && a.File != ""):
			q.AroundLine = n
		case a.File != "":
			return q, false, view.InvalidError("around: want line:N for a file")
		default:
			return q, false, view.InvalidError("around: want cause or line:N")
		}
	}
	switch {
	case q.To != 0 && (a.From != 0 || filtered || a.Around != ""):
		return q, false, view.InvalidError("to: not with from, around, grep or regex")
	case q.To < 0 && a.File == "":
		return q, false, view.InvalidError("to: want a line; only with file it counts from the end")
	}
	plain = a.From == 0 && a.To == 0 && !filtered && a.Around == ""
	if q.From == 0 {
		q.From = 1
	}
	return q, plain, nil
}

func callLog(ctx context.Context, env *Env, args json.RawMessage) (string, error) {
	var a logArgs
	if err := decode(args, &a); err != nil {
		return "", err
	}
	if a.Step <= 0 {
		return "", view.InvalidError("step: give a step id, e.g. from ci_status")
	}
	q, plain, err := a.window()
	if err != nil {
		return "", err
	}
	if a.Attempt < 0 || a.Attempt > 0 && a.File == "" {
		return "", view.InvalidError("attempt: want the number of one, with file; the log is that of the current one")
	}
	env.Target(0, int64(a.Step))
	if a.File != "" {
		if plain {
			q.From, q.KeepEnd = -q.Lines, true
		}
		return callFile(ctx, env, int64(a.Step), int(a.Attempt), string(a.File), q)
	}
	meta, err := env.Backend.LogMeta(ctx, int64(a.Step))
	if err != nil {
		return "", err
	}
	if plain {
		// what one wants of a log: why it failed, or how it ends
		if model.StatusValue(meta.StepStatus).IsFailure() {
			q.AroundCause = true
		} else {
			q.From, q.KeepEnd = -q.Lines, true
		}
	}
	w, err := env.Backend.Window(ctx, int64(a.Step), q)
	if err != nil {
		return "", err
	}
	var o out
	head := fmt.Sprintf("step %d %s", w.StepID, w.StepStatus)
	if len(w.Lines) == 0 {
		switch {
		case meta.Deleted:
			o.linef("%s · %s", head, meta.Gone)
		case meta.LineCount == 0 && model.StatusValue(w.StepStatus).IsDone():
			o.linef("%s · the step wrote no lines", head)
		case meta.LineCount == 0:
			o.linef("%s · no lines yet", head)
		case q.Grep != "" || q.Regex != nil:
			o.linef("%s · no line of %d matches", head, meta.LineCount)
		case q.Part != "":
			o.linef("%s · no lines of its %s; the log has %d", head, q.Part, meta.LineCount)
		default:
			o.linef("%s · no lines there; the log has %d", head, meta.LineCount)
		}
		if q.AroundCause && model.StatusValue(w.StepStatus).IsDone() {
			env.writeFileNames(ctx, &o, w.StepID)
		}
		return o.text(), nil
	}
	first, last := w.Lines[0].N, w.Lines[len(w.Lines)-1].N
	total := max(meta.LineCount, last)
	head += fmt.Sprintf(" · lines %d-%d of %d", first, last, total)
	if q.Part != "" {
		head += fmt.Sprintf(" · its %s only", q.Part)
	}
	if w.Around > 0 && q.AroundCause {
		head += fmt.Sprintf(" · around the first cause, line %d", w.Around)
	}
	o.linef("%s (%s)", head, DataNote)
	filtered := q.Grep != "" || q.Regex != nil
	for _, l := range w.Lines {
		prefix := ""
		if filtered && l.Match && q.Context > 0 {
			prefix = "*"
		}
		o.dataLine(prefix, l.N, l.Text)
	}
	var more []string
	switch {
	case w.StoppedBy == explain.StoppedByTime:
		more = append(more, fmt.Sprintf("cut: reading took too long; more: from=%d", w.NextFrom))
	case w.NextFrom > 0:
		more = append(more, fmt.Sprintf("more: from=%d", w.NextFrom))
	case w.EOF && !model.StatusValue(w.StepStatus).IsDone():
		more = append(more, "end of the log so far, the step runs")
	}
	if !filtered && first > 1 {
		more = append(more, fmt.Sprintf("before: to=%d", first-1))
	}
	if len(more) > 0 {
		o.linef("%s", strings.Join(more, " · "))
	}
	if q.AroundCause && model.StatusValue(w.StepStatus).IsDone() {
		env.writeFileNames(ctx, &o, w.StepID)
	}
	return o.text(), nil
}

var restartTool = &Tool{
	Name:        "ci_restart",
	Title:       "Restart a pipeline",
	Description: "Restart a pipeline as a new one; by default its failed workflows from the steps that did not pass, even while others run on. If another fails later, ask again. Only when the user asks, or for an infrastructure failure.",
	Props: []Prop{
		propPipeline,
		{Name: "failed_only", Type: "boolean", Desc: "failed workflows and those depending on them", Default: func(Defaults) string { return "true" }},
		{Name: "plan", Type: "boolean", Desc: "only tell what would run"},
		{Name: "plan_key", Type: "string", Desc: "do that plan or nothing"},
		{Name: "run", Type: "string", Desc: "passed steps to run too: unit, pkg(ARCH=amd64)/unit"},
		{Name: "from_start", Type: "boolean", Desc: "run failed workflows whole"},
		{Name: "reason", Type: "string", Desc: "why, for the audit"},
	},
	Call: callRestart,
}

func callRestart(ctx context.Context, env *Env, args json.RawMessage) (string, error) {
	var a struct {
		Pipeline   Int   `json:"pipeline"`
		FailedOnly *bool `json:"failed_only"`
		Plan       bool  `json:"plan"`
		PlanKey    Str   `json:"plan_key"`
		Run        Names `json:"run"`
		FromStart  bool  `json:"from_start"`
		Reason     Str   `json:"reason"`
	}
	if err := decode(args, &a); err != nil {
		return "", err
	}
	if a.Pipeline <= 0 {
		return "", view.InvalidError("pipeline: give a pipeline id, e.g. from ci_status")
	}
	failedOnly := a.FailedOnly == nil || *a.FailedOnly
	env.Target(int64(a.Pipeline), 0)
	switch {
	case a.Plan && !failedOnly:
		return "", view.InvalidError("plan: only of the failed workflows; a restart of all runs every step")
	case a.Plan && a.PlanKey != "":
		return "", view.InvalidError("plan: not with plan_key; it tells the key to restart with")
	case a.Plan:
		plan, err := env.Backend.RestartPlan(ctx, int64(a.Pipeline), RestartHow{FailedOnly: true, Run: a.Run, FromStart: a.FromStart})
		if err != nil {
			return "", err
		}
		return restartPlanText(plan), nil
	}
	// the same restart asked again soon, as a client that retries does, is
	// made once
	sum, replayed, err := env.Backend.Restart(ctx, int64(a.Pipeline), RestartHow{
		FailedOnly: failedOnly, Run: a.Run, FromStart: a.FromStart, PlanKey: string(a.PlanKey), Reason: string(a.Reason),
	}, RestartDedup)
	if err != nil {
		return "", err
	}
	var o out
	what := "restarted"
	if failedOnly {
		what = "restarted the failed workflows of"
	}
	if replayed {
		o.linef("already restarted pipeline %d as pipeline %d #%d (by an earlier call)", a.Pipeline, sum.ID, sum.Number)
	} else {
		o.linef("%s pipeline %d as pipeline %d #%d", what, a.Pipeline, sum.ID, sum.Number)
	}
	o.linef("%s · %s", sum.Status, sum.URL)
	for _, line := range restartLines(sum) {
		o.linef("%s", line)
	}
	writeTries(&o, sum.Restart)
	o.linef("next: ci_wait pipeline=%d", sum.ID)
	return o.text(), nil
}

var cancelTool = &Tool{
	Name:        "ci_cancel",
	Title:       "Cancel a pipeline",
	Description: "Cancel a pipeline that has not ended; tells which restarts wait for it. Only when the user asks.",
	Props: []Prop{
		propPipeline,
		{Name: "reason", Type: "string", Desc: "why, for the audit"},
		{Name: "again", Type: "boolean", Desc: "stop its finalizers too"},
	},
	Call: callCancel,
}

func callCancel(ctx context.Context, env *Env, args json.RawMessage) (string, error) {
	var a struct {
		Pipeline Int  `json:"pipeline"`
		Reason   Str  `json:"reason"`
		Again    bool `json:"again"`
	}
	if err := decode(args, &a); err != nil {
		return "", err
	}
	if a.Pipeline <= 0 {
		return "", view.InvalidError("pipeline: give a pipeline id, e.g. from ci_status")
	}
	env.Target(int64(a.Pipeline), 0)
	sum, err := env.Backend.Cancel(ctx, int64(a.Pipeline), string(a.Reason), a.Again)
	if err != nil {
		return "", err
	}
	var o out
	o.linef("canceled pipeline %d #%d", sum.ID, sum.Number)
	o.linef("%s · %s", sum.Status, sum.URL)
	for _, line := range slices.Concat(afterLines(sum, ": cancel with again=true to stop it"), canceledLines(sum)) {
		o.linef("%s", line)
	}
	return o.text(), nil
}

var reposTool = &Tool{
	Name:        "ci_repos",
	Title:       "CI repos",
	Description: "The repos the token reads, newest pipeline first.",
	Props: []Prop{
		{Name: "limit", Type: "integer", Desc: "at most " + strconv.Itoa(view.MaxRepoLimit), Default: func(Defaults) string { return strconv.Itoa(ReposLimit) }},
	},
	ReadOnly: true,
	Call:     callRepos,
}

// ReposLimit is how many repos ci_repos tells unless asked for another number.
const ReposLimit = 20

// reposMore is how many times more repos the more: line of ci_repos asks for.
const reposMore = 2

func callRepos(_ context.Context, env *Env, args json.RawMessage) (string, error) {
	var a struct {
		Limit Int `json:"limit"`
	}
	if err := decode(args, &a); err != nil {
		return "", err
	}
	limit := int(a.Limit)
	switch {
	case limit == 0:
		limit = ReposLimit
	case limit < 0 || limit > view.MaxRepoLimit:
		return "", view.InvalidError("limit: want 1 to %d", view.MaxRepoLimit)
	}
	// one more than told tells whether there are more
	list, err := env.Backend.Repos(min(limit+1, view.MaxRepoLimit))
	if err != nil {
		return "", err
	}
	var o out
	if len(list.Items) == 0 {
		o.linef("no repo: the token reads none, or none is active on the server")
		return o.text(), nil
	}
	items := list.Items
	more := len(items) > limit
	if more {
		items = items[:limit]
	}
	for _, r := range items {
		line := oneLine(r.FullName)
		if r.DefaultBranch != "" {
			line += " · " + oneLine(r.DefaultBranch)
		}
		if r.Private {
			line += " · private"
		}
		o.linef("%s", line)
	}
	switch {
	case more:
		o.linef("more: limit=%d", min(reposMore*limit, view.MaxRepoLimit))
	case limit == view.MaxRepoLimit && len(items) == limit:
		// one more than the most cannot be asked for: there may be others
		o.linef("more: perhaps; %d repos at most are told", view.MaxRepoLimit)
	}
	return o.text(), nil
}

var healthTool = &Tool{
	Name:        "ci_health",
	Title:       "CI server health",
	Description: "Whether the CI server meets its objectives (queue, agent start, logs). Call when unrelated steps fail.",
	ReadOnly:    true,
	Call:        callHealth,
}

func callHealth(_ context.Context, env *Env, args json.RawMessage) (string, error) {
	if err := decode(args, &struct{}{}); err != nil {
		return "", err
	}
	r, err := env.Backend.Health()
	if err != nil {
		return "", err
	}
	var o out
	window := duration(time.Duration(r.WindowSeconds * float64(time.Second)))
	noData := 0
	var breaches []sli.ObjectiveReport
	for _, obj := range r.Objectives {
		switch obj.Status {
		case sli.StatusBreach:
			breaches = append(breaches, obj)
		case sli.StatusNoData:
			noData++
		}
	}
	o.linef("server %s · %d objectives in the last %s, %d breached, %d without data",
		r.Status, len(r.Objectives), window, len(breaches), noData)
	for _, b := range breaches {
		line := fmt.Sprintf("breach %s: p%g", b.Name, percent(b.Quantile))
		if b.ValueSeconds != nil {
			line += fmt.Sprintf(" %gs", round(*b.ValueSeconds))
		}
		line += fmt.Sprintf(", target %gs", round(b.TargetSeconds))
		if b.WithinTarget != nil {
			line += fmt.Sprintf(", %g%% within of %d", round(percent(*b.WithinTarget)), b.Count)
		}
		o.linef("%s — %s", line, b.Description)
	}
	if len(r.Counters) > 0 {
		o.linef("agents: %d waits still WAIT after %s · %d missed ends · %d tool errors of %d calls (last %s)",
			r.Count(CounterWaitNoVerdict), verdict.Duration(NoVerdictAfter), r.Count(CounterMissedEnd),
			r.Count(CounterToolErrors), r.Count(CounterToolCalls), window)
	}
	return o.text(), nil
}

// round rounds to hundredths.
func round(f float64) float64 { return math.Round(f*hundred) / hundred }

func percent(fraction float64) float64 { return fraction * hundred }

const hundred = 100
