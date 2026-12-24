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
	"testing"

	"github.com/stretchr/testify/require"
)

// Whatever a log has, it is read, and what is kept is within the limits.
func FuzzGoLines(f *testing.F) {
	logs, err := filepath.Glob(filepath.Join("testdata", "gotest", "*.log"))
	require.NoError(f, err)
	for _, log := range logs {
		data, err := os.ReadFile(log)
		require.NoError(f, err)
		f.Add(string(data))
	}
	f.Add("FAIL\t\r 0s")
	fuzzLimits(f)
}

func FuzzCppLines(f *testing.F) {
	logs, err := filepath.Glob(filepath.Join("testdata", "cpp", "*.log"))
	require.NoError(f, err)
	for _, log := range logs {
		data, err := os.ReadFile(log)
		require.NoError(f, err)
		f.Add(string(data))
	}
	f.Add("Test project \n  Start 1: \xff\n1/1 Test #1: \xff ....***Failed")
	fuzzLimits(f)
}

func fuzzLimits(f *testing.F) {
	f.Fuzz(func(t *testing.T, log string) {
		for _, rep := range read(log) {
			for _, r := range rep.Results {
				if len(r.Name) > MaxName || len(r.Message) > MaxMessage || r.Name == "" || r.Status == "" {
					t.Errorf("not within the limits: %+v", r)
				}
			}
		}
	})
}
