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

package textfile

import (
	"sort"
	"sync"

	"github.com/jellydator/ttlcache/v3"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

const (
	// How much memory the indexes of all files take at most.
	indexBytes = 8 << 20
	// How far apart the marks of a file are, and what one takes, with room for a
	// slice to grow.
	markEvery = 1 << 20
	markBytes = 32
	// What an index without marks takes.
	indexBase = 512
)

// mark is where a line starts: line is how many are before it.
type mark struct {
	offset int64
	line   int
}

// index is what is known of the content of a file, which never changes.
type index struct {
	cost uint64
	// set once, by who looks first
	look         sync.Mutex
	looked       bool
	gzip, binary bool

	mu    sync.Mutex
	marks []mark
	// back are marks from the end: how many lines start in the last offset bytes.
	back  []mark
	lines int // -1 until they are counted
	// stopped is why the lines counted are not all.
	stopped string
}

// counted gives how many lines can be read, once that is known.
func (x *index) counted() (int, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return max(x.lines, 0), x.lines >= 0
}

// ends tells whether the lines counted are all of the file.
func (x *index) ends() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.stopped == ""
}

func (x *index) setCount(lines int, stopped string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.lines, x.stopped = lines, stopped
}

// before is the last mark that has the line, or one before it, after it.
func (x *index) before(line int) mark {
	x.mu.Lock()
	defer x.mu.Unlock()
	return lastMark(x.marks, line)
}

// beforeEnd is as before from the end of the file: the farthest mark with fewer
// lines after it.
func (x *index) beforeEnd(lines int) mark {
	x.mu.Lock()
	defer x.mu.Unlock()
	return lastMark(x.back, lines-1)
}

// lastMark is the last of the marks with at most so many lines, or the start.
func lastMark(marks []mark, lines int) mark {
	i := sort.Search(len(marks), func(i int) bool { return marks[i].line > lines })
	if i == 0 {
		return mark{}
	}
	return marks[i-1]
}

func (x *index) add(m mark) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.marks = addMark(x.marks, m)
}

func (x *index) addBack(m mark) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.back = addMark(x.back, m)
}

// addMark adds a mark that is after the last, which it takes the place of if that
// is near the one before it: so it is known how far the reads came.
func addMark(marks []mark, m mark) []mark {
	last := len(marks) - 1
	if last < 0 {
		return append(marks, m)
	}
	if m.offset <= marks[last].offset {
		return marks
	}
	before := mark{}
	if last > 0 {
		before = marks[last-1]
	}
	if marks[last].offset-before.offset < markEvery {
		marks[last] = m
		return marks
	}
	return append(marks, m)
}

// indexes are those of the files read last, by the SHA-256 of the content.
type indexes struct {
	cache *ttlcache.Cache[string, *index]
}

func newIndexes(most uint64) indexes {
	return indexes{ttlcache.New(ttlcache.WithMaxCost(most, func(item ttlcache.CostItem[string, *index]) uint64 {
		return item.Value.cost
	}))}
}

func (i indexes) of(file *model.StoredFile) *index {
	// as much as it will take at most: it grows while it is kept
	cost := uint64(indexBase + 2*(max(file.Size, 0)/markEvery+1)*markBytes)
	item, _ := i.cache.GetOrSet(file.SHA256, &index{lines: -1, cost: cost})
	return item.Value()
}
