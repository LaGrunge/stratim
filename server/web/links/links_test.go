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

package links

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPipelineURL(t *testing.T) {
	for _, tt := range []struct {
		name, host, owner, repo string
		pid                     int
		want                    string
	}{
		{"without workflow", "https://ci.example.com", "octo", "hello", 0, "https://ci.example.com/next/r/octo/hello/p/42"},
		{"with workflow", "https://ci.example.com", "octo", "hello", 3, "https://ci.example.com/next/r/octo/hello/p/42?workflow=3"},
		{"escaped", "https://ci.example.com", "octo cat", "hello/world?", 3, "https://ci.example.com/next/r/octo%20cat/hello%2Fworld%3F/p/42?workflow=3"},
		{"under a root path", "https://example.com/ci", "octo", "hello", 0, "https://example.com/ci/next/r/octo/hello/p/42"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, PipelineURL(tt.host, tt.owner, tt.repo, 42, tt.pid))
		})
	}
}

func TestOldPipelineURL(t *testing.T) {
	assert.Equal(t, "https://ci.example.com/repos/5/pipeline/42", OldPipelineURL("https://ci.example.com", 5, 42, 0))
	assert.Equal(t, "https://example.com/ci/repos/5/pipeline/42/3", OldPipelineURL("https://example.com/ci", 5, 42, 3))
}

func TestStatusPipelineURL(t *testing.T) {
	t.Cleanup(func() { SetNextServed(true) })

	assert.True(t, NextServed(), "the new UI is taken to be served until told otherwise")
	assert.Equal(t, "https://ci.example.com/next/r/octo/hello/p/42?workflow=3",
		StatusPipelineURL("https://ci.example.com", 5, "octo", "hello", 42, 3))

	SetNextServed(false)
	assert.Equal(t, "https://ci.example.com/repos/5/pipeline/42/3",
		StatusPipelineURL("https://ci.example.com", 5, "octo", "hello", 42, 3))
	assert.Equal(t, "https://ci.example.com/repos/5/pipeline/42",
		StatusPipelineURL("https://ci.example.com", 5, "octo", "hello", 42, 0))

	SetNextServed(true)
	assert.Equal(t, "https://ci.example.com/next/r/octo/hello/p/42",
		StatusPipelineURL("https://ci.example.com", 5, "octo", "hello", 42, 0))
}

// TestPipelineURLMatchesTheRoute checks the link leads to a route web-next
// has: the pipeline page, which reads the workflow search param.
func TestPipelineURLMatchesTheRoute(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	webNext := filepath.Join(filepath.Dir(file), "..", "..", "..", "web-next", "src")

	// the route r.$owner.$repo.p.$number is /r/$owner/$repo/p/$number
	route, err := os.ReadFile(filepath.Join(webNext, "routes", "r.$owner.$repo.p.$number.tsx"))
	require.NoError(t, err, "the pipeline page of web-next")
	assert.Contains(t, string(route), "createFileRoute('/r/$owner/$repo/p/$number')")
	assert.True(t, strings.HasPrefix(PipelineURL("", "$owner", "$repo", 1, 0), NextPath+"/r/$owner/$repo/p/"))
	assert.Contains(t, string(route), "validatePipelineSearch")

	search, err := os.ReadFile(filepath.Join(webNext, "lib", "model", "pipelineSearch.ts"))
	require.NoError(t, err, "the search params of the pipeline page")
	assert.Contains(t, string(search), "workflow?: number")
	assert.Contains(t, string(search), "workflow: posInt(s.workflow)")
}
