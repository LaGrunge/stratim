// Copyright 2023 Woodpecker Authors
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

package datastore

import (
	"encoding/json"
	"errors"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

func (s storage) ServerConfigGet(key string) (string, error) {
	config := new(model.ServerConfig)
	err := wrapGet(s.engine.ID(key).Get(config))
	if err != nil {
		return "", err
	}

	return config.Value, nil
}

func (s storage) ServerConfigSet(key, value string) error {
	return retryWrite(func() error {
		config := &model.ServerConfig{Key: key}

		sess := s.engine.NewSession()
		defer sess.Close()
		if err := sess.Begin(); err != nil {
			return err
		}

		count, err := sess.Count(config)
		if err != nil {
			return err
		}

		config.Value = value

		if count == 0 {
			err = wrapInsert(sess.Insert(config))
		} else {
			err = wrapUpdate(sess.Where("`key` = ?", config.Key).Cols("value").Update(config))
		}
		if err != nil {
			return err
		}

		return sess.Commit()
	})
}

func (s storage) BackfillGet(key string) (model.Backfill, error) {
	var progress model.Backfill
	value, err := s.ServerConfigGet(key)
	if errors.Is(err, types.ErrRecordNotExist) {
		return progress, nil
	}
	if err != nil {
		return progress, err
	}
	return progress, json.Unmarshal([]byte(value), &progress)
}

func (s storage) BackfillSet(key string, progress model.Backfill) error {
	value, err := json.Marshal(progress)
	if err != nil {
		return err
	}
	return s.ServerConfigSet(key, string(value))
}

func (s storage) ServerConfigDelete(key string) error {
	config := &model.ServerConfig{
		Key: key,
	}

	return retryWrite(func() error {
		return wrapDelete(s.engine.Delete(config))
	})
}
