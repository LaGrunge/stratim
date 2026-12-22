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

package blob

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strings"
)

// idKey is the object that has the ID of a store.
const idKey = "store-id"

// maxIDLen is longer than any ID.
const maxIDLen = 64

// ID is what tells a store from others: a random name, written into it when it
// is first asked for. A store moved with its objects keeps it, and an empty one
// under the name of one lost has another: what the database knows to be in a
// store it knows by this.
func ID(ctx context.Context, s Store) (string, error) {
	id, err := readID(ctx, s)
	if !errors.Is(err, ErrNotFound) {
		return id, err
	}
	text := strings.ToLower(rand.Text())
	// of two servers that start at once one writes it
	_, err = s.Put(ctx, idKey, strings.NewReader(text), int64(len(text)), PutOptions{IfAbsent: true})
	if err != nil && !errors.Is(err, ErrExists) {
		return "", err
	}
	return readID(ctx, s)
}

func readID(ctx context.Context, s Store) (string, error) {
	r, _, err := s.Get(ctx, idKey, Range{})
	if err != nil {
		return "", err
	}
	defer r.Close()
	text, err := io.ReadAll(io.LimitReader(r, maxIDLen+1))
	if err != nil {
		return "", err
	}
	if len(text) == 0 || len(text) > maxIDLen || !validSegment(string(text)) {
		return "", fmt.Errorf("the object %s of the store does not have its ID: without it what is in the store is written anew", idKey)
	}
	return string(text), nil
}
