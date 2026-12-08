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

import "sync"

// background is the server's work that runs until its context is done:
// waited for before the store is closed, so that none of it writes to a
// store gone.
type background struct {
	wg    sync.WaitGroup
	mu    sync.Mutex
	waits []func()
}

// Go runs f until it returns, after the server's context is done.
func (b *background) Go(f func()) { b.wg.Go(f) }

// Add has Wait wait with wait too: of work started elsewhere.
func (b *background) Add(wait func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.waits = append(b.waits, wait)
}

// Wait waits for all the work, once the server's context is done.
func (b *background) Wait() {
	b.wg.Wait()
	b.mu.Lock()
	waits := b.waits
	b.mu.Unlock()
	for _, wait := range waits {
		wait()
	}
}
