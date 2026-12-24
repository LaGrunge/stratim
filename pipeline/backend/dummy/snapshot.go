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

//go:build test

package dummy

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"math/rand/v2"
	"path"
	"strings"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/snapshot"
)

// File is one a step of the dummy leaves, see EnvKeyStepFiles.
type File struct {
	// Path is relative to the working directory of the workflow.
	Path    string `json:"path"`
	Content string `json:"content,omitempty"`
	// Size is how many bytes of what looks random it has instead.
	Size int64 `json:"size,omitempty"`
	// Count is how many such files there are, with a number after the path.
	Count int `json:"count,omitempty"`
	// Link makes it a symbolic link.
	Link bool `json:"link,omitempty"`
}

// StopStep implements snapshot.Backend.
func (e *dummy) StopStep(_ context.Context, step *backend_types.Step, taskUUID string) error {
	if started := e.started(taskUUID, step.UUID); started != nil {
		started.stop(nil)
	}
	return nil
}

// Snapshot implements snapshot.Backend.
func (e *dummy) Snapshot(ctx context.Context, step *backend_types.Step, taskUUID string, req snapshot.Request) (snapshot.Snapshot, error) {
	if _, there := e.kv.Load(stepKey(taskUUID, step.UUID)); !there {
		return nil, fmt.Errorf("the files of step %s are gone", step.UUID)
	}
	var files []File
	if text := step.Environment[EnvKeyStepFiles]; text != "" {
		if err := json.Unmarshal([]byte(text), &files); err != nil {
			return nil, err
		}
	}
	return snapshot.Copy(ctx, req, func(_ context.Context, root snapshot.Root, visit snapshot.Visit) error {
		if root.FromBase {
			return snapshot.ErrOutside
		}
		for _, file := range files {
			for i := range max(file.Count, 1) {
				entry := file.entry(i)
				if root.Path != "." && entry.Path != root.Path && !strings.HasPrefix(entry.Path, root.Path+"/") {
					continue
				}
				if _, err := visit(entry); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (f File) entry(i int) snapshot.Entry {
	entry := snapshot.Entry{Path: path.Clean(f.Path), Mode: 0o644, Size: int64(len(f.Content)), Content: strings.NewReader(f.Content)}
	if f.Count > 0 {
		entry.Path += fmt.Sprint(i)
	}
	if f.Size > 0 {
		entry.Size, entry.Content = f.Size, io.LimitReader(random(entry.Path), f.Size)
	}
	if f.Link {
		entry.Mode |= fs.ModeSymlink
	}
	return entry
}

// random gives the same bytes for the same name.
func random(name string) io.Reader {
	h := fnv.New64a()
	_, _ = h.Write([]byte(name))
	var seed [32]byte
	copy(seed[:], fmt.Sprintf("%032d", h.Sum64()))
	return rand.NewChaCha8(seed)
}
