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

import "slices"

// PullTurn is what an open pull request waits for, as server/pulls.Classify
// tells it of the row at every write of it, and once it changes by the clock.
type PullTurn struct {
	// Group is empty until it is first told.
	Group PullGroup `xorm:"NOT NULL VARCHAR(30) DEFAULT '' 'grp'"`
	// MoverRole is who has the move, Movers their logins: none of an admin, nor
	// when Orphan tells why nobody has it.
	MoverRole PullRole   `xorm:"NOT NULL VARCHAR(20) DEFAULT '' 'mover_role'"`
	Movers    []string   `xorm:"json 'movers'"`
	Orphan    PullOrphan `xorm:"NOT NULL VARCHAR(20) DEFAULT '' 'orphan'"`
	// WaitingSince is when it came to wait for that.
	WaitingSince int64 `xorm:"NOT NULL DEFAULT 0 'waiting_since'"`
	// Also are the obstacles that Group does not tell of.
	Also []PullTag `xorm:"json 'also'"`
	// Tasks are the reviews owed, also while the move is another's.
	Tasks []PullTask `xorm:"json 'tasks'"`
	// Reviews is whether its reviews are known.
	Reviews PullReviews `xorm:"NOT NULL VARCHAR(20) DEFAULT '' 'reviews'"`
	// Unreviewed: it may be merged as far as its review goes though nobody
	// approved it, in one of the three groups of the approved.
	Unreviewed bool `xorm:"NOT NULL DEFAULT false 'unreviewed'"`
	// Tickets are those its title or its source branch names.
	Tickets []Ticket `xorm:"json 'tickets'"`
	// FlipAt is when that is another though nothing changed, 0 for never.
	FlipAt int64 `xorm:"NOT NULL DEFAULT 0 INDEX(pull_flip) 'flip_at'"`
}

// PullTask is what a reviewer owes, since when.
type PullTask struct {
	Login string       `json:"login"`
	Kind  PullTaskKind `json:"kind"`
	Since int64        `json:"since,omitempty"`
}

// Equal tells whether both tell the same.
func (t *PullTurn) Equal(o *PullTurn) bool {
	return t.Group == o.Group && t.MoverRole == o.MoverRole && t.Orphan == o.Orphan && t.WaitingSince == o.WaitingSince &&
		t.Reviews == o.Reviews && t.Unreviewed == o.Unreviewed && t.FlipAt == o.FlipAt && slices.Equal(t.Movers, o.Movers) && slices.Equal(t.Also, o.Also) && slices.Equal(t.Tasks, o.Tasks) &&
		slices.Equal(t.Tickets, o.Tickets)
}
