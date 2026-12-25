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

// ForgeState is how a repo stands with its forge, as the server last found it.
type ForgeState string

const (
	// ForgeOK: the forge has the repo, and its webhook works.
	ForgeOK ForgeState = "ok"
	// ForgeRestored is ForgeOK where the server put the webhook right within
	// the last day.
	ForgeRestored ForgeState = "restored"
	// ForgeNoAccess: the forge does not let the server look, or put right what
	// is wrong, as the owner of the repo here.
	ForgeNoAccess ForgeState = "no_access"
	// ForgeNotFound: the forge has no such repo, or no webhook of it that works.
	ForgeNotFound ForgeState = "not_found"
	// ForgeUnsettled: the forge tells another name or owner of the repo, that the
	// server cannot take over: a person is to settle it. Nothing is changed, and no
	// pipeline is made of its webhooks.
	ForgeUnsettled ForgeState = "unsettled"
	// ForgeUnchecked: not looked yet, or it cannot be told.
	ForgeUnchecked ForgeState = "unchecked"
)

// ForgeCheck is what the server found when it last looked how a repo stands with
// its forge.
type ForgeCheck struct {
	// State is "" until it is looked at first.
	State ForgeState `xorm:"varchar(20) 'forge_state'"`
	// Reason is a sentence for people: what was put right, or what is wrong.
	Reason string `xorm:"varchar(500) 'forge_reason'"`
	// CheckedAt and RestoredAt are unix seconds, 0 for never: when it was
	// looked, and when the webhook was last put right.
	CheckedAt  int64 `xorm:"NOT NULL DEFAULT 0 'forge_checked_at'"`
	RestoredAt int64 `xorm:"NOT NULL DEFAULT 0 'forge_restored_at'"`
}

// RepoPlace is where a repo is on its forge, and whose it is here.
type RepoPlace struct {
	Owner, Name, FullName string
	// OrgID is the organization it is of.
	OrgID int64
	// OrgRenamed is the ID that organization has on the forge when it is to have the
	// name of the owner from now on, "" to leave its name.
	OrgRenamed ForgeRemoteID
	// Of is the ID the repo had on the forge when its place was asked for, "" not to
	// tell: one that is of another by now is not moved.
	Of ForgeRemoteID
}
