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

package main

import (
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/outputs"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// setupOutputs makes what keeps the outputs of steps in blobs.
func setupOutputs(c *cli.Command, s store.Store, blobs blob.Store) (*outputs.Service, error) {
	const mib = 1 << 20
	return outputs.New(s, s, blobs, outputs.Options{
		MaxStep:     c.Int64("outputs-max-step-mib") * mib,
		MaxFile:     c.Int64("outputs-max-file-mib") * mib,
		MaxFiles:    c.Int("outputs-max-files"),
		MaxTotal:    c.Int64("outputs-max-total-mib") * mib,
		MinFree:     c.Int64("outputs-min-free-mib") * mib,
		Keep:        c.Duration("outputs-keep"),
		ReadTimeout: c.Duration("outputs-read-timeout"),
	})
}
