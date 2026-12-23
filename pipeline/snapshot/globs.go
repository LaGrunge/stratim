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

// cspell:words Unvalidated

import (
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
)

// Root is a file or directory in which files are looked for.
type Root struct {
	// Dir is what Path is relative to, with slashes, relative to the base of the
	// workspace; "." is the base. FromBase tells that it is not the working
	// directory of the workflow.
	Dir      string
	FromBase bool
	// Path is with slashes, "." is all of Dir.
	Path string
}

// has tells whether what is in other is in r too.
func (r Root) has(other Root) bool {
	return r.Dir == other.Dir && r.FromBase == other.FromBase &&
		(r.Path == "." || other.Path == r.Path || strings.HasPrefix(other.Path, r.Path+"/"))
}

// globs are those of an output.
type globs struct {
	dir     Root
	in, out []string
}

func globsOf(o *backend_types.Output) globs {
	g := globs{dir: Root{Dir: o.Dir, FromBase: o.FromBase}}
	if o.Dir == "" || o.FromBase {
		g.dir.Dir = "."
	}
	for _, glob := range o.Paths {
		if left, not := strings.CutPrefix(glob, "!"); not {
			g.out = append(g.out, left)
		} else {
			g.in = append(g.in, glob)
		}
	}
	return g
}

// match tells whether the output has the file.
func (g globs) match(path string) bool {
	has := func(glob string) bool { return covers(glob, path) }
	return slices.ContainsFunc(g.in, has) && !slices.ContainsFunc(g.out, has)
}

// covers tells whether the glob matches the file or a directory it is in.
func covers(glob, path string) bool {
	return doublestar.MatchUnvalidated(glob, path) || doublestar.MatchUnvalidated(glob+"/**", path)
}

// reach tells whether files in the directory may be wanted.
func (g globs) reach(dir string) bool {
	return !slices.ContainsFunc(g.out, func(glob string) bool { return covers(glob, dir) }) &&
		slices.ContainsFunc(g.in, func(glob string) bool { return reaches(glob, dir) })
}

func reaches(glob, dir string) bool {
	if dir == "." || strings.Contains(glob, "{") {
		return true // braces may have slashes: not looked at more closely
	}
	parts := strings.Split(glob, "/")
	for i, name := range strings.Split(dir, "/") {
		if i == len(parts) || parts[i] == "**" {
			return true
		}
		if !doublestar.MatchUnvalidated(parts[i], name) {
			return false
		}
	}
	return true
}

// roots are where the files of the output are looked for.
func (g globs) roots() []Root {
	roots := make([]Root, len(g.in))
	for i, glob := range g.in {
		roots[i] = g.dir
		roots[i].Path = glob
		if strings.ContainsAny(glob, `*?[{\`) {
			roots[i].Path, _ = doublestar.SplitPattern(glob)
		}
	}
	return roots
}

// widest are the roots without those in others of them.
func widest(roots []Root) []Root {
	var kept []Root
	for i, r := range roots {
		if !slices.ContainsFunc(roots[:i], func(o Root) bool { return o.has(r) }) &&
			!slices.ContainsFunc(roots[i+1:], func(o Root) bool { return o != r && o.has(r) }) {
			kept = append(kept, r)
		}
	}
	return kept
}
