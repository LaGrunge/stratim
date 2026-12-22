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
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// flakeRuns are the runs of a workflow told as "number<parent started+seconds
// step:state ...": a letter names a step, + passed and - failed. The id of a
// step is 100 times that of its run, from 1, and its place, from 1.
func flakeRuns(t *testing.T, told ...string) []JudgedRun[byte] {
	t.Helper()
	runs := make([]JudgedRun[byte], 0, len(told))
	for i, text := range told {
		r := JudgedRun[byte]{ID: int64(i + 1)}
		head, steps, _ := strings.Cut(text, ":")
		_, err := fmt.Sscanf(head, "%d<%d %d+%d", &r.Number, &r.Parent, &r.Started, &r.TookS)
		assert.NoError(t, err, text)
		for j, s := range strings.Fields(steps) {
			r.Results = append(r.Results, JudgedResult[byte]{ID: r.ID*100 + int64(j+1), Of: s[0], Failed: s[1] == '-'})
		}
		runs = append(runs, r)
	}
	return runs
}

func TestJudgeFlakes(t *testing.T) {
	for name, tt := range map[string]struct {
		runs []string
		want []string // "step outcome run passed lost"
	}{
		"alone": {
			[]string{"1<0 10+5: a- b+"},
			[]string{"101 real 1 0 0"},
		},
		"passed after": {
			[]string{"1<0 10+5: a-", "2<0 20+5: a+"},
			[]string{"101 flake 1 201 0"},
		},
		"passed before": {
			[]string{"1<0 10+5: a+", "2<0 20+5: a-"},
			[]string{"201 flake 2 101 0"},
		},
		"the first pass after is told, not one before nor a later one": {
			[]string{"1<0 10+5: a+", "2<0 20+5: a-", "3<0 30+5: a-", "4<0 40+5: a+", "5<0 50+5: a+"},
			[]string{"201 flake 2 401 0", "301 flake 3 401 0"},
		},
		"the last pass before": {
			[]string{"1<0 10+5: a+", "2<0 20+5: a+", "3<0 30+5: a-"},
			[]string{"301 flake 3 201 0"},
		},
		"by the time they started, not as they are given": {
			[]string{"3<0 30+5: a+", "2<0 20+5: a+", "1<0 10+5: a-"},
			[]string{"301 flake 1 201 0"},
		},
		"another step passed": {
			[]string{"1<0 10+5: a- b+", "2<0 20+5: a- b+"},
			[]string{"101 real 1 0 0", "201 real 2 0 0"},
		},
		"a restart that chased a flake": {
			[]string{"1<0 10+5: a-", "2<1 20+7: a+"},
			[]string{"101 flake 1 201 7"},
		},
		"the time of a restart is told by every step that failed": {
			[]string{"1<0 10+5: a- b-", "2<1 20+7: a+ b+"},
			[]string{"101 flake 1 201 7", "102 flake 1 202 7"},
		},
		"another push of the same code is no restart": {
			[]string{"1<0 10+5: a-", "2<0 20+7: a+"},
			[]string{"101 flake 1 201 0"},
		},
		"a restart that fixed a flake and hit a real failure": {
			[]string{"1<0 10+5: a- b-", "2<1 20+7: a+ b-"},
			[]string{"101 flake 1 201 0", "102 real 1 0 0", "202 real 2 0 0"},
		},
		"of a run that did not fail": {
			[]string{"1<0 10+5: a+", "2<1 20+7: a+"},
			nil,
		},
		"a restart of a restart, each for the one before": {
			[]string{"1<0 10+5: a-", "2<1 20+7: a-", "3<2 30+9: a+"},
			[]string{"101 flake 1 301 7", "201 flake 2 301 9"},
		},
		"two restarts of one pipeline": {
			[]string{"1<0 10+5: a-", "2<1 20+7: a+", "3<1 30+9: a+"},
			[]string{"101 flake 1 201 16"},
		},
		"a restart of a run that is not one of these": {
			[]string{"1<0 10+5: a-", "3<2 30+9: a+"},
			[]string{"101 flake 1 201 0"},
		},
		"a restart of one chain chased nothing of another": {
			[]string{"1<0 10+5: a-", "2<0 20+5: a-", "3<1 30+9: a+"},
			[]string{"101 flake 1 301 9", "201 flake 2 301 0"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			for id, v := range JudgeFlakes(flakeRuns(t, tt.runs...)) {
				got = append(got, fmt.Sprintf("%d %s %d %d %d", id, v.Outcome, v.Run, v.Passed, v.LostS))
				assert.Equal(t, v.Passed/100, v.PassedRun)
			}
			assert.ElementsMatch(t, tt.want, got)
		})
	}
}

// The conditions are of the key of a run, and no name stands in for them.
func TestFlakeRunKey(t *testing.T) {
	matrix := map[string]string{"a": "1"}
	keys := []string{
		FlakeRunKey("w", nil, ""), FlakeRunKey("w", nil, "c"), FlakeRunKey("w", nil, "d"), FlakeRunKey("w c", nil, ""), FlakeRunKey("w", matrix, "c"),
		FlakeKeyHash("w", nil),
	}
	for i, k := range keys {
		assert.Len(t, k, 32)
		assert.NotContains(t, keys[:i], k)
	}
	assert.Equal(t, keys[4], FlakeRunKey("w", map[string]string{"a": "1"}, "c"))
}

// Names that could be read as others are not.
func TestFlakeKeyHash(t *testing.T) {
	keys := []string{
		FlakeKeyHash("w", nil), FlakeKeyHash("W", nil), FlakeKeyHash("w", nil, ""), FlakeKeyHash("w", nil, "s"),
		FlakeKeyHash("w", map[string]string{"a": "1"}), FlakeKeyHash("w", map[string]string{"a": "1", "b": "2"}),
		FlakeKeyHash("w", map[string]string{"a": `1" "b"="2`}), FlakeKeyHash("w", map[string]string{"a": "1"}, "s"),
		FlakeKeyHash(`w "a"="1"`, nil), FlakeKeyHash(`w" step "s`, nil),
	}
	for i, k := range keys {
		assert.Len(t, k, 32)
		assert.NotContains(t, keys[:i], k)
	}
	assert.Equal(t, FlakeKeyHash("w", nil), FlakeKeyHash("w", make(map[string]string)))
}

func TestCauseSignature(t *testing.T) {
	sign := func(title string) string { return (&StepCause{Kind: "k", Title: title}).Signature() }
	for name, same := range map[string][2]string{
		"numbers":   {"wait_test.go:88: want 3, got 4", "wait_test.go:91: want 3, got 17"},
		"times":     {"timed out after 1.5s at 12:03:44", "timed out after 300ms at 09:15:00"},
		"hashes":    {"lost 1f9c49b85a at 0x7ffd1", "lost 0a3214d9d1 at 0x00"},
		"uuids":     {"no job 0b0c3f0e-5a1d-4c1e-9f3a-1d2c3b4a5f60", "no job FFFFFFFF-5a1d-4c1e-9f3a-abcdefabcdef"},
		"dates":     {"at 2026-12-22T10:00:01.5Z: gone", "at 2025-01-02T23:59:59+02:00: gone"},
		"days":      {"[2026-12-22 10:00:01] gone", "[2025-01-02 03:04:05,123] gone"},
		"capitals":  {"lost 1F9C49B85A", "lost 0A3214D9D1"},
		"temporary": {"no file /tmp/a.b1/x", "no file /tmp/zz/y/z"},
	} {
		assert.Equal(t, sign(same[0]), sign(same[1]), name)
	}
	for name, other := range map[string][2]string{
		"tests by their names": {"FAIL mcs4049", "FAIL mcs4050"},
		"words of hex letters": {"defaced", "effaced"},
		"files":                {"a_test.go:1: x", "b_test.go:1: x"},
	} {
		assert.NotEqual(t, sign(other[0]), sign(other[1]), name)
	}
	assert.NotEqual(t, (&StepCause{Kind: "a", Title: "x"}).Signature(), (&StepCause{Kind: "b", Title: "x"}).Signature())
}
