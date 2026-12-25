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

package loggroup

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

var update = flag.Bool("update", false, "write the groups of the logs that the web UI is tested with")

// fixtures are logs as the script of a step prints them, each line after its time and a tab.
const fixtures = "../../web-next/fixtures/logs"

// TestFixtures keeps the groups that the pages are tested with those that the server tells.
func TestFixtures(t *testing.T) {
	ended := func(state model.StatusValue, after *model.StepAfter) *model.Step {
		return &model.Step{State: state, Started: 1000, Finished: 1000 + 2436, After: after}
	}
	got := make(map[string]Table)
	for _, tt := range []struct {
		name, file string
		lines      int // the first ones, 0 of all
		step       *model.Step
	}{
		{"passed", "passed", 0, ended(model.StatusSuccess, nil)},
		{"failed", "failed", 0, ended(model.StatusFailure, nil)},
		{"single", "single", 0, ended(model.StatusSuccess, nil)},
		{"running", "passed", 300, &model.Step{State: model.StatusRunning, Started: 1000}},
		{"running-on", "passed", 480, &model.Step{State: model.StatusRunning, Started: 1000}},
		{"nested", "nested", 0, ended(model.StatusFailure, &model.StepAfter{
			CommandsState: model.StatusFailure, State: model.StatusSuccess, Started: 1000 + 2415, Finished: 1000 + 2436, LogFrom: 144,
		})},
	} {
		s := NewScanner(tt.step)
		lines := linesOf(t, tt.file)
		if tt.lines > 0 {
			lines = lines[:tt.lines]
		}
		for _, l := range lines {
			s.Add(l)
		}
		got[tt.name] = s.Table().Of(tt.step, len(lines))
	}
	data, err := json.MarshalIndent(got, "", "  ")
	require.NoError(t, err)
	data = append(data, '\n')
	path := filepath.Join(fixtures, "groups.json")
	if *update {
		require.NoError(t, os.WriteFile(path, data, 0o644))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(want), string(data), "go test -tags test ./server/loggroup -update")
}

func linesOf(t *testing.T, name string) []*model.LogEntry {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fixtures, name+".log"))
	require.NoError(t, err)
	var entries []*model.LogEntry
	for line := range bytes.Lines(data) {
		at, text, found := bytes.Cut(bytes.TrimSuffix(line, []byte("\n")), []byte("\t"))
		require.True(t, found)
		var time int64
		_, err := fmt.Sscan(string(at), &time)
		require.NoError(t, err)
		entries = append(entries, &model.LogEntry{Line: len(entries), Time: time, Data: text})
	}
	return entries
}
