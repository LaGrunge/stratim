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

package core

import (
	"context"
	"os"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	// How often the alive file is touched while the agent is of use.
	aliveEvery = 30 * time.Second
	// How recent the last contact with the server is for the agent to be
	// of use without work: a few health reports.
	contactRecent = 3 * reportHealthInterval
)

// lastContact is when the agent last reached the server, in unix
// nanoseconds: a health report it took.
var lastContact atomic.Int64

// noteContact notes the server was reached now.
func noteContact() {
	lastContact.Store(time.Now().UnixNano())
}

// keepAlive makes the file at path if there is none, and touches it every
// while the agent is of use: it reached the server lately, or it
// runs workflows. Something outside, the machine's boot script say, can
// then end a machine whose agent has been of no use for long, its server
// gone. A file there already is left as it is when the agent starts: an
// agent that restarts again and again, failing to connect, is of no use.
// It returns when ctx is done; nothing is done for an empty path.
func keepAlive(ctx context.Context, path string, every time.Duration, running func() int) {
	if path == "" {
		return
	}
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644); err == nil {
		_ = f.Close()
	} else if !os.IsExist(err) {
		log.Error().Err(err).Str("path", path).Msg("cannot make the alive file")
	}
	touch := func() {
		now := time.Now()
		if err := os.Chtimes(path, now, now); err != nil {
			log.Error().Err(err).Str("path", path).Msg("cannot touch the alive file")
		}
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if running() > 0 || time.Since(time.Unix(0, lastContact.Load())) < contactRecent {
				touch()
			}
		}
	}
}
