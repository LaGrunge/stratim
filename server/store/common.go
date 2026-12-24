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

package store

import (
	"fmt"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

type XORM struct {
	Log             bool
	ShowSQL         bool
	MaxIdleConns    int
	MaxOpenConns    int
	ConnMaxLifetime time.Duration
	// SlowQuery is how long a query takes to be logged as slow; never if 0.
	SlowQuery time.Duration
}

// SettingsOf are the settings that hold for the repo.
func SettingsOf(s interface {
	RepoSettings(repoIDs ...int64) (map[int64]model.SettingsInForce, error)
}, repo *model.Repo,
) (model.SettingsInForce, error) {
	all, err := s.RepoSettings(repo.ID)
	is, ok := all[repo.ID]
	if err == nil && !ok {
		err = types.ErrRecordNotExist
	}
	if err != nil {
		return is, fmt.Errorf("cannot read the settings of %s: %w", repo.FullName, err)
	}
	return is, nil
}

// Opts are options for a new database connection.
type Opts struct {
	Driver string
	Config string
	XORM   XORM
	// Settings are what holds of the settings that neither a repo nor its
	// organization sets.
	Settings model.ServerSettings
}
