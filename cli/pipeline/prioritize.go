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

package pipeline

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/internal"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

var pipelinePrioritizeCmd = &cli.Command{
	Name:      "prioritize",
	Usage:     "put a pipeline first in the queue",
	ArgsUsage: "<repo-id|repo-full-name> <pipeline>",
	Description: `The workflows of the pipeline that wait are handed to agents before all others of the
server. For admins of the server.`,
	Action: pipelinePrioritize,
}

func pipelinePrioritize(ctx context.Context, c *cli.Command) error {
	client, err := internal.NewClient(ctx, c)
	if err != nil {
		return err
	}
	repoID, number, err := pipelineArgs(client, c)
	if err != nil {
		return err
	}
	if err := client.PipelinePrioritize(repoID, number); err != nil {
		return err
	}
	_, err = fmt.Fprintf(c.Root().Writer, "Pipeline %s#%d is first in the queue\n", c.Args().First(), number)
	return err
}

// pipelineArgs are the repo and the number of the pipeline a command is about.
func pipelineArgs(client woodpecker.Client, c *cli.Command) (repoID, number int64, err error) {
	repo := c.Args().First()
	if repo == "" {
		return 0, 0, errors.New("missing required argument repo-id / repo-full-name")
	}
	if number, err = strconv.ParseInt(c.Args().Get(1), 10, 64); err != nil || number <= 0 {
		return 0, 0, fmt.Errorf("invalid pipeline '%s': want its number", c.Args().Get(1))
	}
	if repoID, err = internal.ParseRepo(client, repo); err != nil {
		return 0, 0, fmt.Errorf("invalid repo '%s': %w", repo, err)
	}
	return repoID, number, nil
}
