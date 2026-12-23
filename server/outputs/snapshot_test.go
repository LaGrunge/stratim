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

//go:build test

package outputs

import (
	"context"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types" //nolint:depguard // what an agent has
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// TestCheckTakesSnapshots: what an agent takes within the limits, the server
// takes, and a file it would not take the agent leaves out.
func TestCheckTakesSnapshots(t *testing.T) {
	const most = 100
	files := map[string]string{
		"build/a.deb": strings.Repeat("a", 60), "build/b.log": strings.Repeat("b", 40), "logs/same": strings.Repeat("b", 40),
		"build/new\nline": "1", `build/back\slash`: "1", "build/bad\xff": "1", "build/a b": "", "build/" + strings.Repeat("n", MaxPath): "1",
	}
	outputs := []*backend_types.Output{
		{Name: "all", Paths: []string{"build"}}, {Name: "debs", Paths: []string{"build/*.deb"}}, {Name: "logs", Paths: []string{"logs"}},
	}
	taken, err := snapshot.Copy(t.Context(), snapshot.Request{
		Outputs: outputs, Disk: snapshot.NewDisk(t.TempDir(), 1<<20),
		Limits: snapshot.Limits{StepBytes: most, FileBytes: most, Files: 10, PathBytes: MaxPath, PathsBytes: MaxPaths, Time: time.Minute},
	}, func(_ context.Context, root snapshot.Root, visit snapshot.Visit) error {
		for path, content := range files {
			if !strings.HasPrefix(path, root.Path+"/") {
				continue
			}
			if _, err := visit(snapshot.Entry{Path: path, Mode: 0o644, Size: int64(len(content)), Content: strings.NewReader(content)}); err != nil {
				return err
			}
		}
		return nil
	})
	require.NoError(t, err)
	defer taken.Close()
	read, err := taken.Read(t.Context())
	require.NoError(t, err)

	var results []*model.OutputResult
	var declared []*model.StepOutput
	for _, r := range read {
		require.Empty(t, r.Failed)
		result := &model.OutputResult{Name: r.Output.Name, State: model.OutputKept}
		for _, f := range r.Files {
			result.Files = append(result.Files, model.OutputFile{Path: f.Path, Size: f.Size, SHA256: hex.EncodeToString(f.SHA256)})
		}
		results = append(results, result)
		declared = append(declared, &model.StepOutput{Name: r.Output.Name})
	}
	assert.Len(t, results[0].Files, 3)
	assert.Equal(t, 4, read[0].Others)
	s := &Service{opts: Options{MaxStep: most, MaxFile: most, MaxFiles: 10}}
	assert.NoError(t, s.check(results, declared))
	s.opts.MaxStep--
	assert.ErrorIs(t, s.check(results, declared), ErrInvalid)
}
