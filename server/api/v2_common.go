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

// What the handlers of /api/v2 share: their errors, as view tells them.

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

func badRequest(format string, args ...any) error { return view.InvalidError(format, args...) }

var (
	errNotFound = view.ErrNotFound
	errUserGone = view.ErrUserGone
)

func notFoundOr(err error) error {
	if errors.Is(err, types.ErrRecordNotExist) {
		return errNotFound
	}
	return err
}

// v2Error is the status and the message a client is told of an error of a
// request, if it is one a client is told of (a view.Error).
func v2Error(err error) (int, string, bool) {
	e, ok := errors.AsType[*view.Error](err)
	if !ok {
		return 0, "", false
	}
	switch e.Kind {
	case view.Invalid:
		return http.StatusBadRequest, e.Msg, true
	case view.NotFound:
		return http.StatusNotFound, e.Msg, true
	case view.Unauthorized:
		return http.StatusUnauthorized, e.Msg, true
	default:
		return http.StatusInternalServerError, e.Msg, true
	}
}

// v2Access is the access of the user of a request to repos, as the views
// check it.
func v2Access(c *gin.Context) *view.Access {
	p := session.PrincipalOf(c)
	return view.NewAccess(store.FromContext(c), view.Principal{User: p.User, Bot: p.Bot})
}
