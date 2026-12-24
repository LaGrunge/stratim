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

package types

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReadVolume(t *testing.T) {
	t.Parallel()
	for volume, want := range map[string]struct {
		source   string
		kind     VolumeKind
		readOnly bool
	}{
		"/cache":                      {"/cache", VolumeOfStep, false},
		"build:/build":                {"build", VolumeNamed, false},
		"build-1.2_x:/build:ro":       {"build-1.2_x", VolumeNamed, true},
		"build:/build:z,ro":           {"build", VolumeNamed, true},
		"build:/build:rw":             {"build", VolumeNamed, false},
		"/var/run/docker.sock:/s":     {"/var/run/docker.sock", VolumeOnMachine, false},
		"/srv/../data/:/data:ro":      {"/data", VolumeOnMachine, true},
		"./here:/data":                {"here", VolumeOnMachine, false},
		"~/here:/data":                {"~/here", VolumeOnMachine, false},
		":/data":                      {".", VolumeOnMachine, false},
		`C:\data:C:\data`:             {`C:\data:C:\data`, VolumeOnMachine, false},
		"$VOLUME:/data":               {"$VOLUME", VolumeOnMachine, false},
		"//var/run/docker.sock:/sock": {"/var/run/docker.sock", VolumeOnMachine, false},
	} {
		source, kind, readOnly := ReadVolume(volume)
		assert.Equal(t, want.source, source, volume)
		assert.Equal(t, want.kind, kind, volume)
		assert.Equal(t, want.readOnly, readOnly, volume)
	}
}

func TestMachineNetwork(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"", "none", "bridge", "default"} {
		assert.False(t, MachineNetwork(mode), mode)
	}
	for _, mode := range []string{"host", "container:db", "shared"} {
		assert.True(t, MachineNetwork(mode), mode)
	}
}

func TestUsesOutside(t *testing.T) {
	t.Parallel()
	all := Uses{
		Volumes: []string{"/anonymous", "ro:/r:ro", "/s:/s", "m1:/a", "/t:/t:ro", "m2:/b"},
		Network: "host", Privileged: true, Devices: []string{"/dev/kvm"}, Beside: []string{"db", "serve"},
	}
	for _, want := range []struct {
		Outside
		without func()
	}{
		{Outside{OutsideMachine, []string{"/s", "/t"}}, func() { all.Volumes = []string{"/anonymous", "ro:/r:ro", "m1:/a", "m2:/b"} }},
		{Outside{OutsideNetwork, []string{"host"}}, func() { all.Network = "bridge" }},
		{Outside{OutsideBeside, []string{"db", "serve"}}, func() { all.Beside = nil }},
		{Outside{OutsideVolume, []string{"m1", "m2"}}, func() { all.Volumes = all.Volumes[:2] }},
		{Outside{OutsidePrivileged, nil}, func() { all.Privileged = false }},
		{Outside{OutsideDevice, []string{"/dev/kvm"}}, func() { all.Devices = nil }},
		{Outside{}, func() {}},
	} {
		assert.Equal(t, want.Outside, all.Outside())
		want.without()
	}
}
