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

	"github.com/gin-gonic/gin"

	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/apiv2"
	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// writeV2Error answers a request with an error: as view tells it, or as an
// internal error, whose cause is logged and not told.
func writeV2Error(c *gin.Context, err error) { apiv2.Abort(c, err) }

// abortV2f answers a request with an error of the kind.
func abortV2f(c *gin.Context, kind view.ErrorKind, format string, args ...any) {
	if kind == view.Invalid {
		apiv2.Abort(c, view.InvalidError(format, args...))
		return
	}
	apiv2.Abort(c, view.Errorf(kind, format, args...))
}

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

// v2Access is the access of the user of a request to repos, as the views
// check it.
func v2Access(c *gin.Context) *view.Access {
	p := session.PrincipalOf(c)
	access := view.NewAccess(store.FromContext(c), view.Principal{User: p.User, Bot: p.Bot})
	c.Set(accessKey, append(accessesOf(c), access))
	return access
}

const accessKey = "v2-access"

func accessesOf(c *gin.Context) []*view.Access {
	of, _ := c.Get(accessKey)
	accesses, _ := of.([]*view.Access)
	return accesses
}

// RenewRights has the forge asked, once a request is answered, for the rights it
// needed that were too old to go by: a later one has them.
func RenewRights(renewals *session.Renewals) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		for _, access := range accessesOf(c) {
			renewals.Repos(c, access.Due()...)
			renewals.Orgs(c, access.DueOrgs()...)
		}
	}
}
