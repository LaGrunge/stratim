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

package api

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/events"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// The ends the metrics of agents read are those the hub's events tell, on
// the server's clock, as the store and the events have them: none of a pipeline that runs, of
// one done whose end the hub never published, or of one unknown; and a
// wait tells when it read what it answers.
func TestMCPEndTimes(t *testing.T) {
	env := newEventsV2Env(t)
	p := env.running(t, env.mine, 1)
	_, ok := env.ends.Ended(p.ID)
	assert.False(t, ok, "it runs")

	// done in the store, the hub not told yet
	p.Commit = strings.Repeat("ab", 20)
	env.finish(t, p, model.StatusSuccess)
	_, ok = env.ends.Ended(p.ID)
	assert.False(t, ok, "no end published")

	access := view.NewAccess(env.store, view.Principal{User: env.user})
	before := time.Now()
	until, err := events.ParseUntil("finished")
	require.NoError(t, err)
	out, err := env.views.Wait(t.Context(), access, p.ID, view.WaitOptions{Until: until, Timeout: time.Second})
	require.NoError(t, err)
	assert.True(t, out.Result.Done, "the wait reads the store")
	assert.False(t, out.Result.ReadAt.Before(before), "read after it was asked")
	assert.False(t, out.Result.ReadAt.After(time.Now()))

	// of a commit, each pipeline tells when it was read
	before = time.Now()
	commit, err := env.views.WaitCommit(t.Context(), access, env.mine.FullName, p.Commit, view.WaitOptions{Until: until, Timeout: time.Second})
	require.NoError(t, err)
	require.NotEmpty(t, commit.Result.Pipelines)
	for _, r := range commit.Result.Pipelines {
		assert.False(t, r.ReadAt.Before(before), "read after it was asked")
		assert.False(t, r.ReadAt.After(time.Now()))
	}

	published := time.Now()
	env.observe(t, env.mine, p.ID)
	at, ok := env.ends.Ended(p.ID)
	require.True(t, ok, "published")
	assert.False(t, at.Before(published), "on the server's clock, as the hub took it: %s", at)
	assert.Less(t, time.Since(at), time.Second, "to the nanosecond, not the second the agent told")

	_, ok = env.ends.Ended(p.ID + 1000)
	assert.False(t, ok, "not found")
}

func TestMCPPrincipal(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		user *model.User
		bot  *model.BotToken
		want string
	}{
		{&model.User{ID: 7}, &model.BotToken{ID: 12}, "bot:12"},
		{&model.User{ID: 7}, nil, "user:7"},
		{nil, nil, ""},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		if tc.user != nil {
			c.Set("user", tc.user)
		}
		if tc.bot != nil {
			c.Set("bot", tc.bot)
		}
		assert.Equal(t, tc.want, mcpPrincipal(c))
	}
}
