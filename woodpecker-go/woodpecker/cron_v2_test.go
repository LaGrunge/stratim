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

package woodpecker

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCrons(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = r.Method + " " + r.URL.Path + " " + string(body)
		switch {
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"repo":"o/r","items":[{"id":3,"name":"nightly"}]}`))
		case r.URL.Path == "/api/v2/repos/7/crons/preview":
			_, _ = w.Write([]byte(`{"next":["2026-12-02T03:00:00Z"],"run":{"starts":true}}`))
		default:
			_, _ = w.Write([]byte(`{"id":3,"name":"nightly","enabled":true}`))
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, srv.Client())

	list, err := c.Crons(7)
	require.NoError(t, err)
	assert.Equal(t, "nightly", list.Items[0].Name)
	assert.Equal(t, "GET /api/v2/repos/7/crons ", got)

	cron, err := c.CronCreate(7, &CronRequest{Name: new("nightly"), Schedule: new("@daily")})
	require.NoError(t, err)
	assert.Equal(t, int64(3), cron.ID)
	assert.Equal(t, `POST /api/v2/repos/7/crons {"name":"nightly","schedule":"@daily"}`, got)

	_, err = c.CronUpdate(7, 3, &CronRequest{Branch: new(""), Variables: map[string]*string{"A": new(""), "B": nil}, Enabled: new(false)})
	require.NoError(t, err)
	assert.Equal(t, `PATCH /api/v2/repos/7/crons/3 {"branch":"","variables":{"A":"","B":null},"enabled":false}`, got, "empty is not left out")

	preview, err := c.CronPreview(7, &CronPreviewRequest{ID: 3, Workflow: new("test")})
	require.NoError(t, err)
	assert.True(t, preview.Run.Starts)
	assert.Equal(t, `POST /api/v2/repos/7/crons/preview {"workflow":"test","id":3}`, got)

	require.NoError(t, c.CronDelete(7, 3))
	assert.Equal(t, "DELETE /api/v2/repos/7/crons/3 ", got)
}
