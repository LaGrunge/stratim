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

package pulls

import (
	"bufio"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// The files of testdata are the answers of another implementation of the
// same rules to made up pull requests.

// readLines calls fn with the lines of a file but for the comments.
func readLines(t *testing.T, name string, fn func(string)) {
	t.Helper()
	file, err := os.Open(name)
	require.NoError(t, err)
	defer file.Close()
	lines := bufio.NewScanner(file)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		if !strings.HasPrefix(lines.Text(), "#") {
			fn(lines.Text())
		}
	}
	require.NoError(t, lines.Err())
}

// fromRow reads a row of verdicts.tsv: the facts, the status of the
// pipeline, and the verdict. Times are how many seconds ago.
func fromRow(line string) (f Facts, status model.StatusValue, v Verdict) {
	c := strings.Split(line, "\t")
	is := func(i int) bool { return c[i] == "1" }
	text := func(s string) string { return strings.TrimPrefix(s, "-") }
	ago := func(s string) int64 {
		if s == "-" {
			return 0
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return -1
		}
		return now - n
	}
	list := func(i int) []string {
		if c[i] == "-" {
			return nil
		}
		return strings.Split(c[i], ";")
	}

	status = model.StatusValue(text(c[2]))
	f = Facts{
		Author: "author", Draft: is(0), DNM: is(1), CI: CIOf(status), Stale: is(3), MainRed: is(4), MainOwner: "merger",
		HeadFinished: ago(c[5]), BaseGone: is(6), Mergeable: Mergeable(c[7]), MergeState: text(c[8]),
		ReviewKnown: is(9), Updated: ago(c[10]),
	}
	f.LastPush, f.LastAuthor, f.LastFeedback, f.ReadySince = ago(c[11]), ago(c[12]), ago(c[13]), ago(c[14])
	f.OpenThreads, _ = strconv.Atoi(c[15])
	f.FirstOpenThreadAt = ago(c[16])
	for _, r := range list(17) {
		p := strings.Split(r, ":")
		f.Reviewers = append(f.Reviewers, Reviewer{
			Login: p[0], Requested: p[1] == "1", RequestedAt: ago(p[2]),
			State: ReviewState(text(p[3])), ReviewedAt: ago(p[4]), StateAt: ago(p[5]),
		})
	}

	v = Verdict{Group: Group(c[18]), Since: ago(c[20]), Orphan: text(c[21])}
	for _, task := range list(19) {
		p := strings.Split(task, ":")
		v.Tasks = append(v.Tasks, Task{Login: p[0], Kind: TaskKind(p[1]), Since: ago(p[2])})
	}
	for _, tag := range list(22) {
		v.Also = append(v.Also, Tag(tag))
	}
	return f, status, v
}

func TestVerdictsAsRecorded(t *testing.T) {
	t.Parallel()
	groups := make(map[Group]int)
	killed := 0
	readLines(t, "testdata/verdicts.tsv", func(line string) {
		f, status, want := fromRow(line)
		got := classifyAt(f, now)
		if status == model.StatusKilled {
			// red there, no verdict here
			killed++
			assert.Contains(t, []Group{GroupMainRed, GroupDraftRed, GroupReadyRed}, want.Group, line)
			assert.Contains(t, []Group{GroupNoCI, GroupDraftNoCI, GroupDormant}, got.Group, line)
			return
		}
		groups[want.Group]++
		got.Role, got.Movers, got.FlipAt = "", nil, 0
		assert.Equal(t, want, got, line)
	})
	assert.Len(t, groups, len(allGroups))
	assert.NotZero(t, killed)
}

func TestActivitiesAsRecorded(t *testing.T) {
	t.Parallel()
	read := 0
	readLines(t, "testdata/activities.jsonl", func(line string) {
		var row struct {
			Review   Review
			Activity Activity
			Approved bool
			Learned  []string
		}
		require.NoError(t, json.Unmarshal([]byte(line), &row))
		read++
		got, learned := Fold(row.Review)
		assert.Equal(t, row.Approved, (&Facts{Activity: got}).approved(), line)
		assert.ElementsMatch(t, row.Learned, learned, line)
		if len(row.Activity.Reviewers) == 0 {
			row.Activity.Reviewers = nil // not empty
		}
		assert.Equal(t, row.Activity, got, line)
	})
	assert.NotZero(t, read)
}
