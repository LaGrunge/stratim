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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/shared/ansi"
)

// readLog reads a log as the server does: without its colors.
func readLog(log string) []*Report {
	r := NewReader()
	for i, line := range strings.Split(strings.TrimSuffix(log, "\n"), "\n") {
		r.Line(i+1, ansi.StripLine(nil, []byte(line)))
	}
	return r.Reports()
}

// The logs of testdata/cpp are of real runs of ctest and of a program of
// GoogleTest; the reports of each are in the file of its name that ends on
// .want.
func TestCppLogs(t *testing.T) {
	logs, err := filepath.Glob(filepath.Join("testdata", "cpp", "*.log"))
	require.NoError(t, err)
	require.NotEmpty(t, logs)
	for _, log := range logs {
		t.Run(filepath.Base(log), func(t *testing.T) {
			data, err := os.ReadFile(log)
			require.NoError(t, err)
			var got strings.Builder
			for _, rep := range readLog(string(data)) {
				got.WriteString("== " + rep.Framework + ", " + told(rep))
			}
			want := strings.TrimSuffix(log, ".log") + ".want"
			if *update {
				require.NoError(t, os.WriteFile(want, []byte(got.String()), 0o600))
			}
			expected, err := os.ReadFile(want)
			require.NoError(t, err)
			assert.Equal(t, string(expected), got.String())
		})
	}
}
