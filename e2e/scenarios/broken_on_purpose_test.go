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

package scenarios

import (
	"os"
	"testing"
)

// TestBrokenOnPurpose fails in one step only: a trial of the restart of our own CI.
func TestBrokenOnPurpose(t *testing.T) {
	if os.Getenv("STRATIM_E2E_DATASOURCE") != "" {
		t.Fatal("broken on purpose")
	}
}
