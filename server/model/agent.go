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

package model

import (
	"encoding/base32"
	"fmt"
	"maps"

	"github.com/tink-crypto/tink-go/v2/subtle/random"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
)

type Agent struct {
	ID           int64             `json:"id"            xorm:"pk autoincr 'id'"`
	Created      int64             `json:"created"       xorm:"created"`
	Updated      int64             `json:"updated"       xorm:"updated"`
	Name         string            `json:"name"          xorm:"name"`
	OwnerID      int64             `json:"owner_id"      xorm:"'owner_id'"`
	Token        string            `json:"token"         xorm:"token"`
	LastContact  int64             `json:"last_contact"  xorm:"last_contact"`
	LastWork     int64             `json:"last_work"     xorm:"last_work"` // last time the agent did something, this value is used to determine if the agent is still doing work used by the autoscaler
	Platform     string            `json:"platform"      xorm:"VARCHAR(100) 'platform'"`
	Backend      string            `json:"backend"       xorm:"VARCHAR(100) 'backend'"`
	Capacity     int32             `json:"capacity"      xorm:"capacity"`
	Version      string            `json:"version"       xorm:"'version'"`
	NoSchedule   bool              `json:"no_schedule"   xorm:"no_schedule"`
	CustomLabels map[string]string `json:"custom_labels" xorm:"JSON 'custom_labels'"`
	// Capabilities are what the agent told it is able to as it connected, as
	// inputs: a workflow that requires one is given to no agent without.
	Capabilities []string `json:"capabilities" xorm:"JSON 'capabilities'"`
	// Lacks tells of capabilities it does not have why.
	Lacks map[string]string `json:"lacks,omitempty" xorm:"JSON 'lacks'"`
	// ProtoVersion is the version of the protocol it spoke as it registered.
	ProtoVersion int32 `json:"-" xorm:"'proto_version'"`
	// Outdated tells that this is not the one of the server, which refuses it.
	Outdated bool `json:"outdated" xorm:"-"`
	// OrgID is counted as unset if set to -1, this is done to ensure a new(Agent) still enforce the OrgID check by default
	OrgID int64 `json:"org_id" xorm:"INDEX 'org_id'"`
	// Server side enforced agent filters
	Filters map[string]string `json:"filters" xorm:"'filters' json"`
} //	@name	Agent

const (
	IDNotSet = -1
)

// TableName return database table name for xorm.
func (Agent) TableName() string {
	return "agents"
}

// AfterLoad has xorm tell what follows from the columns.
func (a *Agent) AfterLoad() {
	a.Outdated = a.LastContact != 0 && a.ProtoVersion != proto.Version
}

func (a *Agent) IsSystemAgent() bool {
	return a.OwnerID == IDNotSet &&
		a.OrgID == IDNotSet
}

func GenerateNewAgentToken() string {
	return base32.StdEncoding.EncodeToString(random.GetRandomBytes(32))
}

func (a *Agent) GetServerLabels() (map[string]string, error) {
	// clone, the returned map is amended below and must not leak back into the agent
	filters := maps.Clone(a.Filters)
	if filters == nil {
		filters = make(map[string]string)
	}

	// enforce filters for user and organization agents
	if a.OrgID != IDNotSet {
		filters[pipeline.LabelFilterOrg] = fmt.Sprintf("%d", a.OrgID)
	} else {
		filters[pipeline.LabelFilterOrg] = "*"
	}

	return filters, nil
}

func (a *Agent) CanAccessRepo(repo *Repo) bool {
	// global agent
	if a.OrgID == IDNotSet {
		return true
	}

	// agent has access to the organization
	if a.OrgID == repo.OrgID {
		return true
	}

	return false
}
