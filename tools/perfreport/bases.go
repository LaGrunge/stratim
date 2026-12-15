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
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

func runBases(args []string) error {
	fs := flag.NewFlagSet("bases", flag.ExitOnError)
	out := fs.String("out", "", "the file of the list of bases")
	mainCommit := fs.String("main", "", "a pull request's: the whole commit of main")
	night := fs.Bool("night", false, "a night's: the weekly base from the Stratim API, and the anchor")
	anchorPath := fs.String("anchor", "scripts/perf-anchor", "the file of the anchor's commit")
	cron := fs.String("cron", "", "the cron of the night, as perf-bench/nightly")
	branch := fs.String("branch", "main", "the branch of the nights")
	names := fs.Bool("names", false, "prints the names of the bases of the list FILE, a line each")
	commitOf := fs.String("commit", "", "prints the commit of the base of this name of the list FILE")
	parse(fs, args)
	if *names || *commitOf != "" {
		return readList(os.Stdout, fs.Args(), *names, *commitOf)
	}
	var l baseList
	switch {
	case *out == "" || *night == (*mainCommit != ""):
		return errors.New("bases needs -out, and -main or -night")
	case !*night:
		if !sha.MatchString(*mainCommit) {
			return fmt.Errorf("-main: %q is not a whole commit", *mainCommit)
		}
		b, _ := newBase(baseMain, *mainCommit)
		l = baseList{bases: []base{b}}
	default:
		if *cron == "" {
			return errors.New("a night needs -cron")
		}
		anchor, err := readAnchor(*anchorPath)
		if err != nil {
			return err
		}
		find, repo, err := apiFinder(os.Getenv)
		if err != nil {
			return err
		}
		if l, err = nightBases(os.Stdout, find, repo, *cron, *branch, anchor, *anchorPath, time.Now()); err != nil {
			return err
		}
	}
	f, err := os.Create(*out)
	if err != nil {
		return err
	}
	if err := l.write(f); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// readAnchor reads the anchor's commit from its file: the first line that
// is not blank nor a comment (#).
func readAnchor(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		if !sha.MatchString(text) {
			return "", fmt.Errorf("%s: %q is not a whole commit", path, text)
		}
		return text, nil
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("%s: no commit", path)
}

// readList prints what the scripts read of a list of bases, whose grammar
// is perfreport's alone: the names of its bases, or the commit of one.
func readList(w io.Writer, args []string, names bool, commitOf string) error {
	if len(args) != 1 || names == (commitOf != "") {
		return errors.New("bases -names FILE, or bases -commit NAME FILE")
	}
	l, err := readBaseList(args[0])
	if err != nil {
		return err
	}
	for _, b := range l.bases {
		switch {
		case names:
			if _, err := fmt.Fprintln(w, b.name); err != nil {
				return err
			}
		case b.name == commitOf:
			_, err := fmt.Fprintln(w, b.commit)
			return err
		}
	}
	if names {
		return nil
	}
	return fmt.Errorf("%s: no base %s", args[0], commitOf)
}
