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

package secret

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

var unsureWords = map[string]string{
	"not_read":  "no pipeline of the default branch read its config yet",
	"variables": "the jsonnet config reads the variables of a run",
	"names":     "a step asks by a name made of variables",
	"broken":    "the config of a branch has errors",
	"extension": "a service gives the config, maybe another each time",
	"branches":  "there are more branches than the configs of the last 100 tell of",
}

// showHeld lists the secrets that hold in a repo, and who asks for each.
func showHeld(w io.Writer, held *woodpecker.SecretsHeld) error {
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0) //nolint:mnd
	fmt.Fprintln(table, "SECRET\tFROM\tOVERRIDES\tEVENTS\tPLUGINS\tASKED FOR BY")
	for _, s := range held.Items {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", s.Name, s.Source, orDash(s.Overrides), orDash(s.Events), orDash(s.Images), askedBy(s, held.DefaultBranch))
	}
	if err := table.Flush(); err != nil {
		return err
	}
	if held.External {
		fmt.Fprintln(w, "A service outside the server gives more, which are not listed and come first.")
	}
	for _, why := range held.Unsure {
		word, ok := unsureWords[why.Reason]
		if !ok {
			word = why.Reason
		}
		if why.Branch != "" && why.Reason != "not_read" {
			word += " (" + why.Branch
			if why.Pipeline != 0 {
				word += fmt.Sprintf(" #%d", why.Pipeline)
			}
			word += ")"
		}
		fmt.Fprintf(w, "More steps may ask: %s.\n", word)
	}
	return nil
}

func askedBy(s woodpecker.SecretHeld, defaultBranch string) string {
	if len(s.AskedBy) == 0 {
		if s.Asked == "no" {
			return "nobody"
		}
		return "not known"
	}
	workflows := make([]string, len(s.AskedBy))
	for i, by := range s.AskedBy {
		workflows[i] = by.Workflow
		if by.Branch != defaultBranch {
			workflows[i] += " (" + by.Branch + ")"
		}
	}
	return strings.Join(workflows, ", ")
}

func orDash(all []string) string {
	if len(all) == 0 {
		return "-"
	}
	return strings.Join(all, ",")
}
