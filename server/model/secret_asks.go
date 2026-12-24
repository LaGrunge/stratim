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

package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// MaxSecretAsks is of how many branches of a repo it is kept which secrets their
// config asks for: of those built last, and of the default one.
const MaxSecretAsks = 100

// SecretAsks are the secrets the config of a branch asks for by name, as the last
// pipeline of the branch read it: those of every workflow and step of it, whether
// they run or not. They are written when a pipeline is made.
type SecretAsks struct {
	ID     int64  `xorm:"pk autoincr 'id'"`
	RepoID int64  `xorm:"NOT NULL UNIQUE(s) 'repo_id'"`
	Branch string `xorm:"VARCHAR(500) NOT NULL DEFAULT '' 'branch'"`
	// BranchKey tells branches apart that a collation does not, as Main and main.
	BranchKey string `xorm:"VARCHAR(64) NOT NULL UNIQUE(s) 'branch_key'"`
	// PipelineID and Pipeline are the id and the number of the pipeline.
	PipelineID int64 `xorm:"NOT NULL DEFAULT 0 'pipeline_id'"`
	Pipeline   int64 `xorm:"NOT NULL DEFAULT 0 'pipeline'"`
	// Created is when that pipeline was made.
	Created int64 `xorm:"NOT NULL DEFAULT 0 'created'"`
	// Unsure is why the config may ask for more.
	Unsure []SecretAsksUnsure `xorm:"json 'unsure'"`
	// AsksKey is the same for the same Asks: most branches ask for the same.
	AsksKey string      `xorm:"VARCHAR(64) NOT NULL DEFAULT '' 'asks_key'"`
	Asks    []SecretAsk `xorm:"LONGTEXT 'asks'"`
}

// TableName is the table of the secrets configs ask for.
func (SecretAsks) TableName() string { return "secret_asks" }

// SecretAsk is a secret that steps of a workflow ask for.
type SecretAsk struct {
	// Secret is the name in lower case.
	Secret   string   `json:"secret"`
	Workflow string   `json:"workflow"`
	Steps    []string `json:"steps"`
}

// SecretAsksUnsure is why more steps may ask for secrets than is known.
type SecretAsksUnsure string //	@name	SecretAsksUnsure

const (
	// SecretAsksNotRead: no pipeline of the default branch read its config yet.
	SecretAsksNotRead SecretAsksUnsure = "not_read"
	// SecretAsksVariables: a jsonnet config reads the variables of a run, and may have
	// other workflows with others.
	SecretAsksVariables SecretAsksUnsure = "variables"
	// SecretAsksNames: a step asks for a secret whose name is made of variables.
	SecretAsksNames SecretAsksUnsure = "names"
	// SecretAsksBroken: some of the config cannot be read.
	SecretAsksBroken SecretAsksUnsure = "broken"
	// SecretAsksExtension: a service gives the config, and may give each pipeline
	// another.
	SecretAsksExtension SecretAsksUnsure = "extension"
	// SecretAsksBranches: there are more branches than MaxSecretAsks.
	SecretAsksBranches SecretAsksUnsure = "branches"
)

// Keyed sets the keys the asks are stored by.
func (a *SecretAsks) Keyed() error {
	asks, err := json.Marshal(a.Asks)
	if err != nil {
		return err
	}
	a.AsksKey, a.BranchKey = keyOf(asks), SecretAsksBranchKey(a.Branch)
	return nil
}

// SecretAsksBranchKey is the BranchKey of a branch.
func SecretAsksBranchKey(branch string) string { return keyOf([]byte(branch)) }

func keyOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
