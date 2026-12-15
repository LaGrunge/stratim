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
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

const (
	// WeeklyAge is how old the weekly base is at least: the night of a
	// week ago, whatever minutes late its cron started.
	weeklyAge = 7*24*time.Hour - 12*time.Hour
	// The green nights are read basesPageSize a page, basesMaxPages at
	// most.
	basesPageSize = 50
	basesMaxPages = 10
	// The API is given apiTimeout a request.
	apiTimeout = 30 * time.Second
)

// sha is a whole commit.
var sha = regexp.MustCompile(`^[0-9a-f]{40}$`)

// listPipelines lists the pipelines of the repository, as the API does.
type listPipelines func(woodpecker.PipelineListOptions) ([]*woodpecker.Pipeline, error)

// weekly is the last green night of the cron on the branch that is a week
// old or older, nil if there is none.
func weekly(list listPipelines, cron, branch string, now time.Time) (*woodpecker.Pipeline, error) {
	opt := woodpecker.PipelineListOptions{
		Branch: branch, Events: []string{"cron"}, Status: "success", Before: now.Add(-weeklyAge), PerPage: basesPageSize,
	}
	for page := 1; page <= basesMaxPages; page++ {
		opt.Page = page
		ps, err := list(opt)
		if err != nil {
			return nil, err
		}
		for _, p := range ps {
			// the API filters by event, status and branch; checked here too,
			// so that a server that ignored a filter gives no wrong base
			if p.Cron == cron && p.Event == "cron" && p.Status == "success" && p.Branch == branch && sha.MatchString(p.Commit) {
				return p, nil
			}
		}
		if len(ps) < basesPageSize {
			break
		}
	}
	return nil, nil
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

// writeBases writes the night's bases as scripts/perf-bases.sh lists them:
// "weekly <commit>" when there is a weekly base, else a note that there is
// none and why, and "anchor <commit>".
func writeBases(w io.Writer, week *woodpecker.Pipeline, noWeek, cron, anchor, anchorPath string) error {
	var err error
	write := func(format string, args ...any) {
		if err == nil {
			_, err = fmt.Fprintf(w, format+"\n", args...)
		}
	}
	if week != nil {
		write("# weekly base: %s, the green night #%d of %s of %s", week.Commit[:shaLen], week.Number, cron,
			time.Unix(week.Created, 0).UTC().Format("2006-01-02 15:04 MST"))
		write("%s %s", baseWeekly, week.Commit)
	} else {
		write("# no weekly base: %s; compared with the anchor only", noWeek)
	}
	write("# anchor: %s, of %s", anchor[:shaLen], anchorPath)
	write("%s %s", baseAnchor, anchor)
	return err
}

// apiLister lists pipelines from the Stratim API, as STRATIM_API_URL,
// STRATIM_API_TOKEN and CI_REPO_ID tell; nil without STRATIM_API_URL.
func apiLister(getenv func(string) string) (listPipelines, error) {
	url := getenv("STRATIM_API_URL")
	if url == "" {
		return nil, nil
	}
	token, repo := getenv("STRATIM_API_TOKEN"), getenv("CI_REPO_ID")
	if token == "" || repo == "" {
		return nil, errors.New("STRATIM_API_URL needs STRATIM_API_TOKEN and CI_REPO_ID")
	}
	id, err := strconv.ParseInt(repo, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("CI_REPO_ID: %w", err)
	}
	c := oauth2.NewClient(context.Background(), oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token}))
	c.Timeout = apiTimeout
	client := woodpecker.NewClient(strings.TrimRight(url, "/"), c)
	return func(opt woodpecker.PipelineListOptions) ([]*woodpecker.Pipeline, error) {
		ps, err := client.PipelineList(id, opt)
		if err != nil {
			return nil, fmt.Errorf("the green nights of repository %d: %w", id, err)
		}
		return ps, nil
	}, nil
}

func runBases(args []string) error {
	fs := flag.NewFlagSet("bases", flag.ExitOnError)
	anchorPath := fs.String("anchor", "scripts/perf-anchor", "the file of the anchor's commit")
	cron := fs.String("cron", "", "the cron of the night, as perf-bench/nightly")
	branch := fs.String("branch", "main", "the branch of the nights")
	parse(fs, args)
	if *cron == "" {
		return errors.New("bases needs -cron")
	}
	anchor, err := readAnchor(*anchorPath)
	if err != nil {
		return err
	}
	list, err := apiLister(os.Getenv)
	if err != nil {
		return err
	}
	return bases(os.Stdout, list, *cron, *branch, anchor, *anchorPath, time.Now())
}

// bases writes the bases of a night of the cron to w: the weekly base from
// list (none without it, told so) and the anchor.
func bases(w io.Writer, list listPipelines, cron, branch, anchor, anchorPath string, now time.Time) error {
	if list == nil {
		return writeBases(w, nil, "STRATIM_API_URL is not set", cron, anchor, anchorPath)
	}
	week, err := weekly(list, cron, branch, now)
	if err != nil {
		return err
	}
	return writeBases(w, week, fmt.Sprintf("no green night of %s on %s a week old or older", cron, branch), cron, anchor, anchorPath)
}
