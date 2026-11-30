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

package main

import (
	"context"
	// The warm hours' time zone: the image has no zone files.
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
	_ "time/tzdata"

	_ "github.com/joho/godotenv/autoload"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/config"
	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/engine"
	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/engine/types"
	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/providers/aws"
	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/providers/digitalocean"
	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/providers/hetznercloud"
	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/providers/linode"
	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/providers/openstack"
	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/providers/scaleway"
	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/providers/vultr"
	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/server"
	"go.woodpecker-ci.org/woodpecker/v3/autoscaler/version"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

func setupProvider(ctx context.Context, cmd *cli.Command, config *config.Config) (types.Provider, error) {
	switch cmd.String("provider") {
	case "aws":
		return aws.New(ctx, cmd, config)
	case "digitalocean":
		return digitalocean.New(ctx, cmd, config)
	case "hetznercloud":
		return hetznercloud.New(ctx, cmd, config)
	case "linode":
		return linode.New(ctx, cmd, config)
	case "vultr":
		return vultr.New(ctx, cmd, config)
	case "openstack":
		return openstack.New(ctx, cmd, config)
	case "scaleway":
		return scaleway.New(ctx, cmd, config)
	case "":
		return nil, fmt.Errorf("please select a provider")
	}

	return nil, fmt.Errorf("unknown provider: %s", cmd.String("provider"))
}

func run(ctx context.Context, cmd *cli.Command) error {
	log.Log().Msgf("starting autoscaler with version '%s'", version.String())

	client, err := server.NewClient(ctx, cmd)
	if err != nil {
		return err
	}

	agentEnvironment := make(map[string]string)
	for _, env := range cmd.StringSlice("agent-env") {
		before, after, _ := strings.Cut(env, "=")
		if before == "" || after == "" {
			return fmt.Errorf("invalid agent environment variable: %s", env)
		}
		agentEnvironment[before] = after
	}

	agentLabels := make(map[string]string)
	for _, env := range cmd.StringSlice("agent-labels") {
		before, after, _ := strings.Cut(env, "=")
		if before == "" || after == "" {
			return fmt.Errorf("invalid agent labels variable: %s", env)
		}
		agentLabels[before] = after
	}

	if _, exist := agentEnvironment["WOODPECKER_AGENT_LABELS"]; exist {
		log.Error().Msg("setting WOODPECKER_AGENT_LABELS via WOODPECKER_AGENT_ENV is forbidden, use native autoscaler setting for that")
		return fmt.Errorf("'WOODPECKER_AGENT_ENV' has forbidden env var set: \"WOODPECKER_AGENT_LABELS\"")
	}

	warmHours, err := parseWarmHours(cmd.String("warm-hours"), cmd.String("warm-timezone"))
	if err != nil {
		return err
	}
	if err := checkWarmAgents(cmd.Int("warm-agents"), cmd.Int("max-agents"), warmHours); err != nil {
		return err
	}

	config := &config.Config{
		MinAgents:         cmd.Int("min-agents"),
		WarmAgents:        cmd.Int("warm-agents"),
		WarmHours:         warmHours,
		MaxAgents:         cmd.Int("max-agents"),
		WorkflowsPerAgent: cmd.Int("workflows-per-agent"),
		PoolID:            cmd.String("pool-id"),
		GRPCAddress:       cmd.String("grpc-addr"),
		GRPCSecure:        cmd.Bool("grpc-secure"),
		Image:             cmd.String("agent-image"),
		UserData:          cmd.String("cloudinit-template"),
		ExtraAgentLabels:  agentLabels,
		Environment:       agentEnvironment,
	}

	provider, err := setupProvider(ctx, cmd, config)
	if err != nil {
		return err
	}
	config.BillingModel = provider.BillingModel()

	config.AgentInactivityTimeout, err = time.ParseDuration(cmd.String("agent-inactivity-timeout"))
	if err != nil {
		return fmt.Errorf("can't parse agent-inactivity-timeout: %w", err)
	}

	config.AgentCreationTimeout, err = time.ParseDuration(cmd.String("agent-creation-timeout"))
	if err != nil {
		return fmt.Errorf("can't parse agent-creation-timeout: %w", err)
	}

	config.AgentIdleTimeout, err = time.ParseDuration(cmd.String("agent-idle-timeout"))
	if err != nil {
		return fmt.Errorf("can't parse agent-idle-timeout: %w", err)
	}

	config.AgentBillingTeardownMargin, err = time.ParseDuration(cmd.String("agent-billing-teardown-margin"))
	if err != nil {
		return fmt.Errorf("can't parse agent-billing-teardown-margin: %w", err)
	}

	reconciliationInterval, err := parseReconciliationInterval(cmd.String("reconciliation-interval"))
	if err != nil {
		return err
	}
	config.ReconciliationInterval = reconciliationInterval

	autoscaler, err := engine.NewAutoscaler(ctx, provider, client, config)
	if err != nil {
		return fmt.Errorf("could not create autoscaler: %w", err)
	}

	if config.BillingModel == types.BillingHourlyRoundUp {
		log.Info().
			Str("provider", cmd.String("provider")).
			Str("teardown-window", (config.AgentBillingTeardownMargin + reconciliationInterval).String()).
			Msg("hourly-round-up billing: idle agents are kept warm until just before each paid-hour boundary")
	}

	if config.WarmAgents > 0 {
		log.Info().Int("agents", config.WarmAgents).Str("hours", warmHours.String()).Msg("warm agents kept up")
	}

	if err := startMetricsServer(ctx, cmd.String("metrics-server-addr")); err != nil {
		return err
	}

	// The interval keeps reconciliations that far apart, start to start,
	// however long one takes; the server's events start one as soon as a
	// pipeline is made, the interval catching what they miss.
	kicks := engine.NewKicks()
	if events, ok := client.(woodpecker.Client); ok && cmd.Bool("queue-events") {
		go server.NewQueueWatcher(events, kicks.Kick).Run(ctx)
	}
	autoscaler.Run(ctx, reconciliationInterval, kicks)
	return nil
}

// parseWarmHours reads when the warm agents are kept up; nil, always, for
// none.
func parseWarmHours(hours, timezone string) (*config.Schedule, error) {
	if hours == "" {
		return nil, nil //nolint:nilnil // always
	}
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return nil, fmt.Errorf("warm-timezone: %w", err)
	}
	return config.ParseSchedule(hours, loc)
}

// checkWarmAgents refuses warm agents the pool cannot hold, and hours
// without warm agents.
func checkWarmAgents(warm, maxAgents int, hours *config.Schedule) error {
	switch {
	case warm < 0:
		return fmt.Errorf("warm-agents must not be negative, got %d", warm)
	case warm > maxAgents:
		return fmt.Errorf("warm-agents (%d) is more than max-agents (%d)", warm, maxAgents)
	case warm == 0 && hours != nil:
		return errors.New("warm-hours is set but warm-agents is 0")
	}
	return nil
}

// startMetricsServer serves /metrics on addr until ctx is done; nothing if
// addr is empty.
func startMetricsServer(ctx context.Context, addr string) error {
	if addr == "" {
		return nil
	}
	registry := prometheus.NewRegistry()
	if err := engine.Register(registry); err != nil {
		return err
	}
	registry.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
	// bound now: an address that cannot be served stops the start
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("metrics-server-addr: %w", err)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second} //nolint:mnd
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	go func() {
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error().Err(err).Str("addr", addr).Msg("metrics server failed")
		}
	}()
	return nil
}

// parseReconciliationInterval reads the reconcile period, which must be
// positive.
func parseReconciliationInterval(value string) (time.Duration, error) {
	interval, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("can't parse reconciliation-interval: %w", err)
	}
	if interval <= 0 {
		return 0, fmt.Errorf("reconciliation-interval must be positive, got %s", value)
	}
	return interval, nil
}

func main() {
	app := &cli.Command{
		Name:    "autoscaler",
		Version: version.String(),
		Usage:   "scale to the moon and back",
		Flags:   flags,
		Before: func(ctx context.Context, cmd *cli.Command) (context.Context, error) {
			zerolog.SetGlobalLevel(zerolog.InfoLevel)
			if cmd.IsSet("log-level") {
				logLevelFlag := cmd.String("log-level")
				lvl, err := zerolog.ParseLevel(logLevelFlag)
				if err != nil {
					log.Warn().Msgf("log-level = %s is unknown", logLevelFlag)
				}
				zerolog.SetGlobalLevel(lvl)
			}

			// if debug or trace also log the caller
			if zerolog.GlobalLevel() <= zerolog.DebugLevel {
				log.Logger = log.With().Caller().Logger()
			}

			return ctx, nil
		},
		Action: run,
	}

	app.Flags = append(app.Flags, hetznercloud.ProviderFlags...)
	app.Flags = append(app.Flags, scaleway.ProviderFlags...)
	app.Flags = append(app.Flags, linode.ProviderFlags...)
	app.Flags = append(app.Flags, aws.ProviderFlags...)
	app.Flags = append(app.Flags, digitalocean.ProviderFlags...)
	app.Flags = append(app.Flags, vultr.ProviderFlags...)
	app.Flags = append(app.Flags, openstack.ProviderFlags...)

	if err := app.Run(context.Background(), os.Args); err != nil {
		log.Error().Err(err).Msg("got error while try to run autoscaler")
	}
}
