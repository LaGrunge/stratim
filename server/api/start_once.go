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
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/router/middleware/session"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// answerStart makes a pipeline and answers with it, as API v1 does: with an
// Idempotency-Key once for the key, see IdempotencyKeys. The fingerprint tells the
// request from others with the key.
func answerStart(c *gin.Context, keys IdempotencyKeys, fingerprint string, create CreateOnce) {
	_store := store.FromContext(c)
	key := c.GetHeader(IdempotencyKeyHeader)
	if len(key) > idempotencyKeyMaxLen {
		c.String(http.StatusBadRequest, "Idempotency-Key: want at most %d bytes", idempotencyKeyMaxLen)
		return
	}
	var id int64
	var err error
	if key == "" {
		id, err = create(nil)
	} else {
		var replayed bool
		id, replayed, err = keys.Do(c.Request.Context(), _store, principalOf(session.PrincipalOf(c)), key, fingerprint, create)
		if replayed {
			c.Header("Idempotent-Replayed", "true")
		}
	}
	if told, ok := errors.AsType[*view.Error](err); ok && told.Kind != view.Overloaded {
		// of the key: used for another request, or nobody knows whether it started
		status := http.StatusConflict
		if told.Kind == view.Timeout {
			status = http.StatusGatewayTimeout
		}
		c.String(status, "%s", told)
		return
	}
	if err != nil {
		handlePipelineErr(c, err)
		return
	}
	pl, err := _store.GetPipeline(id)
	if err == nil {
		pl.Workflows, err = _store.WorkflowGetTree(pl)
	}
	if err != nil {
		answerUnread(c, id, err)
		return
	}
	c.JSON(http.StatusOK, pl.ToAPIModel())
}

// answerUnread answers a start whose pipeline is made but cannot be read: not with an
// error that tells that it is not.
func answerUnread(c *gin.Context, id int64, err error) {
	log.Error().Err(err).Int64("pipeline_id", id).Msg("cannot read the pipeline that was started")
	c.String(http.StatusGatewayTimeout, "a pipeline was started, but cannot be read")
}
