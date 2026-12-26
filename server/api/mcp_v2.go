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

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/mcp"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/textfile"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// The headers of an MCP request that tell the checkout the agent works in,
// as the stdio bridge finds it: what the tools take when not told.
const (
	MCPRepoHeader   = "X-Stratim-Repo"
	MCPBranchHeader = "X-Stratim-Branch"
	MCPCommitHeader = "X-Stratim-Commit"
)

var (
	mcpRepoPattern   = regexp.MustCompile(`^[^\s/]+(/[^\s/]+)+$`)
	mcpCommitPattern = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)
)

// MCPDeps are what the tools of MCP read and do.
type MCPDeps struct {
	Views   *view.Service
	Explain *explain.Explainer
	Windows *explain.Windows
	// Texts read files of outputs; nil if the server keeps none.
	Texts *textfile.Reader
	SLO   *sli.Tracker
	// Keys are the idempotency keys of restarts, shared with the restarts of
	// API v2.
	Keys IdempotencyKeys
	// Previews tell what a cron would start.
	Previews *pipeline.Previewer
}

// MCPV2 is the MCP server, read-only or not, as the user of the request.
//
//	@Summary		MCP server
//	@Description	The tools of Stratim for agents over MCP (stateless Streamable HTTP): POST one JSON-RPC message.
//	@Description	/api/v2/mcp/readonly never offers ci_restart, nor does /api/v2/mcp to a bot token without the restart
//	@Description	scope, nor ci_settings_set and ci_cron_set without the settings scope. The headers X-Stratim-Repo (repos by full name, comma-separated: the first the user may read
//	@Description	is taken), X-Stratim-Branch and X-Stratim-Commit tell the checkout of the agent, what the tools take
//	@Description	when not told. The text of the tools may change in any version: it is read
//	@Description	by models, not parsed.
//	@Router			/v2/mcp [post]
//	@Router			/v2/mcp/readonly [post]
//	@Accept			json
//	@Produce		json
//	@Success		200
//	@Success		202
//	@Failure		401	{object}	apiv2.Error
//	@Failure		403	{object}	apiv2.Error
//	@Failure		413	{object}	apiv2.Error
//	@Tags			MCP
//	@Param			Authorization	header	string	true	"Insert your personal access token"	default(Bearer <personal access token>)
func MCPV2(srv *mcp.Server, deps MCPDeps, readOnly bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Method != http.MethodPost {
			srv.ServeHTTP(c.Writer, c.Request, nil) // refused before the call is needed
			return
		}
		session.SkipBotAudit(c, true) // until a tool is asked for
		access := v2Access(c)
		backend := &mcpBackend{c: c, deps: deps, access: access}
		call := &mcp.Call{
			Backend:   backend,
			Defaults:  func() mcp.Defaults { return mcpDefaults(c, access) },
			ReadOnly:  readOnly,
			Principal: mcpPrincipal(c),
			Started: func(tool string) {
				// refused or not: a call of a tool is audited
				session.SkipBotAudit(c, false)
				session.SetBotAuditReason(c, tool)
			},
			Done: func(pipelineID, stepID int64) { session.SetBotAuditTarget(c, pipelineID, stepID) },
		}
		srv.ServeHTTP(c.Writer, c.Request, call)
		if backend.trigger != nil {
			// the event after which a wait ended is delivered with the answer
			backend.trigger.Delivered(time.Now())
		}
	}
}

// mcpPrincipal tells who calls the tools: the bot token, or the user.
func mcpPrincipal(c *gin.Context) string {
	if bot := session.Bot(c); bot != nil {
		return "bot:" + strconv.FormatInt(bot.ID, 10)
	}
	if user := session.User(c); user != nil {
		return "user:" + strconv.FormatInt(user.ID, 10)
	}
	return ""
}

const (
	// The most repos X-Stratim-Repo names.
	mcpMaxRepos = 4
	// The longest header of the checkout taken.
	mcpMaxHeader = 1024
	// The longest branch or repo name taken.
	mcpMaxName = 255
)

// mcpDefaults are the defaults the headers of the request tell: of the
// repos X-Stratim-Repo names, the first the user may read that is active,
// e.g. the upstream of a fork before the fork. One that is not well-formed
// is none.
func mcpDefaults(c *gin.Context, access *view.Access) mcp.Defaults {
	d := mcp.Defaults{Branch: c.GetHeader(MCPBranchHeader), Commit: c.GetHeader(MCPCommitHeader)}
	if len(d.Branch) > mcpMaxName {
		d.Branch = ""
	}
	if !mcpCommitPattern.MatchString(d.Commit) {
		d.Commit = ""
	}
	header := c.GetHeader(MCPRepoHeader)
	if header == "" || len(header) > mcpMaxHeader {
		return d
	}
	for name := range strings.SplitSeq(header, ",") {
		name = strings.TrimSpace(name)
		if !mcpRepoPattern.MatchString(name) || len(name) > mcpMaxName {
			continue
		}
		if d.Candidates = append(d.Candidates, name); len(d.Candidates) == mcpMaxRepos {
			break
		}
	}
	for _, name := range d.Candidates {
		if repo, err := access.FindRepo(name); err == nil && repo.IsActive {
			d.Repo = repo.FullName
			break
		}
	}
	return d
}

// mcpBackend is what the tools of one MCP request read and do: the
// operations of API v2, as its user.
type mcpBackend struct {
	c      *gin.Context
	deps   MCPDeps
	access *view.Access
	// trigger is the event after which a wait ended, delivered once the
	// answer is written
	trigger *events.Record
	// explained is the step told of last, which the user may read
	explained *model.Step
}

func (b *mcpBackend) Pipelines(q view.PipelineQuery) (*view.PipelinePage, error) {
	page, err := b.deps.Views.Pipelines(b.access, q)
	if err == nil && len(page.Items) > 0 {
		// a tool that tells of the newest audits it
		session.SetBotAuditResolved(b.c, 0, page.Items[0].ID, page.Items[0].RepoID)
	}
	return page, err
}

func (b *mcpBackend) Pipeline(id int64) (*view.PipelineSummary, error) {
	sum, err := b.deps.Views.Pipeline(b.access, id)
	if err == nil {
		session.SetBotAuditResolved(b.c, 0, sum.ID, sum.RepoID)
	}
	return sum, err
}

func (b *mcpBackend) Config(id int64) (*view.PipelineConfig, error) {
	config, err := b.deps.Views.Config(b.access, id)
	if err == nil {
		session.SetBotAuditResolved(b.c, 0, config.PipelineID, config.RepoID)
	}
	return config, err
}

func (b *mcpBackend) Wait(ctx context.Context, id int64, until events.Until, timeout time.Duration) (*view.WaitResult, error) {
	out, err := b.deps.Views.Wait(ctx, b.access, id, view.WaitOptions{
		Until: until, Timeout: timeout, Stopping: middleware.StoppingOf(b.c),
	})
	switch {
	case errors.Is(err, view.ErrNoEvents):
		return nil, view.Errorf(view.Unavailable, "%s", err.Error())
	case err != nil:
		return nil, err
	case out.ClientGone:
		return nil, context.Canceled
	}
	b.trigger = out.Trigger
	session.SetBotAuditResolved(b.c, 0, out.Result.Pipeline.ID, out.Result.Pipeline.RepoID)
	return out.Result, nil
}

func (b *mcpBackend) WaitCommit(ctx context.Context, repo, commit string, until events.Until, timeout time.Duration) (*view.CommitWaitResult, error) {
	out, err := b.deps.Views.WaitCommit(ctx, b.access, repo, commit, view.WaitOptions{
		Until: until, Timeout: timeout, Stopping: middleware.StoppingOf(b.c),
	})
	switch {
	case errors.Is(err, view.ErrNoEvents):
		return nil, view.Errorf(view.Unavailable, "%s", err.Error())
	case err != nil:
		return nil, err
	case out.ClientGone:
		return nil, context.Canceled
	}
	b.trigger = out.Trigger
	if n := len(out.Result.Pipelines); n > 0 {
		newest := out.Result.Pipelines[n-1].Pipeline
		session.SetBotAuditResolved(b.c, 0, newest.ID, newest.RepoID)
	}
	return out.Result, nil
}

func (b *mcpBackend) Explain(ctx context.Context, stepID int64) (*explain.Result, error) {
	r, step, err := explainStep(b.c, ctx, b.deps.Explain, stepID)
	if err == nil {
		b.explained = step
	}
	return r, mcpReadError(err)
}

func (b *mcpBackend) Window(ctx context.Context, stepID int64, q explain.WindowQuery) (*explain.Window, error) {
	w, _, err := stepLogWindow(b.c, ctx, b.deps.Windows, stepID, q)
	return w, mcpReadError(err)
}

func (b *mcpBackend) LogMeta(ctx context.Context, stepID int64) (*explain.LogMeta, error) {
	m, _, err := stepLogMeta(b.c, ctx, b.deps.Windows, stepID)
	return m, mcpReadError(err)
}

func (b *mcpBackend) Tests(q view.TestsQuery) (*view.TestsPage, error) {
	page, err := b.deps.Views.Tests(b.access, q)
	if err == nil {
		session.SetBotAuditResolved(b.c, q.StepID, page.PipelineID, page.RepoID)
	}
	return page, err
}

// Outputs implements mcp.Backend.
func (b *mcpBackend) Outputs(ctx context.Context, stepID int64) (all []view.OutputSummary, attempt int, err error) {
	step := b.explained
	if step == nil || step.ID != stepID {
		if step, err = readableStep(ctx, b.c, stepID); err != nil {
			return nil, 0, err
		}
	}
	rows, err := store.FromContext(b.c).OutputsOfStep(stepID) //nolint:contextcheck // the store of the request, not a context to read in
	if err != nil {
		return nil, 0, err
	}
	now := time.Now()
	for _, o := range rows {
		all = append(all, view.OutputOf(o, now))
	}
	return all, step.Attempt, nil
}

// OutputFiles implements mcp.Backend.
func (b *mcpBackend) OutputFiles(ctx context.Context, of mcp.OutputOf, dir string, q explain.WindowQuery) (found []view.OutputFile, all int, err error) {
	o, err := readableOutput(ctx, b.c, of.StepID, of.Attempt, of.Name)
	if err != nil {
		return nil, 0, err
	}
	var paths []string
	for after := int64(0); ; {
		rows, err := store.FromContext(b.c).FileSetFiles(o.SetID, after, view.MaxOutputFiles) //nolint:contextcheck // as above
		if err != nil {
			return nil, 0, err
		}
		for _, f := range view.OutputPageOf(view.OutputSummary{}, rows, len(rows)).Files {
			all++
			if strings.HasPrefix(f.Path, dir) {
				found, paths = append(found, f), append(paths, f.Path)
			}
		}
		if len(rows) < view.MaxOutputFiles {
			break
		}
		after = rows[len(rows)-1].ID
	}
	if q.Grep == "" && q.Regex == nil {
		return found, all, nil
	}
	if b.deps.Texts == nil {
		return nil, 0, errNoOutputs
	}
	ctx, cancel := readContext(b.c, ctx, outputTextTimeout)
	defer cancel()
	matching, err := b.deps.Texts.Paths(ctx, readerOf(b.c), fmt.Sprintf("%d %s", o.SetID, dir), paths, q)
	switch {
	case errors.Is(err, context.DeadlineExceeded) && b.c.Request.Context().Err() == nil:
		return nil, 0, view.Errorf(view.Timeout, "the paths could not be searched in time; use grep or a simpler regex, or file=<output>/<directory>/")
	case err != nil:
		return nil, 0, mcpReadError(textError(b.c, err, q))
	}
	// both are by path
	return slices.DeleteFunc(found, func(f view.OutputFile) bool {
		if len(matching) == 0 || matching[0] != f.Path {
			return true
		}
		matching = matching[1:]
		return false
	}), all, nil
}

// OutputText implements mcp.Backend.
func (b *mcpBackend) OutputText(ctx context.Context, of mcp.OutputOf, path string, q explain.WindowQuery) (*view.OutputText, error) {
	o, err := readableOutput(ctx, b.c, of.StepID, of.Attempt, of.Name)
	if err != nil {
		return nil, err
	}
	file, err := store.FromContext(b.c).FileSetFile(o.SetID, path) //nolint:contextcheck // as above
	if errors.Is(err, types.ErrRecordNotExist) {
		return nil, mcp.ErrNoFile
	}
	if err != nil {
		return nil, err
	}
	w, err := outputText(b.c, ctx, b.deps.Texts, o, file, q)
	return w, mcpReadError(err)
}

func (b *mcpBackend) Flakes(q view.FlakesQuery) (*view.FlakesReport, error) {
	r, err := b.deps.Views.Flakes(b.access, q)
	if err == nil {
		auditFlakes(b.c, b.access, q, r)
	}
	return r, err
}

func (b *mcpBackend) Settings(repo string) (*view.SettingsView, error) {
	settings, err := b.deps.Views.RepoSettings(b.access, repo)
	if err == nil {
		session.SetBotAuditRepo(b.c, settings.ID)
	}
	return settings, err
}

func (b *mcpBackend) SettingsSchema() *model.SettingsSchema { return b.deps.Views.SettingsSchema }

func (b *mcpBackend) SettingsHistory(ref string, q view.SettingsHistoryQuery) (*view.SettingsHistory, error) {
	history, repo, err := b.deps.Views.RepoSettingsHistory(b.access, ref, q)
	if err == nil {
		session.SetBotAuditRepo(b.c, repo.ID)
	}
	return history, err
}

func (b *mcpBackend) SetSettings(ref string, change model.SettingsPatch, version string, dryRun bool) (*view.SettingsChanged, error) {
	repo, err := settingsRepo(b.c, ref)
	if err != nil {
		return nil, err
	}
	return setSettings(b.c, model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID}, repo.FullName,
		&SettingsChange{Settings: change, Version: version, DryRun: dryRun})
}

func (b *mcpBackend) Pulls(q view.PullQuery) (*view.PullList, error) {
	list, err := b.deps.Views.Pulls(b.c, b.access, q)
	if err == nil && len(q.Repos) == 1 {
		if repo, err := b.access.FindRepo(q.Repos[0]); err == nil {
			session.SetBotAuditRepo(b.c, repo.ID)
		}
	}
	return list, err
}

func (b *mcpBackend) Heads(repos []string) (*view.HeadList, error) {
	list, err := b.deps.Views.Heads(b.access, repos)
	if err == nil && len(repos) == 1 {
		if repo, err := b.access.FindRepo(repos[0]); err == nil {
			session.SetBotAuditRepo(b.c, repo.ID)
		}
	}
	return list, err
}

func (b *mcpBackend) Secrets(repo string) (*view.SecretList, error) { return secretsOf(b.c, repo) }

func (b *mcpBackend) Registries(repo string) (*view.RegistryList, error) {
	return registriesOf(b.c, repo)
}

func (b *mcpBackend) Crons(repo string) (*view.CronList, error) { return cronsOf(b.c, repo) }

func (b *mcpBackend) PreviewCron(ref string, id int64, change *model.CronPatch) (*view.CronPreview, error) {
	repo, err := cronRepo(b.c, ref)
	if err != nil {
		return nil, err
	}
	return previewCron(b.c, b.deps.Previews, repo, id, change, false)
}

func (b *mcpBackend) SetCron(ref string, id int64, change *model.CronPatch) (*view.CronView, error) {
	repo, err := cronRepoToChange(b.c, ref)
	if err != nil {
		return nil, err
	}
	var cron *model.Cron
	if id == 0 {
		cron, err = createCron(b.c, repo, change)
	} else {
		cron, err = changeCron(b.c, repo, id, change)
	}
	if err != nil {
		return nil, err
	}
	return view.NewCronView(repo, cron, false, time.Now()), nil
}

func (b *mcpBackend) DeleteCron(ref string, id int64) error {
	repo, err := cronRepoToChange(b.c, ref)
	if err != nil {
		return err
	}
	return deleteCron(b.c, repo, id)
}

func (b *mcpBackend) SettingsRefused() error { return mayChangeSettings(b.c) }

func (b *mcpBackend) FlakyStepBrief(id int64, days int, manual bool) (*view.FlakyStepBrief, error) {
	brief, err := b.deps.Views.FlakyStepBrief(b.access, id, days, manual)
	if err == nil {
		auditFlakyStep(b.c, "ci_flakes", id, brief.RepoID)
	}
	return brief, err
}

// mcpReadError is the error of a read of a log as a tool tells it.
func mcpReadError(err error) error {
	if errors.Is(err, errClientGone) {
		return context.Canceled
	}
	return err
}

func (b *mcpBackend) Restart(ctx context.Context, id int64, how mcp.RestartHow, dedup time.Duration) (*view.PipelineSummary, bool, error) {
	if !b.CanRestart() {
		return nil, false, &view.Error{Kind: view.MissingScope, Msg: "missing scope: restart", Scope: string(model.BotScopeRestart)}
	}
	audit := "ci_restart"
	if how.Reason != "" {
		audit += ": " + how.Reason
	}
	session.SetBotAuditReason(b.c, audit)
	// a client that sends a restart again gets the pipeline the first made,
	// unless there is something to restart that it does not run
	once := func(pl *model.Pipeline, repo *model.Repo) (string, int64, error) { //nolint:contextcheck // the store has the context of the request
		if !how.FailedOnly {
			return fmt.Sprintf("mcp-restart/%d/all", id), 0, nil
		}
		if how.PlanKey != "" {
			// what it made, if this is it again: the key does not hold for another
			// restart, whoever made one since
			return fmt.Sprintf("mcp-restart/%d/plan/%s/%t/%q", id, how.PlanKey, how.FromStart, how.Run), 0, nil
		}
		would, err := pipeline.RestartRequestOf(store.FromContext(b.c), repo, pl)
		if err != nil {
			return "", 0, err
		}
		// one that names what to run is another restart than the one made
		asked := how.FromStart || len(how.Run) > 0
		if !asked && would.Made != nil && time.Since(time.Unix(would.Made.Created, 0)) <= dedup {
			return "", would.Made.ID, nil
		}
		return fmt.Sprintf("mcp-restart/%d/%s/%t/%q", id, would.Key, how.FromStart, how.Run), 0, nil
	}
	//nolint:contextcheck // the restart is of the request, as over API v2
	return restartPipelineV2Core(b.c, b.deps.Views, b.deps.Keys, id, RestartRequest(how), once, dedup)
}

func (b *mcpBackend) RestartPlan(_ context.Context, id int64, how mcp.RestartHow) (*view.RestartPlan, error) {
	if !b.CanRestart() {
		return nil, &view.Error{Kind: view.MissingScope, Msg: "missing scope: restart", Scope: string(model.BotScopeRestart)}
	}
	session.SetBotAuditReason(b.c, "ci_restart plan")
	//nolint:contextcheck // the plan is of the request, as over API v2
	return restartPlanV2(b.c, b.deps.Views, id, pipeline.FailedRestart{Run: how.Run, FromStart: how.FromStart})
}

func (b *mcpBackend) Cancel(_ context.Context, id int64, reason string, again bool) (*view.PipelineSummary, error) {
	if !b.CanRestart() {
		return nil, &view.Error{Kind: view.MissingScope, Msg: "missing scope: restart", Scope: string(model.BotScopeRestart)}
	}
	// a refused reason is not recorded
	if len(reason) > cancelReasonMaxLen {
		return nil, badRequest("reason: want at most %d bytes", cancelReasonMaxLen)
	}
	audit := "ci_cancel"
	if reason != "" {
		audit += ": " + reason
	}
	session.SetBotAuditReason(b.c, audit)
	//nolint:contextcheck // the cancel is of the request, as over API v2
	return cancelPipelineV2Core(b.c, b.deps.Views, id, reason, again)
}

func (b *mcpBackend) Repos(limit int) (*view.RepoList, error) {
	return b.deps.Views.Repos(b.access, nil, limit)
}

func (b *mcpBackend) Health() (*sli.Report, error) {
	if b.deps.SLO == nil {
		return nil, view.Errorf(view.Unavailable, "the objectives are not tracked")
	}
	r := b.deps.SLO.Report()
	return &r, nil
}

func (b *mcpBackend) CanRestart() bool {
	bot := session.Bot(b.c)
	return bot == nil || bot.HasScope(model.BotScopeRestart)
}
