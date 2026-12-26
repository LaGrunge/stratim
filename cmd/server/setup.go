// Copyright 2022 Woodpecker Authors
// Copyright 2018 Drone.IO Inc.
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
	"encoding/base32"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/rs/zerolog/log"
	"github.com/tink-crypto/tink-go/v2/subtle/random"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/jsonnet"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/bottoken"
	"go.woodpecker-ci.org/woodpecker/v3/server/cache"
	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain/worker"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge/setup"
	"go.woodpecker-ci.org/woodpecker/v3/server/forgestatus"
	"go.woodpecker-ci.org/woodpecker/v3/server/logging"
	"go.woodpecker-ci.org/woodpecker/v3/server/logseal"
	"go.woodpecker-ci.org/woodpecker/v3/server/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/pubsub/memory"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
	"go.woodpecker-ci.org/woodpecker/v3/server/queue"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler"
	"go.woodpecker-ci.org/woodpecker/v3/server/services"
	service_log "go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log/addon"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log/chunked"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log/file"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/permissions"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	"go.woodpecker-ci.org/woodpecker/v3/server/stall"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

func setupStore(ctx context.Context, c *cli.Command, settings model.ServerSettings) (store.Store, error) {
	datasource := c.String("db-datasource")
	driver := c.String("db-driver")
	xorm := store.XORM{
		Log:             c.Bool("db-log"),
		ShowSQL:         c.Bool("db-log-sql"),
		MaxOpenConns:    c.Int("db-max-open-connections"),
		MaxIdleConns:    c.Int("db-max-idle-connections"),
		ConnMaxLifetime: c.Duration("db-max-connection-timeout"),
		SlowQuery:       c.Duration("db-slow-query"),
	}

	if driver == "sqlite3" {
		if datastore.SupportedDriver("sqlite3") {
			log.Debug().Msg("server has sqlite3 support")
		} else {
			log.Debug().Msg("server was built without sqlite3 support!")
		}
	}

	if !datastore.SupportedDriver(driver) {
		return nil, fmt.Errorf("database driver '%s' not supported", driver)
	}

	if driver == "sqlite3" {
		if err := checkSqliteFileExist(datasource); err != nil {
			return nil, fmt.Errorf("check sqlite file: %w", err)
		}
	}

	opts := &store.Opts{
		Driver:   driver,
		Config:   datasource,
		XORM:     xorm,
		Settings: settings,
	}
	log.Debug().Str("driver", driver).Any("xorm", xorm).Msg("setting up datastore")
	store, err := datastore.NewEngine(opts)
	if err != nil {
		return nil, fmt.Errorf("could not open datastore: %w", err)
	}

	if err = store.Ping(); err != nil {
		return nil, err
	}

	if err := store.Migrate(ctx, c.Bool("migrations-allow-long")); err != nil {
		return nil, fmt.Errorf("could not migrate datastore: %w", err)
	}

	return store, nil
}

// serverSettings are what the server is set to for its repos and organizations.
func serverSettings(c *cli.Command) (model.ServerSettings, error) {
	is := model.ServerSettings{MaxTimeoutMinutes: c.Int64("max-pipeline-timeout"), ConfigPaths: c.StringSlice("default-pipeline-configs")}
	timeout := c.Int64("default-pipeline-timeout")
	if is.MaxTimeoutMinutes > 0 {
		timeout = min(timeout, is.MaxTimeoutMinutes)
	}
	events := make([]model.WebhookEvent, 0)
	for _, event := range c.StringSlice("default-cancel-previous-pipeline-events") {
		events = append(events, model.WebhookEvent(event))
	}
	defaults := make(model.SettingsPatch)
	for _, flag := range []struct {
		name  string
		patch model.SettingsPatch
	}{
		{"default-pipeline-timeout", model.TimeoutMinutes.Patch(timeout)},
		{"default-allow-pull-requests", model.AcceptPulls.Patch(c.Bool("default-allow-pull-requests"))},
		{"default-approval-mode", model.ApprovalRequiredFor.Patch(model.ApprovalMode(c.String("default-approval-mode")))},
		{"default-cancel-previous-pipeline-events", model.CancelPreviousEvents.Patch(events)},
	} {
		if err := flag.patch.Validate(model.SettingsOrg, model.SettingForServerAdmins, &is); err != nil {
			return is, fmt.Errorf("%s: %w", flag.name, err)
		}
		maps.Copy(defaults, flag.patch)
	}
	stored, err := defaults.Apply("")
	if err != nil {
		return is, err
	}
	is.Defaults, err = model.ReadSettings(model.SettingsDefault, stored)
	return is, err
}

func checkSqliteFileExist(path string) error {
	_, err := os.Stat(path)
	if err != nil && os.IsNotExist(err) {
		log.Warn().Msgf("no sqlite3 file found, will create one at '%s'", path)
		return nil
	}
	return err
}

// setupWorkflowEnd is what follows every workflow's end, through the
// server's services, which are set up by then; its metrics registered into
// registerer.
func setupWorkflowEnd(s store.Store, registerer prometheus.Registerer) pipeline.WorkflowEnd {
	return pipeline.WorkflowEnd{
		Store:     s,
		Publisher: server.Config.Services.Scheduler,
		Logs:      server.Config.Services.Logs,
		Statuses:  server.Config.Services.Statuses,
		Metrics:   newWorkflowEndMetrics(registerer),
		Jobs:      newPipelineJobs(server.Config.Services.Jobs),
		StepJobs:  newStepJobs(server.Config.Services.Jobs, server.Config.Services.LogSeal),
	}
}

// startBotTokenAuditPurge deletes, now and every hour, the audit lines of
// bot token calls older than their retention.
func startBotTokenAuditPurge(ctx context.Context, bg *background, c *cli.Command, s store.Store) error {
	retention := c.Duration("bot-token-audit-retention")
	if retention < time.Hour {
		return fmt.Errorf("bot-token-audit-retention: want at least 1h, got %s", retention)
	}
	bg.Go(func() { bottoken.RunPurge(ctx, s, retention) })
	return nil
}

// startCanceledWorkflowsSweep kills, now and every minute, the workflows a
// cancel left that nothing ends any more once their time is up (a restart
// loses the queue's running tasks), and ends the pipelines that did not reach the
// queue, their ends followed by end.
func startCanceledWorkflowsSweep(ctx context.Context, bg *background, end pipeline.WorkflowEnd) {
	bg.Go(func() { pipeline.RunCanceledWorkflowsSweep(ctx, end, pipeline.SweepInterval) })
}

func setupQueue(ctx context.Context, s store.Store) (queue.Queue, error) {
	return queue.New(ctx, queue.Config{
		Backend: queue.TypeMemory,
		Store:   s,
	})
}

func setupMembershipService(_ context.Context, _store store.Store) cache.MembershipService {
	return cache.NewMembershipService()
}

func setupLogStore(c *cli.Command, s store.Store) (service_log.Service, error) {
	switch c.String("log-store") {
	case "file":
		return file.NewLogStore(c.String("log-store-file-path"))
	case "addon":
		return addon.Load(c.String("log-store-file-path"))
	default:
		return s, nil
	}
}

const jwtSecretID = "jwt-secret"

func setupGrpcSecret(secret string) (string, bool) {
	if secret != "" {
		return secret, false
	}

	return base32.StdEncoding.EncodeToString(random.GetRandomBytes(32)), true
}

func setupJWTSecret(_store store.Store) (string, error) {
	jwtSecret, err := _store.ServerConfigGet(jwtSecretID)
	if errors.Is(err, types.ErrRecordNotExist) {
		jwtSecret := base32.StdEncoding.EncodeToString(
			random.GetRandomBytes(32),
		)
		err = _store.ServerConfigSet(jwtSecretID, jwtSecret)
		if err != nil {
			return "", err
		}
		log.Debug().Msg("created jwt secret")
		return jwtSecret, nil
	}

	if err != nil {
		return "", err
	}

	return jwtSecret, nil
}

func setupEvilGlobals(ctx context.Context, bg *background, c *cli.Command, s store.Store) (err error) {
	// services
	server.Config.Services.Logs = logging.New()
	server.Config.Services.Membership = setupMembershipService(ctx, s)
	pubsub := memory.New()
	taskQueue, err := setupQueue(ctx, s)
	if err != nil {
		return fmt.Errorf("could not setup queue: %w", err)
	}
	if q, ok := taskQueue.(queue.BackgroundWaiter); ok {
		bg.Add(q.WaitBackground)
	}
	bufferSize := c.Int("events-buffer-size")
	if err := events.CheckBufferSize(bufferSize); err != nil {
		return fmt.Errorf("events-buffer-size: %w", err)
	}
	log.Info().Int("events", bufferSize).Msg("pipeline events: keeping the latest for replay")
	// the ends of pipelines, kept as the events tell them, for the metrics
	// of agents
	ends := events.NewEndIndex(nil)
	server.Config.Services.Events = events.NewHub(events.Options{BufferSize: bufferSize, Recorders: []events.Recorder{ends}})
	server.Config.Services.LogStore, err = setupLogStore(c, s)
	if err != nil {
		return fmt.Errorf("could not setup log store: %w", err)
	}
	server.Config.Services.Blobs, err = setupBlobStore(ctx, c, prometheus.DefaultRegisterer)
	if err != nil {
		return fmt.Errorf("could not setup blob store: %w", err)
	}
	blobs := server.Config.Services.Blobs
	bg.Go(func() { blob.RunSweep(ctx, blobs) })
	server.Config.Services.Outputs, err = setupOutputs(c, s, blobs)
	if err != nil {
		return err
	}
	if c.Bool("log-seal") && !blobStoreConfigured(c) {
		return errors.New("STRATIM_LOG_SEAL moves the logs to the blob store: set WOODPECKER_BLOB_STORE or WOODPECKER_BLOB_STORE_FILE_PATH")
	}
	logs := chunked.New(server.Config.Services.LogStore, s, blobs)
	server.Config.Services.LogStore = logs
	server.Config.Server.PublicOutputs = c.Bool("outputs-public")
	groups := explain.NewGroups(ctx, logs, s)
	bg.Add(groups.Wait)
	server.Config.Services.Explain = explain.New(server.Config.Services.LogStore, explain.Options{Tests: s, Causes: s, Groups: groups})
	server.Config.Services.LogStore = explain.ForgetDeleted(server.Config.Services.LogStore, server.Config.Services.Explain, s, server.Config.Services.Events)
	server.Config.Services.LogSeal = logseal.New(s, logs, blobs, logseal.Options{
		Enabled: c.Bool("log-seal"), NoSweep: !c.Bool("log-seal-sweep"), Workers: c.Int("log-seal-workers"),
		Keep: c.Duration("log-seal-keep"), Delete: server.Config.Services.LogStore.LogDelete,
	})
	server.Config.Services.LogWindows = explain.NewWindows(server.Config.Services.LogStore, server.Config.Services.Explain)
	if err := server.Config.Services.Events.Seed(s); err != nil {
		return err
	}
	friction, counters, objectives, err := mcp.Setup(prometheus.DefaultRegisterer, ends)
	if err != nil {
		return fmt.Errorf("register the metrics of agents: %w", err)
	}
	server.Config.Services.MCP = friction
	server.Config.Services.SLO = sli.NewTracker(slices.Concat(sli.DefaultObjectives(), objectives), counters, nil)
	server.Config.Services.Durations = summary.NewDurations(0)
	if workers := c.Int("explain-workers"); workers > 0 {
		pool := worker.New(server.Config.Services.Events, server.Config.Services.Explain, s, worker.Options{
			Workers: workers,
			Timeout: c.Duration("explain-timeout"),
		})
		pool.Start(ctx)
		bg.Add(pool.Wait)
		log.Info().Int("workers", workers).Msg("failed steps: explaining them in the background")
	}
	stallAfter := c.Duration("step-stall-after")
	if err := stall.CheckAfter(stallAfter); err != nil {
		return fmt.Errorf("step-stall-after: %w", err)
	}
	server.Config.Services.Stalls = stall.New(server.Config.Services.Events, s, stall.Options{After: stallAfter})
	server.Config.Services.Stalls.Start(ctx)
	bg.Add(server.Config.Services.Stalls.Wait)
	// the rows of the Actions page, read again after events, and the pull
	// requests kept in the store: no request asks a forge
	server.Config.Services.Board = view.NewBoard(server.Config.Services.Events, s)
	server.Config.Services.Manager, err = services.NewManager(c, s, setup.Forge)
	if err != nil {
		return fmt.Errorf("could not setup service manager: %w", err)
	}
	forgeOf := server.Config.Services.Manager.ForgeFromRepo
	server.Config.Services.Pulls = pulls.New(s, forgeOf,
		pulls.NewWriter(s, forgeOf, server.Config.Services.Events, server.Config.Services.Board.Changed))
	// the watchdog after the hub: a step.started comes before its step.stalled;
	// the CI of a pull request before it: the event is told of a row that has it
	server.Config.Services.Scheduler = scheduler.NewScheduler(ctx, s, taskQueue, pubsub,
		scheduler.WithPipelineObserver(pulls.NewHeadObserver(server.Config.Services.Pulls)),
		scheduler.WithPipelineObserver(server.Config.Services.Events),
		scheduler.WithPipelineObserver(server.Config.Services.Durations),
		scheduler.WithPipelineObserver(server.Config.Services.Stalls))
	server.Config.Services.Board.Start(ctx)
	statusPolicy := forgestatus.DefaultPolicy
	statusPolicy.ResendSince = c.Duration("forge-status-resend-since")
	statusPolicy.ResendMax = c.Int("forge-status-resend-max")
	server.Config.Services.Statuses = forgestatus.New(ctx, s, server.Config.Services.Manager.ForgeFromRepo,
		func(ctx context.Context, f forge.Forge, u *model.User) { forge.Refresh(ctx, f, s, u) }, statusPolicy)
	bg.Add(server.Config.Services.Statuses.Wait)
	// the background jobs: their kinds are handled before the server runs it
	if server.Config.Services.Jobs, err = setupJobs(s, server.Config.Services.LogStore, server.Config.Services.Pulls, server.Config.Services.Outputs, server.Config.Services.LogSeal, prometheus.DefaultRegisterer); err != nil {
		return fmt.Errorf("could not setup the background jobs: %w", err)
	}

	// agents
	server.Config.Agent.DisableUserRegisteredAgentRegistration = c.Bool("disable-user-agent-registration")

	// authentication
	server.Config.Pipeline.AuthenticatePublicRepos = c.Bool("authenticate-public-repos")
	server.Config.Server.AsyncRepositoryUpdate = c.Bool("async-repository-update")
	server.Config.Server.Pprof = c.Bool("pprof")
	server.Config.Server.TrustedProxies, err = parseTrustedProxies(c.StringSlice("trusted-proxies"))
	if err != nil {
		return fmt.Errorf("trusted-proxies: %w", err)
	}

	// Cloning
	server.Config.Pipeline.DefaultClonePlugin = c.String("default-clone-plugin")
	server.Config.Pipeline.TrustedClonePlugins = c.StringSlice("plugins-trusted-clone")
	server.Config.Pipeline.TrustedClonePlugins = append(server.Config.Pipeline.TrustedClonePlugins, server.Config.Pipeline.DefaultClonePlugin)

	_labels := c.StringSlice("default-workflow-labels")
	labels := make(map[string]string, len(_labels))
	for _, v := range _labels {
		name, value, ok := strings.Cut(v, "=")
		if !ok {
			return fmt.Errorf("invalid label filter: %s", v)
		}
		labels[name] = value
	}
	server.Config.Pipeline.DefaultWorkflowLabels = labels

	// backend options for pipeline compiler
	server.Config.Pipeline.Proxy.No = c.String("backend-no-proxy")
	server.Config.Pipeline.Proxy.HTTP = c.String("backend-http-proxy")
	server.Config.Pipeline.Proxy.HTTPS = c.String("backend-https-proxy")

	// pipeline config paths
	server.Config.Pipeline.ConfigPaths = c.StringSlice("default-pipeline-configs")
	server.Config.Pipeline.ConfigExtensions = c.StringSlice("default-pipeline-config-extensions")
	setupJsonnet(c) //nolint:contextcheck // each evaluation has a timeout of its own and serves no single request

	// server configuration
	server.Config.Server.JWTSecret, err = setupJWTSecret(s)
	if err != nil {
		return fmt.Errorf("could not setup jwt secret: %w", err)
	}
	server.Config.Server.Cert = c.String("server-cert")
	server.Config.Server.Key = c.String("server-key")
	server.Config.Server.AgentToken = c.String("agent-secret")
	serverHost := strings.TrimSuffix(c.String("server-host"), "/")
	server.Config.Server.Host = serverHost
	if c.IsSet("server-webhook-host") {
		server.Config.Server.WebhookHost = c.String("server-webhook-host")
	} else {
		server.Config.Server.WebhookHost = serverHost
	}
	server.Config.Services.Pulls.UpdateHooks(server.Config.Server.WebhookHost)
	server.Config.Server.OAuthHost = serverHost
	server.Config.Server.Port = c.String("server-addr")
	server.Config.Server.PortTLS = c.String("server-addr-tls")
	server.Config.Server.StatusContext = c.String("status-context")
	server.Config.Server.StatusContextFormat = c.String("status-context-format")
	server.Config.Server.SessionExpires = c.Duration("session-expires")
	u, _ := url.Parse(server.Config.Server.Host)
	rootPath := strings.TrimSuffix(u.Path, "/")
	if rootPath != "" && !strings.HasPrefix(rootPath, "/") {
		rootPath = "/" + rootPath
	}
	server.Config.Server.RootPath = rootPath
	server.Config.Server.CustomCSSFile = strings.TrimSpace(c.String("custom-css-file"))
	server.Config.Server.CustomJsFile = strings.TrimSpace(c.String("custom-js-file"))
	server.Config.Pipeline.Networks = c.StringSlice("network")
	server.Config.Pipeline.Volumes = c.StringSlice("volume")
	server.Config.WebUI.EnableSwagger = c.Bool("enable-swagger")
	server.Config.WebUI.SkipVersionCheck = c.Bool("skip-version-check")
	server.Config.WebUI.MaxPipelineLogLineCount = c.Uint("max-pipeline-log-line-count")
	server.Config.Pipeline.PrivilegedPlugins = c.StringSlice("plugins-privileged")

	// TODO: remove with version 4.x
	server.Config.Pipeline.ForceIgnoreServiceFailure = c.Bool("force-ignore-service-failure")
	if server.Config.Pipeline.ForceIgnoreServiceFailure {
		log.Info().Msg("WOODPECKER_FORCE_IGNORE_SERVICE_FAILURE is true by default. To prepare for v4.0.0, set it to false and update your pipeline definitions if needed.")
	}

	// prometheus
	server.Config.Prometheus.AuthToken = c.String("prometheus-auth-token")

	// permissions
	server.Config.Permissions.Open = c.Bool("open")
	server.Config.Permissions.Admins = permissions.NewAdmins(c.StringSlice("admin"))
	server.Config.Permissions.Orgs = permissions.NewOrgs(c.StringSlice("orgs"))
	server.Config.Permissions.OwnersAllowlist = permissions.NewOwnersAllowlist(c.StringSlice("repo-owners"))
	return nil
}

// minJsonnetMemoryMiB is the least memory an evaluation gets: below it, the
// child cannot even start.
const minJsonnetMemoryMiB = 256

// setupJsonnet evaluates jsonnet configs in child processes of this binary,
// so that a config can neither hang the server nor take its memory. If that
// does not work, jsonnet configs fail rather than run unguarded.
func setupJsonnet(c *cli.Command) {
	timeout := c.Duration("jsonnet-timeout")
	memory := uint64(max(c.Int("jsonnet-memory-mib"), minJsonnetMemoryMiB)) << 20 //nolint:gosec,mnd
	evaluate := jsonnet.Subprocess(serverBinary(), timeout, memory)
	if err := jsonnet.SelfCheck(evaluate); err != nil {
		log.Error().Err(err).Msg("jsonnet configs cannot be evaluated in a child process; they fail until a check passes")
		evaluate = jsonnet.Recovering(evaluate, err, time.Minute)
	}
	jsonnet.Default = jsonnet.NewRenderer(evaluate, c.Int("jsonnet-concurrency"))

	if msg := jsonnetExtensionsProblem(server.Config.Pipeline.ConfigExtensions); msg != "" {
		log.Warn().Msg(msg)
	}
}

// serverBinary is how this binary can be run again: on Linux through
// /proc/self/exe, which still works when the file was replaced since start.
func serverBinary() string {
	if runtime.GOOS == "linux" {
		return "/proc/self/exe"
	}
	if executable, err := os.Executable(); err == nil {
		return executable
	}
	return os.Args[0]
}

// jsonnetExtensionsProblem says what is wrong with config extensions that
// leave jsonnet half read, or "".
func jsonnetExtensionsProblem(extensions []string) string {
	hasConfigs, hasLibraries := slices.Contains(extensions, jsonnet.Ext), slices.Contains(extensions, jsonnet.LibExt)
	switch {
	case hasConfigs && !hasLibraries:
		return fmt.Sprintf("pipeline config extensions include %s but not %s: jsonnet configs cannot import their libraries", jsonnet.Ext, jsonnet.LibExt)
	case !hasConfigs && hasLibraries:
		return fmt.Sprintf("pipeline config extensions include %s but not %s: jsonnet libraries are fetched but no config is read", jsonnet.LibExt, jsonnet.Ext)
	}
	return ""
}

// parseTrustedProxies reads the addresses and networks of the trusted
// proxies: each an IP address or a CIDR network, blanks around it trimmed,
// empty ones left out.
func parseTrustedProxies(values []string) ([]string, error) {
	var proxies []string
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, _, err := net.ParseCIDR(value); err != nil && net.ParseIP(value) == nil {
			return nil, fmt.Errorf("%q is no IP address or CIDR network", value)
		}
		proxies = append(proxies, value)
	}
	return proxies, nil
}
