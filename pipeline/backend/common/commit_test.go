// Copyright 2026 LaGrunge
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

package common

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHeadCommit(t *testing.T) {
	sha1, sha256 := strings.Repeat("a1", 20), strings.Repeat("b2", 32)
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"a ref fetched and checked out":      {map[string]string{"HEAD": sha1 + "\n"}, sha1},
		"a commit the branch was reset to":   {map[string]string{"HEAD": "ref: refs/heads/a/b\n", "refs/heads/a/b": sha1 + "\n"}, sha1},
		"sha256":                             {map[string]string{"HEAD": sha256}, sha256},
		"no repository":                      {nil, ""},
		"a branch with no commit":            {map[string]string{"HEAD": "ref: refs/heads/main"}, ""},
		"a ref out of refs":                  {map[string]string{"HEAD": "ref: refs/../x", "refs/../x": sha1}, ""},
		"a ref not below refs":               {map[string]string{"HEAD": "ref: x", "x": sha1}, ""},
		"not a commit":                       {map[string]string{"HEAD": "a1a1"}, ""},
		"a branch that names another branch": {map[string]string{"HEAD": "ref: refs/heads/a", "refs/heads/a": "ref: refs/heads/b"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, c.want, HeadCommit(func(name string) (string, bool) {
				content, ok := c.files[name]
				return content, ok
			}))
		})
	}
}
