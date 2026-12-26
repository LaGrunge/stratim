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
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/perm"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	"go.woodpecker-ci.org/woodpecker/v3/server/textfile"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/shared/constant"
)

// now is the clock of the tests.
var now = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func rfc(d time.Duration) string { return now.Add(-d).Format(time.RFC3339) }

// fakeBackend answers the tools from what it holds.
type fakeBackend struct {
	mu        sync.Mutex
	pipelines []view.PipelineView // newest first
	causes    map[int64]*explain.Result
	logs      map[int64][]explain.WindowLine
	statuses  map[int64]string
	// gone are the logs that were deleted
	gone      map[int64]explain.Gone
	explainIn time.Duration // how long Explain takes
	wait      func(ctx context.Context, id int64, timeout time.Duration) (*view.WaitResult, error)
	// waitCommit, if set, answers a wait for a commit once it is checked as
	// the server checks it, with the pipelines of the commit, oldest first.
	waitCommit func(ctx context.Context, commit string, pipelines []view.PipelineView, until events.Until, timeout time.Duration) (*view.CommitWaitResult, error)
	restarts   map[string]int64
	plan       *view.RestartPlan
	wishes     []string // run of the last plan
	how        RestartHow
	canceled   map[int64]string // the reason of each canceled pipeline
	repos      []view.RepoView
	configs    map[int64]*view.PipelineConfig
	nextID     int64
	canWrite   bool
	report     *sli.Report
	// tests are the tests of each pipeline
	tests map[int64]*view.TestsPage
	// outputs are the outputs of each step
	outputs    map[int64][]view.OutputSummary
	filesErr   error
	outputsErr error
	// files are those of outputs, by output and path
	files map[string]string
	// flakes are the flaky steps told, and flakesQuery what was asked last
	flakes      *view.FlakesReport
	flakesQuery view.FlakesQuery
	// pulls are the open pull requests told, and pullsQuery what was asked last
	pulls      *view.PullList
	pullsQuery view.PullQuery
	heads      *view.HeadList
	headsOf    []string
	// settings are those of the levels of every repo
	settings []model.LevelSettings
	rights   perm.State
	// crons are those told, cronPreview what each would do; what was asked for is
	// kept in cronCalls
	crons           *view.CronList
	cronPreview     *view.CronPreview
	cronCalls       []cronCall
	settingsRefused error
	// settingsUser is who asks for settings, a reader if not set
	settingsUser view.SettingsUser
	history      *view.SettingsHistory
	// changed is who changed the timeout last
	changed      *view.SettingChangedBy
	historyQuery view.SettingsHistoryQuery
	// flakedStep is the run of a step a brief tells of
	flakedStep int64
	// workflows are the workflows of each pipeline
	workflows map[int64][]view.WorkflowView
	// pipelineErr, if set, fails the read of one pipeline
	pipelineErr error

	queries []view.PipelineQuery

	secrets    *view.SecretList
	registries *view.RegistryList
}

type cronCall struct {
	do     string
	id     int64
	change *model.CronPatch
}

func (b *fakeBackend) Secrets(repo string) (*view.SecretList, error) {
	if b.secrets == nil || b.secrets.Repo != repo {
		return nil, view.ErrNotFound
	}
	return b.secrets, nil
}

func (b *fakeBackend) Registries(repo string) (*view.RegistryList, error) {
	if b.registries == nil || b.registries.Repo != repo {
		return nil, view.ErrNotFound
	}
	return b.registries, nil
}

func (b *fakeBackend) Crons(repo string) (*view.CronList, error) {
	if b.crons == nil || b.crons.Repo != repo {
		return nil, view.ErrNotFound
	}
	return b.crons, nil
}

func (b *fakeBackend) PreviewCron(_ string, id int64, change *model.CronPatch) (*view.CronPreview, error) {
	b.cronCalls = append(b.cronCalls, cronCall{"preview", id, change})
	if b.cronPreview == nil {
		return nil, view.Errorf(view.Timeout, "the forge does not answer")
	}
	return b.cronPreview, nil
}

func (b *fakeBackend) SetCron(_ string, id int64, change *model.CronPatch) (*view.CronView, error) {
	b.cronCalls = append(b.cronCalls, cronCall{"set", id, change})
	for i := range b.crons.Items {
		if b.crons.Items[i].ID == id {
			return &b.crons.Items[i], nil
		}
	}
	return &view.CronView{ID: 99, Name: *change.Name, Enabled: true, Schedule: *change.Schedule, Timezone: "UTC", NextAt: rfc(-time.Hour)}, nil
}

func (b *fakeBackend) DeleteCron(_ string, id int64) error {
	b.cronCalls = append(b.cronCalls, cronCall{"delete", id, nil})
	return nil
}

func (b *fakeBackend) SettingsRefused() error { return b.settingsRefused }

func newFake() *fakeBackend {
	failedStep := view.StepView{
		ID: 9912, Name: "unit-go", WorkflowID: 7, Workflow: "test", Status: "failure",
		ExitCode: new(1), DurationS: new(int64(123)),
		Cause: &view.CauseView{Kind: "go-test", Title: "--- FAIL: TestWaitTimeout (0.02s)", Line: 1480, Confidence: "high", Untrusted: true},
	}
	lintStep := view.StepView{
		ID: 9915, Name: "golangci", WorkflowID: 8, Workflow: "lint", Status: "failure",
		ExitCode: new(2), DurationS: new(int64(41)),
		Cause: &view.CauseView{Kind: "error", Title: "main.go:3:1: unused", Line: 40, Confidence: "medium", Untrusted: true},
	}
	b := &fakeBackend{
		settingsUser: view.SettingsPerson(model.SettingForReaders),
		pipelines: []view.PipelineView{{
			ID: 48213, RepoID: 3, Repo: "lagrunge/stratim", Number: 1207, Trigger: "pull_request",
			Branch: "main", SourceBranch: "feat/mcp", TargetBranch: "main", Commit: "9f3c2ab0c0ffee0000000000000000000000beef", PullRequest: "77",
			Status: "failure", CreatedAt: rfc(11 * time.Minute), StartedAt: rfc(10*time.Minute + 12*time.Second),
			FinishedAt: rfc(4 * time.Minute), StepsTotal: 14, StepsOK: 11, StepsFailed: 2,
			FailedSteps: []view.StepView{failedStep, lintStep},
			URL:         "https://ci.example/r/lagrunge/stratim/p/1207",
		}, {
			ID: 48190, RepoID: 3, Repo: "lagrunge/stratim", Number: 1203, Trigger: "push", Branch: "main",
			Commit: "1a2b3c4d00000000000000000000000000000000", Status: "success",
			CreatedAt: rfc(2*time.Hour + 10*time.Minute), StartedAt: rfc(2*time.Hour + 9*time.Minute),
			FinishedAt: rfc(2 * time.Hour), StepsTotal: 14, StepsOK: 14,
			URL: "https://ci.example/r/lagrunge/stratim/p/1203",
		}},
		causes: map[int64]*explain.Result{9912: {
			StepID: 9912, StepStatus: "failure", ExitCode: new(1), LineCount: 1630, Whole: true, Untrusted: true,
			Causes: []explain.Cause{{
				Kind: "go-test", Title: "--- FAIL: TestWaitTimeout (0.02s)", Line: 1480, Confidence: explain.High,
				Excerpt: []explain.Line{
					{N: 1476, Text: "=== RUN   TestWaitStops"},
					{N: 1477, Text: "--- PASS: TestWaitStops (0.01s)"},
					{N: 1478, Text: "=== RUN   TestWaitTimeout"},
					{N: 1479, Text: "    wait_test.go:88: want done=false, got true"},
					{N: 1480, Text: "--- FAIL: TestWaitTimeout (0.02s)"},
					{N: 1481, Text: "FAIL"},
					{N: 1482, Text: "FAIL\tgo.woodpecker-ci.org/woodpecker/v3/server/view\t1.204s"},
				},
			}, {
				Kind: "exit-code", Title: "exit code 1", Confidence: explain.Low,
			}},
		}},
		logs:     make(map[int64][]explain.WindowLine),
		statuses: map[int64]string{9912: "failure", 9915: "failure", 9001: "success"},
		restarts: make(map[string]int64),
		canceled: make(map[int64]string),
		repos: []view.RepoView{
			{ID: 3, FullName: "lagrunge/stratim", DefaultBranch: "main"},
			{ID: 4, FullName: "lagrunge/stratim-deploy", DefaultBranch: "main", Private: true},
			{ID: 5, FullName: "lagrunge/columnstore", DefaultBranch: "stable-23.10"},
		},
		nextID:   48300,
		canWrite: true,
	}
	for n := 1; n <= 1630; n++ {
		text := "ok line " + strconv.Itoa(n)
		switch n {
		case 1479:
			text = "    wait_test.go:88: want done=false, got true"
		case 1480:
			text = "--- FAIL: TestWaitTimeout (0.02s)"
		}
		b.logs[9912] = append(b.logs[9912], explain.WindowLine{N: n, TS: int64(n / 10), Text: text})
	}
	for n := 1; n <= 200; n++ {
		b.logs[9001] = append(b.logs[9001], explain.WindowLine{N: n, Text: "built " + strconv.Itoa(n)})
	}
	return b
}

func (b *fakeBackend) Pipelines(q view.PipelineQuery) (*view.PipelinePage, error) {
	b.mu.Lock()
	b.queries = append(b.queries, q)
	pipelines := b.pipelines
	b.mu.Unlock()
	if len(q.Repos) != 1 || q.Repos[0] != "lagrunge/stratim" && q.Repos[0] != "3" {
		return nil, view.ErrNotFound
	}
	page := &view.PipelinePage{Items: []view.PipelineView{}}
	for _, p := range pipelines {
		switch {
		case q.PullRequest != "" && p.PullRequest != q.PullRequest,
			q.Branch != "" && p.Branch != q.Branch,
			q.HeadBranch != "" && p.SourceBranch != q.HeadBranch && (p.PullRequest != "" || p.Branch != q.HeadBranch),
			q.Commit != "" && !strings.HasPrefix(p.Commit, q.Commit),
			len(q.Statuses) > 0 && !slices.Contains(q.Statuses, p.Status):
			continue
		}
		if q.Limit > 0 && len(page.Items) == q.Limit {
			page.NextCursor = strconv.FormatInt(page.Items[len(page.Items)-1].ID, 10)
			break
		}
		page.Items = append(page.Items, p)
	}
	return page, nil
}

func (b *fakeBackend) Config(id int64) (*view.PipelineConfig, error) {
	if config := b.configs[id]; config != nil {
		return config, nil
	}
	return nil, view.ErrNotFound
}

func (b *fakeBackend) Pipeline(id int64) (*view.PipelineSummary, error) {
	if b.pipelineErr != nil {
		return nil, b.pipelineErr
	}
	b.mu.Lock()
	pipelines := b.pipelines
	b.mu.Unlock()
	for _, p := range pipelines {
		if p.ID == id {
			return &view.PipelineSummary{PipelineView: p, Workflows: b.workflows[id]}, nil
		}
	}
	return nil, view.ErrNotFound
}

func (b *fakeBackend) Wait(ctx context.Context, id int64, _ events.Until, timeout time.Duration) (*view.WaitResult, error) {
	if b.wait != nil {
		return b.wait(ctx, id, timeout)
	}
	sum, err := b.Pipeline(id)
	if err != nil {
		return nil, err
	}
	// as the server's: a wait tells no causes, its result is small
	p := sum.PipelineView
	p.FailedSteps = append([]view.StepView(nil), p.FailedSteps...)
	for i := range p.FailedSteps {
		p.FailedSteps[i].Cause = nil
	}
	return &view.WaitResult{V: 1, Done: true, Met: true, Reason: "pipeline_finished", Until: "finished", Pipeline: p}, nil
}

// WaitCommit checks the commit and the repo as the server does, then tells
// the pipelines of the commit as they are, oldest first; one not ended is
// not done, as of a wait whose timeout passed.
func (b *fakeBackend) WaitCommit(ctx context.Context, repo, commit string, until events.Until, timeout time.Duration) (*view.CommitWaitResult, error) {
	sha, err := view.FullCommit(commit)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(repo, "lagrunge/stratim") && repo != "3" {
		return nil, view.ErrNotFound
	}
	b.mu.Lock()
	var pipelines []view.PipelineView
	for _, p := range b.pipelines {
		if p.Commit == sha {
			pipelines = append([]view.PipelineView{p}, pipelines...)
		}
	}
	b.mu.Unlock()
	if b.waitCommit != nil {
		return b.waitCommit(ctx, sha, pipelines, until, timeout)
	}
	r := &view.CommitWaitResult{
		V: 1, Reason: view.WaitTimeout, Until: until.String(), Repo: "lagrunge/stratim", Commit: sha,
		NoPipelineAfterS: int64(view.NoPipelineAfter / time.Second), Pipelines: []view.WaitResult{},
	}
	for _, p := range pipelines {
		w := view.WaitResult{V: 1, Reason: view.WaitTimeout, Until: until.String(), Pipeline: p}
		switch {
		case p.FinishedAt == "":
		case until.Kind == events.UntilFailed && model.StatusValue(p.Status).IsFailure():
			w.Done, w.Met, w.Reason = true, true, events.ReasonStepFailed
		case until.Kind == events.UntilStep:
			w.Done, w.Reason = true, events.ReasonNoSuchStep
		default:
			w.Done, w.Met, w.Reason = true, until.Kind == events.UntilFinished, events.ReasonPipelineFinished
		}
		r.Pipelines = append(r.Pipelines, w)
	}
	r.Decide(until)
	return r, nil
}

func (b *fakeBackend) Pulls(q view.PullQuery) (*view.PullList, error) {
	b.pullsQuery = q
	return b.pulls, nil
}

func (b *fakeBackend) Heads(repos []string) (*view.HeadList, error) {
	b.headsOf = repos
	return b.heads, nil
}

func (b *fakeBackend) Settings(repo string) (*view.SettingsView, error) {
	for _, r := range b.repos {
		if r.FullName == repo {
			v := view.NewSettingsView(b.settings, b.settingsUser)
			if b.changed != nil {
				is := v.Settings[model.TimeoutMinutes.Key()]
				is.Changed = b.changed
				v.Settings[model.TimeoutMinutes.Key()] = is
			}
			v.RightsState = b.rights
			return v, nil
		}
	}
	return nil, view.ErrNotFound
}

func (b *fakeBackend) SettingsSchema() *model.SettingsSchema {
	return model.NewSettingsSchema(&model.ServerSettings{ConfigPaths: constant.DefaultConfigOrder}, true)
}

func (b *fakeBackend) SettingsHistory(_ string, q view.SettingsHistoryQuery) (*view.SettingsHistory, error) {
	b.historyQuery = q
	return b.history, nil
}

func (b *fakeBackend) SetSettings(_ string, change model.SettingsPatch, version string, dryRun bool) (*view.SettingsChanged, error) {
	if version != "" && version != b.settings[0].Version {
		return nil, &view.Error{Kind: view.Conflict, Msg: "meanwhile", Settings: view.NewSettingsView(b.settings, b.settingsUser)}
	}
	after := slices.Clone(b.settings)
	stored, err := change.Apply("")
	if err != nil {
		return nil, view.InvalidError("%s", err)
	}
	if after[0].Settings, err = model.ReadSettings(model.SettingsRepo, stored); err != nil {
		return nil, err
	}
	after[0].Version = "v2"
	if !dryRun {
		b.settings, after = after, b.settings
		return view.NewSettingsChanged(after, b.settings, b.settingsUser, false), nil
	}
	return view.NewSettingsChanged(b.settings, after, b.settingsUser, true), nil
}

func (b *fakeBackend) Flakes(q view.FlakesQuery) (*view.FlakesReport, error) {
	b.flakesQuery = q
	return b.flakes, nil
}

func (b *fakeBackend) FlakyStepBrief(id int64, days int, manual bool) (*view.FlakyStepBrief, error) {
	return &view.FlakyStepBrief{Text: fmt.Sprintf("# Flaky CI step %d, %d days, %v\n", id, days, manual), Untrusted: true, FlakyStepID: id, StepID: b.flakedStep}, nil
}

func (b *fakeBackend) Outputs(_ context.Context, stepID int64) ([]view.OutputSummary, int, error) {
	all := slices.Clone(b.outputs[stepID])
	for i := range all {
		all[i].Attempt = cmp.Or(all[i].Attempt, 2)
	}
	return all, 2, b.outputsErr
}

func (b *fakeBackend) OutputFiles(ctx context.Context, of OutputOf, dir string, q explain.WindowQuery) (files []view.OutputFile, all int, err error) {
	match := q.Matcher(ctx)
	for _, name := range slices.Sorted(maps.Keys(b.files)) {
		if path, is := strings.CutPrefix(name, of.Name+"/"); is {
			all++
			if strings.HasPrefix(path, dir) && (match == nil || match([]byte(path))) {
				files = append(files, view.OutputFile{Path: path, Size: int64(len(b.files[name]))})
			}
		}
	}
	return files, all, nil
}

// ReadRange implements textfile.Source.
func (b *fakeBackend) ReadRange(_ context.Context, f *model.StoredFile, offset, length int64) (io.ReadCloser, error) {
	r := strings.NewReader(b.files[f.Key])
	return io.NopCloser(io.NewSectionReader(r, offset, cmp.Or(length, r.Size()))), nil
}

func (b *fakeBackend) OutputText(ctx context.Context, of OutputOf, path string, q explain.WindowQuery) (*view.OutputText, error) {
	key := of.Name + "/" + path
	content, found := b.files[key]
	if !found {
		return nil, ErrNoFile
	}
	if b.filesErr != nil {
		return nil, b.filesErr
	}
	size := int64(len(content))
	w, err := textfile.New(b, textfile.Options{Unpack: 100}).Window(ctx, "", &model.StoredFile{Key: key, SHA256: key, Size: size}, q)
	if err != nil {
		return nil, err
	}
	return &view.OutputText{StepID: of.StepID, Attempt: of.Attempt, Output: of.Name, Path: path, Size: size, Window: *w}, nil
}

func (b *fakeBackend) Tests(q view.TestsQuery) (*view.TestsPage, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, page := range b.tests {
		if q.PipelineID != id && q.StepID == 0 {
			continue
		}
		out := *page
		out.Steps, out.Results, out.Total = nil, nil, view.TestCounts{}
		for _, st := range page.Steps {
			if q.StepID == 0 || st.StepID == q.StepID {
				out.Steps = append(out.Steps, st)
				out.Total.Total += st.Total
				out.Total.Passed += st.Passed
				out.Total.Failed += st.Failed
				out.Total.Flaky += st.Flaky
				out.Total.Skipped += st.Skipped
				out.Total.Disabled += st.Disabled
				out.Total.PassedUnlisted = out.Total.PassedUnlisted || st.PassedUnlisted
			}
		}
		if q.StepID != 0 && len(out.Steps) == 0 {
			continue
		}
		statuses := q.Statuses
		if len(statuses) == 0 {
			statuses = []model.TestStatus{model.TestFailed, model.TestFlaky}
		}
		for _, r := range page.Results {
			if (q.StepID == 0 || r.StepID == q.StepID) && slices.Contains(statuses, model.TestStatus(r.Status)) {
				out.Results = append(out.Results, r)
			}
		}
		if len(out.Results) > q.Limit {
			out.Results, out.More = out.Results[:q.Limit], true
		}
		return &out, nil
	}
	return nil, view.ErrNotFound
}

func (b *fakeBackend) Explain(ctx context.Context, stepID int64) (*explain.Result, error) {
	if b.explainIn > 0 {
		select {
		case <-ctx.Done():
			return nil, view.Errorf(view.Timeout, "the log could not be read in time")
		case <-time.After(b.explainIn):
		}
	}
	r, ok := b.causes[stepID]
	if !ok {
		if status, ok := b.statuses[stepID]; ok {
			return &explain.Result{StepID: stepID, StepStatus: status, Causes: []explain.Cause{}, LineCount: len(b.logs[stepID]), Whole: true}, nil
		}
		return nil, view.ErrNotFound
	}
	return r, nil
}

// Window reads a window as explain.Windows does, simply.
func (b *fakeBackend) Window(_ context.Context, stepID int64, q explain.WindowQuery) (*explain.Window, error) {
	lines, ok := b.logs[stepID]
	if !ok {
		return nil, view.ErrNotFound
	}
	w := &explain.Window{StepID: stepID, StepStatus: b.statuses[stepID], Lines: []explain.WindowLine{}, Untrusted: true}
	from := q.From
	switch {
	case q.To > 0:
		from = max(q.To-q.Lines+1, 1)
		q.Lines = q.To - from + 1
	case q.AroundCause:
		w.Around = b.causes[stepID].Causes[0].Line
		from = max(w.Around-(q.Lines-1)/2, 1)
	case q.AroundLine > 0:
		w.Around = q.AroundLine
		from = max(w.Around-(q.Lines-1)/2, 1)
	case from < 0:
		from = max(len(lines)+from+1, 1)
	}
	for _, l := range lines[min(from-1, len(lines)):] {
		if len(w.Lines) == q.Lines {
			w.NextFrom = l.N
			w.StoppedBy = explain.StoppedByLines
			break
		}
		match := q.Grep == "" && q.Regex == nil ||
			q.Grep != "" && strings.Contains(l.Text, q.Grep) || q.Regex != nil && q.Regex.MatchString(l.Text)
		if match {
			l.Match = q.Grep != "" || q.Regex != nil
			w.Lines = append(w.Lines, l)
		}
	}
	w.EOF = w.StoppedBy == ""
	return w, nil
}

func (b *fakeBackend) LogMeta(_ context.Context, stepID int64) (*explain.LogMeta, error) {
	lines, ok := b.logs[stepID]
	if !ok {
		return nil, view.ErrNotFound
	}
	return &explain.LogMeta{StepID: stepID, StepStatus: b.statuses[stepID], LineCount: len(lines), Gone: b.gone[stepID]}, nil
}

func (b *fakeBackend) Restart(_ context.Context, id int64, how RestartHow, _ time.Duration) (*view.PipelineSummary, bool, error) {
	key := fmt.Sprintf("%d/%t", id, how.FailedOnly)
	b.how = how
	if _, err := b.Pipeline(id); err != nil {
		return nil, false, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	replayed := true
	newID, ok := b.restarts[key]
	if !ok {
		replayed, b.nextID = false, b.nextID+1
		newID = b.nextID
		b.restarts[key] = newID
	}
	sum := &view.PipelineSummary{}
	sum.ID, sum.Number, sum.Status = newID, 1300+newID-48300, "pending"
	sum.URL = "https://ci.example/r/lagrunge/stratim/p/" + strconv.FormatInt(sum.Number, 10)
	return sum, replayed, nil
}

func (b *fakeBackend) RestartPlan(_ context.Context, id int64, how RestartHow) (*view.RestartPlan, error) {
	if _, err := b.Pipeline(id); err != nil {
		return nil, err
	}
	b.wishes = how.Run
	return b.plan, nil
}

func (b *fakeBackend) Cancel(_ context.Context, id int64, reason string, _ bool) (*view.PipelineSummary, error) {
	sum, err := b.Pipeline(id)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.canceled[id]; ok || sum.Status != "running" && sum.Status != "pending" && sum.Status != "blocked" {
		return nil, view.Errorf(view.Conflict, "the pipeline is %s: only a pending, running or blocked pipeline can be canceled", sum.Status)
	}
	b.canceled[id] = reason
	sum.Status = "killed"
	return sum, nil
}

func (b *fakeBackend) Repos(limit int) (*view.RepoList, error) {
	return &view.RepoList{Items: b.repos[:min(limit, len(b.repos))]}, nil
}

func (b *fakeBackend) Health() (*sli.Report, error) {
	if b.report == nil {
		return nil, view.Errorf(view.Unavailable, "the objectives are not tracked")
	}
	return b.report, nil
}

func (b *fakeBackend) CanRestart() bool { return b.canWrite }
