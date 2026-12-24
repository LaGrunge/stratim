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
	"bytes"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
)

// TestChangeSettings: a change is logged and has the pull requests judged again, but
// not one that is only tried, or that changes nothing.
func TestChangeSettings(t *testing.T) {
	s := newTestStore(t)
	repo, user := cronFixture(t, s)
	runner, err := jobs.New(s, jobs.Options{})
	require.NoError(t, err)
	reader := pulls.New(s, noForge, pulls.NewWriter(s, noForge, nil, nil))
	require.NoError(t, reader.Register(runner, nil))
	was, logger := server.Config.Services.Pulls, log.Logger
	t.Cleanup(func() { server.Config.Services.Pulls, log.Logger = was, logger })
	var logged bytes.Buffer
	server.Config.Services.Pulls, log.Logger = reader, zerolog.New(&logged)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("store", s)
	c.Set("user", user)
	change := &SettingsChange{Settings: model.ReviewBeforeMerge.Patch(model.ReviewNotRequired)}
	for _, step := range []struct {
		dryRun bool
		judged int
	}{{true, 0}, {false, 1}, {true, 1}, {false, 1}} {
		logged.Reset()
		before, err := s.JobsOfKind(pulls.JudgeJobKind)
		require.NoError(t, err)
		change.DryRun = step.dryRun
		_, _, err = changeSettings(c, model.SettingsOf{Level: model.SettingsRepo, ID: repo.ID}, repo.FullName, change)
		require.NoError(t, err)
		judged, err := s.JobsOfKind(pulls.JudgeJobKind)
		require.NoError(t, err)
		assert.Len(t, judged, step.judged)
		assert.Equal(t, len(judged) > len(before), bytes.Contains(logged.Bytes(), []byte("settings changed")))
	}
}
