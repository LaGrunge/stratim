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

package backfill

import (
	"context"
	"fmt"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

const (
	// The pipelines that ended within missedWindow, but for the last Grace, are
	// looked for every missedEvery: one not done by then is given up.
	missedEvery  = time.Hour
	missedWindow = 3 * 24 * time.Hour
	// How long a pass over them may take.
	missedWaitFor = 24 * time.Hour
)

// givenUpPipelines are those that will not be done any more.
var givenUpPipelines = promauto.NewGaugeVec(prometheus.GaugeOpts{
	Namespace: "woodpecker",
	Name:      "backfill_given_up_pipelines",
	Help:      "Pipelines that ended days ago and of which something is still not kept, as last counted, by what that is; should be 0.",
}, []string{"of"})

// missed does the next batch of those that ended a while ago and are not done,
// and answers NotYet, to be run again, until it went over all; then it counts
// those still not done.
func (b *Backfill) missed(ctx context.Context, _ jobs.Job) error {
	key := b.Key + "-missed"
	stored, err := b.Store.BackfillGet(key)
	if err != nil {
		return err
	}
	now := b.Now()
	// of a pass, Since is the first end looked for, and Whole and Before the end
	// and the id of the last pipeline done
	pass := stored
	if pass.Since == 0 {
		pass = model.Backfill{Since: now.Add(-missedWindow).Unix(), Whole: now.Add(-Grace).Unix()}
	}
	pipelines, err := b.Missed(ctx, pass.Since, pass.Whole, pass.Before, Batch)
	if err != nil {
		return err
	}
	if err := Each(ctx, b.Store, b.Key, pipelines, func(ctx context.Context, p *model.Pipeline) error {
		return b.Do(ctx, p.ID)
	}); err != nil {
		return err
	}
	if len(pipelines) == Batch {
		last := pipelines[Batch-1]
		pass.Whole, pass.Before = last.Finished, last.ID
		if err := b.Store.BackfillSet(key, pass); err != nil {
			return err
		}
		return jobs.NotYet(fmt.Errorf("done down to pipeline %d", pass.Before))
	}
	if err := b.count(ctx, now); err != nil {
		return err
	}
	if stored.Since == 0 {
		return nil
	}
	return b.Store.BackfillSet(key, model.Backfill{})
}

// count counts those not done, and tells of those given up; none of them is
// before the history is done, which may do them still.
func (b *Backfill) count(ctx context.Context, now time.Time) error {
	history, err := b.Store.BackfillGet(b.Key)
	if err != nil || history.Since == 0 {
		return err
	}
	since := max(history.Since, model.StatsDayOf(now.Unix())-model.MaxReportDays*model.DaySeconds)
	givenUp, err := b.Count(ctx, since, now.Add(-Grace).Unix(), now.Add(-missedWindow).Unix())
	if err != nil || !history.Done {
		return err
	}
	givenUpPipelines.WithLabelValues(b.Key).Set(float64(givenUp))
	if told := b.givenUp.Swap(givenUp); givenUp > told {
		log.Warn().Int64("pipelines", givenUp).Str("of", b.Key).Str("since", dateOf(since)).
			Msg("backfill: pipelines that ended days ago are not done, and are given up")
	}
	return nil
}
