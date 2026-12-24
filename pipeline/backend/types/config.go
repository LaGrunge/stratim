// Copyright 2023 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package types

import "time"

// Config defines the runtime configuration of a workflow.
type Config struct {
	Stages  []*Stage  `json:"pipeline"` // workflow stages
	Network string    `json:"network"`  // network definition
	Volume  string    `json:"volume"`   // volume definition
	Secrets []*Secret `json:"secrets"`  // secret definitions
	// FinalizeTimeout is how long the finalizer stages may run in all, set
	// by the compiler when there are any; zero bounds them only by their
	// steps' own timeouts.
	FinalizeTimeout time.Duration `json:"finalize_timeout,omitempty"`
	// VolumeKept: the volume is one an earlier run of the workflow left, which
	// this one goes on in. No attempt has one of its own, nor removes it for
	// another attempt.
	VolumeKept bool `json:"volume_kept,omitempty"`
}

// CliCommand is the context key to pass cli context to backends if needed.
var CliCommand contextKey

// contextKey is just an empty struct. It exists so CliCommand can be
// an immutable public variable with a unique type. It's immutable
// because nobody else can create a ContextKey, being unexported.
type contextKey struct{}
