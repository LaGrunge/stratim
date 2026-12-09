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

package watch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/common"
	"go.woodpecker-ci.org/woodpecker/v3/cli/internal"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// defaultCauseWait is how long to wait for the cause of a failure by
// default.
const defaultCauseWait = 10 * time.Second

// maxArgs are the repository and the pipeline.
const maxArgs = 2

// Command is "pipeline watch". It tells its own failures, also the ones
// before it runs, of the logger, the server and the token or the usage: the
// error, then the verdict.
var Command = common.OwnFailures(&cli.Command{
	Name:      "watch",
	Usage:     "follow a pipeline, one line per event, and exit with how it went",
	ArgsUsage: "<repo-id|repo-full-name> [pipeline-number|last]",
	Description: `Follows the events of a pipeline over /api/v2 until the condition of --exit-on is met.
The pipeline is the one of the number, the latest one, or the latest one of a pull
request, a commit or a branch with --pr, --commit or --branch. Right after a push,
--pr and --branch find the newest pipeline that exists, the one of the commit before
until the new one comes: --commit waits for the pipeline of the commit itself.

Exit codes: 0 the pipeline succeeded, or ended without failing with --exit-on failed;
1 it failed or timed out, or with --exit-on failed a step or workflow failed before its end;
2 it ended killed, canceled, declined or in an error; 3 a wrong usage, a server that
cannot be reached, does not serve /api/v2 or refuses the login; 4 --timeout passed;
5 with --exit-on stalled a step wrote nothing to its log for longer than its stall_after;
130 interrupted. The last line of the output, also of stdout and stderr together, is the
verdict: END, MET, WAIT or ERROR and why.`,
	Action: run,
	OnUsageError: func(_ context.Context, c *cli.Command, err error, _ bool) error {
		return failedBeforeRun(c, err)
	},
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:  "exit-on",
			Usage: "exit when the pipeline finished, on the first failure that is not ignored, or on a step that stalled (finished|failed|stalled)",
			Value: ExitOnFinished,
		},
		&cli.StringFlag{
			Name:  "level",
			Usage: "a line per event, or the summary of the pipeline when it changed (line|summary)",
			Value: LevelLine,
		},
		&cli.StringFlag{
			Name:  "severity",
			Usage: "the least severity of the events printed (debug|info|notice|warning|error)",
			Value: woodpecker.SeverityNotice.String(),
		},
		&cli.DurationFlag{
			Name:  "timeout",
			Usage: "how long to watch at most, 0 for no limit",
		},
		&cli.StringFlag{
			Name:  "pr",
			Usage: "watch the latest pipeline of the pull request with this number",
		},
		&cli.StringFlag{
			Name:  "commit",
			Usage: "watch the latest pipeline of the commit, its sha or the start of it",
		},
		&cli.StringFlag{
			Name:  "branch",
			Usage: "watch the latest pipeline of the branch",
		},
		&cli.DurationFlag{
			Name:  "cause-wait",
			Usage: "with --exit-on failed, how long to wait for the cause of the failure found in the log",
			Value: defaultCauseWait,
		},
	},
}, failedBeforeRun)

// failedBeforeRun ends a watch that failed before it ran.
func failedBeforeRun(c *cli.Command, err error) error {
	return failed(c, ExitError, err.Error())
}

func run(ctx context.Context, c *cli.Command) error {
	opt, err := parseOptions(c)
	if err != nil {
		return failed(c, ExitError, err.Error())
	}
	// the timeout and Ctrl-C bound the lookups too
	ctx, cancel := withTimeout(ctx, opt.Timeout)
	defer cancel()
	client, err := internal.NewClient(ctx, c)
	if err != nil {
		return failed(c, ExitError, describe(err))
	}
	find := Find{PullRequest: c.String("pr"), Commit: c.String("commit"), Branch: c.String("branch")}
	opt.MaxBackoff, opt.RetryBudget = commandMaxBackoff, commandRetryBudget
	opt.served = newServedTracker(opt.RetryBudget)
	target, err := resolveContext(ctx, client, c.Args().First(), c.Args().Get(1), find, opt.served, c.Root().ErrWriter)
	if err != nil {
		code, err := exitFor(ctx, opt.Timeout, err)
		return failed(c, code, err.Error())
	}

	opt.Out, opt.Err = c.Root().Writer, c.Root().ErrWriter
	opt.Location = time.Local
	// Watch prints its error before its verdict
	if code, _ := Watch(ctx, client, target, opt); code != ExitSuccess {
		return cli.Exit("", code)
	}
	return nil
}

// failed ends a watch that could not start: the error first, on the
// standard error, then the verdict, so that the verdict is the last line
// also of both written to one file. The error goes to no other place.
func failed(c *cli.Command, code int, msg string) error {
	if msg != "" {
		fmt.Fprintln(c.Root().ErrWriter, msg)
	}
	fmt.Fprintln(c.Root().Writer, undecided(code, ""))
	return cli.Exit("", code)
}

// resolveContext is resolve, given up on when the context ends: the
// lookups of the client take no context. A commit with no pipeline yet, just
// pushed, is looked up again every findEvery for findWait at most from the
// first lookup that found none: the pipeline comes once the forge's webhook
// did. A lookup that failed on the way, a server that cannot be reached or
// answers 5xx, is tried again with backoff for transientWait of failures in
// a row at most, however long the timeout, and as the context ends sooner;
// once API v2 answered a lookup of the pipelines, a 404 without an error of
// API v2 too: a proxy answers it while the server behind it is recreated.
func resolveContext(ctx context.Context, client woodpecker.Client, repoArg, pipelineArg string, find Find,
	served *servedTracker, errOut io.Writer,
) (Target, error) {
	type resolved struct {
		target Target
		err    error
	}
	// failingSince is the first of the failures in a row, findStart the
	// first lookup that found no pipeline; zero until then
	var failingSince, findStart time.Time
	failures := 0
	for {
		done := make(chan resolved, 1)
		go func() {
			target, err := resolve(client, repoArg, pipelineArg, find, served)
			done <- resolved{target, err}
		}()
		var got resolved
		select {
		case <-ctx.Done():
			return Target{}, ctx.Err()
		case got = <-done:
		}
		retry := transient(got.err, served)
		if !retry {
			failingSince, failures = time.Time{}, 0
		}
		if got.err == nil {
			return got.target, nil
		}
		if errors.Is(got.err, errNoPipeline) && findStart.IsZero() {
			findStart = time.Now()
		}
		var delay time.Duration
		switch {
		case retry:
			if failures == 0 {
				failingSince = time.Now()
			}
			failures++
			delay = woodpecker.EventsBackoff(transientEvery, failures, transientMaxDelay)
			if time.Since(failingSince)+delay > transientWait {
				return got.target, got.err
			}
			fmt.Fprintf(errOut, "the lookup failed on the way (%s), trying again in %s\n", describe(got.err), delay)
		case errors.Is(got.err, errNoPipeline) && find.Commit != "" && time.Since(findStart)+findEvery <= findWait:
			delay = findEvery
			fmt.Fprintf(errOut, "no pipeline of %s yet, looking again in %s\n", find, findEvery)
		case errors.Is(got.err, errNoPipeline) && find.Commit != "":
			return got.target, fmt.Errorf("no pipeline of %s after %s: CI skipped for it, or the webhook is late", find, minutes(findWait))
		default:
			return got.target, got.err
		}
		select {
		case <-ctx.Done():
			return Target{}, ctx.Err()
		case <-time.After(delay):
		}
	}
}

// transient tells whether a lookup failed on the way and may work when tried
// again: a server that cannot be reached, drops the connection, times out,
// or answers 408, 429 or 5xx; once API v2 served the watch, a 404 without
// an error of API v2 too. A refusal such as 401, 403 or another 404, a
// redirect elsewhere and a wrong usage are not.
func transient(err error, served *servedTracker) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if _, ok := errors.AsType[*woodpecker.RedirectError](err); ok {
		return false
	}
	if _, ok := errors.AsType[*woodpecker.ClientError](err); ok {
		return served.retryable(err)
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) {
		return true
	}
	if dnsErr, ok := errors.AsType[*net.DNSError](err); ok {
		return dnsErr.IsTemporary || dnsErr.IsTimeout
	}
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		return true
	}
	_, ok := errors.AsType[*net.OpError](err)
	return ok
}

// How often and how long a commit with no pipeline yet is looked up, and a
// lookup that failed on the way is tried again, whatever the timeout.
var (
	findEvery         = 3 * time.Second
	findWait          = 2 * time.Minute
	transientEvery    = time.Second
	transientMaxDelay = 15 * time.Second
	transientWait     = 2 * time.Minute
)

// How the command reconnects and checks again: the defaults of Watch when
// zero.
var (
	commandMaxBackoff  time.Duration
	commandRetryBudget time.Duration
)

// minutes is a duration of whole minutes as 2m, any other as Go writes it.
func minutes(d time.Duration) string {
	if d > 0 && d%time.Minute == 0 {
		return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
	}
	return d.String()
}

// errNoPipeline is a lookup that found no pipeline.
var errNoPipeline = errors.New("no pipeline")

func parseOptions(c *cli.Command) (Options, error) {
	opt := Options{
		ExitOn:    c.String("exit-on"),
		Level:     c.String("level"),
		Timeout:   c.Duration("timeout"),
		CauseWait: c.Duration("cause-wait"),
	}
	if opt.ExitOn != ExitOnFinished && opt.ExitOn != ExitOnFailed && opt.ExitOn != ExitOnStalled {
		return opt, fmt.Errorf("--exit-on: want %s, %s or %s, not %q", ExitOnFinished, ExitOnFailed, ExitOnStalled, opt.ExitOn)
	}
	if opt.Level != LevelLine && opt.Level != LevelSummary {
		return opt, fmt.Errorf("--level: want %s or %s, not %q", LevelLine, LevelSummary, opt.Level)
	}
	severity, err := woodpecker.ParseEventSeverity(c.String("severity"))
	if err != nil {
		return opt, fmt.Errorf("--severity: %w", err)
	}
	opt.Severity = severity
	if opt.Timeout < 0 || opt.CauseWait < 0 {
		return opt, errors.New("--timeout and --cause-wait cannot be negative")
	}
	if c.Args().Len() > maxArgs {
		return opt, errors.New("want a repository and a pipeline number or last")
	}
	return opt, nil
}

// Find selects the latest pipeline of a pull request, a commit or a branch;
// the zero Find none.
type Find struct {
	PullRequest, Commit, Branch string
}

func (f Find) set() bool { return f.PullRequest != "" || f.Commit != "" || f.Branch != "" }

func (f Find) String() string {
	var parts []string
	for _, p := range [][2]string{{"pull request", f.PullRequest}, {"commit", f.Commit}, {"branch", f.Branch}} {
		if p[1] != "" {
			parts = append(parts, p[0]+" "+p[1])
		}
	}
	return strings.Join(parts, ", ")
}

// resolve looks up the pipeline of a repository by its number, the latest
// one with "last" or none, or the latest one find selects. Only the lookup
// of API v2, of find, marks the watch served.
func resolve(client woodpecker.Client, repoArg, pipelineArg string, find Find, served *servedTracker) (Target, error) {
	if find.set() {
		if pipelineArg != "" {
			return Target{}, errors.New("give a pipeline number or --pr, --commit, --branch, not both")
		}
		return resolveFind(client, repoArg, find, served)
	}
	repoID, err := internal.ParseRepo(client, repoArg)
	if err != nil {
		return Target{}, err
	}
	var number int64
	if pipelineArg == "" || pipelineArg == "last" {
		last, err := client.PipelineLast(repoID, woodpecker.PipelineLastOptions{})
		if err != nil {
			return Target{}, fmt.Errorf("cannot find the latest pipeline: %w", err)
		}
		number = last.Number
	} else {
		number, err = strconv.ParseInt(pipelineArg, 10, 64)
		if err != nil || number <= 0 {
			return Target{}, fmt.Errorf("want a pipeline number or last, not %q", pipelineArg)
		}
	}
	pipeline, err := client.Pipeline(repoID, number)
	if err != nil {
		return Target{}, fmt.Errorf("cannot find pipeline %d: %w", number, err)
	}

	name := repoArg
	if !strings.Contains(name, "/") {
		name = strconv.FormatInt(repoID, 10)
		if repo, err := client.Repo(repoID); err == nil {
			name = repo.FullName
		}
	}
	return Target{
		PipelineID: pipeline.ID,
		Name:       fmt.Sprintf("%s #%d", name, pipeline.Number),
		Status:     pipeline.Status,
	}, nil
}

// resolveFind looks up the latest pipeline of a repository find selects,
// over API v2: an answer, also one with no pipeline yet, marks the watch
// served.
func resolveFind(client woodpecker.Client, repoArg string, find Find, served *servedTracker) (Target, error) {
	if repoArg == "" {
		return Target{}, errors.New("want a repository")
	}
	page, err := client.PipelineFind(woodpecker.PipelineFindOptions{
		Repo: repoArg, PullRequest: find.PullRequest, Commit: find.Commit, Branch: find.Branch, Limit: 1,
	})
	if err != nil {
		return Target{}, fmt.Errorf("cannot find the latest pipeline of %s: %w", find, err)
	}
	served.mark()
	if len(page.Items) == 0 {
		return Target{}, fmt.Errorf("%w of %s", errNoPipeline, find)
	}
	pipeline := page.Items[0]
	name := repoArg
	if !strings.Contains(name, "/") {
		name = pipeline.Repo
	}
	return Target{
		PipelineID: pipeline.ID,
		Name:       fmt.Sprintf("%s #%d", name, pipeline.Number),
		Status:     pipeline.Status,
	}, nil
}
