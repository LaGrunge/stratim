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

	"github.com/rs/zerolog"
)

// minFree is what is left free of the disk: the builds of the agent may need
// it, on the same one.
const minFree = 2 << 30

// Disk is the directory the files of all snapshots of an agent are in until
// they are sent.
type Disk struct {
	dir string
	max int64

	// refused is why no files are kept there, nil if they are.
	refused error

	mu   sync.Mutex
	used int64
	// stat tells of the disk, minFree is what is left free of it.
	stat    func(dir string) (DiskStat, error)
	minFree int64
}

// DiskStat is what the system tells of a disk.
type DiskStat struct {
	Free, Total int64
	// Memory tells that its files take memory.
	Memory bool
}

// NewDisk takes at most maxBytes in dir, the system's directory for temporary
// files if empty.
func NewDisk(dir string, maxBytes int64) *Disk {
	if dir == "" {
		dir = os.TempDir()
	}
	return &Disk{dir: dir, max: maxBytes, stat: diskStat, minFree: minFree}
}

// NoDisk keeps nothing, for the reason.
func NoDisk(reason error) *Disk { return &Disk{refused: reason} }

// defaultShare is the part of its disk a Disk takes at most by default.
const defaultShare = 4

// NewDefaultDisk is NewDisk with at most maxBytes, and no more than a quarter of
// the disk.
func NewDefaultDisk(dir string, maxBytes int64) *Disk {
	d := NewDisk(dir, maxBytes)
	if stat, err := d.stat(d.dir); err == nil {
		d.max = min(d.max, stat.Total/defaultShare)
	}
	return d
}

// Log tells of the disk, and what may be wrong with it.
func (d *Disk) Log(logger zerolog.Logger) {
	stat, err := d.stat(d.dir)
	if err != nil {
		logger.Info().Str("dir", d.dir).Str("most", Bytes(d.max)).Msg("outputs: files wait here until they are sent")
		return
	}
	logger.Info().Str("dir", d.dir).Str("most", Bytes(d.max)).Str("free", Bytes(stat.Free)).Msg("outputs: files wait here until they are sent")
	if stat.Free < d.minFree {
		logger.Warn().Str("dir", d.dir).Str("free", Bytes(stat.Free)).Msgf("outputs: none are kept while less than %s of the disk are free", Bytes(d.minFree))
	}
	if stat.Memory {
		logger.Warn().Str("dir", d.dir).Msg("outputs: the directory is in memory, which the files take until they are sent")
	}
}

// Used is how many bytes files take there now.
func (d *Disk) Used() int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.used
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

// Refused is why no files are kept there, nil if they are.
func (d *Disk) Refused() error { return d.refused }

// Room is a file of a Disk for files that come from elsewhere.
type Room struct {
	*os.File
	disk   *Disk
	size   int64
	remove func() error
}

// Room gives a file with room for n bytes, or tells why there is none. The
// second tells whether there may be some later, when others gave theirs back.
func (d *Disk) Room(n int64) (room *Room, later bool, err error) {
	if d.refused != nil {
		return nil, false, d.refused
	}
	if err := d.take(n); err != nil {
		return nil, n <= d.max, err
	}
	f, remove, err := d.create()
	if err != nil {
		d.give(n)
		return nil, false, err
	}
	return &Room{File: f, disk: d, size: n, remove: remove}, false, nil
}

// Close gives the room back.
func (r *Room) Close() error {
	defer r.disk.give(r.size)
	return errors.Join(r.File.Close(), r.remove())
}

func (d *Disk) give(n int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.used -= n
}

// left tells whether enough of the disk is free once n bytes are written. Where
// that is not known it is.
func (d *Disk) left(n int64) error {
	stat, err := d.stat(d.dir)
	if err == nil && stat.Free-n < d.minFree {
		return fmt.Errorf("the disk of the agent has only %s left", Bytes(stat.Free))
	}
	return nil
}
