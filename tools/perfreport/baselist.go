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

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

// sha is a whole commit.
var sha = regexp.MustCompile(`^[0-9a-f]{40}$`)

// The list of bases, the file "bases" scripts/perf-bases.sh has perfreport
// bases write, and perfreport bench|ui -runs read. A line each:
//
//	main|weekly|anchor <commit>  a base, its whole commit
//	none <name> <why>            a base of the night not measured, and why
//	cron <name>                  the cron of the night
//
// Main is a pull request's base, alone; weekly and anchor a night's, whose
// list has its cron, and the anchor or why it has none.
type baseList struct {
	bases []base
	// night tells the bases are a night's
	night bool
	cron  string
	// absent are the bases of the night not measured, by name, and why
	absent map[string]string
}

// write writes the list as perfreport bench|ui read it.
func (l baseList) write(w io.Writer) error {
	var b strings.Builder
	if l.cron != "" {
		fmt.Fprintf(&b, "cron %s\n", l.cron)
	}
	for _, name := range []string{baseMain, baseWeekly, baseAnchor} {
		if why, ok := l.absent[name]; ok {
			fmt.Fprintf(&b, "none %s %s\n", name, why)
		}
		for _, x := range l.bases {
			if x.name == name {
				fmt.Fprintf(&b, "%s %s\n", x.name, x.commit)
			}
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// parseBaseList reads a list of bases, and refuses one that is not whole:
// a commit that is not whole, a base twice, main with a night's bases.
func parseBaseList(r io.Reader) (baseList, error) {
	l := baseList{absent: make(map[string]string)}
	seen := make(map[string]bool)
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" {
			continue
		}
		word, rest, _ := strings.Cut(text, " ")
		rest = strings.TrimSpace(rest)
		bad := func(format string, args ...any) (baseList, error) {
			return baseList{}, fmt.Errorf("line %d: %s", n, fmt.Sprintf(format, args...))
		}
		switch word {
		case "cron":
			if rest == "" || l.cron != "" {
				return bad("one cron, named")
			}
			l.cron = rest
			continue
		case "none":
			name, why, _ := strings.Cut(rest, " ")
			if name != baseWeekly && name != baseAnchor {
				return bad("none of %q: want weekly or anchor", name)
			}
			if seen[name] {
				return bad("the %s base twice", name)
			}
			if why = strings.TrimSpace(why); why == "" {
				return bad("none %s: why?", name)
			}
			seen[name], l.absent[name] = true, why
			continue
		}
		if seen[word] {
			return bad("the %s base twice", word)
		}
		if !sha.MatchString(rest) {
			return bad("the %s base: %q is not a whole commit", word, rest)
		}
		b, err := newBase(word, rest)
		if err != nil {
			return bad("%v", err)
		}
		seen[word] = true
		l.bases = append(l.bases, b)
	}
	if err := sc.Err(); err != nil {
		return baseList{}, err
	}
	if len(l.bases) == 0 {
		return baseList{}, errors.New("no base")
	}
	l.night = !seen[baseMain]
	switch {
	case !l.night && len(seen) > 1:
		return baseList{}, errors.New("main, a pull request's base, with a night's")
	case !l.night && l.cron != "":
		return baseList{}, errors.New("a cron with main, a pull request's base")
	case l.night && l.cron == "":
		return baseList{}, errors.New("a night's list without its cron")
	case l.night && !seen[baseAnchor]:
		// the anchor is measured every night, or told why not
		return baseList{}, errors.New("a night's list without its anchor")
	}
	return l, nil
}

// readBaseList reads the list of bases from a file.
func readBaseList(path string) (baseList, error) {
	f, err := os.Open(path)
	if err != nil {
		return baseList{}, err
	}
	defer f.Close()
	l, err := parseBaseList(f)
	if err != nil {
		return baseList{}, fmt.Errorf("%s: %w", path, err)
	}
	return l, nil
}
