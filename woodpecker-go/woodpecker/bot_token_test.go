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
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBotTokenRenew(t *testing.T) {
	status := http.StatusCreated
	answer := `{"id":8,"name":"agent","prefix":"stb_ab","scopes":["read"],"repo_ids":[2],"status":"active",` +
		`"expires_at":"2027-03-25T12:00:00Z","token":"stb_abc"}`
	var asked, sent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		asked, sent = r.Method+" "+r.URL.Path, string(body)
		w.WriteHeader(status)
		_, err = fmt.Fprint(w, answer)
		assert.NoError(t, err)
	}))
	defer srv.Close()
	client := NewClient(srv.URL, http.DefaultClient)

	made, err := client.BotTokenRenew(7, BotTokenRenewOptions{ExpiresInDays: 90})
	require.NoError(t, err)
	assert.Equal(t, "POST /api/v2/bot-tokens/7/renew", asked)
	assert.JSONEq(t, `{"expires_in_days":90}`, sent)
	assert.Equal(t, &BotTokenCreated{
		ID: 8, Name: "agent", Prefix: "stb_ab", Scopes: []string{"read"}, RepoIDs: []int64{2}, Status: "active",
		ExpiresAt: time.Date(2027, time.March, 25, 12, 0, 0, 0, time.UTC),
		Token:     "stb_abc",
	}, made)

	_, err = client.BotTokenRenew(7, BotTokenRenewOptions{})
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, sent, "the server has its default")

	status, answer = http.StatusConflict, `{"error":{"code":"conflict","message":"renewed already"}}`
	_, err = client.BotTokenRenew(7, BotTokenRenewOptions{})
	assert.ErrorContains(t, err, "renewed already")
}
