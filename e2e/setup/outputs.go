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

package setup

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/file"
	blob_s3 "go.woodpecker-ci.org/woodpecker/v3/server/blob/s3"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/outputs"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
)

// S3EndpointEnv names the variable that has the outputs of steps kept in an S3
// service, with its credentials in the variables of AWS, not in a directory.
const S3EndpointEnv = "STRATIM_TEST_S3_ENDPOINT"

// newBlobs makes the blob store of a server.
func newBlobs(ctx context.Context, t *testing.T) blob.Store {
	t.Helper()
	endpoint := os.Getenv(S3EndpointEnv)
	if endpoint == "" {
		s, err := file.New(t.TempDir())
		require.NoError(t, err)
		t.Cleanup(func() { s.Close() })
		return s
	}
	const bucket = "stratim-test"
	conf, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion("us-east-1"))
	require.NoError(t, err)
	client := s3.NewFromConfig(conf, func(o *s3.Options) { o.BaseEndpoint, o.UsePathStyle = &endpoint, true })
	_, err = client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)})
	if _, owned := errors.AsType[*types.BucketAlreadyOwnedByYou](err); !owned {
		require.NoError(t, err)
	}
	s, err := blob_s3.New(ctx, blob_s3.Options{Bucket: bucket, Prefix: "e2e/" + strings.ToLower(rand.Text()), Endpoint: endpoint, PathStyle: true})
	require.NoError(t, err)
	return s
}

// newOutputs keeps the outputs of steps with the limits a server has.
func newOutputs(t *testing.T, s store.Store, blobs blob.Store, expired *atomic.Bool) *outputs.Service {
	t.Helper()
	const gib5 = 5 << 30
	service, err := outputs.New(agingStore{s, expired}, s, blobs, outputs.Options{
		MaxStep: gib5, MaxFile: gib5, MaxFiles: 2000, Keep: 14 * 24 * time.Hour, ReadTimeout: 2 * time.Minute, //nolint:mnd
	})
	require.NoError(t, err)
	if os.Getenv(S3EndpointEnv) != "" {
		// as the server does (cmd/server), for the links: they are used once
		// they were tried out, before the first sweep is queued
		tried := make(sweeps, 1)
		go service.Run(t.Context(), tried)
		<-tried
	}
	return service
}

// agingStore has all outputs expired once it is told.
type agingStore struct {
	store.OutputStore
	expired *atomic.Bool
}

func (a agingStore) OutputGet(id int64) (*model.StepOutput, error) {
	o, err := a.OutputStore.OutputGet(id)
	if err == nil && a.expired.Load() {
		o.Expires = 1
	}
	return o, err
}

func (a agingStore) OutputsOfStep(stepID int64) ([]*model.StepOutput, error) {
	outputs, err := a.OutputStore.OutputsOfStep(stepID)
	for _, o := range outputs {
		if a.expired.Load() {
			o.Expires = 1
		}
	}
	return outputs, err
}

// ExpireOutputs has the time of all outputs over for the agents.
func (env *ServerEnv) ExpireOutputs() { env.outputsExpired.Store(true) }

// sweeps takes the jobs of an outputs.Service, and runs none.
type sweeps chan struct{}

func (s sweeps) Enqueue(string, string, any, time.Duration) (bool, error) {
	select {
	case s <- struct{}{}:
	default:
	}
	return true, nil
}

// GetOutput asks the API for what is at the path below the outputs of a step, as
// the fixture owner; the caller closes it.
func (env *ServerEnv) GetOutput(t *testing.T, stepID int64, path string) io.ReadCloser {
	t.Helper()
	to := env.APIURL(t) + "/api/v2/steps/" + strconv.FormatInt(stepID, 10) + "/outputs/" + (&url.URL{Path: path}).EscapedPath()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, to, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+env.OwnerToken(t))
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, path)
	return resp.Body
}
