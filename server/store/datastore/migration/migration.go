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

package migration

import (
	"context"
	"fmt"
	"reflect"
	"slices"

	"src.techknowlogick.com/xormigrate"
	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// APPEND NEW MIGRATIONS
// They are executed in order and if one fails Xormigrate will try to rollback that specific one and quits.
var migrationTasks = []*xormigrate.Migration{
	&legacyToXormigrate,
	&addOrgID,
	&alterTableTasksUpdateColumnTaskDataType,
	&alterTableConfigUpdateColumnConfigDataType,
	&removePluginOnlyOptionFromSecretsTable,
	&convertToNewPipelineErrorFormat,
	&renameLinkToURL,
	&cleanRegistryPipeline,
	&setForgeID,
	&unifyColumnsTables,
	&alterTableRegistriesFixRequiredFields,
	&cronWithoutSec,
	&renameStartEndTime,
	&fixV31Registries,
	&removeOldMigrationsOfV1,
	&addOrgAgents,
	&addCustomLabelsToAgent,
	&splitTrusted,
	&correctPotentialCorruptOrgsUsersRelation,
	&gatedToRequireApproval,
	&removeRepoNetrcOnlyTrusted,
	&renameTokenFields,
	&setNewDefaultsForRequireApproval,
	&removeRepoScm,
	&unsanitizeOrgAndUserNames,
	&replaceZeroForgeIDsInOrgs,
	&fixForgeColumns,
	&addCronField,
	&updatePipelineStructureTagsReleases,
	&replaceZeroForgeIDsInUsers,
	&deduplicateLogEntries,
	&addForgeStatuses,
	&dropMainBreaks,
}

var allBeans = []any{
	new(model.Agent),
	new(model.Pipeline),
	new(model.PipelineConfig),
	new(model.Config),
	new(model.LogEntry),
	new(model.Perm),
	new(model.Step),
	new(model.Registry),
	new(model.Repo),
	new(model.Secret),
	new(model.Task),
	new(model.User),
	new(model.ServerConfig),
	new(model.Cron),
	new(model.Redirection),
	new(model.Forge),
	new(model.Workflow),
	new(model.Org),
	new(model.ForgeStatus),
	new(model.BotToken),
	new(model.BotTokenCall),
	new(model.WebhookDelivery),
	new(model.StepCause),
	new(model.StepGroups),
	new(model.Job),
	new(model.Pull),
	new(model.PullSync),
	new(model.PullAsk),
	new(model.PullLimit),
	new(model.PullThread),
	new(model.PullReviewSync),
	new(model.MainBreak),
	new(model.PullPerson),
	new(model.PullHistorySync),
	new(model.StepTests),
	new(model.TestResult),
	new(model.StatsPipeline),
	new(model.StatsDay),
	new(model.FlakeWorkflow),
	new(model.FlakeSeries),
	new(model.FlakeStep),
	new(model.FlakeFailure),
	new(model.FlakeLeft),
	new(model.FlakeDay),
	new(model.FlakeRepoDay),
	new(model.FlakeCode),
	new(model.Blob),
	new(model.FileSet),
	new(model.FileEntry),
	new(model.StepOutput),
	new(model.StepInput),
	new(model.WorkflowAttempt),
	new(model.LogEntryRetried),
	new(model.LogObject),
	new(model.UnrunPush),
	new(model.RequestKey),
	new(model.PipelineNumber),
	new(model.SettingsEntry),
	new(model.SecretAsks),
}

// Beans are the tables there are.
func Beans() []any { return slices.Clone(allBeans) }

// TODO: make xormigrate context aware
func Migrate(_ context.Context, e *xorm.Engine, allowLong bool) error {
	e.SetDisableGlobalCache(true)

	m := xormigrate.New(e, migrationTasks)
	m.AllowLong(allowLong)

	oldExist, err := e.IsTableExist("migrations")
	if err != nil {
		return err
	}

	oldEmpty := false
	if oldExist {
		oldEmpty, err = e.IsTableEmpty("migrations")
		if err != nil {
			return err
		}
	}

	if !oldExist || oldEmpty {
		// allow new schema initialization if old migrations table is empty or it does not exist (err != nil)
		// schema initialization will always run if we call `InitSchema`
		m.InitSchema(func(_ *xorm.Engine) error {
			// do nothing on schema init, models are synced in any case below
			return nil
		})
	}

	m.SetLogger(&xormigrateLogger{})

	if err := m.Migrate(); err != nil {
		return err
	}

	e.SetDisableGlobalCache(false)

	if err := syncAll(e); err != nil {
		return fmt.Errorf("msg: %w", err)
	}

	return nil
}

func syncAll(sess *xorm.Engine) error {
	for _, bean := range allBeans {
		if err := sess.Sync(bean); err != nil {
			return fmt.Errorf("sync error '%s': %w", reflect.TypeOf(bean), err)
		}
	}
	return nil
}
