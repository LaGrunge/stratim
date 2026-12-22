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

package testparse

import (
	"cmp"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// record runs go test for every case of the matrix again:
//
//	go test ./server/testparse -run TestGoMatrix -record
var record = flag.Bool("record", false, "run go test for the logs of the matrix")

// The matrix: how a run of go test fails, by what goes on around the test
// that fails, by the form of the output.
var (
	matrixKinds = []string{"assert", "panic", "gopanic", "exit", "fatal", "testmain", "timeout", "race"}
	// one test fails after one that passed; after one that failed; in the
	// second of two runs; as one of parallel tests that run one at a time;
	// while parallel tests are paused; after a child process, the test binary, printed PASS; after
	// output without the end of its line, as the last test's is.
	matrixLayouts = []string{"one", "after", "two", "parallel", "parked", "child", "unended"}
	matrixForms   = map[string][]string{"short": nil, "verbose": {"-v"}, "json": {"-json"}}
)

// matrixSource is the test file of the packages of the matrix.
const matrixSource = `package ci

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"testing"
	"time"
)

var kind, layout = os.Getenv("KIND"), os.Getenv("LAYOUT")

func TestMain(m *testing.M) {
	code := m.Run()
	if kind == "testmain" {
		fmt.Println("cleanup failed")
		code = 1
	}
	os.Exit(code)
}

func TestAPassed(t *testing.T) {}

func TestBEarlier(t *testing.T) {
	if layout == "after" {
		t.Error("want 3, got 4")
	}
}

func TestCParked(t *testing.T) { parallel(t, "parallel", "parked") }

func TestDBad(t *testing.T) {
	parallel(t, "parallel")
	switch layout {
	case "child":
		child := exec.Command(os.Args[0], "-test.run=^TestAPassed$")
		child.Env = append(os.Environ(), "KIND=", "LAYOUT=")
		child.Stdout = os.Stdout
		if err := child.Run(); err != nil {
			t.Fatal(err)
		}
	case "unended":
		fmt.Print("working...")
	}
	switch kind {
	case "assert":
		t.Error("want 1, got 2")
	case "panic":
		panic("boom")
	case "gopanic":
		go panic("boom")
		select {}
	case "exit":
		fmt.Println("bad config")
		os.Exit(3)
	case "fatal":
		log.SetFlags(0)
		log.Fatal("no database")
	case "timeout":
		time.Sleep(time.Hour)
	case "race":
		n, done := 0, make(chan bool)
		go func() { n++; close(done) }()
		n++
		<-done
	}
}

func TestEParked(t *testing.T) { parallel(t, "parallel", "parked") }

func TestFLast(t *testing.T) {
	if layout == "unended" {
		fmt.Print("working...")
	}
}

func parallel(t *testing.T, layouts ...string) {
	for _, l := range layouts {
		if l == layout {
			t.Parallel()
		}
	}
}
`

// matrixRun runs go test as a case of the matrix does.
func matrixRun(t *testing.T, dir, kind, layout, form string) string {
	t.Helper()
	run := func(pkg, kind, layout string) string {
		args := append([]string{"test", "-trimpath", "-count=1", "-parallel=1"}, matrixForms[form]...)
		switch kind {
		case "timeout":
			args = append(args, "-timeout=1s")
		case "race":
			args = append(args, "-race")
		}
		cmd := exec.CommandContext(t.Context(), "go", append(args, "./"+pkg)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "KIND="+kind, "LAYOUT="+layout, "GOFLAGS=")
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		require.ErrorAs(t, err, &exit, string(out))
		return string(out)
	}
	if layout == "two" {
		return run("a", "assert", "one") + run("b", kind, "one")
	}
	return run("b", kind, layout)
}

// matrixWant are the failures of a case: "test: message".
func matrixWant(kind, layout, form string) []string {
	bad := func(message string) []string { return []string{"example.com/ci/b.TestDBad: " + message} }
	// the short form does not name the test that ended the process
	ended := func(line string) []string {
		switch {
		case form != "short":
			return bad("the tests ended before it did: " + line)
		case layout == "after":
			return []string{"example.com/ci/b: the tests ended early: " + line}
		}
		return []string{"example.com/ci/b: " + line}
	}
	unended := ""
	if layout == "unended" {
		unended = "working..."
	}
	var want []string
	switch kind {
	case "assert":
		want = bad("ci_test.go:48: want 1, got 2")
	case "panic":
		want = bad("panic: boom [recovered, repanicked]")
	case "gopanic":
		want = bad("panic: boom")
	case "exit":
		want = ended(unended + "bad config")
	case "fatal":
		want = ended(unended + "no database")
	case "testmain":
		// once a test failed, it is why
		if layout != "after" {
			want = []string{"example.com/ci/b: cleanup failed"}
		}
	case "timeout":
		want = bad("test timed out after 1s")
	case "race":
		want = bad("DATA RACE: example.com/ci/b.TestDBad.func1 (ci_test.go:64)")
	}
	switch layout {
	case "after":
		want = append(want, "example.com/ci/b.TestBEarlier: ci_test.go:27: want 3, got 4")
	case "two":
		want = append(want, "example.com/ci/a.TestDBad: ci_test.go:48: want 1, got 2")
	}
	slices.Sort(want)
	return want
}

// The logs are of real runs, one file for each kind of failure, each log
// after a line with its case.
func TestGoMatrix(t *testing.T) {
	if *record {
		recordMatrix(t)
	}
	for _, kind := range matrixKinds {
		data, err := os.ReadFile(filepath.Join("testdata", "gotest", "matrix", kind+".log"))
		require.NoError(t, err)
		cases := strings.Split(string(data), "@@ ")[1:]
		require.Len(t, cases, len(matrixLayouts)*len(matrixForms), kind)
		for _, c := range cases {
			head, log, _ := strings.Cut(c, "\n")
			layout, form, _ := strings.Cut(head, " ")
			t.Run(kind+"/"+layout+"/"+form, func(t *testing.T) {
				reports := read(strings.TrimSuffix(log, "\n"))
				require.Len(t, reports, 1)
				got := []string{}
				for _, r := range reports[0].Results {
					switch {
					case r.Status == Failed:
						got = append(got, r.Name+": "+r.Message)
						assert.Equal(t, 1, r.Runs, r.Name)
						assert.Positive(t, r.Line)
					default:
						assert.Equal(t, Passed, r.Status, r.Name)
					}
				}
				slices.Sort(got)
				assert.Equal(t, matrixWant(kind, layout, form), got)
				assert.Equal(t, form == "short", reports[0].PassedUnlisted)
			})
		}
	}
}

func recordMatrix(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/ci\n\ngo 1.27\n"), 0o600))
	for _, pkg := range []string{"a", "b"} {
		require.NoError(t, os.Mkdir(filepath.Join(dir, pkg), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, pkg, "ci_test.go"), []byte(matrixSource), 0o600))
	}
	forms := make([]string, 0, len(matrixForms))
	for form := range matrixForms {
		forms = append(forms, form)
	}
	slices.SortFunc(forms, func(a, b string) int { return cmp.Compare(b, a) })
	to := filepath.Join("testdata", "gotest", "matrix")
	require.NoError(t, os.MkdirAll(to, 0o750))
	for _, kind := range matrixKinds {
		var b strings.Builder
		for _, layout := range matrixLayouts {
			for _, form := range forms {
				fmt.Fprintf(&b, "@@ %s %s\n%s", layout, form, matrixRun(t, dir, kind, layout, form))
			}
		}
		require.NoError(t, os.WriteFile(filepath.Join(to, kind+".log"), []byte(b.String()), 0o600))
	}
}

// The short form: PASS after a test failed is not of the tests, but of a
// process one of them started; the process then ended early.
func TestGoPassOfAChildAfterAFailure(t *testing.T) {
	failed := []string{"--- FAIL: TestA (0.00s)", "    a_test.go:5: want 1"}
	rep := goReport(t, append(failed, "PASS", "no database", "exit status 1", "FAIL\texample.com/ci/a\t0.1s")...)
	require.Len(t, rep.Results, 2)
	assert.Equal(t, "the tests ended early: no database", rep.Results[1].Message)
	rep = goReport(t, append(failed, "FAIL", "cleanup failed", "exit status 1", "FAIL\texample.com/ci/a\t0.1s")...)
	assert.Len(t, rep.Results, 1, "the tests ended")
	rep = goReport(t, append(failed, "working...FAIL", "coverage: 5.0% of statements", "exit status 1", "FAIL\texample.com/ci/a\t0.1s")...)
	assert.Len(t, rep.Results, 1, "the tests ended")
}
