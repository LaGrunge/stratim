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
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/internal"
	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

var pipelineConfigCmd = &cli.Command{
	Name:      "config",
	Usage:     "show the config a pipeline ran with",
	ArgsUsage: "<repo-id|repo-full-name> <pipeline> [file]",
	Description: `Prints the files of the config as they were read when the pipeline was made: of
secrets they have the names only. With the path of a file, or the last part of one, only
that file, as it is. Whether a restart ran with the same config goes to stderr.`,
	Action: pipelineConfig,
}

func pipelineConfig(ctx context.Context, c *cli.Command) error {
	client, err := internal.NewClient(ctx, c)
	if err != nil {
		return err
	}
	repoID, number, err := pipelineArgs(client, c)
	if err != nil {
		return err
	}
	pipeline, err := client.Pipeline(repoID, number)
	if err != nil {
		return err
	}
	config, err := client.PipelineConfig(pipeline.ID)
	if err != nil {
		return err
	}
	return writeConfig(c.Root().Writer, c.Root().ErrWriter, config, c.Args().Get(2)) //nolint:mnd
}

// writeConfig writes the files of a config, each after a comment with its name, or the
// one named alone.
func writeConfig(out, errOut io.Writer, config *woodpecker.PipelineConfig, name string) error {
	if len(config.Files) == 0 {
		return fmt.Errorf("no config is kept of pipeline %d", config.Number)
	}
	if name != "" {
		for _, same := range []func(string) bool{
			func(file string) bool { return file == name },
			func(file string) bool { return path.Base(file) == name },
		} {
			for _, f := range config.Files {
				if same(f.Name) {
					_, err := io.WriteString(out, f.Data)
					return err
				}
			}
		}
		names := make([]string, len(config.Files))
		for i, f := range config.Files {
			names[i] = f.Name
		}
		return fmt.Errorf("the config has no file %s, but %s", name, strings.Join(names, ", "))
	}
	if r := config.RestartOf; r != nil {
		told := fmt.Sprintf("The same as in #%d", r.Number)
		if !r.Same {
			told = fmt.Sprintf("Differs from #%d: %s", r.Number, strings.Join(r.Changed, ", "))
		}
		if _, err := fmt.Fprintln(errOut, told); err != nil {
			return err
		}
	}
	for i, f := range config.Files {
		between := ""
		if i > 0 {
			between = "\n"
		}
		if _, err := fmt.Fprintf(out, "%s# %s\n%s\n", between, f.Name, strings.TrimSuffix(f.Data, "\n")); err != nil {
			return err
		}
	}
	return nil
}
