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
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/ccmenu"
	"go.woodpecker-ci.org/woodpecker/v3/server/links"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
)

// TestGetCCWebURL: the CCMenu feed links the newest pipeline's page, in the
// new UI when it is served, else in the old one, under the root path.
func TestGetCCWebURL(t *testing.T) {
	gin.SetMode(gin.TestMode)
	host := server.Config.Server.Host
	t.Cleanup(func() {
		server.Config.Server.Host = host
		links.SetNextServed(true)
	})
	repo := &model.Repo{ID: 7, Owner: "o", Name: "r", FullName: "o/r"}
	for _, tc := range []struct {
		name   string
		host   string
		served bool
		want   string
	}{
		{"new UI", "https://ci.example.test", true, "https://ci.example.test/r/o/r/p/42"},
		{"old UI", "https://ci.example.test", false, "https://ci.example.test/legacy/repos/7/pipeline/42"},
		{"new UI under a root path", "https://example.test/ci", true, "https://example.test/ci/r/o/r/p/42"},
		{"old UI under a root path", "https://example.test/ci", false, "https://example.test/ci/legacy/repos/7/pipeline/42"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server.Config.Server.Host = tc.host
			links.SetNextServed(tc.served)
			st := store_mocks.NewMockStore(t)
			st.On("GetRepo", int64(7)).Return(repo, nil)
			st.On("GetPipelineList", repo, mock.Anything, mock.Anything).
				Return([]*model.Pipeline{{Number: 42, Status: model.StatusSuccess}}, nil)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Set("store", st)
			c.Params = gin.Params{{Key: "repo_id_or_owner", Value: "7"}}
			c.Request = httptest.NewRequest(http.MethodGet, "/api/badges/7/cc.xml", nil)
			GetCC(c)
			require.Equal(t, http.StatusOK, w.Code)
			var cc ccmenu.CCProjects
			require.NoError(t, xml.Unmarshal(w.Body.Bytes(), &cc))
			require.NotNil(t, cc.Project)
			assert.Equal(t, tc.want, cc.Project.WebURL)
		})
	}
}
