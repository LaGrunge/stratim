// Copyright 2022 Woodpecker Authors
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
	"strings"
	"unicode/utf8"

	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// maxConfigName is the most characters the column of a name holds.
const maxConfigName = 255

// configName is the name a config is stored with: its path, by which it can be opened,
// and imported by others; the end of one too long, from a folder on. The workflow it
// holds is always told by builder.SanitizePath.
func configName(file string) string {
	for utf8.RuneCountInString(file) > maxConfigName {
		_, rest, cut := strings.Cut(file, "/")
		if !cut {
			runes := []rune(file)
			return string(runes[len(runes)-maxConfigName:])
		}
		file = rest
	}
	return file
}

func findOrPersistPipelineConfig(store store.Store, currentPipeline *model.Pipeline, forgeYamlConfig *forge_types.FileMeta) (*model.Config, error) {
	return store.ConfigPersist(&model.Config{
		RepoID: currentPipeline.RepoID,
		Name:   configName(forgeYamlConfig.Name),
		Data:   forgeYamlConfig.Data,
	})
}
