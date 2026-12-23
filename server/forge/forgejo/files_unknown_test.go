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

package forgejo

import (
	"testing"

	"codeberg.org/mvdkleijn/forgejo-sdk/forgejo/v3"
	"github.com/stretchr/testify/assert"
)

func TestPushFilesUnknown(t *testing.T) {
	hook := func(before string, total int) *pushHook {
		return &pushHook{
			Ref: "refs/heads/main", Before: before, TotalCommits: total, Commits: make([]forgejo.PayloadCommit, 2),
			Repo: &forgejo.Repository{Owner: &forgejo.User{}}, Sender: &forgejo.User{},
		}
	}
	assert.False(t, pipelineFromPush(hook("4b2626259b5a97b6b4eab5e6cca66adb986b672b", 2)).FilesUnknown)
	assert.True(t, pipelineFromPush(hook("4b2626259b5a97b6b4eab5e6cca66adb986b672b", 3)).FilesUnknown, "the hook has the newest commits only")
	assert.Equal(t, "4b2626259b5a97b6b4eab5e6cca66adb986b672b", pipelineFromPush(hook("4b2626259b5a97b6b4eab5e6cca66adb986b672b", 2)).Before)
}
