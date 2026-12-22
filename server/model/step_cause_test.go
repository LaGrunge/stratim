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

package model

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestNewStepCause(t *testing.T) {
	c := NewStepCause(&Step{ID: 2, PipelineID: 1}, "gtest", "gtest: A.B failed", 4, "high", []CauseLine{{N: 3, Text: "a\xff"}}, 5)
	assert.Equal(t, &StepCause{
		StepID: 2, PipelineID: 1, Kind: "gtest", Title: "gtest: A.B failed", Line: 4, Confidence: "high", Created: 5,
		Excerpt: []CauseLine{{N: 3, Text: "a�"}},
	}, c)
}

func TestStepCauseTitle(t *testing.T) {
	for title, want := range map[string]string{
		"a\x00b":            "ab",
		"a\x1b[31mred\x7f":  "a[31mred",
		"one\ttwo\r\nthree": "one two  three",
		"bad \xff utf-8":    "bad � utf-8",
		"é€😀":               "é€😀",
	} {
		assert.Equal(t, want, causeTitle(title), "%q", title)
	}

	long := causeTitle(strings.Repeat("😀", 200) + "\x00")
	assert.Equal(t, MaxStepCauseTitle, utf8.RuneCountInString(long))
	assert.Equal(t, strings.Repeat("😀", MaxStepCauseTitle), long)

	// controls are dropped before the title is cut
	assert.Equal(t, strings.Repeat("x", MaxStepCauseTitle), causeTitle(strings.Repeat("\x00", 50)+strings.Repeat("x", 300)))
}
