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

package testparse

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
)

// mtrLine is a result of the MariaDB test runner:
//
//	main.xa 'innodb'                         w3 [ fail ]  timeout after 900 seconds
//	columnstore/basic.mcol-5005              [ pass ]   6411
//
// the time if --timestamp, the test, its combinations, the worker if more
// than one runs, the result (after the run of --repeat, retry- on a retry)
// and what follows it: the milliseconds of a pass, the reason of a skip.
var mtrLine = regexp.MustCompile(`^\s*(?:\d{6}\s+\d{1,2}:\d{2}:\d{2}\s+(?:\+[\d.]+\s+)?)?` +
	`([\w$/-]+\.[\w$/.@+-]+)((?:\s+'[^']*')*)\s+(?:w\d+\s+)?` +
	`\[ (?:\d+ )?(?:retry-)?(pass|fail|exp-fail|skipped|disabled) \]\s*(.*)$`)

// mtrMessageWithin is how many lines after a failure its message is looked
// for: "mysqltest: At line 12: query 'x' failed".
const mtrMessageWithin = 40

type mtrTest struct {
	result Result
	// failed tells it failed once at least.
	failed bool
}

type mtr struct {
	tests map[string]*mtrTest
	order []*mtrTest
	// truncated tells a test not kept, MaxResults kept already
	truncated bool
	// failing is the test whose failure's message is looked for, until
	// failingUntil
	failing      *mtrTest
	failingUntil int
}

func newMTR() *mtr {
	return &mtr{tests: make(map[string]*mtrTest)}
}

var (
	resultMark = []byte(" ]")
	mysqltest  = []byte("mysqltest: ")
)

func (p *mtr) Line(n int, text []byte) {
	if !bytes.Contains(text, resultMark) {
		p.message(n, text)
		return
	}
	m := mtrLine.FindSubmatch(text)
	if m == nil {
		p.message(n, text)
		return
	}
	p.failing = nil
	name := string(m[1])
	if combos := strings.Fields(string(m[2])); len(combos) > 0 {
		name += " " + strings.Join(combos, " ")
	}
	t := p.tests[name]
	if t == nil {
		if len(p.order) == MaxResults {
			p.truncated = true
			return
		}
		t = &mtrTest{result: Result{Name: clip(name), Line: n}}
		p.tests[name] = t
		p.order = append(p.order, t)
	}
	rest := string(m[4])
	res := &t.result
	switch string(m[3]) {
	case "pass":
		res.Runs++
		res.DurationMS = millis(rest)
		if t.failed {
			res.Status = Flaky
		} else {
			res.Status = Passed
		}
	case "exp-fail":
		// an experimental test failed: told, not a failure
		res.Runs++
		if !t.failed && res.Status != Passed {
			res.Status = Skipped
			res.Line = n
			res.Message = clip("failed, experimental " + rest)
		}
	case "fail":
		res.Runs++
		res.Status = Failed
		if !t.failed {
			t.failed = true
			res.Line = n
			res.Message = clip(rest)
			if res.Message == "" {
				// told on a line after, by mysqltest
				p.failing, p.failingUntil = t, n+mtrMessageWithin
			}
		}
	case "skipped", "disabled":
		if res.Runs > 0 {
			// ran in another combination of the same name, or another run
			return
		}
		res.Status = Skipped
		if string(m[3]) == "disabled" {
			res.Status = Disabled
		}
		res.Message = clip(rest)
	}
}

// message looks for the message of the failure before the line.
func (p *mtr) message(n int, text []byte) {
	if p.failing == nil {
		return
	}
	if n > p.failingUntil {
		p.failing = nil
		return
	}
	if _, msg, ok := bytes.Cut(text, mysqltest); ok {
		p.failing.result.Message = clip(string(msg))
		p.failing = nil
	}
}

// millis is the milliseconds a pass is told with, 0 if none.
func millis(rest string) int64 {
	f, _, _ := strings.Cut(rest, " ")
	ms, err := strconv.ParseInt(f, 10, 64)
	if err != nil || ms < 0 {
		return 0
	}
	return ms
}

func (p *mtr) Report() *Report {
	if len(p.order) == 0 {
		return nil
	}
	rep := &Report{Framework: "mtr", Results: make([]Result, len(p.order)), Truncated: p.truncated}
	for i, t := range p.order {
		rep.Results[i] = t.result
	}
	return rep
}
