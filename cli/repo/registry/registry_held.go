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

package registry

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// showHeld lists the registries whose credentials hold in a repo.
func showHeld(w io.Writer, held *woodpecker.RegistriesHeld) error {
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0) //nolint:mnd
	fmt.Fprintln(table, "REGISTRY\tFROM\tOVERRIDES")
	for _, r := range held.Items {
		overrides := strings.Join(r.Overrides, ",")
		if overrides == "" {
			overrides = "-"
		}
		fmt.Fprintf(table, "%s\t%s\t%s\n", r.Address, r.Source, overrides)
	}
	if err := table.Flush(); err != nil {
		return err
	}
	if held.External {
		fmt.Fprintln(w, "A service outside the server gives more, which are not listed and come first.")
	}
	return nil
}
