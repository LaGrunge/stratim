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
	"path"
	"regexp"
	"strings"
)

// OnRestart tells what a restart of a failed workflow does with a step of it
// that passed. The server decides by it, and by Uses.Outside, which tells what a
// step may leave where the server does not see it.
type OnRestart string

const (
	// OnRestartAuto is the default: the step is credited, unless it may have
	// left something outside its workspace that a step to run depends on.
	OnRestartAuto OnRestart = "auto"
	// OnRestartReuse tells that it leaves nothing outside others need. It tells
	// nothing of the workspace: a step whose files are not there any more runs.
	OnRestartReuse OnRestart = "reuse"
	// OnRestartRun runs it before the steps to run: it prepares what is outside.
	OnRestartRun OnRestart = "run"
)

// Valid tells whether it is one of the values, or not set.
func (o OnRestart) Valid() bool {
	switch o {
	case "", OnRestartAuto, OnRestartReuse, OnRestartRun:
		return true
	}
	return false
}

// VolumeKind is what the source of a volume is.
type VolumeKind int

const (
	// VolumeOfStep is a volume without a source: it goes with the container.
	VolumeOfStep VolumeKind = iota
	// VolumeNamed is a named volume of the machine.
	VolumeNamed
	// VolumeOnMachine is a file, a directory or a socket of the machine.
	VolumeOnMachine
)

var (
	windowsPath = regexp.MustCompile(`^[A-Za-z]:[\\/]`)
	volumeName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
)

// ReadVolume tells of a volume as a step has it, source:destination:mode, what
// it is of and whether the step may only read it. One in doubt is on the machine.
func ReadVolume(volume string) (source string, kind VolumeKind, readOnly bool) {
	if windowsPath.MatchString(volume) {
		return volume, VolumeOnMachine, false
	}
	parts := strings.Split(volume, ":")
	source = parts[0]
	if len(parts) == 1 {
		return source, VolumeOfStep, false
	}
	for _, mode := range parts[2:] {
		for option := range strings.SplitSeq(mode, ",") {
			readOnly = readOnly || option == "ro" || option == "readonly"
		}
	}
	if !volumeName.MatchString(source) {
		return path.Clean(source), VolumeOnMachine, readOnly
	}
	return source, VolumeNamed, readOnly
}

// MachineNetwork tells whether a step with the network mode shares a network the
// server does not see: that of the machine, or of another container.
func MachineNetwork(mode string) bool {
	switch mode {
	case "", "none", "bridge", "default":
		return false
	}
	return true
}

// Uses are what a step has of what is not its own.
type Uses struct {
	// Volumes are those it mounts, source:destination:mode, but for its workspace.
	Volumes    []string
	Network    string // its network mode
	Privileged bool
	Devices    []string
	// Beside are the services and detached steps that run beside it.
	Beside []string
}

// OutsideCode is where a step may leave something.
type OutsideCode string

const (
	// OutsideMachine: in files, directories or sockets of the machine.
	OutsideMachine    OutsideCode = "machine"
	OutsideNetwork    OutsideCode = "network"
	OutsideBeside     OutsideCode = "beside"
	OutsideVolume     OutsideCode = "volume"
	OutsidePrivileged OutsideCode = "privileged"
	OutsideDevice     OutsideCode = "device"
)

// Outside is where a step may have left something its workspace does not have, and
// the names of that; the zero value: nowhere.
type Outside struct {
	Code OutsideCode
	What []string
}

// Outside tells the first of the places the step may leave something others need
// in.
func (u *Uses) Outside() Outside {
	var machine, named []string
	for _, volume := range u.Volumes {
		source, kind, readOnly := ReadVolume(volume)
		switch {
		case kind == VolumeOnMachine:
			machine = append(machine, source)
		case kind == VolumeNamed && !readOnly:
			named = append(named, source)
		}
	}
	switch {
	case len(machine) > 0:
		return Outside{Code: OutsideMachine, What: machine}
	case MachineNetwork(u.Network):
		return Outside{Code: OutsideNetwork, What: []string{u.Network}}
	case len(u.Beside) > 0:
		return Outside{Code: OutsideBeside, What: u.Beside}
	case len(named) > 0:
		return Outside{Code: OutsideVolume, What: named}
	case u.Privileged:
		return Outside{Code: OutsidePrivileged}
	case len(u.Devices) > 0:
		return Outside{Code: OutsideDevice, What: u.Devices}
	}
	return Outside{}
}
