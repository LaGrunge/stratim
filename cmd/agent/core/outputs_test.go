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

package core

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/dummy"
	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
)

// TestOutputsDisk: an agent starts without a directory for outputs, unless it is
// told which one it has.
func TestOutputsDisk(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone")
	for name, tt := range map[string]struct {
		env     map[string]string
		engine  backend_types.Backend
		refused string
		fatal   string
	}{
		"the default":          {nil, dummy.New(), "", ""},
		"no temporary one":     {map[string]string{"TMPDIR": gone}, dummy.New(), "the agent has no directory for them", ""},
		"none named":           {map[string]string{"TMPDIR": gone, "STRATIM_OUTPUTS_DIR": ""}, dummy.New(), "the agent has no directory for them", ""},
		"named and gone":       {map[string]string{"STRATIM_OUTPUTS_DIR": gone}, dummy.New(), "", "cannot write to STRATIM_OUTPUTS_DIR"},
		"named, no files read": {map[string]string{"STRATIM_OUTPUTS_DIR": gone}, struct{ backend_types.Backend }{dummy.New()}, "", ""},
		"none kept":            {map[string]string{"STRATIM_OUTPUTS_DIR": gone, "STRATIM_OUTPUTS_MAX_DISK_MIB": "0"}, dummy.New(), "this agent keeps no files", ""},
		"too much":             {map[string]string{"STRATIM_OUTPUTS_MAX_DISK_MIB": "9999999"}, dummy.New(), "", "must be between 0 and"},
	} {
		t.Run(name, func(t *testing.T) {
			for key, value := range tt.env {
				t.Setenv(key, value)
			}
			var own []cli.Flag // a flag keeps what it was set to
			for _, f := range flags {
				switch f := f.(type) {
				case *cli.StringFlag:
					if f.Name == "outputs-dir" {
						own = append(own, &cli.StringFlag{Name: f.Name, Sources: f.Sources, Value: f.Value})
					}
				case *cli.IntFlag:
					if f.Name == "outputs-max-disk-mib" {
						own = append(own, &cli.IntFlag{Name: f.Name, Sources: f.Sources, Value: f.Value})
					}
				}
			}
			require.Len(t, own, 2)
			app := &cli.Command{Flags: own, Action: func(_ context.Context, c *cli.Command) error {
				disk, err := newOutputsDisk(c, tt.engine)
				if tt.fatal != "" {
					assert.ErrorContains(t, err, tt.fatal)
					return nil
				}
				require.NoError(t, err)
				if tt.refused != "" {
					_, err = snapshot.Copy(t.Context(), snapshot.Request{Disk: disk}, nil) //nolint:contextcheck // that of the test
					assert.ErrorContains(t, err, tt.refused)
				}
				return nil
			}}
			require.NoError(t, app.Run(t.Context(), []string{"agent"}))
		})
	}
}

// Only an agent that can put files in workspaces, and has where to keep them until
// all are there, is given a workflow with inputs.
func TestBringsInputs(t *testing.T) {
	disk := snapshot.NewDisk(t.TempDir(), 1<<20)
	assert.True(t, bringsInputs(dummy.New(), disk))
	assert.False(t, bringsInputs(dummy.New(), snapshot.NoDisk(errors.New("none kept"))))
	assert.False(t, bringsInputs(struct{ backend_types.Backend }{dummy.New()}, disk))
}
