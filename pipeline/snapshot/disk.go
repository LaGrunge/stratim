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

package snapshot

import (
	"errors"
	"fmt"
	"os"
	"sync"
)

// minFree is what is left free of the disk: the builds of the agent may need
// it, on the same one.
const minFree = 2 << 30

// Disk is the directory the files of all snapshots of an agent are in until
// they are sent.
type Disk struct {
	dir string
	max int64

	mu   sync.Mutex
	used int64
	// free gives the free space of the disk, minFree what is left of it.
	free    func(dir string) (int64, error)
	minFree int64
}

// NewDisk takes at most maxBytes in dir, the system's directory for temporary
// files if empty.
func NewDisk(dir string, maxBytes int64) *Disk {
	if dir == "" {
		dir = os.TempDir()
	}
	return &Disk{dir: dir, max: maxBytes, free: diskFree, minFree: minFree}
}

// Check tells whether files can be written there.
func (d *Disk) Check() error {
	f, remove, err := d.create()
	if err != nil {
		return err
	}
	return errors.Join(f.Close(), remove())
}

// create opens a file for a snapshot, and gives what removes it once it is
// closed. Where the system can, it has no name from then on, so nothing is left
// of an agent that is killed.
func (d *Disk) create() (*os.File, func() error, error) {
	f, err := os.CreateTemp(d.dir, "stratim-outputs-*")
	if err != nil {
		return nil, nil, err
	}
	if err := os.Remove(f.Name()); err == nil {
		return f, func() error { return nil }, nil
	}
	return f, func() error { return os.Remove(f.Name()) }, nil
}

// take reserves n bytes, or tells why there is no room for them.
func (d *Disk) take(n int64) error {
	if err := d.left(n); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.used+n > d.max {
		return fmt.Errorf("the agent has room for %s of files not sent yet, and %s are taken", Bytes(d.max), Bytes(d.used))
	}
	d.used += n
	return nil
}

func (d *Disk) give(n int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.used -= n
}

// left tells whether enough of the disk is free once n bytes are written. Where
// that is not known it is.
func (d *Disk) left(n int64) error {
	free, err := d.free(d.dir)
	if err == nil && free-n < d.minFree {
		return fmt.Errorf("the disk of the agent has only %s left", Bytes(free))
	}
	return nil
}
