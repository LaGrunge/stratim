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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/tools/perfreport/metric"
)

// marker is how the speed comment of a pull request is found again. It ends in
// -report, as the marker of any report of a CI: the server does not take the
// comment for an answer in the review.
const marker = "<!-- stratim-perf-report -->"

const (
	// A value from wholeFrom on is told without decimals.
	wholeFrom = 1000
	// A commit is told by its first shaLen digits.
	shaLen = 10
	// The comments of a pull request are read pageSize a page, maxPages at
	// most.
	pageSize = 100
	maxPages = 20
	// GitHub is given httpTimeout a request, commentTimeout in all.
	httpTimeout    = 30 * time.Second
	commentTimeout = 2 * time.Minute
	// Of an error GitHub answers, errorBytes are told.
	errorBytes = 512
)

// readMetrics reads the measures of the *.json files of dir, by file name.
func readMetrics(dir string) ([]metric.Metric, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	slices.Sort(paths)
	var ms []metric.Metric
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var f metric.File
		if err := json.Unmarshal(data, &f); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		ms = append(ms, f.Metrics...)
	}
	return ms, nil
}

// num tells a value to three significant digits, with its unit.
func num(v float64, unit string) string {
	s := fmt.Sprintf("%.3g", v)
	if v >= wholeFrom {
		s = fmt.Sprintf("%.0f", v)
	}
	if unit == "" {
		return s
	}
	return s + " " + unit
}

// verdict is what a measure tells, in a word or two.
func verdict(m metric.Metric) string {
	switch {
	case m.Excused() && !m.Regressed():
		return "over budget as main"
	case m.OverBudget() && !m.Excused():
		return "**over budget**"
	case m.Regressed():
		return "**slower than " + baseWord(m) + "**"
	}
	return "ok"
}

// versus tells the base of a measure and the change from it.
func versus(m metric.Metric) string {
	if m.Base == nil {
		return ""
	}
	s := num(*m.Base, m.Unit)
	if *m.Base > 0 {
		s += fmt.Sprintf(" (%+.0f %%", (m.Value/(*m.Base)-1)*100) //nolint:mnd // per cent
		if !m.Significant {
			s += ", noise"
		}
		s += ")"
	}
	return s
}

// line is a measure on one line, for the log of the step.
func line(m metric.Metric) string {
	s := fmt.Sprintf("%-8s %s: %s", verdict(m), m.Name, num(m.Value, m.Unit))
	if v := versus(m); v != "" {
		s += " vs " + baseLabel(m) + " " + v
	}
	if m.Budget > 0 {
		s += " (budget " + num(m.Budget, m.Unit) + ")"
	}
	return strings.ReplaceAll(s, "*", "")
}

// section is the Markdown of the measures of a workflow, between its
// markers.
func section(name string, ms []metric.Metric, sha, url string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<!-- section %s -->\n### %s\n\n", name, name)
	switch {
	case url != "" && sha != "":
		fmt.Fprintf(&b, "[%s](%s)\n\n", sha, url)
	case sha != "":
		fmt.Fprintf(&b, "%s\n\n", sha)
	}
	if len(ms) == 0 {
		b.WriteString("Nothing measured: see the log of the workflow.\n")
	} else {
		b.WriteString("| | measure | this pull request | main | budget |\n|---|---|---|---|---|\n")
		for _, m := range ms {
			budget := ""
			if m.Budget > 0 {
				budget = num(m.Budget, m.Unit)
			}
			name := m.Name
			if m.BaseName != "" && m.BaseName != baseMain {
				// a night's: a row a base
				name += " vs " + baseLabel(m)
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", verdict(m), name, num(m.Value, m.Unit), versus(m), budget)
		}
	}
	fmt.Fprintf(&b, "<!-- /section %s -->\n", name)
	return b.String()
}

// withSection is the comment body with the section of name put in place
// of the one it had, or after the others; sections stay in name order.
func withSection(body, name, sec string) string {
	if !strings.HasPrefix(body, marker) {
		body = marker + "\n## Speed\n\nMeasured by the perf workflows; budgets and the comparison with main in `.woodpecker/perf.jsonnet`.\n\n"
	}
	open, end := "<!-- section "+name+" -->", "<!-- /section "+name+" -->\n"
	if i := strings.Index(body, open); i >= 0 {
		if j := strings.Index(body[i:], end); j >= 0 {
			return body[:i] + sec + body[i+j+len(end):]
		}
	}
	// before the first section of a later name
	for i := 0; ; {
		k := strings.Index(body[i:], "<!-- section ")
		if k < 0 {
			break
		}
		at := i + k
		rest := body[at+len("<!-- section "):]
		if other, _, ok := strings.Cut(rest, " -->"); ok && other > name {
			return body[:at] + sec + "\n" + body[at:]
		}
		i = at + 1
	}
	return strings.TrimRight(body, "\n") + "\n\n" + sec
}

func runComment(args []string) error {
	fs := flag.NewFlagSet("comment", flag.ExitOnError)
	in := fs.String("in", "", "the directory of the measures")
	name := fs.String("section", "", "the section of the comment, the workflow's")
	parse(fs, args)
	if *in == "" || *name == "" {
		return errors.New("comment needs -in and -section")
	}
	ms, err := readMetrics(*in)
	if err != nil {
		return err
	}
	return tell(ms, *name, os.Getenv("PERF_GITHUB_TOKEN"))
}

// runPlugin is comment as a plugin step, its settings as plugins get them.
func runPlugin() error {
	in, name := os.Getenv("PLUGIN_IN"), os.Getenv("PLUGIN_SECTION")
	if in == "" || name == "" {
		return errors.New("the plugin needs the settings in and section")
	}
	ms, err := readMetrics(in)
	if err != nil {
		return err
	}
	return tell(ms, name, os.Getenv("PLUGIN_TOKEN"))
}

// githubAPI is where comments are written: never another host, whatever
// the environment says, as the token goes with them.
const githubAPI = "https://api.github.com"

// tell prints the section of the measures and puts it in the pull
// request's comment, with the token; it fails when a measure failed.
func tell(ms []metric.Metric, name, token string) error {
	sha := os.Getenv("CI_COMMIT_SHA")
	if len(sha) > shaLen {
		sha = sha[:shaLen]
	}
	sec := section(name, ms, sha, os.Getenv("CI_PIPELINE_URL"))
	fmt.Print(sec)

	pull, repo := os.Getenv("CI_COMMIT_PULL_REQUEST"), os.Getenv("CI_REPO")
	switch {
	case pull == "":
		fmt.Println("not a pull request: no comment")
	case token == "" || repo == "":
		fmt.Println("no token or CI_REPO: no comment")
	default:
		gh := &github{api: githubAPI, token: token, repo: repo, client: direct()}
		ctx, cancel := context.WithTimeout(context.Background(), commentTimeout)
		defer cancel()
		if err := gh.upsert(ctx, pull, name, sec); err != nil {
			// the measures stand without the comment: the log tells them
			fmt.Fprintln(os.Stderr, "perfreport: the comment was not written:", err)
		}
	}
	for _, m := range ms {
		if m.Failed() {
			return errFailed
		}
	}
	return nil
}

// github writes the speed comment of a pull request.
type github struct {
	api, token, repo string
	client           *http.Client
}

type ghComment struct {
	ID   int64  `json:"id"`
	Body string `json:"body"`
}

// upsert puts the section in the pull request's speed comment, made if
// there is none.
func (g *github) upsert(ctx context.Context, pull, name, sec string) error {
	found, err := g.find(ctx, pull)
	if err != nil {
		return err
	}
	if found == nil {
		return g.do(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/issues/%s/comments", g.repo, pull), withSection("", name, sec), nil)
	}
	return g.do(ctx, http.MethodPatch, fmt.Sprintf("/repos/%s/issues/comments/%d", g.repo, found.ID), withSection(found.Body, name, sec), nil)
}

// find is the speed comment of the pull request, nil if none.
func (g *github) find(ctx context.Context, pull string) (*ghComment, error) {
	for page := 1; page <= maxPages; page++ {
		var cs []ghComment
		if err := g.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/issues/%s/comments?per_page=%d&page=%d", g.repo, pull, pageSize, page), "", &cs); err != nil {
			return nil, err
		}
		for i := range cs {
			if strings.HasPrefix(cs[i].Body, marker) {
				return &cs[i], nil
			}
		}
		if len(cs) < pageSize {
			break
		}
	}
	return nil, nil
}

func (g *github) do(ctx context.Context, method, path, body string, out any) error {
	var rd io.Reader
	if body != "" {
		data, err := json.Marshal(map[string]string{"body": body})
		if err != nil {
			return err
		}
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(g.api, "/")+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusMultipleChoices {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, errorBytes))
		return fmt.Errorf("%s %s: %s %s", method, path, resp.Status, bytes.TrimSpace(msg))
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// direct is a client that never goes through a proxy: the token goes to
// GitHub and nowhere else.
func direct() *http.Client {
	tr, _ := http.DefaultTransport.(*http.Transport)
	tr = tr.Clone()
	tr.Proxy = nil
	return &http.Client{Timeout: httpTimeout, Transport: tr}
}
