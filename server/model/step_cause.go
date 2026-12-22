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
	"regexp"
	"strings"
	"unicode/utf8"
)

// StepCause is the first cause found of a step that failed, as the
// explaining in the background found it: kept for the views of a pipeline,
// which show it without reading the log. A step explained again has its
// cause replaced; one never explained has none. NewStepCause makes one fit
// to keep. It is kept as the rules of the time found it: a later rule
// changes the causes of the steps that fail after it, and the cause an
// explain reads anew.
type StepCause struct {
	StepID     int64 `xorm:"pk 'step_id'"`
	PipelineID int64 `xorm:"INDEX 'pipeline_id'"`
	// Kind names what found it: gtest, oom, compile, exit, ...
	Kind string `xorm:"VARCHAR(50) 'kind'"`
	// Title is one line about it, at most MaxStepCauseTitle characters,
	// without control characters: text of the log.
	Title string `xorm:"VARCHAR(255) 'title'"`
	// Line is the number of the log line it is at, 0 if at none.
	Line int `xorm:"'line'"`
	// Confidence is high, medium or low.
	Confidence string `xorm:"VARCHAR(20) 'confidence'"`
	// Created is when it was found, unix seconds.
	Created int64 `xorm:"'created'"`
	// Excerpt are the lines of the log that show it, as the explaining cut
	// them; none of a cause found before they were kept. They are read only
	// by who asks for them.
	Excerpt []CauseLine `xorm:"json TEXT 'excerpt'"`
}

// CauseLine is a line of the log: its number, from 1, and its text.
type CauseLine struct {
	N    int    `json:"n"`
	Text string `json:"text"`
}

// MaxStepCauseTitle is the most characters the title of a cause has.
const MaxStepCauseTitle = 160

// TableName return database table name for xorm.
func (StepCause) TableName() string {
	return "step_causes"
}

// NewStepCause is the cause of the step found at (unix seconds), as it is
// kept: its title one line of valid UTF-8 without control characters, which
// not every database takes, cut to MaxStepCauseTitle characters, and its
// excerpt valid UTF-8 too.
func NewStepCause(step *Step, kind, title string, line int, confidence string, excerpt []CauseLine, at int64) *StepCause {
	var lines []CauseLine
	for _, l := range excerpt {
		lines = append(lines, CauseLine{N: l.N, Text: strings.ToValidUTF8(l.Text, string(utf8.RuneError))})
	}
	return &StepCause{
		StepID: step.ID, PipelineID: step.PipelineID, Kind: kind, Title: causeTitle(title), Line: line,
		Confidence: confidence, Created: at, Excerpt: lines,
	}
}

// causeTitle is the title as a cause keeps it.
func causeTitle(title string) string {
	title = strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case r < ' ' || r == '\x7f': // C0 controls, NUL among them, and DEL
			return -1
		}
		return r
	}, strings.ToValidUTF8(title, string(utf8.RuneError)))
	if utf8.RuneCountInString(title) > MaxStepCauseTitle {
		title = string([]rune(title)[:MaxStepCauseTitle])
	}
	return title
}

var (
	signatureTemp   = regexp.MustCompile(`(?:/private)?(?:/var)?/tmp/[^\s:'")\]]+`)
	signatureUUID   = regexp.MustCompile(`\b[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}\b`)
	signatureTime   = regexp.MustCompile(`\b\d{4}-\d\d-\d\d(?:[T ]\d\d:\d\d(?::\d\d(?:[.,]\d+)?)?(?:Z|[+-]\d\d:?\d\d)?)?\b`)
	signatureHex    = regexp.MustCompile(`\b(?:0x[0-9a-fA-F]+|[0-9a-f]{7,64}|[0-9A-F]{7,64})\b`)
	signatureNumber = regexp.MustCompile(`\b\d+(?:[.,:]\d+)*(?:ns|us|µs|ms|s|m|h|%|B|kB|KB|MB|GB|KiB|MiB|GiB)?\b`)
)

// Signature is what causes that differ only in numbers, hashes, times and
// temporary paths have in common. A number that is part of a name stays: it
// may tell one test from another.
func (c *StepCause) Signature() string {
	title := signatureTemp.ReplaceAllString(c.Title, "/tmp/#")
	title = signatureUUID.ReplaceAllString(title, "#")
	title = signatureTime.ReplaceAllString(title, "#")
	title = signatureHex.ReplaceAllStringFunc(title, func(s string) string {
		if strings.ContainsAny(s, "0123456789") {
			return "#"
		}
		return s // a word
	})
	return c.Kind + ": " + signatureNumber.ReplaceAllString(title, "#")
}
