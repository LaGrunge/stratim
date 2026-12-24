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

package pipeline

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker/mocks"
)

func TestWriteConfig(t *testing.T) {
	files := []woodpecker.ConfigFile{{Name: ".woodpecker/build.yaml", Data: "steps: {}\n"}, {Name: ".woodpecker/lint.yaml", Data: "a: 1"}}
	for _, tt := range []struct {
		name, file       string
		config           woodpecker.PipelineConfig
		out, errOut, err string
	}{
		{"all", "", woodpecker.PipelineConfig{Files: files}, "# .woodpecker/build.yaml\nsteps: {}\n\n# .woodpecker/lint.yaml\na: 1\n", "", ""},
		{"one by its path", ".woodpecker/lint.yaml", woodpecker.PipelineConfig{Files: files, RestartOf: &woodpecker.ConfigCompared{Number: 4, Same: true}}, "a: 1", "", ""},
		{"one by its name", "build.yaml", woodpecker.PipelineConfig{Files: files}, "steps: {}\n", "", ""},
		{"none of the name", "x", woodpecker.PipelineConfig{Files: files}, "", "", "the config has no file x, but .woodpecker/build.yaml, .woodpecker/lint.yaml"},
		{"a restart with the same", "", woodpecker.PipelineConfig{Files: files[1:], RestartOf: &woodpecker.ConfigCompared{Number: 4, Same: true}}, "# .woodpecker/lint.yaml\na: 1\n", "The same as in #4\n", ""},
		{"a restart with another", "", woodpecker.PipelineConfig{Files: files[1:], RestartOf: &woodpecker.ConfigCompared{Number: 4, Changed: []string{"a", "b"}}}, "# .woodpecker/lint.yaml\na: 1\n", "Differs from #4: a, b\n", ""},
		{"none kept", "", woodpecker.PipelineConfig{Number: 7}, "", "", "no config is kept of pipeline 7"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			err := writeConfig(&out, &errOut, &tt.config, tt.file)
			if tt.err != "" {
				require.EqualError(t, err, tt.err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.out, out.String())
			assert.Equal(t, tt.errOut, errOut.String())
		})
	}
}

func TestPipelineArgs(t *testing.T) {
	for _, tt := range []struct {
		name string
		args []string
		err  string
	}{
		{"both", []string{"3", "12"}, ""},
		{"no repo", nil, "missing required argument repo-id / repo-full-name"},
		{"no pipeline", []string{"3"}, "invalid pipeline '': want its number"},
		{"no number", []string{"3", "last"}, "invalid pipeline 'last': want its number"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var repoID, number int64
			var err error
			cmd := &cli.Command{Name: "x", Action: func(_ context.Context, c *cli.Command) error {
				repoID, number, err = pipelineArgs(mocks.NewMockClient(t), c)
				return nil
			}}
			require.NoError(t, cmd.Run(t.Context(), append([]string{"x"}, tt.args...)))
			if tt.err != "" {
				require.EqualError(t, err, tt.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, [2]int64{3, 12}, [2]int64{repoID, number})
		})
	}
}
