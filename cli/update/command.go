// Copyright 2024 Woodpecker Authors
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

package update

import (
	"context"
	"errors"

	"github.com/urfave/cli/v3"

	"go.woodpecker-ci.org/woodpecker/v3/cli/internal/config"
)

// ErrUpdate is the answer of the update command: Stratim installs no
// upstream binary over itself. It starts with the name of the product.
var ErrUpdate = errors.New("Stratim: install a new woodpecker-cli from your Stratim server's release") //nolint:staticcheck // Stratim is a name.

// Command exports the update command.
var Command = config.MarkLoadsItself(&cli.Command{
	Name:   "update",
	Usage:  "tells where a new woodpecker-cli comes from: the release of your Stratim server",
	Hidden: true,
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:  "force",
			Usage: "no effect",
		},
	},
	Action: update,
})

func update(context.Context, *cli.Command) error {
	return ErrUpdate
}
