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
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// Wait returns only after the work run and the work added ended.
func TestBackgroundWaits(t *testing.T) {
	var bg background
	var ran, added atomic.Bool
	release := make(chan struct{})
	bg.Go(func() {
		<-release
		time.Sleep(20 * time.Millisecond)
		ran.Store(true)
	})
	other := make(chan struct{})
	go func() {
		<-release
		time.Sleep(40 * time.Millisecond)
		added.Store(true)
		close(other)
	}()
	bg.Add(func() { <-other })

	waited := make(chan struct{})
	go func() {
		bg.Wait()
		close(waited)
	}()
	select {
	case <-waited:
		t.Fatal("Wait returned before the work ended")
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	<-waited
	assert.True(t, ran.Load())
	assert.True(t, added.Load())
}
