// Copyright 2023 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cron

import (
	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/common"
)

// Command exports the cron command set.
var Command = newCommand()

func newCommand() *cli.Command {
	id := &cli.Int64Flag{Name: "id", Usage: "cron id", Required: true}
	format := common.FormatFlag(tmplCron, true)
	return &cli.Command{
		Name:  "cron",
		Usage: "manage cron jobs",
		Commands: []*cli.Command{
			command("add", "add a cron job", cronCreate, append(settingFlags(true), format)...),
			command("rm", "remove a cron job", cronDelete, id),
			command("ls", "list cron jobs", cronList, format),
			command("preview", "tell when a cron job, or a change of the one of --id, would run and what it would start", cronPreview,
				append(settingFlags(false), &cli.Int64Flag{Name: "id", Usage: "id of the cron to change; without it a new one is told of"})...),
			command("show", "show cron job information", cronShow, id, format),
			command("update", "change what is given of a cron job", cronUpdate, append(settingFlags(false), id, format)...),
		},
	}
}
