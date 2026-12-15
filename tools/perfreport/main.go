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

// Command perfreport turns what the perf workflows measured into measures
// compared with main, and tells them in the pull request.
//
//	perfreport bench -main main.txt -pr pr.txt -out DIR
//	    go test -bench outputs of main and of the pull request, runs of
//	    each in turn: the medians, compared by a Mann-Whitney U test
//	perfreport ui -main DIR -pr DIR -out DIR
//	    the BUDGET lines of web-next's page tests (BUDGETS_OUT), runs of
//	    each: the medians, the pull request's against its budgets and main
//	perfreport bench|ui -runs DIR -out DIR
//	    as above, against each base of the list DIR/bases, the runs of
//	    each in DIR beside the pull request's (pr)
//	perfreport bases -out FILE -main COMMIT
//	perfreport bases -out FILE -night -cron NAME [-anchor FILE]
//	perfreport bases -names FILE | -commit NAME FILE
//	    writes the list of bases scripts/perf-bases.sh checks out: main of
//	    a pull request; or a night's, the last green night of the cron
//	    NAME on main a week old or older, read from API v2 of the Stratim
//	    API (STRATIM_API_URL, STRATIM_API_TOKEN, CI_REPO_ID; a night
//	    without them fails), and the anchor, the commit of FILE
//	    (scripts/perf-anchor). Without a weekly base it warns, and the
//	    night has the anchor only. -names and -commit print what the
//	    scripts read of a list: the names of its bases, the commit of one
//	perfreport comment -in DIR -section NAME
//	    prints the measures of DIR as Markdown and puts them in the
//	    section NAME of the pull request's speed comment, when
//	    PERF_GITHUB_TOKEN and CI_COMMIT_PULL_REQUEST are set
//	perfreport plugin
//	    comment as a plugin step: DIR, NAME and the token in PLUGIN_IN,
//	    PLUGIN_SECTION and PLUGIN_TOKEN. The image of it (lagrunge/
//	    stratim-perfreport) is built from main, and the token is given to
//	    it alone: a pull request, which runs its own config and code, never
//	    has the token in a step of its own.
//
// Each command but comment and bases writes one JSON file of measures (see
// metric) and fails when one of them fails: over its budget, or more than
// 20 % slower than main and not by noise; at night more than 20 % slower
// than the weekly base, or 40 % than the anchor, each failure told on a
// line of its own that names the measure and the base. A night's measures
// are also printed as their series will keep them (series lines). The
// comment command fails so too, after it told.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
)

func main() {
	if len(os.Args) <= 1 {
		usage()
	}
	var err error
	switch cmd, args := os.Args[1], os.Args[2:]; cmd {
	case "bench":
		err = runBench(args)
	case "ui":
		err = runUI(args)
	case "bases":
		err = runBases(args)
	case "comment":
		err = runComment(args)
	case "plugin":
		err = runPlugin()
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "perfreport:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: perfreport bench|ui|bases|comment|plugin [flags]; see the package's doc")
	os.Exit(exitUsage)
}

// exitUsage is the exit code of a wrong command line.
const exitUsage = 2

// errFailed is what a command returns when a measure fails the build.
var errFailed = errors.New("a measure failed: over its budget, or slower than its base")

func parse(fs *flag.FlagSet, args []string) {
	if err := fs.Parse(args); err != nil {
		os.Exit(exitUsage)
	}
}
