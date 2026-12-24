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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/dummy"
	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/delivery"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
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

// noFolders is a backend that found that it cannot make folders.
type noFolders struct{ backend_types.Backend }

func (noFolders) Folders(context.Context) error { return errors.New("no overlays") }

func (noFolders) StartStepWith(context.Context, *backend_types.Step, string, []delivery.File, func()) error {
	return nil
}

// Only an agent that can give steps folders, and has where to keep them until
// all are there, is given a workflow with inputs.
func TestBringsInputs(t *testing.T) {
	disk := snapshot.NewDisk(t.TempDir(), 1<<20)
	assert.NoError(t, bringsInputs(t.Context(), dummy.New(), disk))
	assert.ErrorContains(t, bringsInputs(t.Context(), dummy.New(), snapshot.NoDisk(errors.New("none kept"))), "none kept")
	assert.ErrorContains(t, bringsInputs(t.Context(), struct{ backend_types.Backend }{dummy.New()}, disk), "its backend, dummy, cannot give")
	assert.ErrorContains(t, bringsInputs(t.Context(), noFolders{dummy.New()}, disk), "no overlays")
}

// One bad moment of the daemon does not decide it: it is tried until it is known, and the
// server is told each time.
func TestInputsTrial(t *testing.T) {
	unable := &delivery.UnableError{Why: "it has no overlays", Err: errors.New("mount /secret/path")}
	for name, c := range map[string]struct {
		tries []error
		told  []string
		able  bool
	}{
		"able":              {[]error{nil}, []string{""}, true},
		"never":             {[]error{unable}, []string{"it has no overlays"}, false},
		"after a while":     {[]error{errors.New("slow"), errors.New("slow"), nil}, []string{notKnownYet, notKnownYet, ""}, true},
		"never, a while on": {[]error{errors.New("slow"), unable}, []string{notKnownYet, "it has no overlays"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			var told []string
			able, tried := false, 0
			trial := inputsTrial{
				try:  func() error { tried++; return c.tries[tried-1] },
				able: func() { able = true },
				register: func(lacks map[string]string) error {
					assert.Equal(t, able, lacks == nil, "what it is able to is known before it registers")
					told = append(told, lacks[rpc.CapabilityInputs])
					return nil
				},
				pause: time.Millisecond,
			}
			again, err := trial.once()
			require.NoError(t, err)
			assert.Equal(t, len(c.tries) > 1, again)
			if again {
				trial.goOn(t.Context())
			}
			assert.Equal(t, c.told, told)
			assert.Equal(t, c.able, able)
		})
	}
}
