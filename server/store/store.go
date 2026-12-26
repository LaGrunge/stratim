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

package store

import (
	"context"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// TODO: CreateX func should return new object to not indirect let storage change an existing object (alter ID etc...)

type Store interface {
	// Users
	// GetUser gets a user by unique ID.
	GetUser(int64) (*model.User, error)
	// GetUserByRemoteID gets a user by remote ID.
	GetUserByRemoteID(int64, model.ForgeRemoteID) (*model.User, error)
	// GetUserByLogin gets a user by its login name.
	GetUserByLogin(int64, string) (*model.User, error)
	// GetUserList gets a list of all users in the system.
	GetUserList(p *model.ListOptionsWithAll) ([]*model.User, error)
	// GetUserCount gets a count of all users in the system.
	GetUserCount() (int64, error)
	// CreateUser creates a new user account. One without an ID on the forge is known by the
	// login alone until they sign in first.
	CreateUser(*model.User) error
	// UpdateUser updates a user account, all but its secret.
	UpdateUser(*model.User) error
	// UpdateUserCols updates the columns of a user account, never its
	// secret. ErrLastAdmin when nobody who
	// has signed in would be an admin any more.
	UpdateUserCols(user *model.User, cols ...string) error
	// UserSignIn updates the columns of a user account with what the forge told, as it
	// was set then. ErrForgeTokensOver if it is another target since: nothing is written.
	UserSignIn(user *model.User, forge *model.Forge, cols ...string) error
	// UserRenewTokens writes the tokens of the forge the user got for the used ones.
	// ErrForgeTokensOver if those are not the stored ones any more: nothing is written.
	UserRenewTokens(user *model.User, usedAccess, usedRefresh string) error
	// UserResetSecret gives a user a new secret, which ends their personal
	// token and their sessions, and revokes their active bot tokens at now
	// (unix seconds), at once: it returns the new secret.
	UserResetSecret(userID, now int64) (string, error)
	// DeleteUser deletes a user account. ErrLastAdmin when nobody who
	// has signed in would be an admin any more. With it goes OrgLostWithUser, as OrgDelete
	// deletes it, or nothing does.
	DeleteUser(user *model.User, repoIDs []int64) error
	// OrgLostWithUser is the organization that DeleteUser deletes with the user, nil for
	// none.
	OrgLostWithUser(*model.User) (*model.Org, error)
	// ActiveBotTokens counts the bot tokens that work at now (unix seconds), by the ID of
	// their owner.
	ActiveBotTokens(now int64) (map[int64]int64, error)
	// RepoCountsByUser counts the repos the server uses the access of each user to the
	// forge for, by the ID of the user.
	RepoCountsByUser() (map[int64]model.RepoCounts, error)
	// ReposActingAs are the active ones of the user by name, with the ID, the name, the
	// organization and the state on the forge alone.
	ReposActingAs(userID int64) ([]*model.Repo, error)
	// ReposOfServer are all repos by name, with the ID, the name, the forge, the user, and
	// how each stands with its forge alone.
	ReposOfServer() ([]*model.Repo, error)

	// Repos
	// GetRepo gets a repo by unique ID.
	GetRepo(int64) (*model.Repo, error)
	// GetRepoForgeID gets a repo by its forge ID and forge remote ID.
	GetRepoForgeID(int64, model.ForgeRemoteID) (*model.Repo, error)
	// GetRepoNameFallback gets the repo by its forge ID and forge remote ID, and if this doesn't exist by its full name.
	GetRepoNameFallback(forgeID int64, remoteID model.ForgeRemoteID, fullName string) (*model.Repo, error)
	// GetRepoName gets a repo by its full name.
	GetRepoName(string) (*model.Repo, error)
	// RepoFindMany gets the repos of the ids and of the full names, in any case,
	// in one read; those there are none of are left out, a name before a repo was
	// renamed too.
	RepoFindMany(ids []int64, fullNames []string) ([]*model.Repo, error)
	// GetRepoCount gets a count of all repositories in the system.
	GetRepoCount() (int64, error)
	// RepoActsAs has the server use the access of the user to the forge for the repo from
	// now on. How the repo stands with its forge is looked at again as soon as can be: what
	// the access of the one before did not let the server see is forgotten.
	RepoActsAs(repoID, userID int64, by model.ChangedBy) error
	// RepoContents counts what a deletion of the repo takes with it: its pipelines, and
	// the secrets, the registries and the crons made in it, not those of its config.
	RepoContents(repoID int64) (*model.RepoContents, error)
	// CreateRepo creates a new repository.
	CreateRepo(*model.Repo) error
	// UpdateRepo writes the repo but its owner, name and organization: RepoMove does.
	// Whether it is active, its user and its secret are written with it: the repo is to be
	// read again under webhook.LockRepo first.
	UpdateRepo(*model.Repo) error
	// RepoTold writes what a webhook tells of the repo: its links, branch and visibility,
	// unless it has another ID on the forge by now.
	RepoTold(*model.Repo) error
	// RepoForgeChecked writes how the repo stands with its forge, and the entry into
	// its journal unless that is nil, both or neither.
	RepoForgeChecked(repoID int64, is model.ForgeCheck, entry *model.SettingsEntry) error
	// RepoMove writes where the repo is on its forge now, all or nothing: its names, a
	// redirection from the one it had, its organization, or the new name of that,
	// and the entry in its journal. types.ErrInsertDuplicateDetected when another
	// repo has the name here.
	RepoMove(repoID int64, to model.RepoPlace, by model.ChangedBy) error
	// DeleteRepo deletes a user repository.
	DeleteRepo(*model.Repo) error

	// Redirections
	// HasRedirectionForRepo checks if there's a redirection for the given repo and full name
	HasRedirectionForRepo(int64, string) (bool, error)

	// Pipelines
	// GetPipeline gets a pipeline by unique ID.
	GetPipeline(int64) (*model.Pipeline, error)
	// GetPipelineNumber gets a pipeline by number.
	GetPipelineNumber(*model.Repo, int64) (*model.Pipeline, error)
	// PipelinesKept tells which of the pipelines with the ids are not deleted.
	PipelinesKept(ids ...int64) (map[int64]bool, error)
	// PipelineNumbers gives the numbers of the pipelines with the ids, by id; those
	// deleted are left out.
	PipelineNumbers(ids ...int64) (map[int64]int64, error)
	// GetPipelineBadge gets the last relevant pipeline for the badge.
	GetPipelineBadge(*model.Repo, string, []model.WebhookEvent) (*model.Pipeline, error)
	// GetPipelineLastByBranch gets the last pipeline for the branch.
	GetPipelineLastByBranch(*model.Repo, string) (*model.Pipeline, error)
	// DeployTargets are where the repo was deployed to, the newest first, limit at most.
	DeployTargets(repoID int64, limit int) ([]string, error)
	// GetPipelineLastBefore gets the last pipeline before pipeline number N.
	GetPipelineLastBefore(*model.Repo, string, int64) (*model.Pipeline, error)
	// PipelineCheckoutBaseline gets the last pipeline before p of its line
	// (the same pull request, cron, or branch and event) that checked out
	// other repositories.
	PipelineCheckoutBaseline(p *model.Pipeline) (*model.Pipeline, error)
	// PipelineCheckoutUpdate stores the checkout of p only.
	PipelineCheckoutUpdate(p *model.Pipeline) error
	// PipelinePathScopeUpdate stores the path scope of p only.
	PipelinePathScopeUpdate(p *model.Pipeline) error
	// PushesBefore gets the pipelines of pushes to the default branch of the
	// repo made before the pipeline p of it, the newest first: only what
	// model.ScopePaths reads of them.
	PushesBefore(repo *model.Repo, p *model.Pipeline, limit int) ([]*model.Pipeline, error)
	// PushesChanges gets the changed files and the messages of the pipelines of
	// a repo with the numbers, the oldest first.
	PushesChanges(repoID int64, numbers ...int64) ([]*model.Pipeline, error)
	// UnrunPushCreate keeps a push without a pipeline, and the
	// model.MaxUnrunPushes newest of its repo.
	UnrunPushCreate(*model.UnrunPush) error
	// UnrunPushes gets those of the default branch of the repo, without their
	// files and messages.
	UnrunPushes(*model.Repo) ([]*model.UnrunPush, error)
	// UnrunPushesByID gets those with the ids, whole, the oldest first.
	UnrunPushesByID(ids ...int64) ([]*model.UnrunPush, error)
	// GetPipelineList gets a list of pipelines for the repository
	GetPipelineList(*model.Repo, *model.ListOptionsWithAll, *model.PipelineFilter) ([]*model.Pipeline, error)
	// PipelineFind finds the pipelines of a repo a query selects, newest
	// first, by the indexes of its fields.
	PipelineFind(repoID int64, q *model.PipelineQuery) ([]*model.Pipeline, error)
	// PipelineGroups count the pipelines a query selects by pull request
	// and commit, with the id of the newest of each.
	PipelineGroups(repoID int64, q *model.PipelineQuery) ([]*model.PipelineGroup, error)
	// GetRepoLatestPipelines gets the latest pipelines for the given repo IDs.
	GetRepoLatestPipelines([]int64) ([]*model.Pipeline, error)
	// GetActivePipelineList gets a list of the active pipelines for the repository
	GetActivePipelineList(repo *model.Repo) ([]*model.Pipeline, error)
	// PipelinesActive are those of the repos that are pending, running or blocked,
	// the newest first of each repo, in one read.
	PipelinesActive(repoIDs ...int64) ([]*model.Pipeline, error)
	// PipelinesUnfinished are those of the repos that are not over, the newest first of each
	// repo, with their id, repo, number and status only: also one that was canceled, while an
	// agent runs a workflow of it.
	PipelinesUnfinished(repoIDs ...int64) ([]*model.Pipeline, error)
	// ReposHeld are the ids of the repos with a pipeline that waits for an approval.
	ReposHeld() ([]int64, error)
	// PipelinesCreated tells when the pipelines with the numbers, by repo, were made. One
	// not found is left out.
	PipelinesCreated(numbers map[int64][]int64) (map[model.InRepo]int64, error)
	// GetPipelineQueue gets a list of pipelines in queue.
	GetPipelineQueue() ([]*model.Feed, error)
	// GetPipelineCount gets a count of all pipelines in the system.
	GetPipelineCount() (int64, error)
	// CreatePipeline creates a new pipeline and steps, and stores its Request, if any,
	// with it: types.ErrRequestMade if that made one already.
	CreatePipeline(*model.Pipeline, ...*model.Step) error
	// RequestKeyFind gets the request with the hash, which made a pipeline.
	RequestKeyFind(hash string) (*model.RequestKey, error)
	// RequestKeyDelete forgets the request with the hash, if it made the pipeline.
	RequestKeyDelete(hash string, pipelineID int64) error
	// RequestKeysDeleteBefore forgets the requests stored before the unix time.
	RequestKeysDeleteBefore(created int64) error
	// NextPipelineNumber gives a number for CreateRestart that no other pipeline of the
	// repo gets, whether it is used or not.
	NextPipelineNumber(repoID int64) (int64, error)
	// CreateRestart creates a pipeline that restarts workflows of others, with the
	// number and the time it has, its workflows and its Request, and takes what it claims, or fails and
	// writes nothing: with ErrRestarted if another restart took a workflow,
	// ErrOutputGone if files are not kept any more, and ErrRequestMade as above.
	CreateRestart(*model.Pipeline, *model.RestartClaim) error
	// UpdatePipeline updates a pipeline.
	UpdatePipeline(*model.Pipeline) error
	// UpdatePipelineStatus updates only the status, errors, started and
	// finished columns of a pipeline.
	UpdatePipelineStatus(*model.Pipeline) error
	// DeletePipeline deletes a pipeline.
	DeletePipeline(*model.Pipeline) error

	// Repositories
	RepoList(user *model.User, owned, active bool, filter *model.RepoFilter) ([]*model.Repo, error)
	RepoListAll(active bool, p *model.ListOptionsWithAll) ([]*model.Repo, error)

	// Permissions
	PermFind(user *model.User, repo *model.Repo) (*model.Perm, error)
	// PermFindMany finds the stored permissions of a user on the repos with
	// the ids in one read, by repo id; a repo without one is not in it.
	PermFindMany(user *model.User, repoIDs []int64) (map[int64]*model.Perm, error)
	// PermUpsert stores what the forge told of a user and a repo as it was asked at
	// Synced, unless what it told later is stored, or was that they have none.
	PermUpsert(perm *model.Perm) error
	// PermPrune deletes the permissions of a user but those on the repos to keep, all
	// that the forge told of as it was asked at before, unix seconds, and those it told
	// at before or later. None told before comes back.
	PermPrune(userID int64, keepRepoIDs []int64, before int64) error

	// Configs
	ConfigsForPipeline(pipelineID int64) ([]*model.Config, error)
	ConfigPersist(*model.Config) (*model.Config, error)
	PipelineConfigCreate(*model.PipelineConfig) error

	// Secrets
	SecretFind(*model.Repo, string) (*model.Secret, error)
	SecretList(*model.Repo, bool, *model.ListOptionsWithAll) ([]*model.Secret, error)
	SecretListAll() ([]*model.Secret, error)
	// SecretsAround are those of the repo, its organization and the server, by name,
	// without their values.
	SecretsAround(*model.Repo) ([]*model.Secret, error)
	// SecretAsksPut keeps which secrets the config of a branch of the repo asks for,
	// unless that of a newer pipeline is kept.
	SecretAsksPut(*model.Repo, *model.SecretAsks) error
	// SecretAsksForget drops what is kept so of a branch, deleted at the time (unix
	// seconds), unless a pipeline made later wrote it.
	SecretAsksForget(repo *model.Repo, branch string, at int64) error
	// SecretAsks are what is kept so of the branches of the repo, the newest first: one
	// more than model.MaxSecretAsks if there are more, and of the default branch.
	SecretAsks(*model.Repo) ([]*model.SecretAsks, error)
	SecretCreate(*model.Secret, model.ChangedBy) error
	SecretUpdate(*model.Secret, model.ChangedBy, func(*model.Secret) error) error
	SecretDelete(*model.Secret, model.ChangedBy) error
	OrgSecretFind(int64, string) (*model.Secret, error)
	OrgSecretList(int64, *model.ListOptionsWithAll) ([]*model.Secret, error)
	GlobalSecretFind(string) (*model.Secret, error)
	GlobalSecretList(*model.ListOptionsWithAll) ([]*model.Secret, error)

	// Registries
	RegistryFind(*model.Repo, string) (*model.Registry, error)
	RegistryList(*model.Repo, bool, *model.ListOptionsWithAll) ([]*model.Registry, error)
	RegistryListAll() ([]*model.Registry, error)
	// RegistriesAround are those of the repo, its organization and the server, without
	// their passwords.
	RegistriesAround(*model.Repo) ([]*model.Registry, error)
	RegistryCreate(*model.Registry, model.ChangedBy) error
	RegistryUpdate(*model.Registry, model.ChangedBy, func(*model.Registry) error) error
	RegistryDelete(*model.Registry, model.ChangedBy) error
	OrgRegistryFind(int64, string) (*model.Registry, error)
	OrgRegistryList(int64, *model.ListOptionsWithAll) ([]*model.Registry, error)
	GlobalRegistryFind(string) (*model.Registry, error)
	GlobalRegistryList(*model.ListOptionsWithAll) ([]*model.Registry, error)

	// Steps
	StepLoad(pipelineID, stepID int64) (*model.Step, error)
	// StepGet gives the step with the id, of whatever pipeline.
	StepGet(stepID int64) (*model.Step, error)
	// StepsByID gives those of the steps there are, by id.
	StepsByID(ids ...int64) (map[int64]*model.Step, error)
	StepByUUID(uuid string) (*model.Step, error)
	StepList(pipelineID int64) ([]*model.Step, error)
	StepUpdate(*model.Step) error
	StepListFromWorkflowFind(*model.Workflow) ([]*model.Step, error)

	// Logs
	LogFind(context.Context, *model.Step) ([]*model.LogEntry, error)
	LogStream(context.Context, *model.Step, func(*model.LogEntry) error) error
	LogStreamFrom(context.Context, *model.Step, int, func(*model.LogEntry) error) error
	LogLastLine(context.Context, *model.Step) (int, error)
	LogAppend(context.Context, *model.Step, []*model.LogEntry) error
	LogDelete(context.Context, *model.Step) error
	StepFinished(context.Context, *model.Step) error

	// Tasks
	// TaskList TODO: paginate & opt filter
	TaskList() ([]*model.Task, error)
	// TaskGet gives a stored task: types.ErrRecordNotExist if it is not.
	TaskGet(id string) (*model.Task, error)
	TaskInsert(*model.Task) error
	// TasksInsert stores all of the tasks, or none.
	TasksInsert([]*model.Task) error
	TaskDelete(string) error
	// TaskSetBoost sets the boost of the stored tasks of ids, those with a
	// lower one; ones not stored are left out.
	TaskSetBoost(ids []string, boost int64) error
	// TaskSetQueued sets when the stored task of id was queued, if it was
	// not set yet (0).
	TaskSetQueued(id string, queued int64) error

	// ServerConfig
	ServerConfigGet(string) (string, error)
	ServerConfigSet(string, string) error
	ServerConfigDelete(string) error

	// Settings are those the levels of what is asked for store, and below them
	// what holds when none sets it, the nearest
	// first: of a repo its own and those of its organization.
	Settings(of model.SettingsOf) ([]model.LevelSettings, error)
	// RepoSettings are the settings that hold for the repos, by id, in two reads.
	RepoSettings(repoIDs ...int64) (map[int64]model.SettingsInForce, error)
	// SettingsPatch writes the patch, valid, into the settings of one level, and
	// tells the levels before and after. Of two at once each is written whole, one
	// after the other. A patch that cannot be taken for what is stored with it is a
	// *model.SettingError; one of another version than what is stored, if it names
	// one, a *model.SettingsStale. With dryRun nothing is written.
	SettingsPatch(of model.SettingsOf, patch model.SettingsPatch, version string, dryRun bool, by model.ChangedBy) (before, after []model.LevelSettings, err error)
	// SettingsLog are the entries of the journal of a level, the newest first. The
	// changes of settings, secrets, registries and crons write it, each with itself: of
	// both there are both or none.
	SettingsLog(of model.SettingsOf, q model.SettingsLogQuery) ([]*model.SettingsEntry, error)
	// SettingsLast are the last entries of the settings of the repos, or of the
	// organizations: of each one for every setting, and for every entry of a map,
	// without what was and is.
	SettingsLast(level model.SettingsLevel, ids ...int64) ([]*model.SettingsEntry, error)
	// BackfillGet is how far the backfill named is, its zero before it began.
	BackfillGet(key string) (model.Backfill, error)
	BackfillSet(key string, progress model.Backfill) error

	// Cron
	CronCreate(*model.Cron, model.ChangedBy) error
	CronFind(*model.Repo, int64) (*model.Cron, error)
	CronList(*model.Repo, *model.ListOptionsWithAll) ([]*model.Cron, error)
	// CronUpdate saves what change makes of the settings of the cron as it is
	// now: no other change comes in between. An error of change is returned, and
	// nothing saved. It may be called again, as the write is tried again.
	CronUpdate(repo *model.Repo, id int64, by model.ChangedBy, change func(*model.Cron) error) error
	// CronNameTaken tells whether a cron of the repo other than except has the
	// name, as the database tells names apart: some take Nightly for nightly.
	CronNameTaken(repo *model.Repo, name string, except int64) (bool, error)
	CronDelete(*model.Repo, int64, model.ChangedBy) error
	// CronListNextExecute lists crons whose next run is due at now, limit at
	// most, the longest due first; CronListRetry those that owe a run to be
	// tried again at now.
	CronListNextExecute(now, limit int64) ([]*model.Cron, error)
	CronListRetry(now, limit int64) ([]*model.Cron, error)
	// CronSetRun saves when the cron runs next, the run it owes and the one it
	// missed, unless another did since it was read, as was; it tells whether it
	// did. NextExec, RetryAt, DueAt or Tries has to change.
	CronSetRun(was, is *model.Cron) (bool, error)
	// CronsOweNone has the crons of a repo owe no run any more.
	CronsOweNone(*model.Repo) error
	// CronRunMade gets the pipeline of the run the cron owes, if it was made.
	CronRunMade(*model.Cron) (*model.Pipeline, error)
	// CronApplyConfig makes the repository's managed crons those plan works
	// out from its crons, in one transaction, unless the config of the
	// pipeline pipelineID, or of a later one, was applied already: it
	// reports whether it applied. Applies for one repository run one at a
	// time.
	CronApplyConfig(repo *model.Repo, pipelineID int64, plan func(existing []*model.Cron) (*model.CronPlan, error)) (bool, error)

	// Forge
	ForgeCreate(*model.Forge) error
	ForgeGet(int64) (*model.Forge, error)
	ForgeList(p *model.ListOptionsWithAll) ([]*model.Forge, error)
	// ForgeUpdate writes all of the forge. When it is not the same target any more, see
	// model.Forge.SameTarget, the tokens its users have there are cleared with it.
	ForgeUpdate(*model.Forge) error
	// ForgeUpdateOfEnv updates the forge the environment sets, at each start: the tokens
	// of its users are kept unless it is another forge.
	ForgeUpdateOfEnv(forge *model.Forge, another bool) error
	ForgeDelete(*model.Forge) error
	// ForgeUses counts the repos and the users of each forge, by its id; a forge
	// without any is left out.
	ForgeUses() (map[int64]model.ForgeUse, error)

	// Agent
	AgentCreate(*model.Agent) error
	AgentFind(int64) (*model.Agent, error)
	// AgentNames gives the names of the agents, by id; none for one that is
	// gone.
	AgentNames(ids ...int64) (map[int64]string, error)
	AgentFindByToken(string) (*model.Agent, error)
	AgentList(p *model.ListOptionsWithAll) ([]*model.Agent, error)
	AgentUpdate(*model.Agent) error
	// AgentSet writes what people set of the agent, its name, filters and whether it
	// gets work, and nothing it tells itself.
	AgentSet(*model.Agent) error
	// AgentSeen writes when the agent was last there and last at work, with the version
	// of the protocol it speaks, and nothing else of it: what it is able to may change
	// meanwhile.
	AgentSeen(*model.Agent) error
	// AgentsOf are the agents of the organization and of the server, with what
	// tells which workflows they may get, and whether they are at work.
	AgentsOf(orgID int64) ([]*model.Agent, error)
	AgentDelete(*model.Agent) error
	AgentListForOrg(orgID int64, opt *model.ListOptionsWithAll) ([]*model.Agent, error)

	// Workflow
	WorkflowGetTree(*model.Pipeline) ([]*model.Workflow, error)
	// WorkflowTrees returns the workflows of the pipelines with their steps,
	// by pipeline id, in two queries.
	WorkflowTrees(pipelineIDs ...int64) (map[int64][]*model.Workflow, error)
	WorkflowList(*model.Pipeline) ([]*model.Workflow, error)
	WorkflowsCreate([]*model.Workflow) error
	WorkflowLoad(int64) (*model.Workflow, error)
	WorkflowByStep(*model.Step) (*model.Workflow, error)
	// WorkflowUpdate writes a workflow whole but for superseded_by and
	// built_commit.
	WorkflowUpdate(*model.Workflow) error
	// WorkflowsByID are the workflows with the ids that exist, by id, without
	// their steps.
	WorkflowsByID(ids ...int64) (map[int64]*model.Workflow, error)
	// WorkflowsSupersedeUndo gives the workflows by restarted what they had
	// before it.
	WorkflowsSupersedeUndo(was map[int64]int64, by int64) error
	// WorkflowBuiltCommit writes the commit a clone step of the workflow left,
	// model.BuiltCommitUnknown, or "" for one that passed and told none. First
	// tells that the step had not ended before. A workflow that has another
	// commit already, or whose step ended before without one, has run again,
	// its steps maybe on both: it gets model.BuiltCommitUnknown, which stays.
	// The same commit told again changes nothing, nor does one of an attempt
	// that is over.
	WorkflowBuiltCommit(id int64, attempt int, commit string, first bool) error
	// The conditional writes below write only the columns they name, and
	// only if the row still is in the state they name; each reports whether
	// it did. Of two writes at once one wins; an object read before never
	// overwrites what another write wrote meanwhile. Those of a workflow or a
	// step write only the attempt it was read at too.
	//
	// WorkflowHandOut gives the attempt of a workflow to the agent, its task
	// too, in one transaction, if no agent has it and the workflow did not end:
	// it reports whether it did, types.ErrRecordNotExist if its task is not
	// stored. An attempt has one agent. namesAttempt tells that the agent names
	// the attempt in what it reports.
	WorkflowHandOut(workflowID int64, attempt int, agentID int64, namesAttempt bool) (bool, error)
	// WorkflowAttemptEnd ends the attempt of a workflow that is to run again,
	// in one transaction: it is kept as a WorkflowAttempt, and the workflow, its
	// steps and its task are at the next attempt, as before they ran, held by
	// no agent. It gives the workflow with its steps as they are stored then:
	// one ended meanwhile, or at the next attempt already, is left as it is.
	WorkflowAttemptEnd(workflowID int64, attempt int, reason model.AttemptEnd) (*model.Workflow, error)
	// WorkflowAttempts lists the attempts that ended, and ran again, of the
	// workflows of the pipeline, by workflow and attempt.
	WorkflowAttempts(pipelineID int64) ([]*model.WorkflowAttempt, error)
	// WorkflowFinish writes a workflow's end (state, finished, error) if it
	// still is pending or running.
	WorkflowFinish(*model.Workflow) (bool, error)
	// WorkflowStart writes a workflow's start (state, started) if it still
	// is pending.
	WorkflowStart(*model.Workflow) (bool, error)
	// WorkflowSkip writes a workflow that never ran ended (state, finished)
	// if it still is pending.
	WorkflowSkip(*model.Workflow) (bool, error)
	// WorkflowEndUnstarted writes the end of a workflow that never ran (state,
	// finished, error) if it still is pending.
	WorkflowEndUnstarted(*model.Workflow) (bool, error)
	// StepFinish writes a step's end (state, finished) if it still is in
	// one of the states from.
	StepFinish(step *model.Step, from ...model.StatusValue) (bool, error)
	// StepReport writes what an agent reports of a step (state, started,
	// finished, exit_code, error) if it still is in state from.
	StepReport(step *model.Step, from model.StatusValue) (bool, error)
	// PipelineStart writes a pipeline's start (status, started) if it still
	// is pending.
	PipelineStart(*model.Pipeline) (bool, error)
	// PipelineErrorsUpdate writes the errors of a pipeline if it still is pending or
	// running.
	PipelineErrorsUpdate(*model.Pipeline) (bool, error)
	// PipelineEndUnstarted writes the end of a pipeline that never ran (status,
	// started, finished, errors) if it still is created or pending.
	PipelineEndUnstarted(*model.Pipeline) (bool, error)
	// PipelineFinish writes a pipeline's end (status, finished, and the
	// workflows it took over if any) if it still is pending or running.
	PipelineFinish(*model.Pipeline) (bool, error)
	// RestartsTakingOver are the restarts of failed workflows, of the repo and
	// newer than the pipeline afterID, that may have taken over workflows not
	// ended: only their ids, numbers, statuses and reused workflows.
	RestartsTakingOver(repoID, afterID int64) ([]*model.Pipeline, error)
	// PipelineReusedUpdate writes the workflows a pipeline took over if it
	// still is pending or running, or was canceled; one stored as ended stays
	// so.
	PipelineReusedUpdate(*model.Pipeline) (bool, error)
	// PipelineCancel writes a pipeline's cancel (status, finished,
	// cancel_info) if it still is pending, running or blocked: of two
	// cancels, or a cancel and an end, one wins.
	PipelineCancel(*model.Pipeline) (bool, error)
	// PipelineApprove writes that a pipeline is approved (status, reviewer,
	// reviewed, errors) if it still is blocked, with its workflows in place of
	// those it had, unless nil: of an approval, a decline and a cancel at once, one
	// wins.
	PipelineApprove(*model.Pipeline, []*model.Workflow) (bool, error)
	// PipelineDecline writes that a pipeline is declined (status, reviewer,
	// reviewed), its workflows and their steps too, if it still is blocked.
	PipelineDecline(*model.Pipeline) (bool, error)
	// PipelineCanceledKilled writes a canceled pipeline killed (status) if
	// it still is canceled.
	PipelineCanceledKilled(*model.Pipeline) (bool, error)
	// WorkflowsLeftInCanceledPipelines lists, by ID, at most limit workflows
	// still pending or running in pipelines killed or canceled before
	// canceledBefore (unix seconds, their finished), their steps with them.
	WorkflowsLeftInCanceledPipelines(canceledBefore int64, limit int) ([]*model.Workflow, error)
	// PipelinesLeftUnended lists, by ID, at most limit pipelines still
	// pending or running whose workflows all ended before endedBefore (unix
	// seconds, their finished): their ends not written, as the store failed
	// when their last workflow ended.
	PipelinesLeftUnended(endedBefore int64, limit int) ([]*model.Pipeline, error)
	// PipelinesLeftUnstarted lists the IDs, in order, of the pipelines that did not
	// end and are not, or not whole, in the queue: still created, or pending
	// without a workflow, or with a workflow pending that has no task. Some are only
	// being created, or a workflow of them is just ending. One waiting for an
	// approval is none of them.
	PipelinesLeftUnstarted() ([]int64, error)
	// WorkflowsRunning lists, by ID, at most limit workflows running whose
	// ID is above afterID: a page, the next one after its last.
	WorkflowsRunning(afterID int64, limit int) ([]*model.Workflow, error)
	// PipelinesRunning lists, by ID, at most limit pipelines with a workflow running, also
	// if they were canceled, whose ID is above afterID: only their ID and status.
	PipelinesRunning(afterID int64, limit int) ([]*model.Pipeline, error)

	// BotToken
	// BotTokenCreate stores a new bot token unless its owner has maxActive
	// active ones at now (unix seconds), types.ErrBotTokenLimit then, or
	// their secret is not ownerHash, types.ErrUserSecretChanged then.
	// One that was renewed does not count, though it still lives.
	BotTokenCreate(token *model.BotToken, ownerHash string, maxActive int, now int64) error
	// BotTokenRenew stores token, as BotTokenCreate does, in place of the
	// one with oldID, which ends at oldEnds (unix seconds) unless it ends
	// before. It is refused with types.ErrBotTokenRenewed if the old one was
	// renewed or revoked, and with types.ErrBotTokenLimit too if maxActive
	// others that were renewed still live.
	BotTokenRenew(token *model.BotToken, oldID, oldEnds int64, ownerHash string, maxActive int, now int64) error
	BotTokenGet(int64) (*model.BotToken, error)
	// BotTokenFindByHash gets the bot token whose secret has the hash.
	BotTokenFindByHash(hash string) (*model.BotToken, error)
	// BotTokenList lists the bot tokens of a user, of all users when
	// ownerID is 0, newest first: at most limit, below beforeID if not 0.
	BotTokenList(ownerID, beforeID int64, limit int) ([]*model.BotToken, error)
	// BotTokenRevoke revokes a bot token at (unix seconds) unless it is
	// already, and reports whether it did.
	BotTokenRevoke(id, at int64) (bool, error)
	// BotTokenTouch records a use of a bot token at (unix seconds) unless
	// a later one is.
	BotTokenTouch(id, at int64) error
	BotTokenCallAppend(*model.BotTokenCall) error
	// BotTokenCallList lists the latest calls of a bot token, newest
	// first: at most limit, before the cursor if set.
	BotTokenCallList(tokenID int64, before model.BotTokenCallCursor, limit int) ([]*model.BotTokenCall, error)
	// BotTokenCallPurge deletes the calls made before (unix seconds), a
	// batch at a time.
	BotTokenCallPurge(before int64) (int64, error)

	// WebhookDelivery
	// WebhookDeliveryCreate stores a delivery unless the repo's delivery
	// with its GUID is stored already: false then. One stored that failed is
	// queued again with it instead: true.
	WebhookDeliveryCreate(*model.WebhookDelivery) (bool, error)
	// WebhookDeliveriesDue lists, by ID, at most limit deliveries due at now
	// (unix seconds): of each repo, the first not settled, if pending and its
	// turn came or processing and its claim expired. Without their header
	// and body.
	WebhookDeliveriesDue(now int64, limit int) ([]*model.WebhookDelivery, error)
	// WebhookDeliveryClaim claims the delivery, as WebhookDeliveriesDue
	// listed it, until (unix seconds), counting an attempt: false if it
	// changed since, taken by another.
	WebhookDeliveryClaim(d *model.WebhookDelivery, until, now int64) (bool, error)
	WebhookDeliveryGet(id int64) (*model.WebhookDelivery, error)
	// WebhookDeliveryUpdate writes the delivery's state, next try, error,
	// pipeline and update time while the claim of its attempt holds: false
	// if it was lost.
	WebhookDeliveryUpdate(*model.WebhookDelivery) (bool, error)
	// WebhookDeliveriesKnown tells which of guids the repo's deliveries
	// stored have.
	WebhookDeliveriesKnown(forgeID, repoID int64, guids []string) ([]string, error)
	// WebhookLastReceived tells when (unix seconds) the last delivery kept of each
	// repo was received, by repo id: none of a repo without one.
	WebhookLastReceived(repoIDs ...int64) (map[int64]int64, error)
	// WebhookDeliveriesPurge deletes at most limit deliveries settled before
	// (unix seconds), telling how many.
	WebhookDeliveriesPurge(before int64, limit int) (int64, error)

	JobStore

	OutputStore
	LogObjectStore

	PullStore

	// ForgeStatus
	ForgeStatusSet(*model.ForgeStatus) error
	// PipelinesOfCommit are the other pipelines of the commit and event of this one, the
	// newest ones, newest first: their line, how they ended, what they took over, and
	// their workflows, with the name of each only.
	PipelinesOfCommit(*model.Pipeline) ([]*model.Pipeline, error)
	ForgeStatusCandidates(since, before int64, limit int) ([]*model.ForgeStatusCandidate, error)

	// StepCause
	// StepCauseSave keeps the cause of a failed step, replacing the one it
	// had; nothing for a step that is gone, and no excerpt for one whose log
	// was deleted: that of the cause given is cleared then. It is found for an attempt of the step: false, and nothing
	// kept, if the step runs again since.
	StepCauseSave(ctx context.Context, attempt int, cause *model.StepCause) (saved bool, err error)
	// StepLogForget clears the lines kept from the log of a step that is
	// deleted, and has none kept later; the rest of its cause stays. It keeps
	// the LogExpired and LogKeptDays of the step with it. Nothing is written if
	// the step runs again since the attempt.
	StepLogForget(ctx context.Context, step *model.Step) error
	// StepLogDeleted is told before somebody deletes the log of a step, of its current
	// attempt: it keeps who and when, clears what StepLogForget does, and writes the entry
	// into the journal of the repo, all or nothing. Nothing is written of a log that was
	// deleted before. ErrStepRuns of a step that did not end.
	StepLogDeleted(ctx context.Context, step *model.Step, repoID int64, by model.ChangedBy, entry *model.SettingsEntry) error
	// StepGroupsSave keeps the groups of the log of an attempt of a step, in place of
	// those it had; nothing for a step that is gone, or whose log was deleted. It gives
	// false, and keeps nothing, if the step runs again since.
	StepGroupsSave(ctx context.Context, attempt int, groups *model.StepGroups) (saved bool, err error)
	// StepGroupsFind gives the groups of the log of a step, nil if none are kept.
	StepGroupsFind(ctx context.Context, stepID int64) (*model.StepGroups, error)
	// StepCausesFind gives the causes of the failed steps of the pipelines,
	// by step id, in one query.
	StepCausesFind(pipelineIDs ...int64) (map[int64]*model.StepCause, error)
	// StepCausesOf gives the causes of the steps, by step id, with their
	// excerpts or without.
	StepCausesOf(stepIDs []int64, excerpts bool) (map[int64]*model.StepCause, error)

	TestsStore

	StatsStore
	FlakesStore

	// Org
	OrgCreate(*model.Org) error
	OrgGet(int64) (*model.Org, error)
	OrgFindByName(string, int64) (*model.Org, error)
	// OrgNames gives the organizations with the ids, by id, with their names and forges
	// only; those deleted are left out.
	OrgNames(ids ...int64) (map[int64]*model.Org, error)
	// OrgOfOwner is the organization of the owner with the ID on the forge, whatever its
	// name: that with the ID, else that of the user with it, if it has no ID and no other
	// user, which is given the ID.
	OrgOfOwner(forgeID int64, owner model.ForgeRemoteID) (*model.Org, error)
	// OrgSetRemoteID writes the ID the organization has on its forge. One that has
	// another keeps it: ErrRecordNotExist. ErrInsertDuplicateDetected when another
	// organization has the ID.
	OrgSetRemoteID(id int64, remoteID model.ForgeRemoteID) error
	// OrgIsEmpty tells whether nothing here is of the organization: no repo, agent,
	// secret or registry, no user with another ID on the forge than that, and no settings.
	OrgIsEmpty(id int64, user model.ForgeRemoteID) (bool, error)
	OrgLookup(string) (*model.Org, error)
	// OrgUpdate writes the columns of the organization, by default all but the settings
	// and the ID on the forge. ErrOrgNameTaken when another one has the name.
	OrgUpdate(org *model.Org, cols ...string) error
	// OrgOfUser is the organization of the user: that of OrgOfOwner, which takes their
	// login; else that with their login, if nothing is of it; else one that
	// is made. ErrOrgNameTaken when another one has the login. A user who is stored has it
	// and the login from then on; ErrInsertDuplicateDetected, and nothing is changed, when
	// another user has the login.
	OrgOfUser(*model.User) (*model.Org, error)
	// OrgDelete deletes the organization with its repos, secrets, registries and agents.
	// The repos are those of the IDs, which the caller holds: ErrOrgReposChanged when it has
	// another one, and that one stays, as does the organization.
	OrgDelete(orgID int64, repoIDs []int64) error
	// RepoCountsByOrg counts the repos of each organization, by its ID.
	RepoCountsByOrg() (map[int64]model.RepoCounts, error)
	// OrgContents counts what is of the organization.
	OrgContents(orgID int64) (*model.OrgContents, error)
	OrgList(*model.ListOptionsWithAll) ([]*model.Org, error)
	// OrgListOf lists by name the organization of the user itself, and those,
	// not of other users, of the repos the user may pull by a stored permission.
	// They are told without their settings.
	OrgListOf(user *model.User) ([]*model.Org, error)

	// Org repos
	OrgRepoList(*model.Org, *model.ListOptionsWithAll) ([]*model.Repo, error)

	// Store operations
	Ping() error
	Close() error
	Migrate(context.Context, bool) error
}

// JobStore keeps the background jobs: work the server must not lose. Times
// are unix milliseconds. A job's Attempts is the fencing token of its run:
// a write of a run whose lease was lost, another attempt taking the job,
// changes nothing and tells false.
type JobStore interface {
	// JobEnqueue stores a job unless one of its kind and key is stored
	// already: false then. One that failed is queued again with it instead.
	JobEnqueue(*model.Job) (bool, error)
	// JobsClaim takes at most limit jobs of kinds due at now, the earliest
	// first, leasing them until and counting an attempt of each, and a
	// failure of each whose lease expired, in the same write, so that a
	// run that ends its server each time is still counted; rows
	// another server is taking are skipped, not waited for.
	JobsClaim(kinds []string, now, until int64, limit int, expiredFirst bool) ([]*model.Job, error)
	// JobRenew leases the job its attempt runs until then, unless ctx is done
	// before the store took it.
	JobRenew(ctx context.Context, job *model.Job, until int64) (bool, error)
	// JobDone deletes the job its attempt ran.
	JobDone(*model.Job) (bool, error)
	// JobRetry puts the job back to wait until runAt, with its failures
	// and why it failed.
	JobRetry(job *model.Job, runAt, now int64, failures int, reason string) (bool, error)
	// JobFail gives the job up, with its failures and why.
	JobFail(job *model.Job, now int64, failures int, reason string) (bool, error)
	// JobsPurge deletes at most limit jobs failed before, telling how many.
	JobsPurge(before int64, limit int) (int64, error)
	// JobsOfKind gives the jobs of the kind not given up, without their
	// payloads.
	JobsOfKind(kind string) ([]*model.Job, error)
	// JobsCount tells how many jobs of each state are stored.
	JobsCount() (map[model.JobState]int64, error)
}

// PullStore keeps the pull requests of the repos as their forges told them,
// and how far they follow. Times are unix seconds.
type PullStore interface {
	// PullFind finds the pull request of the repo with the number.
	PullFind(repoID, number int64) (*model.Pull, error)
	// PullHeads are the pull requests with the numbers, by repo, of which it tells the
	// head and when the forge changed them. One not found is left out.
	PullHeads(numbers map[int64][]int64) (map[model.InRepo]*model.Pull, error)
	// PullsOpen gives the open pull requests of the repo, by number.
	// PullsOpen, PullsKept and PullsEndedUnread leave out their History.
	PullsOpen(repoID int64) ([]*model.Pull, error)
	// PullApply has change change the pull request of the repo with the
	// number and writes it, with the CI of its head as the pipelines are then:
	// when change tells it did, or, of one stored, its CI is another than it
	// has. One not stored yet has Rev 0, and is stored only if change tells it
	// did. It is all one transaction, the writes of a repo one after another:
	// change is given the row as the write before left it, may be called again,
	// and must not use the store. Of a read, unless 0, as PullSyncBegin numbered
	// it, it is types.ErrPullReadOver once a later one of the repo began. It
	// gives the row as it was and as it is; nil when nothing was written, as
	// for a repo that is gone or is of another repo of the forge now.
	//
	// Then settle, unless nil, is called on the whole row, its CI too, and
	// with who is to repair the default branch for it to pass, as PullMainJudge
	// last had it, whether its head fails while it runs, and the settings of
	// its repo as they are then, for what follows from it, also when nothing
	// else changed: it tells whether it changed the row, and is held to the same.
	PullApply(repo *model.Repo, number, read int64, change func(*model.Pull) bool, settle func(*model.Pull, model.PullAround) bool) (was, is *model.Pull, err error)
	// PullApplyReview is PullApply of a read of the review of a pull request,
	// which stores its threads too: those change gives in place of those kept,
	// which stay when it gives nil.
	PullApplyReview(repo *model.Repo, number int64, change func(*model.Pull) ([]*model.PullThread, bool), settle func(*model.Pull, model.PullAround) bool) (was, is *model.Pull, err error)
	// PullThreads gives the threads kept of the pull requests of the repo with
	// the numbers, by pull request in the order the forge told them.
	PullThreads(repoID int64, numbers ...int64) ([]*model.PullThread, error)
	// PullSettings are the settings the pull requests of the repo are judged
	// by. It waits for the writes of them under way: what is written after it is
	// judged by these, or by later ones.
	PullSettings(repo *model.Repo) (model.SettingsInForce, error)
	// PullsBasePushed takes a push to the branch at (unix seconds): of the open
	// pull requests of the repo into it, whether they merge is unknown since,
	// what was known of it held: what they wait for stays. It counts them.
	PullsBasePushed(repo *model.Repo, branch string, at int64) (int64, error)
	// PullsFlipping gives the open pull requests that wait for something else
	// at now though nothing changed (FlipAt), of the active repos, the longest
	// due first, limit at most: their repos, numbers and nothing else.
	PullsFlipping(now int64, limit int) ([]*model.Pull, error)
	// PullOrphans counts the open pull requests of the active repos that
	// nobody will move, by why.
	PullOrphans() (map[model.PullOrphan]int64, error)
	// PullMainJudge tells how the default branch and the enabled crons of the
	// repo are broken by their last runs, and keeps that, for the writes of its
	// pull requests too. It gives that of the branch, nil when it is not red.
	PullMainJudge(repo *model.Repo) (*model.MainBreak, error)
	// PullMainJudgeOf is PullMainJudge of the default branch alone, or of the one
	// cron, whatever the pipeline is a run of; of another it does nothing.
	PullMainJudgeOf(repo *model.Repo, run *model.Pipeline) error
	// PipelineOrigins are the numbers of the pipelines that the restarts among
	// the runs of the repo are of at first, by the ids of the restarts.
	PipelineOrigins(repoID int64, runs []*model.Pipeline) (map[int64]int64, error)
	// MainBreaks are those kept, the branch first, then the crons by name.
	MainBreaks(repoID int64) ([]*model.MainBreak, error)
	// PullFailedSteps are the steps the pipelines failed, but for those whose
	// failure is ignored.
	PullFailedSteps(pipelineIDs ...int64) (model.FailedSteps, error)
	// PullFailed are the PullFailedSteps and, as a step without a name, each workflow
	// that failed though no step of it did, as one that lost its agents.
	PullFailed(pipelineIDs ...int64) (model.FailedSteps, error)
	// PullsFailing are those of the pipelines, which run, that will end red by what
	// failed of them already: not by what is ignored, cancels them or runs again.
	PullsFailing(pipelineIDs ...int64) (map[int64]bool, error)
	// PullDelete deletes the row, unless its forge told of it anew since it was
	// read: false then. Its CI may have changed. The read is as of PullApply.
	PullDelete(repo *model.Repo, pull *model.Pull, read int64) (bool, error)
	// PullSyncBegin counts a read of the pull requests of the repo that
	// begins, and tells how they stand: no earlier one writes anything
	// from then on. types.ErrRecordNotExist when the repo is gone or of
	// another repo of the forge now.
	PullSyncBegin(*model.Repo) (*model.PullSync, error)
	// PullSyncGet tells how far the pull requests of the repo follow.
	PullSyncGet(repoID int64) (*model.PullSync, error)
	// PullSyncs tells that of repos at once: none of a repo never read.
	PullSyncs(repoIDs []int64) ([]*model.PullSync, error)
	// PullPeople gives who took part in the pull requests of the repos since
	// then (unix seconds), by login, one of each repo they did.
	PullPeople(repoIDs []int64, since int64) ([]*model.PullPerson, error)
	// PullReviewSyncs tells how the reads of the reviews of repos stand: none of a
	// repo whose reviews were never asked for.
	PullReviewSyncs(repoIDs []int64) ([]*model.PullReviewSync, error)
	// PullSyncSave stores how a read of the pull requests of the repo went,
	// and tells whether they were asked to be read again meanwhile. Nothing is
	// stored of a repo that is gone or of another repo of the forge now, nor
	// over a later read: types.ErrPullReadOver once one began.
	PullSyncSave(*model.Repo, *model.PullSync) (again bool, err error)
	// PullSyncAsk makes the pull requests of the repo due to be read at the
	// time of the ask, or, after a read that failed, once retry seconds passed
	// since; it tells whether they are due. The one with the number, unless 0,
	// is to be asked for by itself: kept in PullAsks until PullAsksDone, as
	// the webhook told that is the latest by the forge's clock.
	PullSyncAsk(ask *model.PullAsk, retry int64) (due bool, err error)
	// PullAsks gives the pull requests of the repo to be asked for by
	// themselves, the longest waiting first.
	PullAsks(repoID int64) ([]*model.PullAsk, error)
	// PullAsksDone forgets those as they were read, not one asked for again
	// since.
	PullAsksDone([]*model.PullAsk) error
	// PullSyncsDue lists at most limit active repos whose pull requests are
	// due to be read at now, the longest due first: none of except, nor of an
	// owner whose token the forge limits then, unless it was never tried.
	PullSyncsDue(now int64, except []int64, limit int) ([]int64, error)
	// PullSyncCalls sums the calls the last read took of each active repo of
	// the user but one, one for a repo never read.
	PullSyncCalls(userID, exceptRepoID int64) (int64, error)
	// PullSyncsBehind counts the active repos whose open pull requests were
	// not read whole since.
	PullSyncsBehind(since int64) (int64, error)
	// PullLimit tells until when the forge is not asked with the token of the
	// user, and why.
	PullLimit(userID int64) (*model.PullLimit, error)
	// PullLimitSave keeps that the forge takes no calls with it until then,
	// unless it is known not to for longer.
	PullLimitSave(userID, until int64) error
	// PullDownSave keeps that the forge did not answer since down, and is not
	// asked until then; not over a limit that holds at now.
	PullDownSave(userID, now, until, down int64) error
	// PullDownProbe lets one read ask a forge that did not answer, the others
	// waiting until then: false when another was let meanwhile.
	PullDownProbe(limit *model.PullLimit, until int64) (bool, error)
	// PullDownClear keeps that it answers again.
	PullDownClear(userID int64) error
	// PullReviewSync tells how the reads of the reviews of the repo stand:
	// nothing is due when nothing is kept.
	PullReviewSync(repoID int64) (*model.PullReviewSync, error)
	// PullReviewAsk has the reviews of the repo read at due (unix seconds) at
	// the latest, or, after a read that failed, when they are to be then.
	PullReviewAsk(repoID, due int64) error
	// PullReviewReread is PullReviewAsk of all that were read before at (unix
	// seconds), once for each at: nothing when it was asked for already, or
	// their reviews are not read.
	PullReviewReread(repoID, at, due int64) (bool, error)
	// PullsEndedUnread gives the pull requests of the repo that are not open
	// whose review changed since it was read, as they were told to after since
	// (unix seconds).
	PullsEndedUnread(repoID, since int64) ([]*model.Pull, error)
	// PullReviewSyncSave stores how a read of the reviews of the repo went.
	// Asked for since sync was read, they are due at once, but for a read that
	// failed.
	PullReviewSyncSave(repo *model.Repo, sync *model.PullReviewSync, now int64) error
	// PullReviewsDue lists at most limit active repos whose reviews are due to
	// be read at now (unix seconds), the longest due first: none of except.
	PullReviewsDue(now int64, except []int64, limit int) ([]int64, error)
	// PullsKept gives the pull requests kept of those of the repo with the
	// numbers.
	PullsKept(repoID int64, numbers ...int64) ([]*model.Pull, error)
	// PullsHistoryUnread gives at most limit pull requests whose History is to be
	// read at now (unix seconds), their Number and ReviewFailedAt and nothing
	// else: those the forge did not fail to tell of before the others, the last
	// ended first.
	PullsHistoryUnread(of *model.PullHistoryQuery, now int64, limit int) ([]*model.Pull, error)
	// PullHistoryNext tells whether any of those are left, whenever they are to
	// be read, and when the first is.
	PullHistoryNext(of *model.PullHistoryQuery) (at int64, left bool, err error)
	// PullHistoryProbe gives the number of the pull request of the repo whose
	// review the forge last told, else of any of those, but not of except: one to
	// ask for to know whether the forge tells of any. 0 for none.
	PullHistoryProbe(of *model.PullHistoryQuery, except int64) (int64, error)
	// PullsReopened tells whether any pull request of the repo that ended is
	// open again since then (unix seconds), or was seen as open for the first time
	// since, made before.
	PullsReopened(repoID, since int64) (bool, error)
	// PullHistorySync tells how far the pull requests of the repo that ended are
	// known: not at all when nothing is kept.
	PullHistorySync(repoID int64) (*model.PullHistorySync, error)
	// PullHistorySyncs tells that of repos at once: none of a repo of which
	// nothing is kept.
	PullHistorySyncs(repoIDs []int64) ([]*model.PullHistorySync, error)
	// PullHistorySyncSave stores that. Nothing is stored of a repo that is gone
	// or of another repo of the forge now.
	PullHistorySyncSave(repo *model.Repo, sync *model.PullHistorySync) error
	// PullHistoriesDue lists at most limit active repos whose pull requests that
	// ended are to be read at now (unix seconds), the longest due first: one of
	// each user that may be read, none of the users of the repos of except.
	PullHistoriesDue(now int64, except []int64, limit int) ([]int64, error)
	// PullHistoriesBehind counts the active repos whose pull requests that ended
	// are not all known, or last were at late (unix seconds) or before, and tells
	// since when the read of those of a repo that is the longest due at now (unix seconds) is, 0 when none is.
	PullHistoriesBehind(now, late int64) (n, since int64, err error)
	// PullHistoryTurn takes the turn to read the pull requests that ended of a
	// repo of the user, until then at the latest: false while another has it, or
	// the user's pause lasts.
	PullHistoryTurn(userID, now, until int64) (bool, error)
	// PullReviewsWait tells whether the reviews of any of the repos are due at
	// now (unix seconds), as they are until a read of them ended, and the repo is
	// of the user.
	PullReviewsWait(userID int64, repoIDs []int64, now int64) (bool, error)
	// PullHistoryTurnOver gives the turn back: the next is at until, down since
	// when the forge does not answer them, 0 when it does.
	PullHistoryTurnOver(userID, until, down int64) error
	// PullReviewLimited keeps that the forge takes no calls that tell of reviews
	// with the token of the user until then, unless it is known not to for longer.
	PullReviewLimited(userID, until int64) error
	// PullReviewBudget keeps what the forge told of the limit of those calls as it
	// answered one: they are not limited, unless it was told since until was read.
	// Before one reset the fewest left count, whichever answer comes last.
	PullReviewBudget(userID, until int64, budget model.PullBudget) error
	// PullListBudget keeps what the forge told of the limit of its other calls.
	PullListBudget(userID int64, budget model.PullBudget) error
}

// TestsStore keeps the tests read of the steps' logs.
type TestsStore interface {
	// StepTestsSave keeps the tests read of a step, one of each framework,
	// replacing those it had: none of them, tests empty, when it ran none;
	// nothing for a step that is gone. Those of one whose log was deleted stay as they
	// are. They are read of an attempt of the step:
	// false, and nothing changed, if the step runs again since.
	StepTestsSave(ctx context.Context, stepID int64, attempt int, tests []*model.StepTests, results []*model.TestResult) (saved bool, err error)
	// StepTestsOfStep gives the tests read of the step, without their
	// durations.
	StepTestsOfStep(stepID int64) ([]*model.StepTests, error)
	// StepTestsOfPipeline gives the tests read of the steps of the pipeline,
	// without their durations.
	StepTestsOfPipeline(pipelineID int64) ([]*model.StepTests, error)
	// TestResultsFind gives at most limit results of the steps, of the
	// statuses if any is given, in the order of the steps and their logs;
	// those that repeat others, see TestResult.Repeats, only if asked for.
	TestResultsFind(stepIDs []int64, statuses []model.TestStatus, repeats bool, limit int) ([]*model.TestResult, error)
	// TestHistory gives the runs of the test in the steps of the repo named
	// as the step and its workflow, of the framework, up to the step, the
	// newest first: at most limit.
	TestHistory(key model.TestHistoryKey, limit int) ([]*model.TestRun, error)
}

// FlakesStore keeps how the steps of the workflows that ended did, and which of
// those that failed were flakes: failed on code they passed on too. Its days
// are the UTC days the pipelines were created, from, up to but not to; manual
// takes the pipelines started by hand too.
type FlakesStore interface {
	// FlakesAdd keeps a run of a workflow that ended, and judges anew the runs
	// on its code. False, and nothing written, if it is kept already or its
	// repo is gone.
	FlakesAdd(ctx context.Context, run *model.FlakeRun) (bool, error)
	// FlakesUnkept lists at most limit pipelines created since (unix seconds)
	// with an id below beforeID, the newest first, that ended whole before
	// endedBefore and of which a workflow is not kept.
	FlakesUnkept(ctx context.Context, since, beforeID, endedBefore int64, limit int) ([]*model.Pipeline, error)
	// FlakesMissed lists as FlakesUnkept does those that ended whole from
	// endedFrom, up to but not at endedBefore, the last to end first; of those
	// that ended at endedBefore, the ones with an id below beforeID too.
	FlakesMissed(ctx context.Context, endedFrom, endedBefore, beforeID int64, limit int) ([]*model.Pipeline, error)
	// FlakesLeft counts anew, for FlakesUncounted, the pipelines created since
	// that FlakesUnkept would list; it gives how many of them ended before
	// givenUp.
	FlakesLeft(ctx context.Context, since, endedBefore, givenUp int64) (int64, error)
	// FlakesUncounted are the pipelines of the repos FlakesLeft counted.
	FlakesUncounted(repoIDs []int64, from, to int64) (int64, error)
	// FlakeStepGet is the run of a step of a pipeline.
	FlakeStepGet(stepID int64) (*model.FlakeStep, error)
	// FlakeSeriesFind is the step of a repo with the hash of its names.
	FlakeSeriesFind(repoID int64, keyHash string) (*model.FlakeSeries, error)
	// Flakes are the flakes of the repos: only what sums them.
	Flakes(repoIDs []int64, from, to int64, manual bool) ([]*model.FlakeFailure, error)
	// FlakesOther count the other failures of the steps of the repos.
	FlakesOther(repoIDs []int64, from, to int64, manual bool) ([]*model.FlakeOther, error)
	// FlakeSeriesOf are the steps with the ids, by id.
	FlakeSeriesOf(ids ...int64) (map[int64]*model.FlakeSeries, error)
	// FlakeDays are the days of the steps.
	FlakeDays(seriesIDs []int64, from, to int64, manual bool) ([]*model.FlakeDay, error)
	// FlakeRepoDays are the days of the repos, of the workflow named or, "",
	// of all.
	FlakeRepoDays(repoIDs []int64, workflow string, from, to int64, manual bool) ([]*model.FlakeRepoDay, error)
	// FlakeCodes counts the codes built in the repos since the day from, by
	// the workflow named or any, and those of them a workflow ran more than
	// once on.
	FlakeCodes(repoIDs []int64, workflow string, from int64, manual bool) (built, rerun int64, err error)
	// FlakeFailures are the failures the query asks for, the last first.
	FlakeFailures(q model.FlakeFailuresQuery) ([]*model.FlakeFailure, error)
	// FlakeFailuresOf are the failures of the steps with the ids, the last
	// first.
	FlakeFailuresOf(stepIDs ...int64) ([]*model.FlakeFailure, error)
	// FlakeRunsOf tells which of the runs of its step on its code each failure
	// was, by step id: none if that is not known.
	FlakeRunsOf(failures []*model.FlakeFailure) (map[int64]model.FlakeRunAt, error)
	// FlakeStepsLast are the last runs of the step, at most limit, the last
	// first.
	FlakeStepsLast(seriesID int64, manual bool, limit int) ([]*model.FlakeStepRun, error)
}

// StatsStore keeps the statistics: what the pipelines that ended took, summed
// by UTC days (unix seconds of their first second).
type StatsStore interface {
	// StatsAdd counts a pipeline that ended whole, its row and what it adds
	// to the days in one transaction: false if it was counted already or its
	// repo is gone.
	StatsAdd(ctx context.Context, p *model.StatsPipeline, days []*model.StatsDay) (bool, error)
	// StatsUncounted lists at most limit pipelines created since (unix
	// seconds) with an id below beforeID, the newest first, that ended whole
	// before endedBefore and are not counted: their ids and times created.
	StatsUncounted(ctx context.Context, since, beforeID, endedBefore int64, limit int) ([]*model.Pipeline, error)
	// StatsMissed lists as StatsUncounted does those that ended whole from
	// endedFrom, up to but not at endedBefore, the last to end first; of those
	// that ended at endedBefore, the ones with an id below beforeID too.
	StatsMissed(ctx context.Context, endedFrom, endedBefore, beforeID int64, limit int) ([]*model.Pipeline, error)
	// StatsLeft counts the pipelines created since that StatsUncounted would
	// list.
	StatsLeft(ctx context.Context, since, endedBefore int64) (int64, error)
	// StatsPulls are the pull requests of the repos whose pipelines of the
	// days from, up to but not to, took most, that first: at most limit.
	StatsPulls(repoIDs []int64, from, to int64, limit int) ([]*model.StatsPull, error)
	// StatsTrunk are the pushes to the default branches of the repos, of the
	// days from, up to but not to, that had their outcome, the oldest first:
	// without their titles and authors.
	StatsTrunk(repoIDs []int64, from, to int64) ([]*model.StatsPipeline, error)
	// StatsSlowest are the pipelines of each repo of the days from, up to but
	// not to, whose verdict took longest, the oldest first of those that took
	// as long: only their repo, number and verdict.
	StatsSlowest(repoIDs []int64, from, to int64) ([]*model.StatsPipeline, error)
	// StatsDays are the rows of the scope of the repos of the days from, up
	// to but not to.
	StatsDays(repoIDs []int64, scope string, from, to int64) ([]*model.StatsDay, error)
}

// LogObjectStore keeps which logs are objects of the store of blobs. A log is
// that of an attempt of a step. As the rows of a pipeline are deleted, also with
// its repo, those of its objects are marked dead.
type LogObjectStore interface {
	// LogObjectCreate keeps an object that is to be written, as pending. It
	// gives types.ErrRecordNotExist if there is no such step, types.ErrLogDeleted
	// if its log was deleted.
	LogObjectCreate(ctx context.Context, object *model.LogObject) error
	// LogObjectSeal tells that a pending object is written: the log is read
	// from it from now on, and the one it was read from before is dead. It gives
	// false, and the object is dead, if the log was deleted meanwhile, or the one
	// before has as late lines, or as many. It does too if the one before is
	// another than from, 0 for none, the ID of the one there was when the log began
	// to be read: what that one has may not be what was read.
	LogObjectSeal(ctx context.Context, object *model.LogObject, from int64) (bool, error)
	// LogObjectFind gives the sealed object of a log, nil if it has none; its
	// Catalog only if asked for.
	LogObjectFind(ctx context.Context, stepID int64, attempt int, catalog bool) (*model.LogObject, error)
	// LogObjectLeave keeps an object of a log that is not sealed, but stays in the
	// log store, unless the log has one already, or was deleted.
	LogObjectLeave(ctx context.Context, object *model.LogObject) error
	// LogObjectsDelete marks those of a log dead, also those pending.
	LogObjectsDelete(ctx context.Context, stepID int64, attempt int) error
	// LogObjectDrop marks dead one that is pending: it was not written.
	LogObjectDrop(ctx context.Context, id int64) error
	// LogObjectsPending gives at most limit that are pending since before then, in
	// unix seconds, with an ID after that, by ID.
	LogObjectsPending(ctx context.Context, before, after int64, limit int) ([]*model.LogObject, error)
	// LogObjectsOld gives at most limit that are sealed or left and whose step ended
	// before then, in unix seconds, with an ID after that, by ID.
	LogObjectsOld(ctx context.Context, before, after int64, limit int) ([]*model.LogObject, error)
	// LogObjectsDead gives at most limit dead ones with an ID after that, by ID:
	// what it takes to delete the objects.
	LogObjectsDead(ctx context.Context, after int64, limit int) ([]*model.LogObject, error)
	// LogObjectForget deletes the row of a dead one.
	LogObjectForget(ctx context.Context, id int64) error
	// LogSteps gives at most limit steps, by ID, with an ID after that, and only
	// what it takes to tell whether their logs are to be sealed.
	LogSteps(ctx context.Context, after int64, limit int) ([]*model.LogStep, error)
	// StepsLogDeleted gives at most limit steps whose log somebody deleted since then, in
	// unix seconds, by ID, with an ID after that: also those that run again since, see
	// LogDeletedThrough.
	StepsLogDeleted(ctx context.Context, since, after int64, limit int) ([]*model.Step, error)
}

// OutputStore keeps the outputs of steps, the sets of their files and the
// blobs those are in. Times are unix seconds.
type OutputStore interface {
	// OutputsDeclare keeps the outputs steps declare, all of them or none. Of
	// those it has, one that failed as model.OutputAgentTooOld is pending again
	// if it is declared so, and one pending is failed if it is declared failed.
	// Those of an attempt that is not the step's current one are left out.
	OutputsDeclare(outputs []*model.StepOutput) error
	// OutputsOfStep are the outputs of all attempts of the step, OutputsOfPipeline
	// those of its steps: by step and attempt, in the order they were declared.
	OutputsOfStep(stepID int64) ([]*model.StepOutput, error)
	OutputsOfPipeline(pipelineID int64) ([]*model.StepOutput, error)
	// OutputsOfSteps are those of the steps, by step as given, then as OutputsOfStep.
	OutputsOfSteps(stepIDs []int64) ([]*model.StepOutput, error)
	// OutputsOfWorkflows count the files of the workflows that are kept at now, those of
	// the steps they took over from other runs too; a workflow without any is left out.
	OutputsOfWorkflows(workflowIDs []int64, now int64) ([]*model.WorkflowFiles, error)
	OutputGet(id int64) (*model.StepOutput, error)
	// InputsOfStep are the inputs of the step, in its order, InputsOfPipeline
	// those of its steps: from when the agent of one asked for them.
	InputsOfStep(stepID int64) ([]*model.StepInput, error)
	InputsOfPipeline(pipelineID int64) ([]*model.StepInput, error)
	// InputsKeep keeps those of the inputs of the attempt of the step that it
	// does not have, by their positions, or has as waiting, and gives all it has
	// then:
	// types.ErrStepAttemptOver if the step is at another attempt,
	// types.ErrRecordNotExist without one.
	InputsKeep(ctx context.Context, stepID int64, attempt int, inputs []*model.StepInput) ([]*model.StepInput, error)
	// InputsSettle tells what became of pending inputs of the attempt of the
	// step; one told of already is left as it is. Its errors are those of
	// InputsKeep, types.ErrRecordNotExist also for an input it does not have.
	InputsSettle(ctx context.Context, stepID int64, attempt int, results []*model.InputResult, now int64) error
	// OutputsPublish tells what became of outputs of the attempt of the step,
	// all of them or none; the blobs of their files, written before, are ready
	// from then on. It gives the SHA-256 of the files none of the blobs in scope
	// has: then nothing is kept. An output already told so is left as it is. It
	// gives types.ErrRecordNotExist for a step or an output there is none of,
	// types.ErrOutputSettled for one told otherwise, types.ErrStepAttemptOver if
	// the step is at another attempt.
	OutputsPublish(ctx context.Context, scope model.BlobScope, stepID int64, attempt int, results []*model.OutputResult, now int64) (missing []string, err error)
	// OutputsPending are at most limit outputs not told of, with ids above
	// afterID, by id. One whose step is gone has no StepState.
	OutputsPending(afterID int64, limit int) ([]*model.PendingOutput, error)
	// OutputsFail has outputs not told of failed for the reason.
	OutputsFail(ids []int64, reason string, now int64) error
	// OutputsForget deletes outputs not told of.
	OutputsForget(ids []int64) error
	// FileSetFiles are at most limit files of the set with ids above afterID,
	// by id, which is by path; FileSetFile is the one at the path.
	FileSetFiles(setID, afterID int64, limit int) ([]*model.StoredFile, error)
	FileSetFile(setID int64, path string) (*model.StoredFile, error)
	// FileSetsExpire deletes at most limit files of a set that expired by now,
	// or the set once it has none, and marks the blobs dead no other file is
	// in. It tells whether there was a set.
	FileSetsExpire(ctx context.Context, now int64, limit int) (bool, error)

	// BlobsFind are the blobs in scope with one of the SHA-256: those ready
	// first, then those stored, then those pending; the latter two of those
	// created since.
	BlobsFind(scope model.BlobScope, sums []string, since int64) ([]*model.Blob, error)
	BlobGet(id int64) (*model.Blob, error)
	// BlobsCreate gives a run of a step, all blobs have the same, more to write:
	// types.ErrBlobLimit, and none, if that is more than the limit, and
	// types.ErrStepAttemptOver if the step is at another attempt.
	BlobsCreate(blobs []*model.Blob, limit model.BlobLimit) error
	// BlobsStored tells that pending blobs are in the store of blobs. It gives
	// those that were pending until then.
	BlobsStored(ids []int64) ([]int64, error)
	// BlobsAbandon marks at most limit blobs dead that nothing came to refer to:
	// those created before then, and those pending whose workflow ended before
	// endedBefore, or is gone, or whose step is at a later attempt. It tells how
	// many.
	BlobsAbandon(before, endedBefore int64, limit int) (int64, error)
	// BlobsDead are at most limit dead blobs of a store of blobs, BlobDeleted tells that the object
	// of one was deleted. BlobsDeleted are at most limit of these created before
	// then, BlobForget deletes the row of one.
	BlobsDead(storeID string, limit int) ([]*model.Blob, error)
	BlobDeleted(id int64) error
	BlobsDeleted(storeID string, before int64, limit int) ([]*model.Blob, error)
	BlobForget(id int64) error
	// BlobsSize is what the blobs of the store take, those deleted not, and how
	// much of it is pending.
	BlobsSize(ctx context.Context, storeID string) (total, pending int64, err error)
}
