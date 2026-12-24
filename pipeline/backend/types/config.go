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
	// FinalizeTimeout is how long what is left to do once the workflow was stopped may take: the
	// After of its steps (see AfterTimeout) and the finalizer stages, which have the rest
	// whether it was stopped or not. The compiler sets it when there are any; zero bounds
	// them only by their steps' own timeouts.
	FinalizeTimeout time.Duration `json:"finalize_timeout,omitempty"`
	// AfterTimeout is the part of it the steps with an After may take once the workflow
	// was stopped, together, before the finalizers: zero if there are none.
	AfterTimeout time.Duration `json:"after_timeout,omitempty"`
}

// CliCommand is the context key to pass cli context to backends if needed.
var CliCommand contextKey

// contextKey is just an empty struct. It exists so CliCommand can be
// an immutable public variable with a unique type. It's immutable
// because nobody else can create a ContextKey, being unexported.
type contextKey struct{}
