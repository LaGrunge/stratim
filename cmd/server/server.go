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
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"
	"golang.org/x/sync/errgroup"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	cron_scheduler "go.woodpecker-ci.org/woodpecker/v3/server/cron"
	"go.woodpecker-ci.org/woodpecker/v3/server/flakes"
	"go.woodpecker-ci.org/woodpecker/v3/server/metric"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/router"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	"go.woodpecker-ci.org/woodpecker/v3/server/stats"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/web"
	"go.woodpecker-ci.org/woodpecker/v3/server/webhook"
	"go.woodpecker-ci.org/woodpecker/v3/shared/logger"
	"go.woodpecker-ci.org/woodpecker/v3/version"
)

const (
	shutdownTimeout = time.Second * 5
	// The time a client may take to send the headers of a request. A
	// request has no timeout of its own: long polls, event and log streams
	// and the waits of MCP stay open for many minutes.
	readHeaderTimeout = 10 * time.Second
	// The time a connection is kept open between requests.
	idleTimeout = 2 * time.Minute
)

var (
	stopServerFunc context.CancelCauseFunc = func(error) {}
	// The store is closed by closeStore once the servers are shut down; a
	// variable for tests.
	closeStore = func(s store.Store) error { return s.Close() }
)

func run(ctx context.Context, c *cli.Command) error {
	if err := logger.SetupGlobalLogger(ctx, c, true); err != nil {
		return err
	}

	ctx, ctxCancel := context.WithCancelCause(ctx)
	stopServerFunc = func(err error) {
		if err != nil {
			log.Error().Err(err).Msg("shutdown of whole server")
		}
		stopServerFunc = func(error) {}
		ctxCancel(err)
	}
	defer stopServerFunc(nil)

	// set gin mode based on log level
	if zerolog.GlobalLevel() > zerolog.DebugLevel {
		gin.SetMode(gin.ReleaseMode)
	}

	if c.String("server-host") == "" {
		return fmt.Errorf("WOODPECKER_HOST is not properly configured")
	}

	if !strings.Contains(c.String("server-host"), "://") {
		return fmt.Errorf("WOODPECKER_HOST must be <scheme>://<hostname> format")
	}

	if _, err := url.Parse(c.String("server-host")); err != nil {
		return fmt.Errorf("could not parse WOODPECKER_HOST: %w", err)
	}

	if strings.Contains(c.String("server-host"), "://localhost") {
		log.Warn().Msg(
			"WOODPECKER_HOST should probably be publicly accessible (not localhost)",
		)
	}

	settings, err := serverSettings(c)
	if err != nil {
		return err
	}
	server.Config.Pipeline.Settings = settings
	_store, err := backoff.Retry(ctx,
		func() (store.Store, error) {
			return setupStore(ctx, c, settings)
		},
		backoff.WithBackOff(backoff.NewExponentialBackOff()),
		backoff.WithMaxTries(c.Uint("db-max-retries")),
		backoff.WithNotify(func(err error, delay time.Duration) {
			log.Error().Msgf("failed to setup store: %v: retry in %v", err, delay)
		}))
	if err != nil {
		return err
	}

	defer func() {
		if err := closeStore(_store); err != nil {
			log.Error().Err(err).Msg("could not close store")
		}
	}()

	// the background work, waited for before the store is closed, on every
	// return: deferred after closeStore, this runs before it
	bg := new(background)
	defer func() {
		stopServerFunc(nil)
		bg.Wait()
	}()
	err = setupEvilGlobals(ctx, bg, c, _store)
	if err != nil {
		return fmt.Errorf("can't setup globals: %w", err)
	}
	// one end of workflows for an agent's Done, a settle, a cancel (from the
	// API, a webhook, a cron, a step) and the sweep
	end := setupWorkflowEnd(_store, prometheus.DefaultRegisterer)
	startCanceledWorkflowsSweep(ctx, bg, end)
	if err := startBotTokenAuditPurge(ctx, bg, c, _store); err != nil {
		return err
	}

	// wait for all services until one do stops with an error
	serviceWaitingGroup := errgroup.Group{}

	log.Info().Msgf("starting Woodpecker server with version '%s'", version.String())

	bg.Add(metric.StartMetricsCollector(ctx, c, _store))
	if err := sli.Register(prometheus.DefaultRegisterer); err != nil {
		return fmt.Errorf("register the SLI metrics: %w", err)
	}
	// taken now: the global configuration changes when the server stops
	slo := server.Config.Services.SLO
	bg.Go(func() { slo.Run(ctx) })
	if zerolog.GlobalLevel() <= zerolog.DebugLevel || server.Config.Server.Pprof {
		// only where they are served: they cost a little
		setupContentionProfiles(c)
	}

	// the statuses not through when the server stopped, in the background
	server.Config.Services.Statuses.Resend(ctx)

	// the background jobs run
	jobsRunner := server.Config.Services.Jobs
	bg.Go(func() { jobsRunner.Run(ctx) })
	pullSync := server.Config.Services.Pulls
	bg.Go(func() { pullSync.Run(ctx) })
	bg.Go(func() { stats.Run(ctx, jobsRunner, _store) })
	bg.Go(func() { flakes.Run(ctx, jobsRunner, _store) })
	kept := server.Config.Services.Outputs
	bg.Go(func() { kept.Run(ctx, jobsRunner) })
	seal := server.Config.Services.LogSeal
	bg.Go(func() { seal.Run(ctx, jobsRunner) })
	// the background work waited for when the server stops
	serviceWaitingGroup.Go(func() error {
		<-ctx.Done()
		bg.Wait()
		return nil
	})
	// the webhooks kept made into pipelines; waited for when the server
	// stops, before the store is closed
	inbox := webhook.New(_store, end, webhook.Options{Pulls: pullSync})
	serviceWaitingGroup.Go(func() error {
		inbox.Run(ctx)
		return nil
	})
	// the background reads of the views use the store: waited for before
	// it is closed
	serviceWaitingGroup.Go(func() error {
		<-ctx.Done()
		server.Config.Services.Board.Wait()
		return nil
	})
	// the deliveries that did not reach the server asked again; waited for
	// too, its calls write tokens
	if every := c.Duration("webhook-reconcile-interval"); every > 0 {
		reconciler := webhook.NewReconciler(_store, webhook.ReconcilerOptions{Every: every, Inbox: inbox, Reviews: pullSync})
		serviceWaitingGroup.Go(func() error {
			reconciler.Run(ctx)
			return nil
		})
	}

	serviceWaitingGroup.Go(func() error {
		log.Info().Msg("starting cron service ...")
		if err := cron_scheduler.Run(pipeline.InjectWorkflowEnd(ctx, end), _store); err != nil {
			go stopServerFunc(err)
			return err
		}
		log.Info().Msg("cron service stopped")
		return nil
	})

	// start the grpc server
	serviceWaitingGroup.Go(func() error {
		log.Info().Msg("starting grpc server ...")
		if err := runGrpcServer(ctx, c, _store, end); err != nil {
			// stop whole server as grpc is essential
			go stopServerFunc(err)
			return err
		}
		return nil
	})

	proxyWebUI := c.String("www-proxy")
	var webUIServe func(w http.ResponseWriter, r *http.Request)

	if proxyWebUI == "" {
		webEngine, err := web.New()
		if err != nil {
			log.Error().Err(err).Msg("failed to create web engine")
			return err
		}
		webUIServe = webEngine.ServeHTTP
	} else {
		origin, _ := url.Parse(proxyWebUI)

		director := func(req *httputil.ProxyRequest) {
			req.Out.Header.Add("X-Forwarded-Host", req.Out.Host)
			req.Out.Header.Add("X-Origin-Host", origin.Host)
			req.Out.URL.Scheme = origin.Scheme
			req.Out.URL.Host = origin.Host
		}

		proxy := &httputil.ReverseProxy{Rewrite: director}
		webUIServe = proxy.ServeHTTP
	}

	// setup the server and start the listener
	handler := router.Load(
		webUIServe,
		middleware.Logger(time.RFC3339, true),
		middleware.Version,
		middleware.Store(_store),
		middleware.WorkflowEnd(end),
		middleware.Inbox(inbox),
		middleware.Stopping(ctx),
	)

	if c.String("server-cert") != "" {
		// start the server with tls enabled
		serviceWaitingGroup.Go(func() error {
			tlsServer := newHTTPServer(server.Config.Server.PortTLS, handler)
			tlsServer.TLSConfig = &tls.Config{
				NextProtos: []string{"h2", "http/1.1"},
			}

			shutdownDone := shutdownOnDone(ctx, "tls", tlsServer)

			log.Info().Msg("starting tls server ...")
			err := tlsServer.ListenAndServeTLS(
				c.String("server-cert"),
				c.String("server-key"),
			)
			if errors.Is(err, http.ErrServerClosed) {
				// the requests in flight end before the store is closed
				<-shutdownDone
				return nil
			}
			if err != nil {
				log.Error().Err(err).Msg("TLS server failed")
				stopServerFunc(fmt.Errorf("TLS server failed: %w", err))
			}
			return err
		})

		// http to https redirect
		redirect := func(w http.ResponseWriter, req *http.Request) {
			serverURL, _ := url.Parse(server.Config.Server.Host)
			req.URL.Scheme = "https"
			req.URL.Host = serverURL.Host

			w.Header().Set("Strict-Transport-Security", "max-age=31536000")

			http.Redirect(w, req, req.URL.String(), http.StatusMovedPermanently)
		}

		serviceWaitingGroup.Go(func() error {
			redirectServer := newHTTPServer(server.Config.Server.Port, http.HandlerFunc(redirect))
			shutdownDone := shutdownOnDone(ctx, "redirect", redirectServer)

			log.Info().Msg("starting redirect server ...")
			err := redirectServer.ListenAndServe()
			if errors.Is(err, http.ErrServerClosed) {
				<-shutdownDone
			} else if err != nil {
				log.Error().Err(err).Msg("redirect server failed")
				stopServerFunc(fmt.Errorf("redirect server failed: %w", err))
			}
			return nil
		})
	} else {
		// start the server without tls
		serviceWaitingGroup.Go(func() error {
			network := "tcp"
			addr := c.String("server-addr")
			if strings.HasPrefix(addr, "unix://") {
				network = "unix"
				addr, _ = filepath.Abs(strings.TrimPrefix(addr, "unix://"))
				if _, err := os.Stat(filepath.Dir(addr)); os.IsNotExist(err) {
					err = fmt.Errorf("can not listen to unix socket, parent folder %q not exist", filepath.Dir(addr))
					stopServerFunc(err)
					return err
				}
			}
			lis, err := net.Listen(network, addr)
			if err != nil {
				err = fmt.Errorf("could not start web listener: %w", err)
				stopServerFunc(err)
				return err
			}
			if network == "unix" && c.String("unix-socket-permission") != "" {
				if err := setUnixSocketPermission(addr, c.String("unix-socket-permission")); err != nil {
					stopServerFunc(err)
					return err
				}
			}

			httpServer := newHTTPServer("", handler)

			shutdownDone := shutdownOnDone(ctx, "http", httpServer)

			log.Info().Msg("starting http server ...")
			err = httpServer.Serve(lis)
			if errors.Is(err, http.ErrServerClosed) {
				// the requests in flight end before the store is closed
				<-shutdownDone
				return nil
			}
			if err != nil {
				log.Error().Err(err).Msg("http server failed")
				stopServerFunc(fmt.Errorf("http server failed: %w", err))
			}
			return err
		})
	}

	if metricsServerAddr := c.String("metrics-server-addr"); metricsServerAddr != "" {
		serviceWaitingGroup.Go(func() error {
			metricsRouter := gin.New()
			metricsRouter.GET("/metrics", gin.WrapH(promhttp.Handler()))

			metricsServer := newHTTPServer(metricsServerAddr, metricsRouter)

			shutdownDone := shutdownOnDone(ctx, "metrics", metricsServer)

			log.Info().Msg("starting metrics server ...")
			err := metricsServer.ListenAndServe()
			if errors.Is(err, http.ErrServerClosed) {
				<-shutdownDone
				return nil
			}
			if err != nil {
				log.Error().Err(err).Msg("metrics server failed")
				stopServerFunc(fmt.Errorf("metrics server failed: %w", err))
			}
			return err
		})
	}

	return serviceWaitingGroup.Wait()
}

// newHTTPServer is a server of the handler on addr that times out a client
// slow to send the headers of a request and a connection left idle, never a
// request: see readHeaderTimeout.
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}
}

// shutdownOnDone shuts the server down once ctx is done, giving the requests
// in flight shutdownTimeout to end, then closing their connections. The
// channel it returns is closed once the server is shut down: whoever serves
// waits for it before the store is closed.
func shutdownOnDone(ctx context.Context, name string, srv *http.Server) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		log.Info().Msgf("shutdown %s server ...", name)
		// a signal cancels ctx without a stopServerFunc: the timeout is taken
		// here, so that a request that does not end cannot hold the shutdown
		timeoutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(timeoutCtx); err != nil {
			log.Error().Err(err).Msgf("shutdown %s server failed, closing its connections", name)
			_ = srv.Close()
			return
		}
		log.Info().Msgf("%s server stopped", name)
	}()
	return done
}

func setUnixSocketPermission(path, permission string) error {
	mode, err := strconv.ParseUint(permission, 8, 32)
	if err != nil {
		return fmt.Errorf("invalid unix socket permission %q: %w", permission, err)
	}
	if err := os.Chmod(path, os.FileMode(mode)); err != nil {
		return fmt.Errorf("could not set unix socket permission: %w", err)
	}
	return nil
}
