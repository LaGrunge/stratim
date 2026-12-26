// Copyright 2021 Woodpecker Authors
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

package router

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/api"
	"go.woodpecker-ci.org/woodpecker/v3/server/api/debug"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/links"
	"go.woodpecker-ci.org/woodpecker/v3/server/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/textfile"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
	"go.woodpecker-ci.org/woodpecker/v3/version"
)

func apiRoutes(e *gin.RouterGroup, bots *session.BotRoutes, own *session.OwnTokenRoutes, login *session.LoginRoutes) {
	// one for all: a key is of one request, whatever its route
	keys := api.NewIdempotencyKeys()
	apiBase := e.Group("/api")
	{
		apiBase.GET("/version", api.Version)
		apiBase.GET("/healthz", api.Health)

		user := apiBase.Group("/user")
		{
			user.Use(session.MustUser())
			user.GET("", api.GetSelf)
			user.GET("/feed", api.GetFeed)
			// a personal token is made and reset in a web browser only
			user.POST("/token", session.MustSession(), api.PostToken)
			user.DELETE("/token", session.MustSession(), api.DeleteToken)
			repoUserBase := user.Group("/repos")
			{
				repoUserBase.GET("", api.GetRepos)
				repoUserBase.POST("/refresh", api.RefreshRepos)
			}
		}

		users := apiBase.Group("/users")
		{
			users.Use(session.MustAdmin())
			users.GET("", api.GetUsers)
			users.POST("", api.PostUser)
			users.GET("/:login", api.GetUser)
			users.PATCH("/:login", api.PatchUser)
			users.DELETE("/:login", api.DeleteUser)
			users.DELETE("/:login/token", session.MustSession(), api.DeleteUserToken)
		}

		orgs := apiBase.Group("/orgs")
		{
			orgs.GET("", session.MustAdmin(), api.GetOrgs)
			orgs.GET("/lookup/*org_full_name", api.LookupOrg)
			orgBase := orgs.Group("/:org_id")
			{
				orgBase.Use(session.SetOrg())
				orgBase.Use(session.MustOrg())
				orgBase.GET("/permissions", api.GetOrgPermissions)
				orgBase.GET("", session.MustOrgMember(false), api.GetOrg)

				org := orgBase.Group("")
				{
					org.Use(session.MustOrgMember(true))
					org.PATCH("", api.PatchOrg)
					org.DELETE("", session.MustAdmin(), api.DeleteOrg)

					org.GET("/secrets", api.GetOrgSecretList)
					org.POST("/secrets", api.PostOrgSecret)
					org.GET("/secrets/:secret", api.GetOrgSecret)
					org.PATCH("/secrets/:secret", api.PatchOrgSecret)
					org.DELETE("/secrets/:secret", api.DeleteOrgSecret)

					org.GET("/registries", api.GetOrgRegistryList)
					org.POST("/registries", api.PostOrgRegistry)
					org.GET("/registries/:registry", api.GetOrgRegistry)
					org.PATCH("/registries/:registry", api.PatchOrgRegistry)
					org.DELETE("/registries/:registry", api.DeleteOrgRegistry)

					if !server.Config.Agent.DisableUserRegisteredAgentRegistration {
						org.GET("/agents", api.GetOrgAgents)
						org.POST("/agents", api.PostOrgAgent)
						org.GET("/agents/:agent_id", api.GetOrgAgent)
						org.PATCH("/agents/:agent_id", api.PatchOrgAgent)
						org.DELETE("/agents/:agent_id", api.DeleteOrgAgent)
					}
				}
			}
		}

		repo := apiBase.Group("/repos")
		{
			repo.GET("/lookup/*repo_full_name", session.SetRepo(), session.SetPerm(), session.MustPull, api.LookupRepo)
			repo.POST("", session.MustUser(), api.PostRepo)
			repo.GET("", session.MustAdmin(), api.GetAllRepos)
			repo.POST("/repair", session.MustAdmin(), api.RepairAllRepos)
			repoBase := repo.Group("/:repo_id")
			{
				repoBase.Use(session.SetRepo())
				repoBase.Use(session.SetPerm())

				repoBase.GET("/permissions", api.GetRepoPermissions)

				repo := repoBase.Group("")
				{
					repo.Use(session.MustPull)

					repo.GET("", api.GetRepo)

					repo.GET("/branches", api.GetRepoBranches)
					repo.GET("/pull_requests", api.GetRepoPullRequests)

					repo.GET("/pipelines", api.GetPipelines)
					repo.POST("/pipelines", session.MustPush, api.CreatePipeline(keys))
					repo.GET("/workflows", session.MustPush, api.GetRepoWorkflows)
					repo.DELETE("/pipelines/:pipeline_number", session.MustRepoAdmin(), session.SetPipeline(), api.DeletePipeline)
					repo.GET("/pipelines/:pipeline_number", api.GetPipeline)
					repo.GET("/pipelines/:pipeline_number/config", session.SetPipeline(), api.GetPipelineConfig)
					repo.GET("/pipelines/:pipeline_number/metadata", session.MustPush, session.SetPipeline(), api.GetPipelineMetadata)

					// requires push permissions
					repo.POST("/pipelines/:pipeline_number", session.MustPush, session.SetPipeline(), api.PostPipeline(keys))
					repo.POST("/pipelines/:pipeline_number/restart-failed", session.MustPush, session.SetPipeline(), api.PostPipelineRestartFailed(keys))
					repo.POST("/pipelines/:pipeline_number/cancel", session.MustPush, session.SetPipeline(), api.CancelPipeline)
					repo.POST("/pipelines/:pipeline_number/prioritize", session.MustAdmin(), session.SetPipeline(), api.PrioritizePipeline)
					repo.POST("/pipelines/:pipeline_number/approve", session.MustPush, session.SetPipeline(), api.PostApproval)
					repo.POST("/pipelines/:pipeline_number/decline", session.MustPush, session.SetPipeline(), api.PostDecline)

					repo.GET("/logs/:pipeline_number/:step_id", session.SetPipeline(), session.SetStep(), api.GetStepLogs)
					repo.GET("/logs/:pipeline_number/:step_id/download", session.SetPipeline(), session.SetStep(), api.DownloadStepLogs)
					repo.DELETE("/logs/:pipeline_number/:step_id", session.MustRepoAdmin(), session.SetPipeline(), session.SetStep(), api.DeleteStepLogs)

					repo.DELETE("/logs/:pipeline_number", session.MustRepoAdmin(), session.SetPipeline(), api.DeletePipelineLogs)

					// requires push permissions
					repo.GET("/secrets", session.MustPush, api.GetSecretList)
					repo.POST("/secrets", session.MustPush, api.PostSecret)
					repo.GET("/secrets/:secret", session.MustPush, api.GetSecret)
					repo.PATCH("/secrets/:secret", session.MustPush, api.PatchSecret)
					repo.DELETE("/secrets/:secret", session.MustPush, api.DeleteSecret)

					// requires push permissions
					repo.GET("/registries", session.MustPush, api.GetRegistryList)
					repo.POST("/registries", session.MustPush, api.PostRegistry)
					repo.GET("/registries/:registry", session.MustPush, api.GetRegistry)
					repo.PATCH("/registries/:registry", session.MustPush, api.PatchRegistry)
					repo.DELETE("/registries/:registry", session.MustPush, api.DeleteRegistry)

					// requires push permissions
					repo.GET("/cron", session.MustPush, api.GetCronList)
					repo.POST("/cron", session.MustPush, api.PostCron)
					repo.GET("/cron/:cron", session.MustPush, api.GetCron)
					repo.POST("/cron/:cron", session.MustPush, api.RunCron(keys))
					repo.PATCH("/cron/:cron", session.MustPush, api.PatchCron)
					repo.DELETE("/cron/:cron", session.MustPush, api.DeleteCron)

					// requires admin permissions
					repo.PATCH("", session.MustRepoAdmin(), api.PatchRepo)
					repo.DELETE("", session.MustRepoAdmin(), api.DeleteRepo)
					repo.POST("/chown", session.MustRepoAdmin(), api.ChownRepo)
					repo.POST("/repair", session.MustRepoAdmin(), api.RepairRepo)
					repo.POST("/move", session.MustRepoAdmin(), api.MoveRepo)
				}
			}
		}

		badges := apiBase.Group("/badges/:repo_id_or_owner")
		{
			badges.GET("/status.svg", api.GetBadge)
			badges.GET("/cc.xml", api.GetCC)
		}

		_badges := apiBase.Group("/badges/:repo_id_or_owner/:repo_name")
		{
			_badges.GET("/status.svg", api.GetBadge)
			_badges.GET("/cc.xml", api.GetCC)
		}

		pipelines := apiBase.Group("/pipelines")
		{
			pipelines.Use(session.MustAdmin())
			pipelines.GET("", api.GetPipelineQueue)
		}

		queue := apiBase.Group("/queue")
		{
			queue.Use(session.MustAdmin())
			queue.GET("/info", api.GetQueueInfo)
			queue.POST("/pause", api.PauseQueue)
			queue.POST("/resume", api.ResumeQueue)
			queue.GET("/norunningpipelines", api.BlockTilQueueHasRunningItem)
		}

		// global secrets can be read without actual values by any user
		readGlobalSecrets := apiBase.Group("/secrets")
		{
			readGlobalSecrets.Use(session.MustUser())
			readGlobalSecrets.GET("", api.GetGlobalSecretList)
			readGlobalSecrets.GET("/:secret", api.GetGlobalSecret)
		}
		secrets := apiBase.Group("/secrets")
		{
			secrets.Use(session.MustAdmin())
			secrets.POST("", api.PostGlobalSecret)
			secrets.PATCH("/:secret", api.PatchGlobalSecret)
			secrets.DELETE("/:secret", api.DeleteGlobalSecret)
		}

		// global registries can be read without actual values by any user
		readGlobalRegistries := apiBase.Group("/registries")
		{
			readGlobalRegistries.Use(session.MustUser())
			readGlobalRegistries.GET("", api.GetGlobalRegistryList)
			readGlobalRegistries.GET("/:registry", api.GetGlobalRegistry)
		}
		registries := apiBase.Group("/registries")
		{
			registries.Use(session.MustAdmin())
			registries.POST("", api.PostGlobalRegistry)
			registries.PATCH("/:registry", api.PatchGlobalRegistry)
			registries.DELETE("/:registry", api.DeleteGlobalRegistry)
		}

		logLevel := apiBase.Group("/log-level")
		{
			logLevel.Use(session.MustAdmin())
			logLevel.GET("", api.LogLevel)
			logLevel.POST("", api.SetLogLevel)
		}

		agentBase := apiBase.Group("/agents")
		{
			agentBase.Use(session.MustAdmin())
			agentBase.GET("", api.GetAgents)
			agentBase.POST("", api.PostAgent)
			agentBase.GET("/:agent_id", api.GetAgent)
			agentBase.GET("/:agent_id/tasks", api.GetAgentTasks)
			agentBase.PATCH("/:agent_id", api.PatchAgent)
			agentBase.DELETE("/:agent_id", api.DeleteAgent)
		}

		login.Handle(apiBase, http.MethodGet, "/forges", api.GetForges)
		apiBase.GET("/forges/:forge_id", api.GetForge)
		forgeBase := apiBase.Group("/forges")
		{
			forgeBase.Use(session.MustAdmin())
			forgeBase.POST("", api.PostForge)
			forgeBase.PATCH("/:forge_id", api.PatchForge)
			forgeBase.DELETE("/:forge_id", api.DeleteForge)
		}

		apiBase.GET("/signature/public-key", api.GetSignaturePublicKey)

		own.Handle(apiBase, http.MethodPost, "/hook", api.PostHook)

		stream := apiBase.Group("/stream")
		{
			stream.Use(middleware.LongLived)
			stream.GET("/logs/:repo_id/:pipeline/:step_id",
				session.SetRepo(),
				session.SetPerm(),
				session.MustPull,
				api.LogStreamSSE)
			stream.GET("/events", api.EventStreamSSE)
		}

		v2 := apiBase.Group("/v2")
		v2.Use(middleware.ServerTiming(time.Now))
		renewals := session.NewRenewals()
		v2.Use(api.RenewRights(renewals))
		forgeOf := func(repo *model.Repo) (forge.Forge, error) {
			if server.Config.Services.Manager == nil {
				return nil, session.ErrNoForge
			}
			return server.Config.Services.Manager.ForgeFromRepo(repo)
		}
		views := &view.Service{
			Hub:       server.Config.Services.Events,
			Durations: server.Config.Services.Durations,
			ForgeOf:   forgeOf,
			Host:      server.Config.Server.Host,
			Board:     server.Config.Services.Board,
			OldUI:     func() bool { return !links.NextServed() },
			Memberships: func(user *model.User, org string) (*model.OrgPerm, time.Time, bool) {
				return server.Config.Services.Membership.Known(user, org)
			},
			SettingsSchema: model.NewSettingsSchema(&server.Config.Pipeline.Settings, !server.Config.Agent.DisableUserRegisteredAgentRegistration),
			OrgAgents:      !server.Config.Agent.DisableUserRegisteredAgentRegistration,
		}
		if scheduler := server.Config.Services.Scheduler; scheduler != nil {
			views.AgentWaits, views.Running, views.Line = scheduler, scheduler, scheduler
		}
		if stalls := server.Config.Services.Stalls; stalls != nil {
			views.Stalls = stalls
		}
		{
			// the only routes open to bot tokens, with the scope each needs
			read := func(audit session.BotAudit) session.BotRoute {
				return session.BotRoute{Scope: model.BotScopeRead, Audit: audit}
			}
			// what a person changes too, see model.BotScopeSettings
			settings := session.BotRoute{Scope: model.BotScopeSettings, Audit: session.BotAuditSet}
			bots.Handle(v2, http.MethodGet, "/whoami", session.BotRoute{}, session.MustUser(), api.WhoamiV2)
			bots.Handle(v2, http.MethodGet, "/meta", session.BotRoute{}, session.MustUser(), api.MetaV2(api.MetaDeps{
				Hub:     server.Config.Services.Events,
				Explain: server.Config.Services.Explain != nil,
				Windows: server.Config.Services.LogWindows != nil,
				SLO:     server.Config.Services.SLO != nil,
				Stalls:  server.Config.Services.Stalls != nil,
				APIDocs: server.Config.WebUI.EnableSwagger,
				URL:     server.Config.Server.Host,
			}))
			bots.Handle(v2, http.MethodGet, "/health/slo", read(session.BotAuditNone),
				session.MustUser(), api.SLOReportV2(server.Config.Services.SLO))
			bots.Handle(v2, http.MethodGet, "/events", read(session.BotAuditNone),
				middleware.LongLived, session.MustUser(), api.EventStreamV2(server.Config.Services.Events))
			bots.Handle(v2, http.MethodGet, "/repos", read(session.BotAuditNone),
				middleware.Gzip, session.MustUser(), api.ReposV2(views, renewals))
			bots.Handle(v2, http.MethodGet, "/repos/state", read(session.BotAuditNone),
				middleware.Gzip, session.MustUser(), api.RepoStatesV2(views))
			bots.Handle(v2, http.MethodGet, "/repos/:repo_id/settings", read(session.BotAuditSet),
				session.MustUser(), api.RepoSettingsV2(views))
			bots.Handle(v2, http.MethodGet, "/repos/:repo_id/settings/history", read(session.BotAuditSet),
				middleware.Gzip, session.MustUser(), api.RepoSettingsHistoryV2(views))
			// a token reads which secrets and registries hold, never what is in them
			bots.Handle(v2, http.MethodGet, "/repos/:repo_id/secrets", read(session.BotAuditSet),
				middleware.Gzip, session.MustUser(), api.SecretsV2)
			bots.Handle(v2, http.MethodGet, "/repos/:repo_id/registries", read(session.BotAuditSet),
				middleware.Gzip, session.MustUser(), api.RegistriesV2)
			bots.Handle(v2, http.MethodGet, "/settings/schema", read(session.BotAuditNone),
				middleware.Gzip, session.MustUser(), api.SettingsSchemaV2(views))
			v2.GET("/forges", middleware.Gzip, session.MustUser(), api.ForgesV2)
			v2.GET("/orgs", session.MustUser(), api.OrgsV2(views, renewals))
			bots.Handle(v2, http.MethodPatch, "/repos/:repo_id/settings", settings, session.MustUser(), api.PatchRepoSettingsV2)
			previews := pipeline.NewPreviewer()
			bots.Handle(v2, http.MethodGet, "/repos/:repo_id/crons", read(session.BotAuditSet),
				middleware.Gzip, session.MustUser(), api.CronsV2)
			bots.Handle(v2, http.MethodPost, "/repos/:repo_id/crons/preview", read(session.BotAuditSet),
				middleware.Gzip, session.MustUser(), api.PreviewCronV2(previews))
			bots.Handle(v2, http.MethodPost, "/repos/:repo_id/crons", settings, session.MustUser(), api.CreateCronV2)
			bots.Handle(v2, http.MethodPatch, "/repos/:repo_id/crons/:cron_id", settings, session.MustUser(), api.PatchCronV2)
			bots.Handle(v2, http.MethodDelete, "/repos/:repo_id/crons/:cron_id", settings, session.MustUser(), api.DeleteCronV2)
			// pipelines are started by people: a bot token restarts them, and makes crons
			v2.GET("/repos/:repo_id/contents", session.MustUser(), api.RepoContentsV2)
			v2.GET("/repos/:repo_id/branches", middleware.Gzip, session.MustUser(), api.RepoBranchesV2)
			v2.POST("/repos/:repo_id/pipelines/preview", middleware.Gzip, session.MustUser(), api.PreviewRunV2(previews))
			v2.POST("/repos/:repo_id/pipelines", session.MustUser(), api.StartRunV2(views, keys))
			// what is on the whole server: its admins'
			v2.GET("/users", middleware.Gzip, session.MustUser(), api.UsersV2(views))
			v2.GET("/users/:user_id/contents", middleware.Gzip, session.MustUser(), api.UserContentsV2(views))
			v2.GET("/server/orgs", middleware.Gzip, session.MustUser(), api.ServerOrgsV2(views))
			v2.GET("/server/repos", middleware.Gzip, session.MustUser(), api.ServerReposV2(views))
			v2.GET("/orgs/:org_id/contents", session.MustUser(), api.OrgContentsV2(views))
			v2.PUT("/repos/:repo_id/acts-as", session.MustUser(), api.RepoActsAsV2)
			v2.GET("/orgs/:org_id/settings", session.MustUser(), api.OrgSettingsV2)
			v2.GET("/orgs/:org_id/settings/history", middleware.Gzip, session.MustUser(), api.OrgSettingsHistoryV2(views))
			v2.GET("/orgs/:org_id/settings/overrides", middleware.Gzip, session.MustUser(), api.OrgSettingsOverridesV2(views))
			v2.PATCH("/orgs/:org_id/settings", session.MustUser(), api.PatchOrgSettingsV2)
			v2.GET("/agents", middleware.Gzip, session.MustUser(), api.AgentsV2(views))
			if views.OrgAgents {
				v2.GET("/orgs/:org_id/agents", middleware.Gzip, session.MustUser(), api.OrgAgentsV2(views))
			}
			v2.GET("/queue", middleware.Gzip, session.MustUser(), api.QueueV2(views))
			bots.Handle(v2, http.MethodGet, "/pipelines", read(session.BotAuditNone),
				middleware.Gzip, session.MustUser(), api.PipelinesV2(views))
			bots.Handle(v2, http.MethodGet, "/pulls", read(session.BotAuditNone),
				middleware.Gzip, session.MustUser(), api.PullsV2(views))
			bots.Handle(v2, http.MethodGet, "/pulls/*path", read(session.BotAuditNone),
				middleware.Gzip, session.MustUser(), api.PullV2(views))
			bots.Handle(v2, http.MethodGet, "/people", read(session.BotAuditNone),
				middleware.Gzip, session.MustUser(), api.PeopleV2(views))
			bots.Handle(v2, http.MethodGet, "/heads", read(session.BotAuditNone),
				middleware.Gzip, session.MustUser(), api.HeadsV2(views))
			bots.Handle(v2, http.MethodGet, "/stats", read(session.BotAuditNone),
				middleware.Gzip, session.MustUser(), api.StatsV2(views))
			bots.Handle(v2, http.MethodGet, "/stats/steps", read(session.BotAuditNone),
				middleware.Gzip, session.MustUser(), api.StatsStepsV2(views))
			bots.Handle(v2, http.MethodGet, "/flakes", read(session.BotAuditSet),
				middleware.Gzip, session.MustUser(), api.FlakesV2(views))
			bots.Handle(v2, http.MethodGet, "/flakes/steps/:flaky_step_id", read(session.BotAuditSet),
				middleware.Gzip, session.MustUser(), api.FlakyStepV2(views))
			bots.Handle(v2, http.MethodGet, "/flakes/steps/:flaky_step_id/brief", read(session.BotAuditSet),
				middleware.Gzip, session.MustUser(), api.FlakyStepBriefV2(views))
			bots.Handle(v2, http.MethodGet, "/flakes/steps/:flaky_step_id/failures", read(session.BotAuditSet),
				middleware.Gzip, session.MustUser(), api.FlakeFailuresV2(views))
			bots.Handle(v2, http.MethodGet, "/pipelines/:pipeline_id", read(session.BotAuditPipeline),
				middleware.Gzip, session.MustUser(), api.PipelineV2(views))
			bots.Handle(v2, http.MethodGet, "/pipelines/:pipeline_id/config", read(session.BotAuditPipeline),
				middleware.Gzip, session.MustUser(), api.PipelineConfigV2(views))
			// the metadata is for a run on the machine of a person
			v2.GET("/pipelines/:pipeline_id/metadata", session.MustUser(), api.PipelineMetadataV2)
			// the queue is of the whole server: an admin's, in a web browser only
			v2.POST("/pipelines/:pipeline_id/prioritize", session.MustSession(), api.PrioritizePipelineV2)
			bots.Handle(v2, http.MethodGet, "/pipelines/:pipeline_id/wait", read(session.BotAuditPipeline),
				middleware.LongLived, session.MustUser(), api.WaitPipelineV2(views))
			bots.Handle(v2, http.MethodGet, "/wait", read(session.BotAuditSet),
				middleware.LongLived, session.MustUser(), api.WaitCommitV2(views))
			bots.Handle(v2, http.MethodGet, "/pipelines/:pipeline_id/tests", read(session.BotAuditPipeline),
				middleware.Gzip, session.MustUser(), api.PipelineTestsV2(views))
			bots.Handle(v2, http.MethodGet, "/steps/:step_id/tests", read(session.BotAuditStep),
				middleware.Gzip, session.MustUser(), api.StepTestsV2(views))
			bots.Handle(v2, http.MethodGet, "/steps/:step_id/tests/history", read(session.BotAuditStep),
				middleware.Gzip, session.MustUser(), api.StepTestHistoryV2(views))
			bots.Handle(v2, http.MethodGet, "/steps/:step_id/explain", read(session.BotAuditStep),
				middleware.Gzip, session.MustUser(), api.StepExplainV2(server.Config.Services.Explain))
			bots.Handle(v2, http.MethodGet, "/steps/:step_id/log", read(session.BotAuditStep),
				middleware.Gzip, session.MustUser(), api.StepLogV2(server.Config.Services.LogWindows))
			bots.Handle(v2, http.MethodGet, "/steps/:step_id/log/meta", read(session.BotAuditStep),
				session.MustUser(), api.StepLogMetaV2(server.Config.Services.LogWindows))
			bots.Handle(v2, http.MethodGet, "/steps/:step_id/log/download", read(session.BotAuditStep),
				middleware.LongLived, session.MustUser(), api.StepLogDownloadV2)
			// what a log held is gone for good: an admin of the repo decides on it
			v2.DELETE("/steps/:step_id/log", session.MustUser(), api.DeleteStepLogV2)
			outputsReader := api.OutputsReader(server.Config.Server.PublicOutputs)
			bots.Handle(v2, http.MethodGet, "/pipelines/:pipeline_id/outputs", read(session.BotAuditPipeline),
				middleware.Gzip, outputsReader, api.PipelineOutputsV2)
			bots.Handle(v2, http.MethodGet, "/steps/:step_id/inputs", read(session.BotAuditStep),
				middleware.Gzip, outputsReader, api.StepInputsV2)
			bots.Handle(v2, http.MethodGet, "/steps/:step_id/outputs", read(session.BotAuditStep),
				middleware.Gzip, outputsReader, api.StepOutputsV2)
			bots.Handle(v2, http.MethodGet, "/steps/:step_id/outputs/:output", read(session.BotAuditStep),
				middleware.Gzip, outputsReader, api.StepOutputV2)
			bots.Handle(v2, http.MethodGet, "/steps/:step_id/outputs/:output/files/*path", read(session.BotAuditStep),
				middleware.LongLived, api.OutputFileReader(server.Config.Server.PublicOutputs), api.StepOutputFileV2(server.Config.Services.Outputs))
			// the API and MCP read files with the same limits
			var texts *textfile.Reader
			if kept := server.Config.Services.Outputs; kept != nil {
				texts = textfile.New(kept, textfile.Options{})
			}
			bots.Handle(v2, http.MethodGet, "/steps/:step_id/outputs/:output/text/*path", read(session.BotAuditStep),
				middleware.Gzip, outputsReader, api.StepOutputTextV2(texts))
			// restarts made over API v2 and MCP share their idempotency keys
			bots.Handle(v2, http.MethodPost, "/pipelines/:pipeline_id/restart",
				session.BotRoute{Scope: model.BotScopeRestart, Audit: session.BotAuditPipeline},
				session.MustUser(), api.RestartPipelineV2(views, keys))
			bots.Handle(v2, http.MethodGet, "/pipelines/:pipeline_id/restart-plan",
				session.BotRoute{Audit: session.BotAuditPipeline}, // of any scope: without restart it is told as to a reader
				middleware.Gzip, session.MustUser(), api.RestartPlanV2(views))
			// a cancel needs the restart scope on purpose: the scope covers the
			// writes that run or stop a pipeline, no scope of its own is granted
			bots.Handle(v2, http.MethodPost, "/pipelines/:pipeline_id/cancel",
				session.BotRoute{Scope: model.BotScopeRestart, Audit: session.BotAuditPipeline},
				session.MustUser(), api.CancelPipelineV2(views))

			// an approval is a person's: not with a bot token
			// approvals are given by people, and listed for them
			v2.GET("/approvals", middleware.Gzip, session.MustUser(), api.ApprovalsV2(views))
			v2.POST("/pipelines/:pipeline_id/approve", session.MustUser(), api.ApprovePipelineV2(views))
			v2.POST("/pipelines/:pipeline_id/decline", session.MustUser(), api.DeclinePipelineV2(views))

			// MCP: a tool that restarts checks the restart scope itself
			mcpServer := &mcp.Server{Name: "stratim", Version: version.String(), Tools: mcp.Tools(), Friction: server.Config.Services.MCP}
			mcpDeps := api.MCPDeps{
				Views: views, Explain: server.Config.Services.Explain, Windows: server.Config.Services.LogWindows,
				Texts: texts, SLO: server.Config.Services.SLO, Keys: keys, Previews: previews,
			}
			for path, readOnly := range map[string]bool{"/mcp": false, "/mcp/readonly": true} {
				handler := api.MCPV2(mcpServer, mcpDeps, readOnly)
				bots.Handle(v2, http.MethodPost, path, session.BotRoute{Scope: model.BotScopeRead, Audit: session.BotAuditSet},
					middleware.LongLived, session.MustUser(), handler)
				// answered 405: this server sends no streams of its own and keeps no sessions
				for _, method := range []string{http.MethodGet, http.MethodDelete} {
					bots.Handle(v2, method, path, session.BotRoute{}, handler)
				}
			}

			// bot tokens are managed by their owner, never with a bot token
			botTokens := v2.Group("/bot-tokens")
			{
				botTokens.Use(session.MustUser())
				botTokens.GET("", api.GetBotTokens)
				// a bot token is made in a web browser only
				botTokens.POST("", session.MustSession(), api.PostBotToken)
				botTokens.POST("/:token_id/renew", session.MustSession(), api.RenewBotToken)
				botTokens.DELETE("/:token_id", api.DeleteBotToken)
				botTokens.GET("/:token_id/calls", api.GetBotTokenCalls)
			}
		}

		if zerolog.GlobalLevel() <= zerolog.DebugLevel || server.Config.Server.Pprof {
			debugger := apiBase.Group("/debug")
			{
				debugger.Use(session.MustAdmin())
				debugger.GET("/pprof/", debug.IndexHandler())
				debugger.GET("/pprof/heap", debug.HeapHandler())
				debugger.GET("/pprof/goroutine", debug.GoroutineHandler())
				debugger.GET("/pprof/block", debug.BlockHandler())
				debugger.GET("/pprof/mutex", debug.MutexHandler())
				debugger.GET("/pprof/threadcreate", debug.ThreadCreateHandler())
				debugger.GET("/pprof/cmdline", debug.CmdlineHandler())
				debugger.GET("/pprof/profile", debug.ProfileHandler())
				debugger.GET("/pprof/symbol", debug.SymbolHandler())
				debugger.POST("/pprof/symbol", debug.SymbolHandler())
				debugger.GET("/pprof/trace", debug.TraceHandler())
			}
		}
	}
}
