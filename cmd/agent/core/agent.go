// Copyright 2023 Woodpecker Authors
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

package core

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"go.woodpecker-ci.org/woodpecker/v3/agent"
	"go.woodpecker-ci.org/woodpecker/v3/agent/outputs"
	agent_rpc "go.woodpecker-ci.org/woodpecker/v3/agent/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/delivery"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/shared/logger"
	"go.woodpecker-ci.org/woodpecker/v3/shared/utils"
	"go.woodpecker-ci.org/woodpecker/v3/version"
)

const (
	reportHealthInterval           = time.Second * 10
	authInterceptorRefreshInterval = time.Minute * 30
)

func run(ctx context.Context, c *cli.Command, backends []types.Backend) error {
	log.Info().Str("version", version.String()).Msg("Starting Woodpecker agent")

	agentCtx, ctxCancel := context.WithCancelCause(ctx)
	defer func() {
		log.Info().Msg("shutdown of whole agent")
		ctxCancel(nil)
	}()

	serviceWaitingGroup := errgroup.Group{}

	agentConfigPath := c.String("agent-config")
	hostname := c.String("hostname")
	if len(hostname) == 0 {
		hostname, _ = os.Hostname()
	}

	maxWorkflows := c.Int("max-workflows")
	singleWorkflow := c.Bool("single-workflow")
	if singleWorkflow && maxWorkflows > 1 {
		log.Warn().Msgf("max-workflows forced from %d to 1 due to agent running single workflow mode.", maxWorkflows)
		maxWorkflows = 1
	}

	counter.Polling = maxWorkflows
	counter.Running = 0

	if c.Bool("healthcheck") {
		serviceWaitingGroup.Go(
			func() error {
				server := &http.Server{Addr: c.String("healthcheck-addr")}
				go func() {
					<-agentCtx.Done()
					log.Info().Msg("shutdown healthcheck server ...")

					shutdownCtx, shutdownCtxCancel := agent.GetShutdownContext()
					defer shutdownCtxCancel()

					if err := server.Shutdown(shutdownCtx); err != nil { //nolint:contextcheck
						log.Error().Err(err).Msg("shutdown healthcheck server failed")
					} else {
						log.Info().Msg("healthcheck server stopped")
					}
				}()
				if err := server.ListenAndServe(); err != nil {
					log.Error().Err(err).Msgf("cannot listen on address %s", c.String("healthcheck-addr"))
				}
				return nil
			},
		)
	}

	agentConfig := readAgentConfig(agentConfigPath)

	spoolMaxBytes, err := diskMaxBytes("WOODPECKER_LOG_SPOOL_MAX_SIZE", c.Int("log-spool-max-size"))
	if err != nil {
		return err
	}
	if spoolMaxBytes > 0 {
		if err := agent_rpc.CheckLogSpoolDir(c.String("log-spool-dir")); err != nil {
			return err
		}
	}

	grpcClientCtx, grpcClientCtxCancel := context.WithCancelCause(context.Background())
	defer grpcClientCtxCancel(nil)

	if c.Bool("grpc-secure") {
		log.Trace().Msg("use ssl for grpc")
	}

	skipInsecure := c.Bool("grpc-skip-insecure")
	if c.IsSet("grpc-skip-insecure-deprecated") && !c.IsSet("grpc-skip-insecure") {
		skipInsecure = c.Bool("grpc-skip-insecure-deprecated")
		log.Warn().Msg("WOODPECKER_GRPC_VERIFY is deprecated, use WOODPECKER_GRPC_SKIP_VERIFY")
	}

	agentConn, err := agent_rpc.Dial(grpcClientCtx, grpcDialConfig(c, agentConfig, skipInsecure)) //nolint:contextcheck
	if err != nil {
		return err
	}
	defer agentConn.Close()

	// Persist the agent ID received during auth so that crashloops reuse the
	// same server-side entry instead of creating a new one on every restart.
	if agentConfigPath != "" {
		agentConfig.AgentID = agentConn.AgentID
		if err := writeAgentConfig(agentConfig, agentConfigPath); err == nil {
			log.Debug().Msgf("persisted agent ID %d after auth", agentConfig.AgentID)
		}
	}

	// the last lines are sent when the agent stops too
	logCtx, stopLogs := context.WithCancelCause(context.WithoutCancel(ctx))
	defer stopLogs(nil)
	client := agent_rpc.NewGrpcClient(
		logCtx, agentConn.MainConn,
		agent_rpc.SetConnectionRetryTimeout(c.Duration("retry-timeout")),
		agent_rpc.SetLogEntryBufferSize(c.Int("log-entry-stream-buffer-size")),
		agent_rpc.SetLogSpool(c.String("log-spool-dir"), spoolMaxBytes),
	)
	agentConfigPersisted := atomic.Bool{}

	grpcCtx := metadata.NewOutgoingContext(grpcClientCtx, metadata.Pairs(
		"hostname", hostname,
		"proto-version", strconv.Itoa(int(agent_rpc.ClientGrpcVersion)),
	))

	// check if grpc server version is compatible with agent
	grpcServerVersion, err := client.Version(grpcCtx) //nolint:contextcheck
	if err != nil {
		log.Error().Err(err).Msg("could not get grpc server version")
		return err
	}
	if grpcServerVersion.GrpcVersion != agent_rpc.ClientGrpcVersion {
		err := errors.New("GRPC version mismatch")
		log.Error().Err(err).Msgf("server version %s does report grpc version %d but we only understand %d",
			grpcServerVersion.ServerVersion,
			grpcServerVersion.GrpcVersion,
			agent_rpc.ClientGrpcVersion)
		return err
	}

	// new engine
	backendCtx := context.WithValue(agentCtx, types.CliCommand, c)
	backendName := c.String("backend-engine")
	backendEngine, err := backend.FindBackend(backendCtx, backends, backendName)
	if err != nil {
		log.Error().Err(err).Msgf("cannot find backend engine '%s'", backendName)
		return err
	}
	if !backendEngine.IsAvailable(backendCtx) {
		log.Error().Str("engine", backendEngine.Name()).Msg("selected backend engine is unavailable")
		return fmt.Errorf("selected backend engine %s is unavailable", backendEngine.Name())
	}

	// load engine (e.g. init api client)
	engInfo, err := backendEngine.Load(backendCtx)
	if err != nil {
		log.Error().Err(err).Msg("cannot load backend engine")
		return err
	}
	log.Debug().Msgf("loaded %s backend engine", backendEngine.Name())

	outputsDisk, err := newOutputsDisk(c, backendEngine)
	if err != nil {
		return err
	}
	keeper := outputs.New(agentCtx, agentConn.MainConn, backendEngine.Name(), outputsDisk)
	if bringsInputs(backendEngine, outputsDisk) {
		agentConn.AddCapability(rpc.CapabilityInputs)
	}

	customLabels := make(map[string]string)
	if err := stringSliceAddToMap(c.StringSlice("labels"), customLabels); err != nil {
		return err
	}
	if len(customLabels) != 0 {
		log.Debug().Msgf("custom labels detected: %#v", customLabels)
	}

	agentConfig.AgentID, err = client.RegisterAgent(grpcCtx, rpc.AgentInfo{ //nolint:contextcheck
		Version:      version.String(),
		Backend:      backendEngine.Name(),
		Platform:     engInfo.Platform,
		Capacity:     maxWorkflows,
		CustomLabels: customLabels,
	})
	if err != nil {
		return err
	}

	var runners sync.WaitGroup
	wound := make(chan struct{})

	serviceWaitingGroup.Go(func() error {
		// we close grpc client context once unregister was handled
		defer grpcClientCtxCancel(nil)
		// we wait till agent context is done
		<-agentCtx.Done()
		// and till the server was told all: it takes nothing of an agent it
		// does not know
		select {
		case <-wound:
		case <-time.After(windUpTime):
			log.Warn().Msg("the agent is still busy stopping: it unregisters now")
		}
		// Remove stateless agents from server
		if !agentConfigPersisted.Load() {
			if client.IsConnected() {
				log.Debug().Msg("unregister agent from server ...")
				err := client.UnregisterAgent(grpcClientCtx)
				if err != nil {
					log.Err(err).Msg("failed to unregister agent from server")
				} else {
					log.Info().Msg("agent unregistered from server")
				}
			} else {
				log.Debug().Msg("skipping unregister: server not connected")
			}
		}
		return nil
	})

	if agentConfigPath != "" {
		if err := writeAgentConfig(agentConfig, agentConfigPath); err == nil {
			agentConfigPersisted.Store(true)
		}
	}

	// set default labels ...
	labels := make(map[string]string)
	labels[pipeline.LabelFilterHostname] = hostname
	labels[pipeline.LabelFilterPlatform] = engInfo.Platform
	labels[pipeline.LabelFilterBackend] = backendEngine.Name()
	labels[pipeline.LabelFilterRepo] = "*" // allow all repos by default
	// ... and let it overwrite by custom ones
	maps.Copy(labels, customLabels)

	log.Debug().Any("labels", labels).Msgf("agent configured with labels")

	filter := rpc.Filter{
		Labels: labels,
	}

	log.Debug().Msgf("agent registered with ID %d", agentConfig.AgentID)

	serviceWaitingGroup.Go(func() error {
		reportHealth(agentCtx, grpcCtx, client, keeper.Sending)
		return nil
	})

	// https://go.dev/blog/go1.22 fixed scope for goroutines in loops
	for i := range maxWorkflows {
		runners.Go(func() {
			runner := agent.NewRunner(client, filter, hostname, agentConfig.AgentID, counter, backendEngine).WithOutputs(keeper)
			log.Debug().Msgf("created new runner %d", i)

			for {
				if agentCtx.Err() != nil {
					return
				}

				log.Debug().Msg("polling new workflow")
				if err := runner.Run(agentCtx); err != nil {
					if errors.Is(err, agent_rpc.ErrConnectionLost) {
						log.Error().Err(err).Msg("connection to server lost, shutting down agent")
						ctxCancel(err)
						return
					}
					if singleWorkflow {
						log.Error().Err(err).Msg("runner done with error")
						ctxCancel(nil)
						return
					}
					log.Error().Err(err).Msg("runner error, retrying...")
					// Check if context is canceled
					if agentCtx.Err() != nil {
						return
					}
					// Wait a bit before retrying to avoid hammering the server
					select {
					case <-agentCtx.Done():
						return
					case <-time.After(time.Second * 5):
						// Continue to next iteration
					}
				}

				if singleWorkflow {
					keeper.Wait() // nothing else is sent once the agent ended
					log.Info().Msg("shutdown single workflow runner")
					ctxCancel(nil)
					return
				}
			}
		})
	}

	go func() {
		defer close(wound)
		<-agentCtx.Done()
		windUp(&runners, keeper, client) //nolint:contextcheck // for a time of its own
	}()

	log.Info().
		Str("version", version.String()).
		Str("backend", backendEngine.Name()).
		Str("platform", engInfo.Platform).
		Int("parallel workflows", maxWorkflows).
		Bool("single workflow", singleWorkflow).
		Msg("starting Woodpecker agent")

	err = serviceWaitingGroup.Wait()
	<-wound
	return err
}

// windUpTime is how long an agent that stops stays registered for its server
// to be told all: less than the ten seconds many give a container to stop.
const windUpTime = 8 * time.Second

type waiter interface{ Wait() }

// windUp waits, when the agent stops, until the runners ended and the server was
// told of the files that are not kept, and has the last lines of the logs sent.
func windUp(runners, keeper waiter, client rpc.Peer) {
	runners.Wait() // first: they give the keeper files
	keeper.Wait()
	flushLogs(client)
}

// reportHealth tells the server every while that the agent is there, and whether
// it is sending files, until agentCtx is done. The calls are made with grpcCtx.
func reportHealth(agentCtx, grpcCtx context.Context, client rpc.Peer, sending func() bool) {
	for {
		err := client.ReportHealth(grpcCtx, sending())
		if err == nil {
			noteContact()
		} else {
			log.Err(err).Msg("failed to report health")
			// Check if the error is due to context cancellation
			if grpcCtx.Err() != nil || agentCtx.Err() != nil {
				log.Debug().Msg("terminating health reporting due to context cancellation")
				return
			}
		}

		select {
		case <-agentCtx.Done():
			log.Debug().Msg("terminating health reporting")
			return
		case <-time.After(reportHealthInterval):
		}
	}
}

// flushLogs sends the last lines of the logs, for a few seconds at most.
func flushLogs(client rpc.Peer) {
	if client, ok := client.(agent.LogFlusher); ok {
		ctx, cancel := agent.GetShutdownContext()
		defer cancel()
		client.FlushLogs(ctx, "", 0)
	}
}

// bringsInputs tells whether the agent is able to have the files of others in the
// workspace of a step before it starts: they wait on the disk until all are there.
func bringsInputs(engine types.Backend, disk *snapshot.Disk) bool {
	_, able := engine.(delivery.Backend)
	return able && disk.Refused() == nil
}

// newOutputsDisk makes what the files of steps wait on to be sent. That it
// cannot be written to ends the agent only if the setting names the directory:
// else it keeps no files.
func newOutputsDisk(c *cli.Command, engine types.Backend) (*snapshot.Disk, error) {
	maxBytes, err := diskMaxBytes("STRATIM_OUTPUTS_MAX_DISK_MIB", c.Int("outputs-max-disk-mib"))
	if err != nil {
		return nil, err
	}
	if maxBytes == 0 {
		return snapshot.NoDisk(errors.New("this agent keeps no files, by its settings")), nil
	}
	dir := c.String("outputs-dir")
	disk := snapshot.NewDefaultDisk(dir, maxBytes)
	if c.IsSet("outputs-max-disk-mib") {
		disk = snapshot.NewDisk(dir, maxBytes)
	}
	if _, reads := engine.(snapshot.Backend); !reads {
		return disk, nil
	}
	if err := disk.Check(); err != nil && dir != "" {
		return nil, fmt.Errorf("cannot write to STRATIM_OUTPUTS_DIR: %w", err)
	} else if err != nil {
		log.Warn().Err(err).Msg("outputs: none are kept, as the temporary directory cannot be written to: set STRATIM_OUTPUTS_DIR")
		return snapshot.NoDisk(errors.New("the agent has no directory for them it can write to: see STRATIM_OUTPUTS_DIR")), nil
	}
	disk.Log(log.Logger)
	return disk, nil
}

func runWithRetry(backendEngines []types.Backend) func(ctx context.Context, c *cli.Command) error {
	return func(ctx context.Context, c *cli.Command) error {
		if err := logger.SetupGlobalLogger(ctx, c, true); err != nil {
			return err
		}

		initHealth()

		// over every attempt to connect: one that keeps failing, its server
		// gone, lets the file go stale
		go keepAlive(ctx, c.String("alive-file"), aliveEvery, func() int {
			counter.Lock()
			defer counter.Unlock()
			return counter.Running
		})

		retryCount := c.Int("connect-retry-count")
		retryDelay := c.Duration("connect-retry-delay")
		var err error
		for range retryCount {
			err = run(ctx, c, backendEngines)
			if code := status.Code(err); code == codes.Unavailable || code == codes.DeadlineExceeded {
				log.Warn().Err(err).Msg(fmt.Sprintf("cannot connect to %s, retrying in %v", c.String("server"), retryDelay))
				time.Sleep(retryDelay)
			} else {
				break
			}
		}
		return err
	}
}

// maxDiskMiB is the most a setting of the disk takes: 1 TiB.
const maxDiskMiB = 1 << 20

// diskMaxBytes is how many bytes may be kept on disk by the setting, which has
// mib MiB: zero keeps none.
func diskMaxBytes(setting string, mib int) (int64, error) {
	if mib < 0 || mib > maxDiskMiB {
		return 0, fmt.Errorf("%s must be between 0 and %d MiB, got %d", setting, maxDiskMiB, mib)
	}
	return int64(mib) << 20, nil //nolint:mnd // MiB
}

func stringSliceAddToMap(sl []string, m map[string]string) error {
	if m == nil {
		m = make(map[string]string)
	}
	for _, v := range utils.StringSliceDeleteEmpty(sl) {
		before, after, _ := strings.Cut(v, "=")
		switch {
		case before != "" && after != "":
			m[before] = after
		case before != "":
			return fmt.Errorf("key '%s' does not have a value assigned", before)
		default:
			return fmt.Errorf("empty string in slice")
		}
	}
	return nil
}

func grpcDialConfig(c *cli.Command, agentConfig AgentConfig, skipInsecure bool) agent_rpc.DialConfig {
	return agent_rpc.DialConfig{
		ServerAddr:       c.String("server"),
		AgentToken:       c.String("grpc-token"),
		AgentID:          agentConfig.AgentID,
		Secure:           c.Bool("grpc-secure"),
		SkipTLSVerify:    skipInsecure,
		KeepaliveTime:    c.Duration("keepalive-time"),
		KeepaliveTimeout: c.Duration("keepalive-timeout"),
		AuthRefreshEvery: authInterceptorRefreshInterval,
		Capabilities:     []string{rpc.CapabilityOutputs},
	}
}
