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

package runtime

import (
	"context"
	"io"
	"sync/atomic"
	"time"
)

const (
	// How long nothing may come of the output of a detached step that was
	// stopped, before the rest of it is dropped.
	drainIdle = 5 * time.Second
	// How long all of the rest may take.
	drainTotal = time.Minute
	// How often that is looked at.
	drainCheck = 100 * time.Millisecond
)

// restDropped ends the log of a step whose output did not end with it.
const restDropped = "\n[stratim] the step ended, but not its output: something it started may keep it open; the rest of the output was dropped\n"

// drained is the output of a detached step, see drain.
type drained struct {
	*io.PipeReader
	src io.Closer
}

func (d drained) Close() error {
	err := d.src.Close()
	_ = d.PipeReader.Close()
	return err
}

// drain gives the output src of a detached step. It ends with src, or, once the step was
// stopped, with a note when nothing came of src for idle, when total is over or ctx ends.
// The output need not end with its step: a process that outlives the step, as a daemon does, may
// keep it open. The time the one who reads takes is not counted for idle.
func drain(ctx context.Context, src io.ReadCloser, stopped <-chan struct{}, idle, total time.Duration) io.ReadCloser {
	r, w := io.Pipe()
	ended := make(chan struct{})
	// since when a read of src waits, in unix nanoseconds; zero if none does
	var waits atomic.Int64
	go func() {
		defer close(ended)
		buf := make([]byte, 32*1024)
		for {
			waits.Store(time.Now().UnixNano())
			n, err := src.Read(buf)
			waits.Store(0)
			if n > 0 {
				if _, err := w.Write(buf[:n]); err != nil {
					return // dropped, or nobody reads it any more
				}
			}
			if err != nil {
				_ = w.CloseWithError(err)
				return
			}
		}
	}()
	go func() {
		select {
		case <-ended:
			return
		case <-stopped:
		}
		start := time.Now()
		check := time.NewTicker(min(drainCheck, idle))
		defer check.Stop()
		for {
			select {
			case <-ended:
				return
			case <-ctx.Done():
			case <-check.C:
				since := waits.Load()
				waited := since != 0 && time.Since(time.Unix(0, max(since, start.UnixNano()))) > idle
				if !waited && time.Since(start) < total {
					continue
				}
			}
			_, _ = io.WriteString(w, restDropped)
			_ = w.Close()
			_ = src.Close()
			return
		}
	}()
	return drained{r, src}
}
