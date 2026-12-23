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

//go:build linux

package snapshot

import (
	"os"
	"syscall"
)

// fallocate(2): FALLOC_FL_KEEP_SIZE and FALLOC_FL_PUNCH_HOLE.
// cspell:words fallocate FALLOC
const punchHole = 0x01 | 0x02

// punch has a part of the file take no room on the disk any more.
func punch(f *os.File, offset, size int64) error {
	return syscall.Fallocate(int(f.Fd()), punchHole, offset, size)
}
