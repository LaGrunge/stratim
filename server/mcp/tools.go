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
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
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
)

// Tools are the tools of the server.
func Tools() []*Tool {
	return []*Tool{statusTool, pipelinesTool, waitTool, explainTool, logTool, restartTool, healthTool}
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
	Description: "Status of the newest pipeline of a PR, branch or commit (or a pipeline id): failed steps and " +
		"the first cause of the failure. Call first; with no arguments, the checkout's HEAD, else its branch.",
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
		env.status(ctx, &o, &sum.PipelineView, true)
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
	if len(page.Items) == 0 && a.PR == "" && a.Commit == "" && a.Branch == "" && q.Commit != "" {
		// HEAD may not be pushed yet: the newest of its branch, or of the repo
		o.linef("no pipeline for HEAD %s (not pushed?)", short(q.Commit))
		q.Commit, desc = "", "the repo"
		if env.Defaults().Branch != "" {
			q.HeadBranch, desc = env.Defaults().Branch, "branch "+env.Defaults().Branch
		}
		if page, err = env.Backend.Pipelines(q); err != nil {
			return "", err
		}
	}
	if len(page.Items) == 0 {
		repo := q.Repos[0]
		return "", view.Errorf(view.NotFound, "no pipeline of %s in %s; ci_pipelines repo=%s lists the newest", desc, repo, repo)
	}
	p := &page.Items[0]
	env.Target(p.ID, 0)
	env.status(ctx, &o, p, true)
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

// status tells a pipeline, its failed steps and, with cause, the first
// cause of the first of them.
func (env *Env) status(ctx context.Context, o *out, p *view.PipelineView, cause bool) {
	var first *firstCause
	if cause && len(p.FailedSteps) > 0 {
		first = env.findFirstCause(ctx, &p.FailedSteps[0])
	}
	o.linef("%s", header(p, env.Now))
	o.linef("%s · %s · %s", p.Repo, counts(p), p.URL)
	if p.Error != "" {
		// the server's text, which may quote the config: told as data
		o.linef("pipeline error (%s):", DataNote)
		o.dataLine("", 0, p.Error)
	}
	if p.Warnings > 0 {
		o.linef("config warnings: %d, listed on the pipeline's page", p.Warnings)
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
	if first != nil {
		first.write(o)
		next = append(next, first.next())
	}
	if len(p.FailedSteps) > 0 {
		for _, s := range p.FailedSteps[1:] {
			next = append(next, fmt.Sprintf("ci_explain step=%d", s.ID))
		}
	}
	if running(p) {
		next = append(next, fmt.Sprintf("ci_wait pipeline=%d", p.ID))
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
// CauseBudget at most; one not found then is the one found before, if the
// server found one.
func (env *Env) findFirstCause(ctx context.Context, step *view.StepView) *firstCause {
	ctx, cancel := context.WithTimeout(ctx, CauseBudget)
	defer cancel()
	f := &firstCause{stepID: step.ID}
	r, err := env.Backend.Explain(ctx, step.ID)
	switch {
	case err != nil && step.Cause != nil:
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
	case f.stored != nil:
		c := f.stored
		o.linef("first cause, step %d%s · %s · %s (%s):", f.stepID, lineAt(c.Line), c.Kind, c.Confidence, DataNote)
		o.dataLine("title", 0, c.Title)
	default:
		o.linef("first cause: %s", f.none)
	}
}

// next is the call to make next about the step: to read its log around its
// cause, or to look for one.
func (f *firstCause) next() string {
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
	Name:  "ci_wait",
	Title: "Wait for CI",
	Description: "Wait until a pipeline finished (or failed, stalled, a step ended), then tell it as ci_status does. " +
		"Use after a push instead of polling. The first line is the verdict: END <status> the pipeline ended, " +
		"MET <until> the condition is met, NEVER <until> it can no longer be, all final; " +
		"WAIT means not yet: call ci_wait again, until the first line is no longer WAIT.",
	Props: []Prop{
		propPipeline,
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
	if a.Pipeline <= 0 {
		return "", view.InvalidError("pipeline: give a pipeline id, e.g. from ci_status")
	}
	if a.TimeoutS < 0 || a.TimeoutS > Int(WaitMax/time.Second) {
		return "", view.InvalidError("timeout_s: want 1 to %d", int(WaitMax/time.Second))
	}
	until, err := events.ParseUntil(string(a.Until))
	if err != nil {
		return "", view.InvalidError("until: %v", err)
	}
	env.Target(int64(a.Pipeline), 0)
	r, err := env.Backend.Wait(ctx, int64(a.Pipeline), until, a.timeout())
	if err != nil {
		return "", err
	}
	var o out
	o.linef("%s", waitLine(r, until, a.timeout()))
	env.status(ctx, &o, &r.Pipeline, r.Done)
	return o.text(), nil
}

// waitLine is the first line of a wait, the verdict: its first word is one
// of END, MET, NEVER and WAIT, so that an agent tells by it alone whether to
// wait again. END the pipeline ended, whatever was waited for; MET the
// condition is met before the end; NEVER it can no longer be met; WAIT the
// window passed or the server restarts.
func waitLine(r *view.WaitResult, until events.Until, window time.Duration) string {
	switch {
	case r.Done && !running(&r.Pipeline):
		line := "END " + r.Pipeline.Status
		if until.Kind != events.UntilFinished {
			if r.Met {
				line += " · met " + r.Until
			} else {
				line += " · " + r.Until + " never came"
			}
		}
		return line + stepStatus(r)
	case r.Done && r.Met:
		return "MET " + r.Until + " · " + r.Reason + stepStatus(r)
	case r.Done:
		return "NEVER " + r.Until + " · " + r.Reason
	case r.Reason == view.WaitStopping:
		return "WAIT the server restarts — call ci_wait again"
	default:
		return fmt.Sprintf("WAIT not ended after %s — call ci_wait again", duration(window))
	}
}

// stepStatus tells, of until=step:<name>, how the steps of the name ended.
func stepStatus(r *view.WaitResult) string {
	if r.StepStatus == "" {
		return ""
	}
	return ", step " + r.StepStatus
}

var explainTool = &Tool{
	Name:        "ci_explain",
	Title:       "Why a step failed",
	Description: "The causes a failed step's log shows (compiler, test, OOM, timeout...), each with its line and excerpt.",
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
	head += fmt.Sprintf(" · %d lines", r.LineCount)
	if len(r.Causes) == 0 {
		o.linef("%s · no cause found — ci_log step=%d", head, r.StepID)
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
	if c := r.Causes[0]; c.Line > 0 {
		o.linef("next: ci_log step=%d around=line:%d", r.StepID, c.Line)
	}
	return o.text(), nil
}

var logTool = &Tool{
	Name:  "ci_log",
	Title: "Read a step's log",
	Description: "A window of a step's log, numbered lines. Without arguments, around the first cause of a failed " +
		"step, else the end. Filter with grep/regex rather than paging.",
	Props: []Prop{
		propStep,
		{Name: "from", Type: "integer", Desc: "first line; negative counts from the end"},
		{Name: "lines", Type: "integer", Desc: "at most 500", Default: func(Defaults) string { return strconv.Itoa(LogLines) }},
		{Name: "grep", Type: "string", Desc: "only lines containing this"},
		{Name: "regex", Type: "string", Desc: "only lines matching this RE2"},
		{Name: "ignore_case", Type: "boolean", Desc: "for grep/regex"},
		{Name: "context", Type: "integer", Desc: "lines around each match, at most 20"},
		{Name: "around", Type: "string", Desc: "cause or line:N"},
		{Name: "max_bytes", Type: "integer", Desc: "of text", Default: func(Defaults) string { return strconv.Itoa(LogBytes) }},
	},
	ReadOnly: true,
	Call:     callLog,
}

type logArgs struct {
	Step       Int  `json:"step"`
	From       Int  `json:"from"`
	Lines      Int  `json:"lines"`
	Grep       Str  `json:"grep"`
	Regex      Str  `json:"regex"`
	IgnoreCase bool `json:"ignore_case"`
	Context    Int  `json:"context"`
	Around     Str  `json:"around"`
	MaxBytes   Int  `json:"max_bytes"`
}

// window is the query of the window the arguments ask for; plain when they
// ask for none in particular.
func (a logArgs) window() (q explain.WindowQuery, plain bool, err error) {
	q = explain.WindowQuery{
		From: int(a.From), Lines: int(a.Lines), MaxBytes: int(a.MaxBytes), Grep: string(a.Grep),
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
	filtered := q.Grep != "" || q.Regex != nil
	if q.Context > 0 && !filtered {
		return q, false, view.InvalidError("context: only with grep or regex")
	}
	if a.Around != "" {
		if a.From != 0 || filtered {
			return q, false, view.InvalidError("around: not with from, grep or regex")
		}
		around := strings.TrimPrefix(string(a.Around), "line:")
		if around == "cause" {
			q.AroundCause = true
		} else if n, err := strconv.Atoi(around); err == nil && n > 0 {
			q.AroundLine = n
		} else {
			return q, false, view.InvalidError("around: want cause or line:N")
		}
	}
	plain = a.From == 0 && !filtered && a.Around == ""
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
	env.Target(0, int64(a.Step))
	meta, err := env.Backend.LogMeta(ctx, int64(a.Step))
	if err != nil {
		return "", err
	}
	if plain {
		// what one wants of a log: why it failed, or how it ends
		if model.StatusValue(meta.StepStatus).IsFailure() {
			q.AroundCause = true
		} else {
			q.From = -q.Lines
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
		case q.Grep != "" || q.Regex != nil:
			o.linef("%s · no line of %d matches", head, meta.LineCount)
		default:
			o.linef("%s · no lines there; the log has %d", head, meta.LineCount)
		}
		return o.text(), nil
	}
	first, last := w.Lines[0].N, w.Lines[len(w.Lines)-1].N
	total := max(meta.LineCount, last)
	head += fmt.Sprintf(" · lines %d-%d of %d", first, last, total)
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
		more = append(more, fmt.Sprintf("before: from=%d", max(first-q.Lines, 1)))
	}
	if len(more) > 0 {
		o.linef("%s", strings.Join(more, " · "))
	}
	return o.text(), nil
}

var restartTool = &Tool{
	Name:        "ci_restart",
	Title:       "Restart a pipeline",
	Description: "Restart a pipeline as a new one; by default only its failed workflows. Only when the user asks, or for an infrastructure failure.",
	Props: []Prop{
		propPipeline,
		{Name: "failed_only", Type: "boolean", Desc: "only failed workflows and those depending on them", Default: func(Defaults) string { return "true" }},
		{Name: "reason", Type: "string", Desc: "why, for the audit"},
	},
	Call: callRestart,
}

func callRestart(ctx context.Context, env *Env, args json.RawMessage) (string, error) {
	var a struct {
		Pipeline   Int   `json:"pipeline"`
		FailedOnly *bool `json:"failed_only"`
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
	// the same restart asked again soon, as a client that retries does, is
	// made once
	sum, replayed, err := env.Backend.Restart(ctx, int64(a.Pipeline), failedOnly, string(a.Reason), RestartDedup)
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
	o.linef("next: ci_wait pipeline=%d", sum.ID)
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
	return o.text(), nil
}

// round rounds to hundredths.
func round(f float64) float64 { return math.Round(f*hundred) / hundred }

func percent(fraction float64) float64 { return fraction * hundred }

const hundred = 100
