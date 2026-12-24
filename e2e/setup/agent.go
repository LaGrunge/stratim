// Copyright 2026 Woodpecker Authors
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

//go:build test

package setup

import (
	"context"
	"errors"
	"maps"
	"math"
	"testing"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"

	"go.woodpecker-ci.org/woodpecker/v3/agent"
	"go.woodpecker-ci.org/woodpecker/v3/agent/outputs"
	agent_rpc "go.woodpecker-ci.org/woodpecker/v3/agent/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/dummy"
	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/delivery"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/version"
)

// runnerPause is how long an agent waits to poll again after an error.
const runnerPause = 500 * time.Millisecond

const (
	AgentMaxWorkflows     = 4
	agentAuthRefreshEvery = 30 * time.Minute
)

// AgentEnv holds the running state of one in-process test agent.
// Use AgentID to assert which agent picked up a workflow.
type AgentEnv struct {
	// AgentID is the server-assigned ID after registration.
	// Valid only after WaitForAgentRegistered returns.
	AgentID int64

	// ended is closed once the agent of WithSingleWorkflow has run its workflow.
	ended chan struct{}

	// name is used for logging and as the hostname label.
	name string
}

// Ended is closed once an agent of WithSingleWorkflow polls no more.
func (e *AgentEnv) Ended() <-chan struct{} { return e.ended }

// AgentOption configures an agent before it registers with the server.
type AgentOption func(*agentConfig)

type agentConfig struct {
	// hostname is sent to the server as the agent's hostname metadata and label.
	hostname string

	// customLabels are merged into the agent's filter labels.
	// They are matched against task Labels set in pipeline YAML (labels: key: value).
	customLabels map[string]string

	// orgID pins the agent to a specific organization. See WithOrgID.
	orgID int64

	// store is used to create the org agent record. See WithOrgID.
	store store.Store

	// timeoutUnit is how long one unit of a workflow timeout lasts on this
	// agent; zero keeps the server's meaning, a minute.
	timeoutUnit time.Duration

	// retryTimeout is how long the agent waits for a server it lost; zero
	// keeps its default.
	retryTimeout time.Duration

	// capacity is the number of workflows the agent runs in parallel
	// (advertised to the server and number of runner goroutines).
	capacity int

	// single ends the agent after one workflow. See WithSingleWorkflow.
	single bool

	// hold keeps the steps from ending until it is closed. See WithHold.
	hold <-chan struct{}
	// heldSteps keeps the steps with the names from ending. See WithHeldSteps.
	heldSteps map[string]<-chan struct{}

	// namesNoAttempt is an agent of the version before. See NamingNoAttempt.
	namesNoAttempt bool

	// noOutputs is an agent of the version before. See KeepingNoOutputs.
	noOutputs bool
	// noInputs is an agent that brings no files. See BringingNoInputs.
	noInputs bool

	// backend runs the steps, dummy.New() if nil. See WithBackend.
	backend backend_types.Backend
}

// WithBackend has the agent run its steps with the backend, not the dummy one.
func WithBackend(backend backend_types.Backend) AgentOption {
	return func(c *agentConfig) { c.backend = backend }
}

// WhyNoInputs is what an agent of BringingNoInputs tells.
const WhyNoInputs = "its backend has no folders"

// BringingNoInputs makes the agent one that is not able to bring files to steps, as with
// the Kubernetes backend: it tells WhyNoInputs.
func BringingNoInputs() AgentOption {
	return func(c *agentConfig) { c.noInputs = true }
}

// KeepingNoOutputs makes the agent one of the version before outputs: it
// neither tells that it keeps them nor does.
func KeepingNoOutputs() AgentOption {
	return func(c *agentConfig) { c.noOutputs = true }
}

// NamingNoAttempt makes the agent one of the version before attempts: it
// neither tells that it names them nor does.
func NamingNoAttempt() AgentOption {
	return func(c *agentConfig) { c.namesNoAttempt = true }
}

// noAttempts is the client of an agent that knows of no attempt.
type noAttempts struct{ rpc.Peer }

func (p noAttempts) Next(ctx context.Context, f rpc.Filter) (*rpc.Workflow, error) {
	f.Attempts = false
	workflow, err := p.Peer.Next(ctx, f)
	if workflow != nil {
		workflow.Attempt = 0
	}
	return workflow, err
}

// WithHostname sets the agent's hostname label (default: "test-agent").
func WithHostname(name string) AgentOption {
	return func(c *agentConfig) { c.hostname = name }
}

// WithCustomLabels merges extra labels into the agent's filter set.
// Use this to test label-based task routing, e.g.:
//
//	setup.StartAgent(t, addr, setup.WithCustomLabels(map[string]string{"gpu": "true"}))
//
// The pipeline YAML must set a matching label:
//
//	labels:
//	  gpu: "true"
func WithCustomLabels(labels map[string]string) AgentOption {
	return func(c *agentConfig) {
		maps.Copy(c.customLabels, labels)
	}
}

// WithOrgID restricts the agent to a specific organization. Like a real org
// agent, the agent record is created in the store with the OrgID and its own
// token before the agent connects, so every poll carries the org-id filter.
// Org agents score 10× higher than global agents (score 1) for tasks from the
// same org. Without this option the agent is a global agent.
func WithOrgID(s store.Store, id int64) AgentOption {
	return func(c *agentConfig) {
		c.store = s
		c.orgID = id
	}
}

// WithTimeoutUnit makes the agent count workflow timeouts in unit instead of
// minutes: with time.Second, a repository timeout of 2 stops its workflows
// after two seconds.
func WithTimeoutUnit(unit time.Duration) AgentOption {
	return func(c *agentConfig) { c.timeoutUnit = unit }
}

// WithRetryTimeout sets how long the agent waits for a server it lost before
// it gives up on its workflows.
func WithRetryTimeout(timeout time.Duration) AgentOption {
	return func(c *agentConfig) { c.retryTimeout = timeout }
}

// WithCapacity sets how many workflows the agent runs in parallel. This is the
// value advertised to the server (RegisterAgent capacity) and the number of
// runner goroutines started. Defaults to AgentMaxWorkflows when unset or <= 0.
func WithCapacity(n int) AgentOption {
	return func(c *agentConfig) { c.capacity = n }
}

// WithSingleWorkflow has the agent run one workflow and end then, as with
// WOODPECKER_AGENT_SINGLE_WORKFLOW: see AgentEnv.Ended.
func WithSingleWorkflow() AgentOption {
	return func(c *agentConfig) { c.capacity, c.single = 1, true }
}

// WithHold keeps every step the agent runs from ending until hold is closed,
// or the step is stopped: a pipeline stays running for as long as a test needs.
func WithHold(hold <-chan struct{}) AgentOption {
	return func(c *agentConfig) { c.hold = hold }
}

// WithHeldSteps is WithHold of the steps with the names, each until its own
// channel is closed; the others end as they do.
func WithHeldSteps(steps map[string]<-chan struct{}) AgentOption {
	return func(c *agentConfig) { c.heldSteps = steps }
}

// heldBackend is a backend whose steps do not end until hold is closed, or
// what steps has for their name.
type heldBackend struct {
	backend_types.Backend
	hold  <-chan struct{}
	steps map[string]<-chan struct{}
}

func (b *heldBackend) WaitStep(ctx context.Context, step *backend_types.Step, taskUUID string) (*backend_types.State, error) {
	hold := b.hold
	if hold == nil {
		held, ok := b.steps[step.Name]
		if !ok {
			return b.Backend.WaitStep(ctx, step, taskUUID)
		}
		hold = held
	}
	select {
	case <-hold:
	case <-ctx.Done():
	}
	return b.Backend.WaitStep(ctx, step, taskUUID)
}

// StartStepWith implements delivery.Backend.
func (b *heldBackend) Folders(ctx context.Context) error {
	backend, ok := b.Backend.(delivery.Backend)
	if !ok {
		return errors.New("the backend has no folders")
	}
	return backend.Folders(ctx)
}

func (b *heldBackend) StartStepWith(ctx context.Context, step *backend_types.Step, taskUUID string, files []delivery.File, placed func()) error {
	backend, ok := b.Backend.(delivery.Backend)
	if !ok {
		return errors.New("the backend puts no files in workspaces")
	}
	return backend.StartStepWith(ctx, step, taskUUID, files, placed)
}

// StartAgent connects an in-process agent using the dummy backend to the gRPC
// server at grpcAddr and returns an *AgentEnv whose AgentID is populated once
// the agent has registered. Pass AgentOption values to configure labels, hostname,
// or org-scoping; multiple agents can be started in the same test.
//
// The agent owns its own lifetime via an internal context canceled through
// t.Cleanup. This decouples agent shutdown from the test's own context: the
// agent keeps running until the test completes, regardless of which ctx the
// caller's pipeline operations use.
func StartAgent(t *testing.T, grpcAddr string, opts ...AgentOption) *AgentEnv {
	t.Helper()

	cfg := &agentConfig{
		hostname:     "test-agent",
		customLabels: make(map[string]string),
		orgID:        model.IDNotSet, // global by default
		capacity:     AgentMaxWorkflows,
	}
	for _, o := range opts {
		o(cfg)
	}
	if cfg.capacity <= 0 {
		cfg.capacity = AgentMaxWorkflows
	}

	env := &AgentEnv{name: cfg.hostname, ended: make(chan struct{})}

	agentCtx, agentCancel := context.WithCancelCause(t.Context())
	t.Cleanup(func() { agentCancel(nil) })

	// Global agents authenticate with the shared system token, org agents with
	// the individual token of their pre-created agent record.
	agentToken := TestAgentToken
	if cfg.orgID != model.IDNotSet {
		agent := &model.Agent{
			Name:    cfg.hostname,
			OwnerID: model.IDNotSet,
			OrgID:   cfg.orgID,
			Token:   model.GenerateNewAgentToken(),
		}
		require.NoErrorf(t, cfg.store.AgentCreate(agent), "StartAgent(%s): create org agent", cfg.hostname)
		agentToken = agent.Token
	}

	capabilities := []string{rpc.CapabilityOutputs, rpc.CapabilityInputs}
	var lacks map[string]string
	switch {
	case cfg.noOutputs:
		capabilities = nil
	case cfg.noInputs:
		capabilities, lacks = capabilities[:1], map[string]string{rpc.CapabilityInputs: WhyNoInputs}
	}
	agentConn, err := agent_rpc.Dial(agentCtx, agent_rpc.DialConfig{
		ServerAddr:       grpcAddr,
		AgentToken:       agentToken,
		AgentID:          -1,
		Secure:           false,
		KeepaliveTime:    defaultTimeout,
		KeepaliveTimeout: shortTimeout,
		AuthRefreshEvery: agentAuthRefreshEvery,
		Capabilities:     capabilities,
	})
	if err != nil {
		t.Fatalf("StartAgent(%s): dial gRPC: %v", cfg.hostname, err)
	}
	t.Cleanup(agentConn.Close)

	var clientOpts []agent_rpc.ClientOption
	if cfg.retryTimeout != 0 {
		clientOpts = append(clientOpts, agent_rpc.SetConnectionRetryTimeout(cfg.retryTimeout))
	}
	client := agent_rpc.NewGrpcClient(agentCtx, agentConn.MainConn, clientOpts...)

	grpcCtx := metadata.NewOutgoingContext(agentCtx, metadata.Pairs("hostname", cfg.hostname))

	backend := cfg.backend
	if backend == nil {
		backend = dummy.New()
	}
	if cfg.hold != nil || cfg.heldSteps != nil {
		backend = &heldBackend{Backend: backend, hold: cfg.hold, steps: cfg.heldSteps}
	}
	if !backend.IsAvailable(agentCtx) {
		t.Fatalf("StartAgent(%s): the backend is not available", cfg.hostname)
	}
	engInfo, err := backend.Load(agentCtx)
	if err != nil {
		t.Fatalf("StartAgent(%s): load the backend: %v", cfg.hostname, err)
	}

	env.AgentID, err = client.RegisterAgent(grpcCtx, rpc.AgentInfo{
		Version:      version.String(),
		Backend:      backend.Name(),
		Platform:     engInfo.Platform,
		Capacity:     cfg.capacity,
		CustomLabels: cfg.customLabels,
		Lacks:        lacks,
	})
	require.NoErrorf(t, err, "StartAgent(%s): register with server: %v", cfg.hostname, err)

	require.NoErrorf(t, client.ReportHealth(grpcCtx, false), "StartAgent(%s): report health", cfg.hostname)

	t.Cleanup(func() {
		if err := client.UnregisterAgent(grpcCtx); err != nil {
			log.Warn().Err(err).Str("hostname", cfg.hostname).Msg("test agent: unregister failed (expected during teardown)")
		}
	})

	// Build the filter labels the agent advertises to the queue.
	// org-id is handled server-side via GetServerLabels; we only set
	// the labels the agent explicitly provides (platform, backend, repo wildcard,
	// and any custom labels).
	filter := rpc.Filter{
		Labels: map[string]string{
			"hostname": cfg.hostname,
			"platform": engInfo.Platform,
			"backend":  backend.Name(),
			"repo":     "*",
		},
	}
	maps.Copy(filter.Labels, cfg.customLabels)

	counter := &agent.State{
		Polling:  cfg.capacity,
		Metadata: make(map[string]agent.Info),
	}

	peer := client
	if cfg.namesNoAttempt {
		peer = noAttempts{client}
	}
	var keeper *outputs.Keeper
	if !cfg.noOutputs {
		keeper = outputs.New(agentCtx, agentConn.MainConn, backend.Name(), snapshot.NewDisk(t.TempDir(), math.MaxInt64/2)) //nolint:mnd
	}
	for i := range cfg.capacity {
		go func(slot int) {
			runner := agent.NewRunner(peer, filter, cfg.hostname, env.AgentID, counter, backend).
				WithTimeoutUnit(cfg.timeoutUnit).WithOutputs(keeper)
			log.Debug().Int("slot", slot).Str("hostname", cfg.hostname).Msg("test agent: runner started")
			if err := runner.Take(agentCtx, cfg.single, runnerPause); err != nil && agentCtx.Err() == nil {
				log.Error().Err(err).Int("slot", slot).Str("hostname", cfg.hostname).Msg("test agent: runner ended")
			}
			if cfg.single {
				close(env.ended)
			}
		}(i)
	}

	return env
}
