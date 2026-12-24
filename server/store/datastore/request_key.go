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

package datastore

import (
	"errors"

	"xorm.io/xorm"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func (s storage) RequestKeyFind(hash string) (*model.RequestKey, error) {
	key := new(model.RequestKey)
	return key, wrapGet(s.engine.Where("hash = ?", hash).Get(key))
}

func (s storage) RequestKeyDelete(hash string, pipelineID int64) error {
	return retryWrite(func() error {
		_, err := s.engine.Where("hash = ? AND pipeline_id = ?", hash, pipelineID).Delete(new(model.RequestKey))
		return err
	})
}

func (s storage) RequestKeysDeleteBefore(created int64) error {
	return retryWrite(func() error {
		_, err := s.engine.Where("created < ?", created).Delete(new(model.RequestKey))
		return err
	})
}

// insertRequestKey stores the request that makes the pipeline, if it has a key, in the
// transaction that stores the pipeline.
func insertRequestKey(sess *xorm.Session, pipeline *model.Pipeline) error {
	if pipeline.Request == nil {
		return nil
	}
	pipeline.Request.PipelineID = pipeline.ID
	err := wrapInsert(sess.Insert(pipeline.Request))
	if errors.Is(err, types.ErrInsertDuplicateDetected) {
		return types.ErrRequestMade // tried again it would be there still
	}
	return err
}
