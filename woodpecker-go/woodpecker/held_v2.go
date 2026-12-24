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

package woodpecker

import "fmt"

const (
	pathSecretsV2    = "%s/api/v2/repos/%d/secrets"
	pathRegistriesV2 = "%s/api/v2/repos/%d/registries"
)

// SecretsHeld are the secrets that hold in a repo, with those of its organization and
// the server, by name: the twin of the server's view.SecretList. No value is told.
type SecretsHeld struct {
	Repo          string `json:"repo"`
	DefaultBranch string `json:"default_branch"`
	CanChange     bool   `json:"can_change"`
	// External: a service outside gives more, which are not told.
	External bool `json:"external"`
	// ConfigsRead is of how many branches the config was read to tell who asks.
	ConfigsRead int `json:"configs_read"`
	// Unsure is why more steps may ask than are told.
	Unsure []SecretAsksUnsure `json:"unsure,omitempty"`
	Items  []SecretHeld       `json:"items"`
}

// SecretAsksUnsure is a reason why more steps may ask for a secret than are told:
// not_read, variables, names, broken, extension or branches, with a branch whose config
// is the reason and the number of the pipeline that read it.
type SecretAsksUnsure struct {
	Reason   string `json:"reason"`
	Branch   string `json:"branch,omitempty"`
	Pipeline int64  `json:"pipeline,omitempty"`
}

// SecretHeld is a secret that holds in a repo.
type SecretHeld struct {
	Name string `json:"name"`
	// Source is where it is set: repo, org or server.
	Source string   `json:"source"`
	Events []string `json:"events"`
	// Images are the only plugins that get it; none for every step.
	Images []string `json:"images"`
	Note   string   `json:"note,omitempty"`
	// NoteHidden: it is not told whether there is a note.
	NoteHidden bool `json:"note_hidden,omitempty"`
	// Overrides is where others of the name are set.
	Overrides []string `json:"overrides,omitempty"`
	// Asked is yes, no or unknown.
	Asked   string          `json:"asked"`
	AskedBy []SecretAskedBy `json:"asked_by,omitempty"`
}

// SecretAskedBy is a workflow whose steps ask for a secret, as the config of the
// branch says.
type SecretAskedBy struct {
	Workflow string   `json:"workflow"`
	Steps    []string `json:"steps"`
	Branch   string   `json:"branch"`
	// Pipeline is 0 once deleted, as nothing in it was to run.
	Pipeline int64 `json:"pipeline,omitempty"`
	// PipelineAt is when that pipeline was made, RFC 3339.
	PipelineAt string `json:"pipeline_at"`
}

// RegistriesHeld are the registries whose credentials hold in a repo, by address: the
// twin of the server's view.RegistryList. No password is told.
type RegistriesHeld struct {
	Repo      string         `json:"repo"`
	CanChange bool           `json:"can_change"`
	External  bool           `json:"external"`
	Items     []RegistryHeld `json:"items"`
}

// RegistryHeld is a registry whose credentials hold in a repo.
type RegistryHeld struct {
	Address string `json:"address"`
	// Source is where it is set: repo, org, server or server_file.
	Source    string   `json:"source"`
	Username  string   `json:"username,omitempty"`
	Overrides []string `json:"overrides,omitempty"`
	// NeverUsed: no image is of the address.
	NeverUsed bool `json:"never_used,omitempty"`
	// UsernameHidden: it is not told whether there is a user name.
	UsernameHidden bool `json:"username_hidden,omitempty"`
}

// SecretsHeld lists the secrets that hold in a repo, and who asks for each.
func (c *client) SecretsHeld(repoID int64) (*SecretsHeld, error) {
	out := new(SecretsHeld)
	return out, c.get(fmt.Sprintf(pathSecretsV2, c.addr, repoID), out)
}

// RegistriesHeld lists the registries whose credentials hold in a repo.
func (c *client) RegistriesHeld(repoID int64) (*RegistriesHeld, error) {
	out := new(RegistriesHeld)
	return out, c.get(fmt.Sprintf(pathRegistriesV2, c.addr, repoID), out)
}
