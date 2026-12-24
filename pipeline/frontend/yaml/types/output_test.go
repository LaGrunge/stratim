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

package types

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

func TestOutputsUnmarshal(t *testing.T) {
	t.Parallel()
	const text = `
name: build
logs: build/logs
rest: [a/b, '!a/b/*.tmp']
packages:
  path: build/*.deb
  when: success
  keep: 60d
cores: {path: [cores/core.*], when: failure, keep: 12h}
`
	var got Outputs
	require.NoError(t, yaml.Unmarshal([]byte(text[len("\nname: build"):]), &got))
	want := Outputs{
		{Name: "logs", Path: []string{"build/logs"}},
		{Name: "rest", Path: []string{"a/b", "!a/b/*.tmp"}},
		{Name: "packages", Path: []string{"build/*.deb"}, When: OutputSuccess, Keep: Keep(60 * 24 * time.Hour)},
		{Name: "cores", Path: []string{"cores/core.*"}, When: OutputFailure, Keep: Keep(12 * time.Hour)},
	}
	assert.Equal(t, want, got)

	again, err := yaml.Marshal(want)
	require.NoError(t, err)
	got = nil
	require.NoError(t, yaml.Unmarshal(again, &got))
	assert.Equal(t, want, got, "it is read as it was written")

	for name, bad := range map[string]string{
		"a list":         "[a, b]",
		"no unit":        "a: {path: b, keep: 14}",
		"weeks":          "a: {path: b, keep: 2w}",
		"no time":        "a: {path: b, keep: 0d}",
		"more than most": "a: {path: b, keep: 366d}",
		"below zero":     "a: {path: b, keep: -1d}",
		"a list of keep": "a: {path: b, keep: [1d]}",
		"a map as path":  "a: {path: {b: c}}",
	} {
		assert.Error(t, yaml.Unmarshal([]byte(bad), new(Outputs)), name)
	}
	const ends = "as 14d or 12h, from 1h to 365d, not "
	for bad, want := range map[string]string{
		"a: b\nc: d\na: e":              `line 3: output "a" is there twice`,
		"a:\n  - b\n  - !b/tmp":         `line 3: a path after a ! has to be quoted: '!b/tmp'`,
		"a:\n  path:\n    - !*.tmp":     `line 3: a path after a ! has to be quoted: '!*.tmp'`,
		"a: !b c":                       `line 1: a path after a ! has to be quoted: '!b c'`,
		"a: {path: b, keep: 70000h}":    ends + `"70000h"`,
		"a: {path: b, keep: 8761h}":     ends + `"8761h"`,
		"a: {path: b, keep: 30m}":       ends + `"30m"`,
		"a: {path: b, keep: 99999999d}": ends + `"99999999d"`,
	} {
		assert.ErrorContains(t, yaml.Unmarshal([]byte(bad), new(Outputs)), want, bad)
	}
}

// Outputs that are said to be none are another thing than none told of, also once written
// and read again.
func TestOutputsNone(t *testing.T) {
	t.Parallel()
	for text, none := range map[string]bool{"outputs: {}\n": true, "name: a\n": false, "outputs: {p: a}\n": false} {
		var c Container
		require.NoError(t, yaml.Unmarshal([]byte(text), &c))
		assert.Equal(t, none, c.Outputs.None(), text)
		again, err := yaml.Marshal(&c)
		require.NoError(t, err)
		c = Container{}
		require.NoError(t, yaml.Unmarshal(again, &c))
		assert.Equal(t, none, c.Outputs.None(), "%s", again)
	}
}

func TestOutputCheck(t *testing.T) {
	t.Parallel()
	for _, glob := range []string{"a", "a/", "./a", "../a/*.deb", "../../a", "/woodpecker/a", "a/[*]", "a/{b,c}/**", "..a/b..", "a/..b", "a/{b,.c}/d.{x,y}", "a/.*", "a/.[a-z]*", "a/[{]..x", "a.{x,y}", "a/{.b,c}", "a[.]b", "a/{b,}{c,d}"} {
		assert.NoError(t, (&Output{Name: "o", Path: []string{glob}}).Check(), glob)
	}
	for _, glob := range []string{
		"", `a\b`, "a/[", "a/{b", "a/../b", "**/../b", "/a/../b", "{../a,b}", "{a,..}/b", "a/./b",
		"{.,x}./b", "a/{.,x}./b", ".{.,x}/b", "a/.{x,.}", "a{/.,x}./b", "a/{x,{y,.}}./b", "[.]./b", "a/[.][.]/b", "a/.[!a]/b", `a/\../b`, "a/{.,}{.,}/b", "a/{b,{c,d}}", "a/.{b,}/c", "a/[]]/[.-/]/b",
	} {
		assert.Error(t, (&Output{Name: "o", Path: []string{glob}}).Check(), glob)
	}
	assert.Error(t, (&Output{Name: "o"}).Check(), "no path")
	assert.Error(t, (&Output{Name: "a/b", Path: []string{"a"}}).Check(), "a name")
}

// TestOutputLimits: what is at a limit is taken and matched at once, one over
// it is told.
func TestOutputLimits(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		at, over []string
		want     string
	}{
		"bytes":       {[]string{strings.Repeat("a", 4096)}, []string{strings.Repeat("a", 4097)}, "more than 4096"},
		"braces":      {[]string{strings.Repeat("{a}", 32)}, []string{strings.Repeat("{a}", 33)}, "more than 32 pairs of braces"},
		"brace paths": {[]string{strings.Repeat("{a,a,a,a,a,a,a,a,a,a}", 3)}, []string{strings.Repeat("{a,a,a,a,a,a,a,a,a,a}", 3) + "{b,c}"}, "more than 1000 paths"},
		"paths":       {slices.Repeat([]string{"a/**/b"}, 100), slices.Repeat([]string{"a"}, 101), "more than 100"},
		"all":         {slices.Repeat([]string{strings.Repeat("**/{a,a}*/", 9) + strings.Repeat("*{a}", 23) + strings.Repeat("/**/a*", 600)}, 100), nil, ""},
	} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			assert.NoError(t, (&Output{Name: "o", Path: tt.at}).Check(), name)
			for _, glob := range tt.at {
				doublestar.MatchUnvalidated(glob, strings.Repeat("a/", 400)+strings.Repeat("a", 200)+"b")
			}
		}()
		select {
		case <-done:
		case <-time.After(time.Minute): // what is over a limit may take years
			require.Fail(t, "it is not matched at once", name)
		}
		if tt.over != nil {
			assert.ErrorContains(t, (&Output{Name: "o", Path: tt.over}).Check(), tt.want, name)
		}
	}
	text := "{"
	for i := range 50 {
		text += fmt.Sprintf("o%d: a, ", i)
	}
	require.NoError(t, yaml.Unmarshal([]byte(text+"}"), new(Outputs)))
	assert.ErrorContains(t, yaml.Unmarshal([]byte(text+"more: a}"), new(Outputs)), "51 outputs, more than 50")
}

func TestOutputReadsAll(t *testing.T) {
	t.Parallel()
	const root, dir = "/woodpecker", "/woodpecker/src/a/b"
	reads := []string{"core.*", "**/*.log", ".", "./*", "../*.deb", "..", root, root + "/src", dir + "/**", root + "/src/a/**", "{a,b}/c", "a[1]/*"}
	not := []string{"a/*", "build", "!*.tmp", "../c/*", dir + "/x/**", root + "/src/x/*", "/etc/*"}
	for _, dir := range []string{dir, root + "/src/*/*"} {
		for _, glob := range reads {
			assert.Equal(t, []string{glob}, (&Output{Name: "o", Path: []string{glob}}).ReadsAll(root, dir), "%s in %s", glob, dir)
		}
	}
	for _, glob := range not {
		assert.Empty(t, (&Output{Name: "o", Path: []string{glob}}).ReadsAll(root, dir), glob)
	}
	assert.Equal(t, []string{"*.log"}, (&Output{Name: "o", Path: []string{"../c/x", "*.log", "a/*"}}).ReadsAll(root, dir))
	assert.Equal(t, []string{"*"}, (&Output{Name: "o", Path: []string{"*", "a"}}).ReadsAll(root, root+"/[a]"))
	assert.Equal(t, []string{"*"}, (&Output{Name: "o", Path: []string{"*", "../a"}}).ReadsAll(root, root+"/[a]"))
}

func TestOutputResolve(t *testing.T) {
	t.Parallel()
	const root, dir = "/woodpecker", "/woodpecker/src/a/b"
	for name, tt := range map[string]struct {
		in, want []string
		fromRoot bool
	}{
		"in the directory":         {[]string{"build/*.deb", "./x/", "!build/a*"}, []string{"build/*.deb", "x", "!build/a*"}, false},
		"the whole of it":          {[]string{"."}, []string{"**"}, false},
		"absolute, in it":          {[]string{dir + "/x"}, []string{"x"}, false},
		"beside it":                {[]string{"../c/x", "y"}, []string{"src/a/c/x", "src/a/b/y"}, true},
		"absolute, beside it":      {[]string{root + "/src/server/*.deb"}, []string{"src/server/*.deb"}, true},
		"up and back":              {[]string{"../b/x"}, []string{"src/a/b/x"}, true},
		"a name with a !":          {[]string{"./!note", dir + "/!note", "!./!note"}, []string{`\!note`, `\!note`, "!!note"}, false},
		"with a name like its own": {[]string{"../bc/x"}, []string{"src/a/bc/x"}, true},
	} {
		got, fromRoot, err := (&Output{Name: "o", Path: tt.in}).Resolve(root, dir)
		require.NoError(t, err, name)
		assert.Equal(t, tt.want, got, name)
		assert.Equal(t, tt.fromRoot, fromRoot, name)
	}
	got, _, err := (&Output{Name: "o", Path: []string{"../*.deb", "x"}}).Resolve(root, root+"/a/[b]{c}")
	require.NoError(t, err)
	assert.Equal(t, []string{"a/*.deb", `a/\[b\]\{c\}/x`}, got, "the directory is no glob")
	assert.True(t, doublestar.MatchUnvalidated(got[1], "a/[b]{c}/x"))
	assert.True(t, doublestar.MatchUnvalidated(`\!note`, "!note"))
	for _, dir := range []string{"/etc", "/", "/woodpeckers"} {
		_, _, err := (&Output{Name: "o", Path: []string{"x"}}).Resolve(root, dir)
		assert.ErrorContains(t, err, "is not in the workspace /woodpecker", dir)
	}
	for _, glob := range []string{"a/{.,x}./b", root + "/{.,x}./b"} {
		_, _, err := (&Output{Name: "o", Path: []string{glob}}).Resolve(root, dir)
		assert.Error(t, err, glob)
	}
	for _, out := range []string{"/etc/passwd", "!../../../../x", "../../../../woodpecker/x", "../../../../x", "/woodpeckers/x"} {
		_, _, err := (&Output{Name: "o", Path: []string{out}}).Resolve(root, dir)
		assert.ErrorContains(t, err, "is not in the workspace /woodpecker", out)
	}
}
