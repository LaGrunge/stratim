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
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/textfile"
)

const (
	// DefaultOutputFiles are the files of an output given by default,
	// MaxOutputFiles the most.
	DefaultOutputFiles = 100
	MaxOutputFiles     = 1000

	outputExpired = "expired"

	// PendingRetryAfter is when to ask again for files that are being sent.
	PendingRetryAfter = 10 * time.Second
)

// OutputSummary is an output of a step.
type OutputSummary struct {
	StepID int64 `json:"step_id"`
	// PipelineNumber is that of the pipeline the step ran in, of a step that a restart
	// credits; left out of the steps the pipeline ran itself.
	PipelineNumber int64  `json:"pipeline_number,omitempty"`
	Attempt        int    `json:"attempt"`
	Name           string `json:"name"`
	// When is the outcome of the step its files are kept after: always, success
	// or failure; left out of one kept before the server told it.
	When string `json:"when,omitempty"`
	// State is pending, until the agent tells of it, kept, empty for one no
	// file was found of, skipped for one not kept of a step that ended so,
	// failed, or expired.
	State string `json:"state"`
	// Reason tells why it failed, or what was left out of it.
	Reason string `json:"reason,omitempty"`
	Count  int    `json:"file_count"`
	Size   int64  `json:"size"`
	// Path is that of its file, if it has one only.
	Path string `json:"path,omitempty"`
	// SHA256 is that of a line "<sha256> <size> <mode in octal> <path>" of
	// each file, by path: the same files have the same.
	SHA256  string `json:"sha256,omitempty"`
	Created string `json:"created_at"`
	Expires string `json:"expires_at,omitempty"`
} //	@name	OutputSummary

// OutputsPage are outputs of steps, of a pipeline those of the steps it credits first.
type OutputsPage struct {
	Outputs []OutputSummary `json:"outputs"`
	// TakenOver are the workflows a restart of the failed ones took over that
	// have files kept, in the pipelines they ran in. Of a pipeline only.
	TakenOver []TakenOverFiles `json:"taken_over,omitempty"`
} //	@name	OutputsPage

// TakenOverFiles are the files kept of a workflow in the pipeline it ran in,
// counted.
type TakenOverFiles struct {
	Workflow string `json:"workflow"`
	// WorkflowID is its id in that pipeline.
	WorkflowID     int64 `json:"workflow_id"`
	PipelineNumber int64 `json:"pipeline_number"`
	Count          int   `json:"file_count"`
	Size           int64 `json:"size"`
} //	@name	TakenOverFiles

// OutputFile is a file of an output.
type OutputFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	// Mode has its permission bits, in octal.
	Mode string `json:"mode"`
} //	@name	OutputFile

// OutputPage is an output with files of it, by path.
type OutputPage struct {
	OutputSummary
	Files []OutputFile `json:"files"`
	// Next is the cursor of the next page; none on the last one.
	Next string `json:"next,omitempty"`
} //	@name	OutputPage

// OutputText is a window of a text file of an output.
type OutputText struct {
	StepID  int64  `json:"step_id"`
	Attempt int    `json:"attempt"`
	Output  string `json:"output"`
	Path    string `json:"path"`
	// Size is that of the file, as it is kept.
	Size int64 `json:"size"`
	textfile.Window
} //	@name	OutputText

// OutputOf tells of an output at now.
func OutputOf(o *model.StepOutput, now time.Time) OutputSummary {
	s := OutputSummary{
		StepID: o.StepID, Attempt: o.Attempt, Name: o.Name, When: o.When, State: string(o.State), Reason: o.Reason,
		Count: o.Files, Size: o.Size, Path: o.Path, SHA256: o.Digest, Created: TimeAt(o.Created),
	}
	if o.State == model.OutputKept {
		s.Expires = TimeAt(o.Expires)
		if o.Expires <= now.Unix() {
			s.State = outputExpired
		}
	}
	return s
}

// Address is that of its file in the API, if it has one only, else its own;
// under the root of the server.
func (s OutputSummary) Address() string {
	address := fmt.Sprintf("/api/v2/steps/%d/outputs/%s", s.StepID, url.PathEscape(s.Name))
	if s.Path == "" {
		return address
	}
	parts := strings.Split(s.Path, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return address + "/files/" + strings.Join(parts, "/")
}

// Readable is nil if the files of the output are kept, else what to answer
// who asks for them.
func (s OutputSummary) Readable() error {
	switch s.State {
	case string(model.OutputKept):
		return nil
	case outputExpired:
		return Errorf(NotFound, "the output expired at %s", s.Expires)
	case string(model.OutputFailed):
		return Errorf(NotFound, "the output is not kept: %s", s.Reason)
	case string(model.OutputPending):
		return &Error{Kind: NotFound, Msg: "the files of the output are not all sent yet", RetryAfter: PendingRetryAfter}
	default:
		return Errorf(NotFound, "the output has no files: it is %s", s.State)
	}
}

// OutputPageOf is a page of the output of at most limit files, the files read
// one more.
func OutputPageOf(s OutputSummary, files []*model.StoredFile, limit int) *OutputPage {
	page := &OutputPage{OutputSummary: s, Files: []OutputFile{}}
	if len(files) > limit {
		files = files[:limit]
		page.Next = strconv.FormatInt(files[limit-1].ID, 10)
	}
	for _, f := range files {
		page.Files = append(page.Files, OutputFile{Path: f.Path, Size: f.Size, SHA256: f.SHA256, Mode: fmt.Sprintf("%04o", f.Mode)})
	}
	return page
}
