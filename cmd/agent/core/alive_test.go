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
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func modified(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	return info.ModTime()
}

func runKeepAlive(t *testing.T, path string, running func() int) {
	t.Helper()
	ctx, cancel := context.WithCancelCause(t.Context())
	done := make(chan struct{})
	go func() {
		keepAlive(ctx, path, 10*time.Millisecond, running)
		close(done)
	}()
	t.Cleanup(func() {
		cancel(nil)
		<-done
	})
}

func TestKeepAliveMakesTheFileAtBoot(t *testing.T) {
	lastContact.Store(0)
	path := filepath.Join(t.TempDir(), "alive")
	runKeepAlive(t, path, func() int { return 0 })
	require.Eventually(t, func() bool {
		_, err := os.Stat(path)
		return err == nil
	}, 5*time.Second, 5*time.Millisecond)
}

func TestKeepAliveLeavesAStaleFileOfARestart(t *testing.T) {
	lastContact.Store(0)
	path := filepath.Join(t.TempDir(), "alive")
	stale := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	require.NoError(t, os.Chtimes(path, stale, stale))

	// no contact, no work: an agent that restarts failing to connect
	runKeepAlive(t, path, func() int { return 0 })
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, stale, modified(t, path), "of no use: left stale")
}

func TestKeepAliveTouchesWhileOfUse(t *testing.T) {
	for name, setup := range map[string]func(*atomic.Int32){
		"reaches the server": func(*atomic.Int32) { noteContact() },
		"runs a workflow":    func(running *atomic.Int32) { lastContact.Store(0); running.Store(1) },
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "alive")
			stale := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
			require.NoError(t, os.WriteFile(path, nil, 0o600))
			require.NoError(t, os.Chtimes(path, stale, stale))
			var running atomic.Int32
			setup(&running)

			runKeepAlive(t, path, func() int { return int(running.Load()) })
			assert.Eventually(t, func() bool { return modified(t, path).After(stale) }, 5*time.Second, 5*time.Millisecond)
		})
	}
}

func TestKeepAliveOff(t *testing.T) {
	// returns at once, touching nothing
	keepAlive(t.Context(), "", time.Millisecond, func() int { return 1 })
}
