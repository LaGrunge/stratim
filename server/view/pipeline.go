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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
)

const (
	// A view tells of at most maxFailed of the steps that failed; StepsFailed
	// counts them all.
	maxFailed = 5
	// The title of a pipeline and the error of a step are cut to maxText
	// characters.
	maxText = 200
)

// PipelineView is a pipeline as API v2 tells of it. Its repo and branch are
// cut as the events cut them, and its fields are named as theirs.
type PipelineView struct {
	ID     int64  `json:"id"`
	RepoID int64  `json:"repo_id"`
	Repo   string `json:"repo"`
	Number int64  `json:"number"`
	Event  string `json:"event"`
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit"`
	// PullRequest is the number of the pull request of a pull request
	// pipeline, as the forge numbers it.
	PullRequest string `json:"pull_request,omitempty"`
	// Title is the first line of the commit message or the pull request's
	// title, cut to 200 characters: text of whoever wrote it.
	Title    string `json:"title,omitempty"`
	Author   string `json:"author,omitempty"`
	Status   string `json:"status"`
	Created  int64  `json:"created"`
	Started  int64  `json:"started,omitempty"`
	Finished int64  `json:"finished,omitempty"`
	// Steps are the steps that are not skipped, StepsOK the ones that
	// succeeded and StepsFailed the ones that failed, their failure not
	// ignored.
	Steps       int `json:"steps"`
	StepsOK     int `json:"steps_ok"`
	StepsFailed int `json:"steps_failed"`
	// ETAS is how many seconds it will still take, if that is known.
	ETAS *int64 `json:"eta_s,omitempty"`
	// Failed are the steps that failed, their failure not ignored, the first
	// 5 of them, without their errors.
	Failed []StepView `json:"failed,omitempty"`
	// URL is the page of the pipeline on this server; CommitURL the page of
	// its commit on the forge, if the forge tells it; PullRequestURL the page of its
	// pull request on the forge.
	URL            string `json:"url"`
	CommitURL      string `json:"commit_url,omitempty"`
	PullRequestURL string `json:"pr_url,omitempty"`
}

// StepView is a step as API v2 tells of it, named as the events name it,
// its name and its workflow's cut as theirs.
type StepView struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	WorkflowID int64  `json:"workflow_id"`
	Workflow   string `json:"workflow"`
	Status     string `json:"status"`
	// ExitCode is set once a step that started ended.
	ExitCode *int `json:"exit_code,omitempty"`
	// Ignored marks a failed step whose failure does not fail its workflow.
	Ignored  bool  `json:"ignored,omitempty"`
	Started  int64 `json:"started,omitempty"`
	Finished int64 `json:"finished,omitempty"`
	// DurationS is how long it ran, once it ended.
	DurationS *int64 `json:"duration_s,omitempty"`
	// Error is why it could not run or ended, cut to 200 characters.
	Error string `json:"error,omitempty"`
}

// WorkflowView is a workflow of a PipelineSummary, with its steps.
type WorkflowView struct {
	ID       int64      `json:"id"`
	Name     string     `json:"name"`
	Status   string     `json:"status"`
	Started  int64      `json:"started,omitempty"`
	Finished int64      `json:"finished,omitempty"`
	Error    string     `json:"error,omitempty"`
	Steps    []StepView `json:"steps"`
}

// PipelineSummary is a pipeline with its workflows and their steps, as it
// was after the event EventID: the events after it, from /api/v2/events
// with that cursor, bring it up to date.
type PipelineSummary struct {
	PipelineView
	EventID   int64          `json:"event_id"`
	Workflows []WorkflowView `json:"workflows"`
}

// PipelinePage is a page of the pipelines of a repo, newest first, as they
// were after the event EventID. NextCursor asks for the next page; none
// when this is the last.
type PipelinePage struct {
	Items      []PipelineView `json:"items"`
	NextCursor string         `json:"next_cursor,omitempty"`
	EventID    int64          `json:"event_id"`
}

// links are the links of a pipeline: the server's own, and the forge's.
type links struct {
	host      string
	commitURL func(repo *model.Repo, sha string) string // nil when the forge tells none
}

// newPipelineView is the view of a pipeline with its workflows and their
// steps, which is not changed. Its ETA is from typical, unknown when 0.
func newPipelineView(repo *model.Repo, p *model.Pipeline, l links, typical time.Duration, now time.Time) PipelineView {
	total, ok, failed := summary.StepCounts(p)
	v := PipelineView{
		ID: p.ID, RepoID: repo.ID, Repo: events.CutName(repo.FullName), Number: p.Number,
		Event: string(p.Event), Branch: events.CutName(p.Branch), Commit: p.Commit, PullRequest: p.PullRequest,
		Title: cut(firstLine(titleOf(p)), maxText), Author: events.CutName(p.Author),
		Status: string(p.Status), Created: p.Created, Started: p.Started, Finished: p.Finished,
		Steps: total, StepsOK: ok, StepsFailed: failed,
		URL: fmt.Sprintf("%s/repos/%d/pipeline/%d", l.host, repo.ID, p.Number),
	}
	if left, known := summary.ETA(p, typical, now); known {
		seconds := int64((left + time.Second - 1) / time.Second)
		v.ETAS = &seconds
	}
	if l.commitURL != nil && p.Commit != "" {
		v.CommitURL = l.commitURL(repo, p.Commit)
	}
	if p.PullRequest != "" {
		// a forge links the pull request of a pull request pipeline
		v.PullRequestURL = p.ForgeURL
	}
	for _, w := range p.Workflows {
		for _, s := range w.Children {
			if len(v.Failed) < maxFailed && summary.StepFailed(s) {
				step := newStepView(w, s)
				step.Error = ""
				v.Failed = append(v.Failed, step)
			}
		}
	}
	return v
}

func newStepView(w *model.Workflow, s *model.Step) StepView {
	v := StepView{
		ID: s.ID, Name: events.CutName(s.Name), WorkflowID: w.ID, Workflow: events.CutName(w.Name), Status: string(s.State),
		Ignored: summary.Failed(s.State) && s.Failure == model.FailureIgnore,
		Started: s.Started, Finished: s.Finished, Error: cut(s.Error, maxText),
	}
	if s.State.IsDone() && s.Started > 0 {
		code := s.ExitCode
		v.ExitCode = &code
		if s.Finished >= s.Started {
			d := s.Finished - s.Started
			v.DurationS = &d
		}
	}
	return v
}

func newSummary(repo *model.Repo, p *model.Pipeline, l links, typical time.Duration, now time.Time, eventID int64) *PipelineSummary {
	sum := &PipelineSummary{
		PipelineView: newPipelineView(repo, p, l, typical, now),
		EventID:      eventID,
		Workflows:    make([]WorkflowView, 0, len(p.Workflows)),
	}
	for _, w := range p.Workflows {
		wv := WorkflowView{
			ID: w.ID, Name: w.Name, Status: string(w.State), Started: w.Started, Finished: w.Finished,
			Error: cut(w.Error, maxText), Steps: make([]StepView, 0, len(w.Children)),
		}
		for _, s := range w.Children {
			wv.Steps = append(wv.Steps, newStepView(w, s))
		}
		sum.Workflows = append(sum.Workflows, wv)
	}
	return sum
}

// ETag tells whether the summary changed: it does not change with the event
// the summary is after, nor with its ETA, which change without the pipeline.
func (s *PipelineSummary) ETag() string {
	c := *s
	c.EventID, c.ETAS = 0, nil
	return etagOf(c)
}

// ETag tells whether the page changed, as PipelineSummary.ETag.
func (p *PipelinePage) ETag() string {
	c := *p
	c.EventID = 0
	c.Items = make([]PipelineView, len(p.Items))
	for i, v := range p.Items {
		v.ETAS = nil
		c.Items[i] = v
	}
	return etagOf(c)
}

func etagOf(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	// weak: the same answer, compressed or not
	return `W/"` + hex.EncodeToString(sum[:16]) + `"`
}

// titleOf is the title of a pipeline: of its pull request, or the message
// of its commit.
func titleOf(p *model.Pipeline) string {
	if p.Title != "" {
		return p.Title
	}
	return p.Message
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(line)
}

// cut cuts s to at most n characters, ending with … when it did.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}
