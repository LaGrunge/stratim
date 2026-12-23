// Copyright 2018 Drone.IO Inc.
// Copyright 2021 Informatyka Boguslawski sp. z o.o. sp.k., http://www.ib.pl/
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

package server

import (
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/cache"
	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/forgestatus"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/logging"
	"go.woodpecker-ci.org/woodpecker/v3/server/logseal"
	"go.woodpecker-ci.org/woodpecker/v3/server/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/outputs"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
	"go.woodpecker-ci.org/woodpecker/v3/server/scheduler"
	"go.woodpecker-ci.org/woodpecker/v3/server/services"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/permissions"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	"go.woodpecker-ci.org/woodpecker/v3/server/stall"
	"go.woodpecker-ci.org/woodpecker/v3/server/summary"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

var Config = struct {
	Services struct {
		Scheduler  scheduler.Scheduler
		Logs       logging.Log
		Membership cache.MembershipService
		Manager    services.Manager
		LogStore   log.Service
		// Blobs keep the files of the server.
		Blobs blob.Store
		// LogSeal seals the logs of the steps that ended.
		LogSeal *logseal.Sealer
		// Outputs keeps the files steps leave.
		Outputs  *outputs.Service
		Statuses *forgestatus.Sender
		// Events are the typed pipeline events of /api/v2/events.
		Events *events.Hub
		// Durations are the typical runs of the pipelines of a branch, for
		// the summaries of /api/v2.
		Durations *summary.Durations
		// Explain tells why steps failed, for /api/v2 and step.explained
		// events.
		Explain *explain.Explainer
		// LogWindows gives windows of steps' logs for /api/v2.
		LogWindows *explain.Windows
		// SLO tells how the server's objectives fared, for
		// /api/v2/health/slo.
		SLO *sli.Tracker
		// MCP measures the calls of the tools of MCP as they are answered.
		MCP *mcp.Friction
		// Stalls tell the steps that wrote nothing to their log for long,
		// with step.stalled events.
		Stalls *stall.Watchdog
		// Jobs runs the work the server must not lose, kept in the store
		// before it is run.
		Jobs *jobs.Runner
		// Pulls reads the pull requests of the repos from their forges into
		// the store, in the background; Board keeps the rows of
		// /api/v2/pulls and /api/v2/heads, read again after events.
		Pulls *pulls.Reader
		Board *view.Board
	}
	Server struct {
		JWTSecret             string
		Key                   string
		Cert                  string
		OAuthHost             string
		Host                  string
		WebhookHost           string
		Port                  string
		PortTLS               string
		AgentToken            string
		StatusContext         string
		StatusContextFormat   string
		SessionExpires        time.Duration
		RootPath              string
		CustomCSSFile         string
		CustomJsFile          string
		AsyncRepositoryUpdate bool
		// TrustedProxies are the addresses or networks of the proxies whose
		// X-Forwarded-For gives the client's address; none by default.
		TrustedProxies []string
		// Pprof serves the profiles of /api/debug/pprof to admins at any
		// log level, not at debug only.
		Pprof bool
		// PublicOutputs has the outputs of the steps of public repos read by
		// anybody, not only by who is logged in.
		PublicOutputs bool
	}
	Agent struct {
		DisableUserRegisteredAgentRegistration bool
	}
	WebUI struct {
		EnableSwagger           bool
		SkipVersionCheck        bool
		MaxPipelineLogLineCount uint
	}
	Prometheus struct {
		AuthToken string
	}
	Pipeline struct {
		AuthenticatePublicRepos             bool
		DefaultAllowPullRequests            bool
		DefaultCancelPreviousPipelineEvents []model.WebhookEvent
		DefaultApprovalMode                 model.ApprovalMode
		DefaultWorkflowLabels               map[string]string
		DefaultClonePlugin                  string
		TrustedClonePlugins                 []string
		Volumes                             []string
		Networks                            []string
		PrivilegedPlugins                   []string
		DefaultTimeout                      int64
		MaxTimeout                          int64
		Proxy                               struct {
			No    string
			HTTP  string
			HTTPS string
		}
		ConfigPaths      []string
		ConfigExtensions []string
		// TODO: remove with version 4.x
		ForceIgnoreServiceFailure bool
	}
	Permissions struct {
		Open            bool
		Admins          *permissions.Admins
		Orgs            *permissions.Orgs
		OwnersAllowlist *permissions.OwnersAllowlist
	}
}{}
