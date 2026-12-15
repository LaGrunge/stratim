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
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

const (
	// WeeklyAge is how old the weekly base is at least: the night of a
	// week ago, whatever minutes late its cron started.
	weeklyAge = 7*24*time.Hour - 12*time.Hour
	// The green nights are read basesPageSize a page, basesMaxPages pages
	// at most.
	basesPageSize = 100
	basesMaxPages = 10
	// The API is given apiTimeout a request.
	apiTimeout = 30 * time.Second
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
// Main is a pull request's base, alone; weekly and anchor a night's.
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
	if !l.night && len(seen) > 1 {
		return baseList{}, errors.New("main, a pull request's base, with a night's")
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

// findPipelines reads a page of pipelines, as API v2 does.
type findPipelines func(woodpecker.PipelineFindOptions) (*woodpecker.PipelinePage, error)

// weekly is the last green night of the cron on the branch that is a week
// old or older; nil and why if there is none.
func weekly(find findPipelines, repo, cron, branch string, now time.Time) (*woodpecker.PipelineView, string, error) {
	cutoff := now.Add(-weeklyAge)
	opt := woodpecker.PipelineFindOptions{
		Repo: repo, Cron: cron, Branch: branch, Events: []string{"cron"}, Statuses: []string{"success"}, Limit: basesPageSize,
	}
	for range basesMaxPages {
		page, err := find(opt)
		if err != nil {
			return nil, "", err
		}
		for i := range page.Items {
			p := &page.Items[i]
			// the API filters them; checked here too, so that a server that
			// ignored a filter gives no wrong base
			if p.Cron != cron || p.Trigger != "cron" || p.Status != "success" || p.Branch != branch || !sha.MatchString(p.Commit) {
				continue
			}
			if !p.CreatedAt.IsZero() && !p.CreatedAt.After(cutoff) {
				return p, "", nil
			}
		}
		if page.NextCursor == "" {
			return nil, fmt.Sprintf("no green night of %s on %s a week old or older", cron, branch), nil
		}
		opt.Cursor = page.NextCursor
	}
	return nil, fmt.Sprintf("no green night of %s on %s a week old or older within its newest %d green nights",
		cron, branch, basesPageSize*basesMaxPages), nil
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

// apiFinder reads pipelines from API v2 of the Stratim API that
// STRATIM_API_URL and STRATIM_API_TOKEN tell, of the repo CI_REPO_ID. A
// night needs it: without it, an error.
func apiFinder(getenv func(string) string) (findPipelines, string, error) {
	var missing []string
	get := func(name string) string {
		v := getenv(name)
		if v == "" {
			missing = append(missing, name)
		}
		return v
	}
	url, token, repo := get("STRATIM_API_URL"), get("STRATIM_API_TOKEN"), get("CI_REPO_ID")
	if len(missing) > 0 {
		return nil, "", fmt.Errorf("the weekly base is read from the Stratim API: %s not set", strings.Join(missing, ", "))
	}
	c := oauth2.NewClient(context.Background(), oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token}))
	c.Timeout = apiTimeout
	client := woodpecker.NewClient(strings.TrimRight(url, "/"), c)
	return func(opt woodpecker.PipelineFindOptions) (*woodpecker.PipelinePage, error) {
		page, err := client.PipelineFind(opt)
		if err != nil {
			return nil, fmt.Errorf("the green nights of repository %s: %w", repo, err)
		}
		return page, nil
	}, repo, nil
}

func runBases(args []string) error {
	fs := flag.NewFlagSet("bases", flag.ExitOnError)
	out := fs.String("out", "", "the file of the list of bases")
	mainCommit := fs.String("main", "", "a pull request's: the whole commit of main")
	night := fs.Bool("night", false, "a night's: the weekly base from the Stratim API, and the anchor")
	anchorPath := fs.String("anchor", "scripts/perf-anchor", "the file of the anchor's commit")
	cron := fs.String("cron", "", "the cron of the night, as perf-bench/nightly")
	branch := fs.String("branch", "main", "the branch of the nights")
	parse(fs, args)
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
		fmt.Printf("base main: %s\n", *mainCommit)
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

// nightBases are the bases of a night of the cron: the weekly base found
// with find, or why there is none, and the anchor; told to w.
func nightBases(w io.Writer, find findPipelines, repo, cron, branch, anchor, anchorPath string, now time.Time) (baseList, error) {
	l := baseList{night: true, cron: cron, absent: make(map[string]string)}
	week, why, err := weekly(find, repo, cron, branch, now)
	if err != nil {
		return baseList{}, err
	}
	if week != nil {
		fmt.Fprintf(w, "weekly base: %s, the green night #%d of %s of %s\n", week.Commit[:shaLen], week.Number, cron,
			week.CreatedAt.UTC().Format("2006-01-02 15:04 MST"))
		b, _ := newBase(baseWeekly, week.Commit)
		l.bases = append(l.bases, b)
	} else {
		fmt.Fprintf(w, "warning: no weekly base: %s; the night compares with the anchor only\n", why)
		l.absent[baseWeekly] = why
	}
	fmt.Fprintf(w, "anchor: %s, of %s\n", anchor[:shaLen], anchorPath)
	b, _ := newBase(baseAnchor, anchor)
	l.bases = append(l.bases, b)
	return l, nil
}
