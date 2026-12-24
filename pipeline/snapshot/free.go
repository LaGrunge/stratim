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

//go:build linux || darwin || freebsd

package snapshot

import (
	"os"
	"runtime"
	"syscall"
)

// tmpfsMagic is the type of a file system in memory on Linux; other systems
// give other numbers.
const tmpfsMagic = 0x01021994

// diskStat tells of the disk dir is on; free is what who is not root may use.
func diskStat(dir string) (DiskStat, error) {
	var disk syscall.Statfs_t
	if err := syscall.Statfs(dir, &disk); err != nil {
		return DiskStat{}, err
	}
	//nolint:unconvert,gosec // of other types on other systems // cspell:words Bavail tmpfs
	size, blocks := int64(disk.Bsize), int64(disk.Blocks)
	return DiskStat{
		Free: int64(disk.Bavail) * size, Total: blocks * size, //nolint:gosec // the same
		Memory: runtime.GOOS == "linux" && uint64(disk.Type) == tmpfsMagic, //nolint:gosec // the same
	}, nil
}

// allocated is how much of the disk a file takes, 0 if that is not known.
func allocated(file *os.File) int64 {
	info, err := file.Stat()
	if err != nil {
		return 0
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0
	}
	const block = 512 // whatever those of the disk are
	return stat.Blocks * block
}
