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
	"context"
	"fmt"
	"io"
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
