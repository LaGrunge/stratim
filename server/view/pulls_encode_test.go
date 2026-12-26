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

package view

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPullListEncode: the list is the JSON its fields tell, and its ETag is
// another when anything but its event and when the forge was asked changed.
func TestPullListEncode(t *testing.T) {
	list := func() *PullList {
		one := PullView{Repo: "me/mine", Number: 3, Title: "<b>", SyncedAt: "2026-12-01T10:05:40Z", Workflows: []WorkflowChip{}}
		one.ReviewsReadAt, one.Group = "2026-12-01T10:05:41Z", "no_ci"
		return &PullList{
			Items: []PullView{one, {Repo: "me/mine", Number: 4}}, Counts: PullCounts{Total: 2},
			Errors: []RepoError{{Repo: "a", Code: "stale"}}, ReviewersSilentAfterS: 5, EventID: 7,
		}
	}
	encode := func(l *PullList) (string, string) {
		data, etag, err := l.Encode()
		require.NoError(t, err)
		return string(data), etag
	}
	for name, l := range map[string]*PullList{"two": list(), "none": {Items: []PullView{}}} {
		want, err := json.Marshal(l)
		require.NoError(t, err)
		got, _ := encode(l)
		assert.JSONEq(t, string(want), got, name)
	}

	_, etag := encode(list())
	for name, tt := range map[string]struct {
		change func(*PullList)
		same   bool
	}{
		"nothing":      {func(*PullList) {}, true},
		"the event":    {func(l *PullList) { l.EventID++ }, true},
		"synced":       {func(l *PullList) { l.Items[1].SyncedAt = "x" }, true},
		"reviews read": {func(l *PullList) { l.Items[0].ReviewsReadAt = "" }, true},
		"a row":        {func(l *PullList) { l.Items[1].Group = "no_ci" }, false},
		"one less":     {func(l *PullList) { l.Items = l.Items[:1] }, false},
		"the order":    {func(l *PullList) { l.Items[0], l.Items[1] = l.Items[1], l.Items[0] }, false},
		"the counts":   {func(l *PullList) { l.Counts.Green = 1 }, false},
		"nobody's":     {func(l *PullList) { l.Nobody++ }, false},
		"the unread":   {func(l *PullList) { l.ReviewsUnread++ }, false},
		"the moves":    {func(l *PullList) { l.Moves++ }, false},
		"an error":     {func(l *PullList) { l.Errors = nil }, false},
	} {
		l := list()
		tt.change(l)
		_, is := encode(l)
		assert.Equal(t, tt.same, is == etag, name)
	}
}
