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
	// files are how much of that is of each.
	files map[*os.File]int64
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

// take reserves n bytes for a file, or tells why there is no room for them, or for as
// many times that as copies are made of it.
func (d *Disk) take(n int64, file *os.File, copies int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.leftLocked(n * copies); err != nil {
		return err
	}
	if d.used+n > d.max {
		return fmt.Errorf("the agent has room for %s of files not sent yet, and %s are taken", Bytes(d.max), Bytes(d.used))
	}
	d.used += n
	if d.files == nil {
		d.files = make(map[*os.File]int64)
	}
	d.files[file] += n * copies
	return nil
}

// Refused is why no files are kept there, nil if they are.
func (d *Disk) Refused() error { return d.refused }

// roomCopies are how often what is in a Room is on the disk: once more in a workspace,
// which is on the same one mostly.
const roomCopies = 2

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
	f, remove, err := d.create()
	if err != nil {
		return nil, false, err
	}
	if err := d.take(n, f, roomCopies); err != nil {
		return nil, n <= d.max, errors.Join(err, f.Close(), remove())
	}
	return &Room{File: f, disk: d, size: n, remove: remove}, false, nil
}

// Close gives the room back.
func (r *Room) Close() error {
	defer r.disk.give(r.size, r.File, roomCopies)
	return errors.Join(r.File.Close(), r.remove())
}

func (d *Disk) give(n int64, file *os.File, copies int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.used -= n
	if left := d.files[file] - n*copies; left > 0 {
		d.files[file] = left
	} else {
		delete(d.files, file)
	}
}

// left tells whether enough of the disk is free once n bytes are written, and all
// that was reserved. Where that is not known it is.
func (d *Disk) left(n int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.leftLocked(n)
}

func (d *Disk) leftLocked(n int64) error {
	var coming int64
	for file, size := range d.files {
		coming += max(size-allocated(file), 0)
	}
	stat, err := d.stat(d.dir)
	if err != nil || stat.Free-coming-n >= d.minFree {
		return nil //nolint:nilerr // see above
	}
	if coming > 0 {
		return fmt.Errorf("the disk of the agent has only %s left, and %s are to be written yet", Bytes(stat.Free), Bytes(coming))
	}
	return fmt.Errorf("the disk of the agent has only %s left", Bytes(stat.Free))
}
