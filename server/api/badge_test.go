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
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/ccmenu"
	"go.woodpecker-ci.org/woodpecker/v3/server/links"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	store_mocks "go.woodpecker-ci.org/woodpecker/v3/server/store/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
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
	repo := &model.Repo{ID: 7, Owner: "o", Name: "r", FullName: "o/r", ForgeVisibility: model.VisibilityPublic}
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

// TestBadgeVisibility: the badge and the CCMenu feed of a repo answer a
// guest only when anyone may read the repo, and 404 as for no repo else.
func TestBadgeVisibility(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name       string
		visibility model.RepoVisibility
		user       *model.User
		perm       *model.Perm
		want       int
	}{
		{"public to a guest", model.VisibilityPublic, nil, nil, http.StatusOK},
		{"private to a guest", model.VisibilityPrivate, nil, nil, http.StatusNotFound},
		{"internal to a guest", model.VisibilityInternal, nil, nil, http.StatusNotFound},
		{"private to an admin", model.VisibilityPrivate, &model.User{ID: 1, Login: "root", Admin: true}, nil, http.StatusOK},
		{"private to a user who may not read it", model.VisibilityPrivate, &model.User{ID: 2, Login: "u"}, nil, http.StatusNotFound},
		{"internal to a user", model.VisibilityInternal, &model.User{ID: 3, Login: "in"}, nil, http.StatusOK},
		{
			"private to a user who may pull it", model.VisibilityPrivate, &model.User{ID: 4, Login: "puller"},
			&model.Perm{UserID: 4, RepoID: 7, Pull: true, Synced: time.Now().Unix()}, http.StatusOK,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &model.Repo{ID: 7, Owner: "o", Name: "r", FullName: "o/r", ForgeVisibility: tc.visibility}
			for _, handler := range []struct {
				path string
				fn   gin.HandlerFunc
			}{{"/api/badges/7/status.svg", GetBadge}, {"/api/badges/7/cc.xml", GetCC}} {
				st := store_mocks.NewMockStore(t)
				st.On("GetRepo", int64(7)).Return(repo, nil)
				if tc.perm != nil {
					st.On("PermFind", tc.user, repo).Return(tc.perm, nil)
				} else {
					st.On("PermFind", mock.Anything, repo).Return(nil, types.ErrRecordNotExist).Maybe()
				}
				st.On("GetPipelineBadge", repo, mock.Anything, mock.Anything).
					Return(&model.Pipeline{Number: 42, Status: model.StatusSuccess}, nil).Maybe()
				st.On("GetPipelineList", repo, mock.Anything, mock.Anything).
					Return([]*model.Pipeline{{Number: 42, Status: model.StatusSuccess}}, nil).Maybe()
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Set("store", st)
				if tc.user != nil {
					c.Set("user", tc.user)
				}
				c.Params = gin.Params{{Key: "repo_id_or_owner", Value: "7"}}
				c.Request = httptest.NewRequest(http.MethodGet, handler.path, nil)
				handler.fn(c)
				assert.Equal(t, tc.want, w.Code, handler.path)
			}
		})
	}
}
