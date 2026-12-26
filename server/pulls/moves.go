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

package pulls

import (
	"slices"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// HasMove tells whether somebody has something to do in an open pull request, as
// it was last judged: they owe a review, or have the move. Not when that is to
// repair the default branch: it is one thing, however many pull requests wait for
// it.
func HasMove(row *model.Pull, login string) bool {
	is := func(other string) bool { return login != "" && strings.EqualFold(login, other) }
	return slices.ContainsFunc(row.Tasks, func(t model.PullTask) bool { return is(t.Login) }) ||
		row.MoverRole != model.PullRoleMainOwner && slices.ContainsFunc(row.Movers, is)
}
