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
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/cache"
	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain/worker"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/forgestatus"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/logging"
	"go.woodpecker-ci.org/woodpecker/v3/server/logseal"
	"go.woodpecker-ci.org/woodpecker/v3/server/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/pubsub"
	"go.woodpecker-ci.org/woodpecker/v3/server/pubsub/memory"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	server_rpc "go.woodpecker-ci.org/woodpecker/v3/server/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler"
	"go.woodpecker-ci.org/woodpecker/v3/server/services"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log/chunked"
	service_log_file "go.woodpecker-ci.org/woodpecker/v3/server/services/log/file"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/permissions"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	"go.woodpecker-ci.org/woodpecker/v3/server/stall"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
	"go.woodpecker-ci.org/woodpecker/v3/server/testresults"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/server/webhook"
	"go.woodpecker-ci.org/woodpecker/v3/shared/constant"
)

const (
	// TestAgentToken is the shared secret used between the in-process server
	// and agent. Hard-coded for tests — not a real secret.
	TestAgentToken = "test-agent-secret-for-integration-tests"

	// TestJWTSecret is used for signing gRPC auth JWTs.
	TestJWTSecret = "test-jwt-secret-for-integration-tests"

	// TestForgeType is the forge type the mock pretends to be.
	TestForgeType = model.ForgeTypeGitea
)

var configLock = sync.Mutex{}

// ServerEnv holds all the pieces of a running test server environment.
type ServerEnv struct {
	GRPCAddr string
	Store    store.Store
	Queue    queue.Queue
	Fixtures *Fixtures
	Forge    *forge_mocks.MockForge
	// Files are the config the forge serves; Set changes it.
	Files *Files
	// Statuses are the commit statuses the forge took.
	Statuses *Statuses
	Manager  services.Manager
	// PubSub carries the pipeline events the server publishes; see
	// RecordEvents.
	PubSub pubsub.PubSub
	// Events are the typed events of /api/v2/events; see StreamEventsV2.
	Events *events.Hub
	// Durations are the typical runs of the summaries of /api/v2.
	Durations *summary.Durations
	// Explain explains the steps for the events and /api/v2; see GetV2.
	Explain *explain.Explainer
	// LogWindows gives windows of the steps' logs for /api/v2; see GetV2.
	LogWindows *explain.Windows
	// Stalls tell the steps that set stall_after and wrote nothing for
	// longer, as the server does; it watches no step by default.
	Stalls *stall.Watchdog
	// WorkflowEnd is the server's end of workflows, what a cancel takes.
	WorkflowEnd pipeline.WorkflowEnd
	// OpenPulls are the pull requests of the forge; Pulls reads them into
	// the store in the background and Board keeps the rows of /pulls and
	// /heads, as the server does.
	OpenPulls *OpenPulls
	// Remotes are the other repositories of the forge, which workflows
	// check out.
	Remotes *Remotes
	Pulls   *pulls.Reader
	heads   atomic.Pointer[pulls.HeadObserver]
	Board   *view.Board

	// Blobs has the files of the outputs.
	Blobs blob.Store

	stopStatuses context.CancelCauseFunc
	// stopQueue and stopGRPC stop the server's queue and its gRPC service,
	// see RestartServer.
	stopQueue context.CancelCauseFunc
	stopGRPC  func()
	// outputsExpired is set by ExpireOutputs.
	outputsExpired *atomic.Bool
	ends           *events.EndIndex
	ctx            context.Context
	// rpcStore is the store the gRPC service uses: Store, failing when told
	// (see FailWorkflowFinish).
	rpcStore *FaultyStore
	// steps queues the jobs of the steps that end
	steps stepJobs

	eventsV2Once sync.Once
	eventsV2Base string

	// Inbox keeps the webhooks the API takes and makes pipelines of them.
	Inbox *webhook.Inbox
	// Reconciler has the forge deliver again the webhooks that did not
	// reach the server; it runs a little after the server starts.
	Reconciler *webhook.Reconciler
	// Hooks are the deliveries of webhooks of the forge; see Deliver.
	Hooks *Deliveries
	// stopInbox stops the inbox and the reconciler and waits for them.
	stopInbox func()
	// stopPulls stops Pulls and Board and waits for them.
	stopPulls func()

	// KeptLogs are the logs that are not sealed: all, unless of a server of
	// StartSealingServer.
	KeptLogs log.Service

	apiOnce    sync.Once
	apiHandler http.Handler
	apiMu      sync.Mutex
	apiBase    string
	stopAPI    func()
}

func (env *ServerEnv) DummyPipeline(event model.WebhookEvent) *model.Pipeline {
	return &model.Pipeline{
		Event:  event,
		Branch: "main",
		Commit: "deadbeef",
		Ref:    "refs/heads/main",
		Author: env.Fixtures.Owner.Login,
		Sender: env.Fixtures.Owner.Login,
	}
}

// StartServer wires up the full in-process server stack:
//   - in-memory sqlite store (fully migrated) with seeded fixtures
//   - in-memory queue, pubsub, and logging
//   - MockForge that serves the provided workflow files
//   - gRPC server on a random TCP port
//
// files must contain at least one entry. Single-workflow scenarios pass one
// file named ".woodpecker.yaml"; multi-workflow scenarios pass multiple files
// named ".woodpecker/foo.yaml" etc. The repo's Config path is set accordingly.
//
// All resources are cleaned up via t.Cleanup.
func StartServer(ctx context.Context, t *testing.T, files []*forge_types.FileMeta) *ServerEnv {
	t.Helper()
	return startServer(ctx, t, files, nil, false)
}

// StartSealingServer is StartServer with the logs of steps in files, and sealed
// soon after the steps end.
func StartSealingServer(ctx context.Context, t *testing.T, files []*forge_types.FileMeta) *ServerEnv {
	t.Helper()
	return startServer(ctx, t, files, nil, true)
}

// StartDescribedServer is StartServer with a forge that tells it can do
// caps (forge.Describer); the forge of StartServer does not tell.
func StartDescribedServer(ctx context.Context, t *testing.T, files []*forge_types.FileMeta, caps forge.Capabilities) *ServerEnv {
	t.Helper()
	return startServer(ctx, t, files, &caps, false)
}

func startServer(ctx context.Context, t *testing.T, files []*forge_types.FileMeta, caps *forge.Capabilities, sealing bool) *ServerEnv {
	t.Helper()
	configLock.Lock()
	defer configLock.Unlock()

	memStore := newStore(ctx, t)
	fixtures := seedFixtures(t, memStore)
	statuses := newStatuses(caps)
	served := &Files{files: files}
	openPulls := &OpenPulls{}
	remotes := &Remotes{}
	mockForge := newMockForge(t, served, statuses, openPulls, remotes)
	stubHook(mockForge, fixtures.Repo)
	hooks := &Deliveries{requests: make(map[string]*hookRequest)}

	hooked := &hookForge{MockForge: mockForge, Deliveries: hooks, OpenPulls: openPulls}
	var theForge forge.Forge = hooked
	if caps != nil {
		theForge = &describedForge{hookForge: hooked, caps: *caps}
	}
	mgr, err := newTestManager(memStore, theForge)
	require.NoError(t, err, "create services manager")

	// as the server does (cmd/server): backed by the store
	queueCtx, stopQueue := context.WithCancelCause(ctx)
	t.Cleanup(func() { stopQueue(nil) })
	memQueue, err := queue.New(queueCtx, queue.Config{Backend: queue.TypeMemory, Store: memStore})
	require.NoError(t, err, "create queue")

	// Save and restore server.Config around the test. server.Config is a
	// package-level global read by server/pipeline and server/rpc. Tests run
	// sequentially within a package, but we still need to clean up so the next
	// subtest starts from a known-zero state rather than the previous test's values.
	orig := server.Config
	t.Cleanup(func() {
		configLock.Lock()
		defer configLock.Unlock()
		server.Config = orig
	})

	server.Config.Services.Logs = logging.New()
	ps := memory.New()
	blobs := newBlobs(ctx, t)
	kept := newLogStore(t, memStore, sealing)
	logs := chunked.New(kept, memStore, blobs)
	sealer := logseal.New(memStore, logs, blobs, logseal.Options{Enabled: sealing, Delay: sealDelay, LateEvery: time.Second})
	explainer := explain.New(logs, explain.Options{Tests: memStore})
	// as the server does (cmd/server): the ends of pipelines kept for the
	// metrics of agents
	ends := events.NewEndIndex(nil)
	hub, stalls := newHub(t.Context(), t, memStore, ends, explainer) //nolint:contextcheck
	durations := summary.NewDurations(0)
	server.Config.Services.Durations = durations
	var env *ServerEnv
	server.Config.Services.Scheduler = newScheduler(t.Context(), memStore, memQueue, ps, envPulls{&env}, hub, durations, stalls) //nolint:contextcheck
	server.Config.Services.Explain = explainer
	server.Config.Services.Membership = cache.NewMembershipService()
	server.Config.Services.Manager = mgr
	server.Config.Services.LogStore = explain.ForgetDeleted(logs, explainer, memStore, hub)
	server.Config.Services.LogWindows = explain.NewWindows(logs, explainer)
	friction, counters, objectives, err := mcp.Setup(prometheus.NewRegistry(), ends)
	require.NoError(t, err)
	server.Config.Services.MCP = friction
	server.Config.Services.SLO = sli.NewTracker(slices.Concat(sli.DefaultObjectives(), objectives), counters, nil)
	statusCtx, stopStatuses := context.WithCancelCause(ctx)
	server.Config.Services.Statuses = newStatusSender(statusCtx, memStore, mgr)
	server.Config.Services.Statuses.Resend(statusCtx)

	outputsExpired := new(atomic.Bool)
	server.Config.Services.Blobs = blobs
	server.Config.Services.Outputs = newOutputs(t, memStore, blobs, outputsExpired) //nolint:contextcheck

	server.Config.Server.AgentToken = TestAgentToken
	server.Config.Server.Host = "http://localhost"
	server.Config.Server.JWTSecret = TestJWTSecret

	server.Config.Pipeline.DefaultClonePlugin = "docker.io/woodpeckerci/plugin-git:latest"
	server.Config.Pipeline.TrustedClonePlugins = []string{"docker.io/woodpeckerci/plugin-git:latest"}
	server.Config.Pipeline.Settings = testSettings()

	server.Config.Permissions.Open = true
	server.Config.Permissions.Admins = permissions.NewAdmins([]string{})
	server.Config.Permissions.Orgs = permissions.NewOrgs([]string{})
	server.Config.Permissions.OwnersAllowlist = permissions.NewOwnersAllowlist([]string{})

	// as the server does (cmd/server): one end for Done, settle, cancel and
	// the sweep, which runs more often
	end := pipeline.WorkflowEnd{
		Store:     memStore,
		Publisher: server.Config.Services.Scheduler,
		Logs:      server.Config.Services.Logs,
		Statuses:  server.Config.Services.Statuses,
	}
	go pipeline.RunCanceledWorkflowsSweep(t.Context(), end, SweepInterval) //nolint:contextcheck

	steps := startStepJobs(t, memStore, logs, sealer) //nolint:contextcheck
	rpcStore := &FaultyStore{Store: memStore}
	grpcAddr, stopGRPC := startGRPCServer(ctx, t, rpcStore, end, steps, "127.0.0.1:0")

	inbox := webhook.New(memStore, end, webhook.Options{Poll: inboxPoll, Pulls: envPulls{&env}})
	env = &ServerEnv{
		GRPCAddr:   grpcAddr,
		Store:      memStore,
		Queue:      memQueue,
		Fixtures:   fixtures,
		Forge:      mockForge,
		Files:      served,
		Statuses:   statuses,
		Manager:    mgr,
		PubSub:     ps,
		Events:     hub,
		Durations:  durations,
		Explain:    explainer,
		LogWindows: server.Config.Services.LogWindows,
		Stalls:     stalls,
		Blobs:      blobs,
		KeptLogs:   kept,

		WorkflowEnd: end,
		OpenPulls:   openPulls,
		Remotes:     remotes,

		stopStatuses: stopStatuses,
		stopQueue:    stopQueue,
		stopGRPC:     stopGRPC,

		outputsExpired: outputsExpired,
		ends:           ends,
		ctx:            ctx,
		rpcStore:       rpcStore,
		steps:          steps,

		Inbox: inbox,
		Reconciler: webhook.NewReconciler(memStore, webhook.ReconcilerOptions{
			FirstAfter: reconcileFirstAfter, Link: server.Config.Server.Host, Inbox: inbox, Reviews: envPulls{env: &env},
		}),
		Hooks: hooks,
	}
	hooks.url = env.apiURL
	env.startPulls(ctx, t)
	env.startInbox(ctx, t)
	return env
}

// envPulls are the Pulls of the environment once there are, those it was
// started with last.
type envPulls struct{ env **ServerEnv }

func (p envPulls) Hooked(repo *model.Repo, hook *forge_types.PullRequestHook) {
	(*p.env).Pulls.Hooked(repo, hook)
}

func (p envPulls) Changed(ask model.PullAsk) { (*p.env).Pulls.Changed(ask) }

func (p envPulls) BasePushed(repo *model.Repo, branch string) {
	(*p.env).Pulls.BasePushed(repo, branch)
}

func (p envPulls) ReviewsMissed(repo *model.Repo, then time.Time) {
	(*p.env).Pulls.ReviewsMissed(repo, then)
}

// Observe writes the CI of the pull requests, as its scheduler tells of it.
func (p envPulls) Observe(repo *model.Repo, pipeline *model.Pipeline) {
	(*p.env).heads.Load().Observe(repo, pipeline)
}

// startPulls has the pull requests of the forge kept and the rows of /pulls
// and /heads kept by events, as the server does (cmd/server), until
// StopServer.
func (env *ServerEnv) startPulls(ctx context.Context, t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancelCause(ctx)
	env.Board = view.NewBoard(env.Events, env.Store)
	env.Pulls = pulls.New(env.Store, env.Manager.ForgeFromRepo, pulls.NewWriter(env.Store, env.Manager.ForgeFromRepo, env.Events, env.Board.Changed))
	env.heads.Store(pulls.NewHeadObserver(env.Pulls))
	env.Pulls.UpdateHooks(server.Config.Server.WebhookHost)
	runner, err := jobs.New(env.Store, jobs.Options{Poll: inboxPoll})
	require.NoError(t, err)
	require.NoError(t, env.Pulls.Register(runner, nil))
	server.Config.Services.Pulls, server.Config.Services.Board = env.Pulls, env.Board
	env.Board.Start(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { runner.Run(ctx) })
	wg.Go(func() { env.Pulls.Run(ctx) })
	board := env.Board
	env.stopPulls = sync.OnceFunc(func() {
		cancel(nil)
		wg.Wait()
		board.Wait()
	})
	t.Cleanup(env.stopPulls)
}

const (
	// How often the inbox looks for deliveries due without a new one.
	inboxPoll = 100 * time.Millisecond
	// How often the jobs of the steps are looked for.
	jobsPoll = 100 * time.Millisecond
	// The wait of the reconciler after the server starts.
	reconcileFirstAfter = 500 * time.Millisecond
)

// startInbox runs the inbox and the reconciler until StopServer.
func (env *ServerEnv) startInbox(ctx context.Context, t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancelCause(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { env.Inbox.Run(ctx) })
	wg.Go(func() { env.Reconciler.Run(ctx) })
	var once sync.Once
	env.stopInbox = func() {
		once.Do(func() {
			cancel(nil)
			wg.Wait()
		})
	}
	t.Cleanup(env.stopInbox)
}

// StallTick is how often the watchdog of the test server looks at the
// steps.
const StallTick = 100 * time.Millisecond

func newScheduler(ctx context.Context, s store.Store, q queue.Queue, ps pubsub.PubSub, heads scheduler.PipelineObserver, hub *events.Hub, durations *summary.Durations, stalls *stall.Watchdog) scheduler.Scheduler {
	// as the server does (cmd/server): the CI of a pull request before the hub
	return scheduler.NewScheduler(ctx, s, q, ps, scheduler.WithPipelineObserver(heads), scheduler.WithPipelineObserver(hub), scheduler.WithPipelineObserver(durations),
		scheduler.WithPipelineObserver(stalls))
}

// newHub starts the events of a server as it does itself (cmd/server), with what follows
// them: failed steps explained in the background, and the watch for silent ones.
func newHub(ctx context.Context, t *testing.T, s store.Store, ends *events.EndIndex, explainer *explain.Explainer) (*events.Hub, *stall.Watchdog) {
	t.Helper()
	hub := events.NewHub(events.Options{Recorders: []events.Recorder{ends}})
	require.NoError(t, hub.Seed(s))
	worker.New(hub, explainer, s, worker.Options{}).Start(ctx)
	stalls := stall.New(hub, s, stall.Options{Tick: StallTick})
	stalls.Start(ctx)
	server.Config.Services.Events, server.Config.Services.Stalls = hub, stalls
	return hub, stalls
}

// RestartServer restarts the server's queue, its gRPC service and its views
// on the same store and address, as a deploy does: what they hold in memory
// is lost, they start from the store; the agents connected reconnect.
func (env *ServerEnv) RestartServer(t *testing.T) {
	t.Helper()
	env.StopServer()
	env.StartServerAgain(t)
}

// StopServer stops the server's gRPC service and its queue, as a server
// that went away: its agents cannot reach it until StartServerAgain.
func (env *ServerEnv) StopServer() {
	env.apiMu.Lock()
	stopAPI := env.stopAPI
	env.apiMu.Unlock()
	if stopAPI != nil {
		stopAPI()
	}
	env.stopInbox()
	env.stopPulls()
	env.stopGRPC()
	env.stopQueue(nil)
}

// StartServerAgain starts the server StopServer stopped, on the same store
// and address: the queue starts from the store, the agents reconnect.
func (env *ServerEnv) StartServerAgain(t *testing.T) {
	t.Helper()
	configLock.Lock()
	queueCtx, stopQueue := context.WithCancelCause(env.ctx)
	t.Cleanup(func() { stopQueue(nil) })
	restarted, err := queue.New(queueCtx, queue.Config{Backend: queue.TypeMemory, Store: env.Store})
	require.NoError(t, err, "create queue")
	env.Events, env.Stalls = newHub(t.Context(), t, env.Store, env.ends, env.Explain)
	sched := newScheduler(t.Context(), env.Store, restarted, env.PubSub, envPulls{&env}, env.Events, env.Durations, env.Stalls)
	server.Config.Services.Scheduler = sched
	server.Config.Services.Outputs = newOutputs(t, env.Store, env.Blobs, env.outputsExpired)
	env.WorkflowEnd.Publisher = sched
	env.Queue = restarted
	env.stopQueue = stopQueue
	env.startPulls(env.ctx, t)
	env.eventsV2Once = sync.Once{} // its views have the events and the board of before
	configLock.Unlock()

	_, env.stopGRPC = startGRPCServer(env.ctx, t, env.rpcStore, env.WorkflowEnd, env.steps, env.GRPCAddr)
	env.startInbox(env.ctx, t)
	if addr := strings.TrimPrefix(env.apiURL(), "http://"); addr != "" {
		env.loadAPI(t)
		env.serveAPI(t, addr)
	}
}

// FailWorkflowFinish has the next n writes of a workflow's end its agent
// reports fail with err, as the database going away would.
func (env *ServerEnv) FailWorkflowFinish(n int, err error) {
	env.rpcStore.failWorkflowFinish(n, err)
}

// PanicAfterWorkflowFinish has the handler that writes the next end of a workflow
// its agent reports panic once that is written.
func (env *ServerEnv) PanicAfterWorkflowFinish() { env.rpcStore.breakAfterWorkflowFinish() }

// LoseCancel has the next cancel of a pipeline a step makes written, its
// answer lost with err.
func (env *ServerEnv) LoseCancel(err error) {
	env.rpcStore.loseCancel(err)
}

// FailStepSkip has the next write of a step skipped fail with err.
func (env *ServerEnv) FailStepSkip(err error) {
	env.rpcStore.failStepSkip(err)
}

// FailStepEnd has the next n writes of a step's end its agent reports fail
// with err.
func (env *ServerEnv) FailStepEnd(n int, err error) {
	env.rpcStore.failStepEnd(n, err)
}

// WorkflowFinishFailed tells how many writes of a workflow's end failed so
// far, as FailWorkflowFinish told.
func (env *ServerEnv) WorkflowFinishFailed() int {
	return env.rpcStore.workflowFinishFailed()
}

// StopStatuses stops the sender of commit statuses as a server that stops
// does: what it has not sent by then it does not send.
func (env *ServerEnv) StopStatuses() {
	configLock.Lock()
	defer configLock.Unlock()
	env.stopStatuses(nil)
	server.Config.Services.Statuses.Wait()
}

// StartStatuses starts a sender of commit statuses on the same store, as the
// server started again does.
func (env *ServerEnv) StartStatuses(ctx context.Context) {
	configLock.Lock()
	defer configLock.Unlock()
	statusCtx, stopStatuses := context.WithCancelCause(ctx)
	env.stopStatuses = stopStatuses
	server.Config.Services.Statuses = newStatusSender(statusCtx, env.Store, env.Manager)
	server.Config.Services.Statuses.Resend(statusCtx)
}

func newStatusSender(ctx context.Context, s store.Store, mgr services.Manager) *forgestatus.Sender {
	return forgestatus.New(ctx, s, mgr.ForgeFromRepo, func(ctx context.Context, f forge.Forge, u *model.User) {
		forge.Refresh(ctx, f, s, u)
	}, statusPolicy)
}

// newTestManager builds a services.Manager whose SetupForge always returns
// the provided forge, bypassing real forge instantiation.
func newTestManager(s store.Store, mockForge forge.Forge) (services.Manager, error) {
	cmd := &cli.Command{
		Flags: []cli.Flag{
			// Config fetch tuning.
			&cli.DurationFlag{Name: "forge-timeout", Value: defaultTimeout},
			&cli.UintFlag{Name: "forge-retry", Value: defaultRetry},
			&cli.StringSliceFlag{Name: "environment"},
			// services.NewManager reads the forge type from a cli flag and
			// drives a type-switch in setupForgeService. We set the gitea flag
			// to satisfy that switch; the actual forge instance is overridden
			// below via the SetupForge hook, so the switch result is unused.
			&cli.BoolFlag{Name: string(TestForgeType), Value: true},
			&cli.StringFlag{Name: "forge-url", Value: "https://forge.example.test"},
			&cli.StringSliceFlag{Name: "default-pipeline-configs", Value: constant.DefaultConfigOrder},
			&cli.StringSliceFlag{Name: "default-pipeline-config-extensions", Value: constant.DefaultConfigExtensions},
		},
	}

	setupForge := services.SetupForge(func(*model.Forge) (forge.Forge, error) {
		return mockForge, nil
	})

	return services.NewManager(cmd, s, setupForge)
}

// The jobs of the steps that end, as the server (cmd/server) queues them.
type stepJobs struct {
	queue jobs.Enqueuer
	seal  *logseal.Sealer
}

func (j stepJobs) Ended(step *model.Step) error {
	return errors.Join(testresults.Enqueue(j.queue, step), j.seal.Ended(j.queue, step))
}

func (j stepJobs) Logged(step *model.Step) error {
	return errors.Join(testresults.EnqueueLate(j.queue, step), j.seal.Logged(j.queue, step))
}

// sealDelay is how soon after a step's end its log is sealed.
const sealDelay = 3 * time.Second

// newLogStore is where logs are kept: in files, or in the store.
func newLogStore(t *testing.T, s store.Store, files bool) log.Service {
	t.Helper()
	if !files {
		return s
	}
	logs, err := service_log_file.NewLogStore(t.TempDir())
	require.NoError(t, err)
	return logs
}

// LogLate has a step that ended log more lines, as the gRPC service does.
func (env *ServerEnv) LogLate(t *testing.T, step *model.Step, entries []*model.LogEntry) {
	t.Helper()
	require.True(t, step.State.IsDone())
	require.NoError(t, env.steps.Logged(step))
	require.NoError(t, server.Config.Services.LogStore.LogAppend(t.Context(), step, entries))
}

// startStepJobs runs the jobs of the steps that end, as the server does
// (cmd/server), until the test ends.
func startStepJobs(t *testing.T, s store.Store, logs log.Service, sealer *logseal.Sealer) stepJobs {
	t.Helper()
	runner, err := jobs.New(s, jobs.Options{Poll: jobsPoll})
	require.NoError(t, err, "create the runner of the jobs")
	require.NoError(t, testresults.Register(runner, s, logs))
	require.NoError(t, sealer.Register(runner, nil))
	ctx, stop := context.WithCancelCause(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() { runner.Run(ctx) })
	t.Cleanup(func() {
		stop(nil)
		wg.Wait()
	})
	return stepJobs{queue: runner, seal: sealer}
}

// startGRPCServer binds to a random TCP port and serves Woodpecker's gRPC
// services via the shared server_rpc.Serve helper. A fresh prometheus.Registry
// is passed so subtests don't collide on metric names.
//
// Shutdown is synchronous: t.Cleanup cancels the serve context (triggering
// GracefulStop inside Serve) and then blocks until Serve has returned.
// Without this wait, the next subtest can start while the previous server's
// goroutines are still live, which races on shared state like server.Config.
func startGRPCServer(ctx context.Context, t *testing.T, s store.Store, end pipeline.WorkflowEnd, steps stepJobs, addr string) (string, func()) {
	t.Helper()

	lis, err := net.Listen("tcp", addr)
	require.NoError(t, err, "listen on %s for gRPC", addr)
	addr = lis.Addr().String()

	serveCtx, cancel := context.WithCancelCause(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = server_rpc.Serve(serveCtx, server_rpc.ServeConfig{
			Listener:         lis,
			Store:            s,
			Scheduler:        server.Config.Services.Scheduler,
			Logger:           server.Config.Services.Logs,
			JWTSecret:        TestJWTSecret,
			AgentToken:       TestAgentToken,
			KeepaliveMinTime: shortTimeout,
			WorkflowEnd:      end,
			StepJobs:         steps,
			Outputs:          server.Config.Services.Outputs,
		})
	}()

	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel(nil)
			<-stopped
		})
	}
	t.Cleanup(stop)
	return addr, stop
}
