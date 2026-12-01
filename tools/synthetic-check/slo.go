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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
)

// sloSource reads how the server's objectives fared.
type sloSource func() (*sli.Report, error)

// minObservations is how many observations a breached objective needs to
// fail the check: a night sees few pipelines, and one slow machine start of
// them all, or of another pipeline that hour, is no breach to fail on.
const minObservations = 5

// CheckObjectives tells whether each objective named held in the report's
// window: one breached on minObservations or more fails; one breached on
// fewer, or without observations, is reported and passes; one the report
// does not have fails.
func CheckObjectives(r *sli.Report, names []string) []Result {
	byName := make(map[string]sli.ObjectiveReport, len(r.Objectives))
	for _, o := range r.Objectives {
		byName[o.Name] = o
	}
	results := make([]Result, 0, len(names))
	for _, name := range names {
		check := "objective " + name
		o, ok := byName[name]
		if !ok {
			results = append(results, Result{Check: check, Value: "unknown to the server", Budget: "-", OK: false})
			continue
		}
		budget := fmt.Sprintf("p%s ≤ %s", strconv.FormatFloat(o.Quantile*100, 'f', -1, 64), seconds2(o.TargetSeconds))
		value := "no data in " + seconds2(r.WindowSeconds)
		if o.ValueSeconds != nil && o.WithinTarget != nil {
			value = fmt.Sprintf("%s, %.1f%% of %d within", seconds2(*o.ValueSeconds), *o.WithinTarget*100, o.Count) //nolint:mnd
		}
		failed := o.Status == sli.StatusBreach && o.Count >= minObservations
		if o.Status == sli.StatusBreach && !failed {
			value += fmt.Sprintf(" (too few to judge: %d needed)", minObservations)
		}
		results = append(results, Result{Check: check, Value: value, Budget: budget, OK: !failed})
	}
	return results
}

func seconds2(s float64) string { return strconv.FormatFloat(s, 'f', -1, 64) + "s" }

// apiSLOSource reads /api/v2/health/slo of the Stratim API.
func apiSLOSource(cfg apiConfig) sloSource {
	return func() (*sli.Report, error) {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, trimSlash(cfg.URL)+"/api/v2/health/slo", nil)
		if err != nil {
			return nil, err
		}
		resp, err := cfg.httpClient(requestTimeout).Do(req)
		if err != nil {
			return nil, fmt.Errorf("get the objectives: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("get the objectives: %s", resp.Status)
		}
		r := new(sli.Report)
		if err := json.NewDecoder(resp.Body).Decode(r); err != nil {
			return nil, fmt.Errorf("get the objectives: %w", err)
		}
		if r.WindowSeconds <= 0 && len(r.Objectives) > 0 {
			// a server of another version names its fields otherwise
			return nil, errors.New("get the objectives: the report has no window_s: a server of another version?")
		}
		return r, nil
	}
}
