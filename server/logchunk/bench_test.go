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

package logchunk

import (
	"bytes"
	"fmt"
	"io"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// built is the output of a build of about size bytes.
func built(size int) lines {
	rnd := rand.New(rand.NewPCG(5, 6))
	dirs := []string{"dbcon/joblist", "storage/columnstore", "utils/rowgroup", "primitives/linux-port", "sql"}
	log := lines{}
	for n := 0; size > 0; n++ {
		s := fmt.Sprintf("[%3d%%] Building CXX object %s/CMakeFiles/target.dir/file_%d.cpp.o", n%100, dirs[rnd.IntN(len(dirs))], rnd.IntN(3000))
		switch rnd.IntN(12) {
		case 0:
			s = fmt.Sprintf("/build/%s/file_%d.cpp:%d:%d: \x1b[35mwarning:\x1b[0m unused variable 'v%d' [-Wunused-variable]", dirs[rnd.IntN(len(dirs))], rnd.IntN(3000), rnd.IntN(4000), rnd.IntN(90), rnd.IntN(50))
		case 1:
			s = fmt.Sprintf("2026-12-23 %02d:%02d:%02d 0x%012x %d rows in %d ms", rnd.IntN(24), rnd.IntN(60), rnd.IntN(60), rnd.Uint64()>>16, rnd.IntN(1e6), rnd.IntN(5000))
		}
		log = append(log, line(n, int64(n/200), s))
		size -= len(s) + 1
	}
	return log
}

func BenchmarkSeal(b *testing.B) {
	log := built(32 << 20)
	var sum Summary
	for b.Loop() {
		w := NewWriter(io.Discard)
		for _, entry := range log {
			if err := w.Add(entry); err != nil {
				b.Fatal(err)
			}
		}
		var err error
		if sum, err = w.Close(); err != nil {
			b.Fatal(err)
		}
	}
	b.SetBytes(sum.Text)
	b.ReportMetric(float64(sum.Size)/float64(sum.Text)*100, "%size")
	b.ReportAllocs()
}

// The first page of a log of 300 MiB, its last one, and all of it.
func BenchmarkRead(b *testing.B) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	n := 0
	part := built(30 << 20)
	for range 10 {
		for _, entry := range part {
			require.NoError(b, w.Add(&model.LogEntry{Line: n, Time: int64(n / 200), Data: entry.Data}))
			n++
		}
	}
	sum, err := w.Close()
	require.NoError(b, err)
	o := &object{b: buf.Bytes()}
	for name, q := range map[string][2]int{"first page": {0, 200}, "last page": {n - 200, n}, "all": {0, n}} {
		b.Run(name, func(b *testing.B) {
			o.bytes = 0
			for b.Loop() {
				r, err := Open(b.Context(), o.source, sum.Size)
				if err != nil {
					b.Fatal(err)
				}
				got := 0
				err = r.Lines(b.Context(), q[0], q[1], func(*model.LogEntry) error { got++; return nil })
				if err != nil || got != q[1]-q[0] {
					b.Fatal(got, err)
				}
			}
			if name == "all" {
				b.SetBytes(sum.Text)
			}
			b.ReportMetric(float64(o.bytes)/float64(b.N), "read-B/op")
			b.ReportAllocs()
		})
	}
}
