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

package explain

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// benchTail is how many last lines of a log a step's explanation reads.
const benchTail = 2000

// BenchmarkAnalyze: the causes of the failures of the fixtures, each the
// tail of a log of benchTail, the build's noise before it.
func BenchmarkAnalyze(b *testing.B) {
	paths, err := filepath.Glob(filepath.Join("testdata", "fixtures", "*.log"))
	if err != nil || len(paths) == 0 {
		b.Fatal("no fixtures", err)
	}
	var inputs []*Input
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			b.Fatal(err)
		}
		texts := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
		lines := make([]Line, 0, benchTail)
		for i := len(texts); i < benchTail; i++ {
			lines = append(lines, Line{Text: fmt.Sprintf("[%3d%%] Building CXX object storage/x/CMakeFiles/x.dir/f%04d.cc.o", i*100/benchTail, i)})
		}
		for _, text := range texts[max(0, len(texts)-benchTail):] {
			lines = append(lines, Line{Text: text})
		}
		for i := range lines {
			lines[i].N = i + 1
		}
		inputs = append(inputs, &Input{Lines: lines, ExitCode: 1, State: model.StatusFailure})
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		if _, err := Analyze(b.Context(), inputs[i%len(inputs)]); err != nil {
			b.Fatal(err)
		}
		i++
	}
}
