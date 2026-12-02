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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// A docs link is told only as a whole http(s) URL.
func TestDocsURL(t *testing.T) {
	long := "https://example.com/" + strings.Repeat("a", MaxDocsURL-len("https://example.com/"))
	tests := []struct{ in, want string }{
		{"https://woodpecker-ci.org/docs", "https://woodpecker-ci.org/docs"},
		{"http://x.test/a", "http://x.test/a"},
		{"HTTPS://X.test/a", "HTTPS://X.test/a"},
		{"  https://x.test/a  ", "https://x.test/a"},
		{"javascript:alert(1)", ""},
		{"JavaScript:alert(1)", ""},
		{"//evil.test/a", ""},
		{"/docs/usage", ""},
		{"docs/usage", ""},
		{"data:text/html,x", ""},
		{"https://x.test/a b", ""},
		{"https://x.test/a\nb", ""},
		{long, long},
		{long + "a", ""},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, docsURL(tt.in), "%q", tt.in)
	}
}

// Errors first, then warnings up to the cap; the totals tell what is not
// shown; blank texts are named by their type; texts and places are cut.
func TestPipelineErrorsCap(t *testing.T) {
	e := func(warning bool, msg string) *pipeline_errors.PipelineError {
		return &pipeline_errors.PipelineError{Type: pipeline_errors.PipelineErrorTypeLinter, Message: msg, IsWarning: warning}
	}
	var errs []*pipeline_errors.PipelineError
	for i := range 21 {
		errs = append(errs, e(false, strings.Repeat("e", i+1)))
	}
	errs = append(errs, e(true, "the warning"))
	out, total := pipelineErrors(errs)
	assert.Len(t, out, MaxPipelineErrors)
	assert.Equal(t, 21, total)
	for _, v := range out {
		assert.False(t, v.IsWarning, "the errors fill the cap first")
	}

	errs = nil
	for range 25 {
		errs = append(errs, e(true, "w"))
	}
	errs = append(errs, e(false, "the error"))
	out, total = pipelineErrors(errs)
	assert.Len(t, out, MaxPipelineErrors)
	assert.Equal(t, 1, total)
	assert.Equal(t, "the error", out[0].Message, "an error comes before every warning")
	assert.True(t, out[1].IsWarning)

	p := &model.Pipeline{Errors: append(errs, e(true, "x"))}
	v := newPipelineView(&model.Repo{FullName: "o/r"}, p, pipelineInputs{})
	assert.Equal(t, 26, v.Warnings, "the view counts all the warnings")
}

func TestPipelineErrorTexts(t *testing.T) {
	blank := &pipeline_errors.PipelineError{Type: pipeline_errors.PipelineErrorTypeGeneric, Message: " \n\t "}
	v := newPipelineView(&model.Repo{FullName: "o/r"}, &model.Pipeline{Errors: []*pipeline_errors.PipelineError{blank}}, pipelineInputs{})
	assert.Equal(t, "generic error", v.Error, "a blank error is still an error")
	out, total := pipelineErrors([]*pipeline_errors.PipelineError{blank, {Message: ""}})
	assert.Equal(t, 2, total)
	assert.Equal(t, "generic error", out[0].Message)
	assert.Equal(t, "error", out[1].Message)

	long := strings.Repeat("m", MaxErrorText+1)
	out, _ = pipelineErrors([]*pipeline_errors.PipelineError{{Type: "linter", Message: long}})
	assert.Equal(t, MaxErrorText, len([]rune(out[0].Message)))
	assert.True(t, strings.HasSuffix(out[0].Message, "…"))
	v = newPipelineView(&model.Repo{FullName: "o/r"}, &model.Pipeline{Errors: []*pipeline_errors.PipelineError{{Message: long}}}, pipelineInputs{})
	assert.Equal(t, MaxText, len([]rune(v.Error)))

	at := func(field string) *pipeline_errors.PipelineError {
		return &pipeline_errors.PipelineError{Type: "linter", Message: "m", Data: &pipeline_errors.LinterErrorData{File: "f.yaml", Field: field}}
	}
	out, _ = pipelineErrors([]*pipeline_errors.PipelineError{at(strings.Repeat("f", MaxText)), at(strings.Repeat("f", MaxText+1))})
	assert.Equal(t, strings.Repeat("f", MaxText), out[0].Field, "200 characters are kept whole")
	assert.Equal(t, MaxText, len([]rune(out[1].Field)), "201 are cut to 200")
	assert.True(t, strings.HasSuffix(out[1].Field, "…"))
}
