// Copyright 2023 Woodpecker Authors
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

package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/config"
	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/engine/types"
	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/server"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// Autoscaler reconciles a pool of woodpecker agents against the current queue
// state. The moving parts are split across the engine package by topic:
//
//   - autoscaler.go (this file): the reconcile loop that ties everything
//     together.
//   - buckets.go / labels.go: how tasks and agents are grouped and matched.
//   - plan.go: how much each bucket should scale up or down.
//   - agents.go: bringing agents up, draining, and removing them.
//   - billing.go: the billing-model-dependent teardown policy.
//   - cleanup.go: reconciling drift between the provider and woodpecker.
type Autoscaler struct {
	client               server.Client
	agents               map[string]*woodpecker.Agent
	config               *config.Config
	provider             types.Provider
	providerCapabilities []types.Capability
	scope                poolScope

	// pendingDeploys remembers, by agent name, the capability each agent was
	// deployed for until it first connects. A freshly deployed agent reports
	// no platform or backend before its first contact, so without this record
	// it would match no bucket and the planner would re-provision the same
	// demand every cycle while startup takes longer than the reconciliation
	// interval. Entries are pruned once the agent connects (its self-reported
	// identity wins from then on) or disappears. The record is in-memory
	// only — after an autoscaler restart, agents still booting are
	// unattributed until they connect, and scale-up in that window is bounded
	// by the MaxAgents footprint as before.
	pendingDeploys map[string]types.Capability

	// able are the capabilities agents of a bucket had since the autoscaler started.
	// That of new ones are the same: they have the same settings.
	able map[types.Capability][]string

	// answeringSince is when the server answered first since it last did not,
	// see silent.
	answeringSince time.Time
	// barred are the agents no pending task may run on, by the last plan.
	barred map[string]struct{}

	// now is the clock the warm hours and the silence of agents are told on.
	now func() time.Time
}

// SetClock has the autoscaler tell the time by now; for tests.
func (a *Autoscaler) SetClock(now func() time.Time) {
	a.now = now
}

// floor is how many agents the pool keeps up without work now: the
// minimum, or the warm ones in their hours if more.
func (a *Autoscaler) floor() int {
	floor := a.config.MinAgents
	if a.config.WarmAgents > floor && a.config.WarmHours.Holds(a.clock()) {
		floor = a.config.WarmAgents
	}
	poolFloor.WithLabelValues(a.poolID()).Set(float64(floor))
	return floor
}

func (a *Autoscaler) clock() time.Time {
	if a.now == nil {
		return time.Now()
	}
	return a.now()
}

// poolID is the pool the metrics are of.
func (a *Autoscaler) poolID() string {
	if a.config == nil {
		return ""
	}
	return a.config.PoolID
}

// NewAutoscaler creates a new Autoscaler instance.
// It takes in a Provider, Client and Config, and returns a configured
// Autoscaler struct.
func NewAutoscaler(ctx context.Context, p types.Provider, client server.Client, config *config.Config) (*Autoscaler, error) {
	caps, err := p.Capabilities(ctx)
	if err != nil {
		return nil, fmt.Errorf("could not query provider capabilities: %w", err)
	}
	if err := checkCapabilitiesDisjoint(caps); err != nil {
		return nil, err
	}

	return &Autoscaler{
		provider:             p,
		client:               client,
		config:               config,
		agents:               make(map[string]*woodpecker.Agent),
		pendingDeploys:       make(map[string]types.Capability),
		providerCapabilities: caps,
		scope:                instanceAdminPoolScope(),
		now:                  time.Now,
	}, nil
}

// Reconcile periodically checks the status of the agent pool and adjusts
// it to match the desired capacity based on the current queue state.
//
// The decision is per-bucket: each provider capability merged with the
// configured ExtraAgentLabels is one bucket, and we ask the planner how
// much each bucket needs to scale up or down. Tasks that no bucket can
// serve are excluded from the math — spinning up agents that can't run
// them wouldn't help.
func (a *Autoscaler) Reconcile(ctx context.Context) error {
	// told whether the reconciliation gets to plan or not
	a.floor()
	if err := a.loadAgents(ctx); err != nil {
		return fmt.Errorf("loading agents failed: %w", err)
	}
	poolAgents.WithLabelValues(a.poolID()).Set(float64(len(a.agents)))
	if err := a.drainUnmatchedAgents(a.agentBuckets()); err != nil {
		return fmt.Errorf("draining agents with unavailable capabilities failed: %w", err)
	}

	queueInfo, err := a.client.QueueInfo()
	a.answered(err)
	if err != nil {
		return fmt.Errorf("loading queue info failed: %w", err)
	}
	log.Debug().
		Int("pending", len(queueInfo.Pending)).
		Int("running", len(queueInfo.Running)).
		Msg("queue snapshot")

	// planScaling already logs the per-bucket plan at debug level — we
	// just dispatch. A bucket that fails to scale (e.g. its capability is out
	// of stock) must neither starve the other buckets nor skip the cleanup
	// below, so its error is only reported once the cycle is through.
	var scaleErr error
	// before the plan: they hold slots of MaxAgents
	if err := a.removeOutdatedAgents(ctx); err != nil {
		scaleErr = fmt.Errorf("removing outdated agents failed: %w", err)
	}
	for _, d := range a.planScaling(queueInfo.Pending, queueInfo.Running) {
		var err error
		switch {
		case d.Delta > 0:
			err = a.createAgents(ctx, d.Bucket, d.Delta)
		case d.Delta < 0:
			err = a.drainAgents(ctx, d.Bucket, -d.Delta)
		}
		if err == nil {
			err = a.drainBarred(d.Bucket, d.FreeSlots)
		}
		if err != nil {
			scaleErr = errors.Join(scaleErr, fmt.Errorf("scaling bucket %s/%s: %w",
				d.Bucket.Capability.Platform, d.Bucket.Capability.Backend, err))
		}
	}

	// cleanup agents that are only present at the provider or woodpecker
	if err := a.cleanupDanglingAgents(ctx); err != nil {
		return errors.Join(scaleErr, fmt.Errorf("cleaning up dangling agents failed: %w", err))
	}

	// cleanup agents that haven't contacted the server for a while
	if err := a.cleanupStaleAgents(ctx); err != nil {
		return errors.Join(scaleErr, fmt.Errorf("cleaning up stale agents failed: %w", err))
	}

	// remove agents that are drained
	if err := a.removeDrainedAgents(ctx); err != nil {
		return errors.Join(scaleErr, fmt.Errorf("removing drained agents failed: %w", err))
	}

	return scaleErr
}
