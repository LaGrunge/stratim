// Copyright 2026 LaGrunge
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

//go:build test

package runtime

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types/mocks"
	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
)

// slowImages is a backend that takes a while to tell the image of a step.
type slowImages struct {
	backend_types.Backend
	takes time.Duration
	asked time.Time
}

func (b *slowImages) ImageDigest(ctx context.Context, _ *backend_types.Step, _ string) string {
	b.asked = time.Now()
	select {
	case <-time.After(b.takes):
		return "sha256:abc"
	case <-ctx.Done():
		return ""
	}
}

// The digest of the image is read beside the step and waited for, but holds
// back a step that is to stop for a moment only.
func TestCompleteStepImageDigest(t *testing.T) {
	const runs = 10 * time.Second
	for name, c := range map[string]struct {
		takes, cancelAfter time.Duration
		ends               time.Duration
		want               string
	}{
		"read while it runs":        {takes: time.Second, ends: runs, want: "sha256:abc"},
		"read longer than it runs":  {takes: runs + time.Second, ends: runs + time.Second, want: "sha256:abc"},
		"canceled as it starts":     {takes: imageDigestGrace / 2, cancelAfter: time.Nanosecond, ends: imageDigestGrace / 2, want: "sha256:abc"},
		"canceled, no answer to it": {takes: time.Hour, cancelAfter: time.Second, ends: time.Second + imageDigestGrace},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				engine := mocks.NewMockBackend(t)
				engine.EXPECT().WaitStep(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
					func(ctx context.Context, _ *backend_types.Step, _ string) (*backend_types.State, error) {
						select {
						case <-time.After(runs):
							return &backend_types.State{Exited: true}, nil
						case <-ctx.Done():
							return nil, ctx.Err()
						}
					})
				engine.EXPECT().DestroyStep(mock.Anything, mock.Anything, mock.Anything).Return(nil)
				images := &slowImages{Backend: engine, takes: c.takes}
				ctx, cancel := context.WithCancelCause(t.Context())
				defer cancel(nil)
				if c.cancelAfter > 0 {
					time.AfterFunc(c.cancelAfter, func() { cancel(pipeline_errors.ErrCancel) })
				}
				r := New(&backend_types.Config{}, images, WithTracer(newTestTracer(t)), WithLogger(newTestLogger(t)), WithContext(ctx))

				step, began := dummyStep("s1"), time.Now()
				_, err := r.completeStep(t.Context(), r.ctx, step, func() {}, began.Unix())
				assert.NoError(t, err)
				assert.Equal(t, began, images.asked)
				assert.Equal(t, c.ends, time.Since(began).Truncate(time.Millisecond))
				got, _ := r.imageDigests.Load(step.UUID)
				assert.Equal(t, c.want, got)
			})
		})
	}
}
