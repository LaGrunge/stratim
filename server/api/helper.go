// Copyright 2022 Woodpecker Authors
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
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

func handlePipelineErr(c *gin.Context, err error) {
	var away *pipeline.ErrUnavailable
	var refused *view.Error // its turn did not come
	switch {
	case errors.Is(err, &pipeline.ErrNotFound{}):
		c.String(http.StatusNotFound, "%s", err)
	case errors.Is(err, &pipeline.ErrBadRequest{}):
		c.String(http.StatusBadRequest, "%s", err)
	case errors.Is(err, &pipeline.ErrConflict{}):
		if conflict, ok := errors.AsType[*pipeline.ErrConflict](err); ok && conflict.RetryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(int(conflict.RetryAfter/time.Second)))
		}
		c.String(http.StatusConflict, "%s", err)
	case errors.As(err, &away):
		c.Header("Retry-After", strconv.Itoa(int(away.RetryAfter/time.Second)))
		c.String(http.StatusServiceUnavailable, "%s", err)
	case errors.As(err, &refused) && refused.Kind == view.Overloaded:
		c.Header("Retry-After", strconv.Itoa(int(refused.RetryAfter/time.Second)))
		c.String(http.StatusTooManyRequests, "%s", err)
	case errors.Is(err, pipeline.ErrFiltered):
		// for debugging purpose we add a header
		c.Writer.Header().Add("Pipeline-Filtered", "true")
		c.Status(http.StatusNoContent)
	default:
		_ = c.AbortWithError(http.StatusInternalServerError, err)
	}
}

func handleDBError(c *gin.Context, err error) {
	if errors.Is(err, types.ErrRecordNotExist) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	_ = c.AbortWithError(http.StatusInternalServerError, err)
}

// invalidError is of a change that would leave something invalid.
type invalidError struct{ error }

// invalidStatus is 400 for a name that no path can have and for an address that is no
// host, else 422.
func invalidStatus(err error) int {
	if errors.Is(err, model.ErrNameNotInPath) || errors.Is(err, model.ErrRegistryNotAHost) {
		return http.StatusBadRequest
	}
	return http.StatusUnprocessableEntity
}

// patchSecret is the change of a secret that a request asks for.
func patchSecret(in *model.SecretPatch) func(*model.Secret) error {
	return func(secret *model.Secret) error {
		if in.Value != nil && *in.Value != "" {
			secret.Value, secret.NewValue = *in.Value, true
		}
		if in.Events != nil {
			secret.Events = in.Events
		}
		if in.Images != nil {
			secret.Images = in.Images
		}
		if in.Note != nil {
			secret.Note = *in.Note
		}
		if err := secret.Validate(); err != nil {
			return invalidError{err}
		}
		return nil
	}
}

// registryAddress is that of the path as it is stored: a host is the same in upper and
// lower case.
func registryAddress(c *gin.Context) string { return strings.ToLower(c.Param("registry")) }

// patchRegistry is the change of a registry that a request asks for.
func patchRegistry(in *model.Registry) func(*model.Registry) error {
	return func(registry *model.Registry) error {
		if address := strings.ToLower(in.Address); address != "" && address != registry.Address {
			if in.Password == "" { // that of one registry is not for another
				return invalidError{errors.New("password: another address needs it given anew")}
			}
			registry.Address = address
		}
		if in.Username != "" {
			registry.Username = in.Username
		}
		if in.Password != "" {
			registry.Password, registry.NewPassword = in.Password, true
		}
		if err := registry.Validate(); err != nil {
			return invalidError{err}
		}
		return nil
	}
}

// handleUpdateErrorf answers 404 for what was deleted meanwhile, 422 with what is
// wrong for a change that is invalid (400 for what invalidStatus tells), and with the
// text 409 for one to what there is already, else 500.
func handleUpdateErrorf(c *gin.Context, err error, format string, args ...any) {
	if errors.Is(err, types.ErrRecordNotExist) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	status := http.StatusInternalServerError
	if invalid, ok := errors.AsType[invalidError](err); ok {
		c.String(invalidStatus(invalid.error), "%s", invalid)
		return
	}
	if errors.Is(err, types.ErrInsertDuplicateDetected) {
		status = http.StatusConflict
	}
	c.String(status, format, args...)
}

// refreshUser refreshes the forge token of the user, if the forge has a
// refresh token: the current access token may be stale, so it is refreshed
// before the job is dispatched. An error if the user's forge cannot be
// found.
func refreshUser(c *gin.Context, user *model.User) error {
	_forge, err := server.Config.Services.Manager.ForgeFromUser(user)
	if err != nil {
		log.Error().Err(err).Msg("Cannot get forge from user")
		return err
	}
	forge.Refresh(c, _forge, store.FromContext(c), user)
	return nil
}

// pipelineDeleteAllowed checks if the given pipeline can be deleted based on its status.
// It returns a bool indicating if delete is allowed, and the pipeline's status.
func pipelineDeleteAllowed(pl *model.Pipeline) bool {
	switch pl.Status {
	case model.StatusRunning, model.StatusPending, model.StatusBlocked:
		return false
	}

	return true
}
