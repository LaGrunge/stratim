// Copyright 2021 Woodpecker Authors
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

package token_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/shared/token"
)

const jwtSecret = "secret-to-sign-the-token"

func TestTokenValid(t *testing.T) {
	_token := token.New(token.UserToken)
	_token.Set("user-id", "1")
	signedToken, err := _token.Sign(jwtSecret)
	assert.NoError(t, err)

	parsed, err := token.Parse([]token.Type{token.UserToken}, signedToken, func(_ *token.Token) (string, error) {
		return jwtSecret, nil
	})

	assert.NoError(t, err)
	assert.NotNil(t, parsed)
	assert.Equal(t, "1", parsed.Get("user-id"))
}

func TestTokenWrongType(t *testing.T) {
	_token := token.New(token.UserToken)
	_token.Set("user-id", "1")
	signedToken, err := _token.Sign(jwtSecret)
	assert.NoError(t, err)

	_, err = token.Parse([]token.Type{token.AgentToken}, signedToken, func(_ *token.Token) (string, error) {
		return jwtSecret, nil
	})

	assert.ErrorIs(t, err, jwt.ErrInvalidType)
}

func TestTokenWrongSecret(t *testing.T) {
	_token := token.New(token.UserToken)
	_token.Set("user-id", "1")
	signedToken, err := _token.Sign(jwtSecret)
	assert.NoError(t, err)

	_, err = token.Parse([]token.Type{token.UserToken}, signedToken, func(_ *token.Token) (string, error) {
		return "this-is-a-wrong-secret", nil
	})

	assert.ErrorIs(t, err, jwt.ErrSignatureInvalid)
}

// A user token is taken from the header or the cookie only; X-Gitlab-Token
// and the query carry hook tokens alone.
func TestParseRequestWhere(t *testing.T) {
	secret := func(*token.Token) (string, error) { return jwtSecret, nil }
	sign := func(typ token.Type) string {
		signed, err := token.New(typ).Sign(jwtSecret)
		assert.NoError(t, err)
		return signed
	}
	user, hook := sign(token.UserToken), sign(token.HookToken)
	both := []token.Type{token.UserToken, token.SessToken}

	req := httptest.NewRequest(http.MethodGet, "/?access_token="+user, nil)
	_, err := token.ParseRequest(both, req, secret)
	assert.Error(t, err, "a user token in the query")

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Gitlab-Token", user)
	_, err = token.ParseRequest(both, req, secret)
	assert.Error(t, err, "a user token in X-Gitlab-Token")

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+user)
	_, err = token.ParseRequest(both, req, secret)
	assert.NoError(t, err, "a user token in the header")

	req = httptest.NewRequest(http.MethodPost, "/?access_token="+hook, nil)
	_, err = token.ParseRequest([]token.Type{token.HookToken}, req, secret)
	assert.NoError(t, err, "a hook token in the query")

	req = httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set("X-Gitlab-Token", hook)
	_, err = token.ParseRequest([]token.Type{token.HookToken}, req, secret)
	assert.NoError(t, err, "a hook token in X-Gitlab-Token")

	req = httptest.NewRequest(http.MethodPost, "/?access_token="+user, nil)
	_, err = token.ParseRequest([]token.Type{token.HookToken}, req, secret)
	assert.Error(t, err, "a user token in the query of a hook")
}
