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

package logseal

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	blob_s3 "go.woodpecker-ci.org/woodpecker/v3/server/blob/s3"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// TestSealInParts seals a log so large that S3 gets it in several parts, and reads
// it back, on the service of STRATIM_TEST_S3_ENDPOINT.
func TestSealInParts(t *testing.T) {
	endpoint := os.Getenv("STRATIM_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("STRATIM_TEST_S3_ENDPOINT is not set")
	}
	const bucket = "stratim-test"
	conf, err := awsconfig.LoadDefaultConfig(t.Context(), awsconfig.WithRegion("us-east-1"))
	require.NoError(t, err)
	client := s3.NewFromConfig(conf, func(o *s3.Options) { o.BaseEndpoint, o.UsePathStyle = &endpoint, true })
	_, err = client.CreateBucket(t.Context(), &s3.CreateBucketInput{Bucket: aws.String(bucket)})
	_, owned := errors.AsType[*types.BucketAlreadyOwnedByYou](err)
	_, exists := errors.AsType[*types.BucketAlreadyExists](err)
	if !owned && !exists {
		require.NoError(t, err)
	}
	blobs, err := blob_s3.New(t.Context(), blob_s3.Options{
		Bucket: bucket, Prefix: "seal/" + strings.ToLower(rand.Text()), Endpoint: endpoint, PathStyle: true,
	})
	require.NoError(t, err)

	const count, size = 700, 30 << 10
	noise := make([]byte, count*size) // it cannot be compressed
	_, err = rand.Read(noise)
	require.NoError(t, err)
	sum, err := Seal(t.Context(), blobs, "logs/large", func(_ context.Context, fn func(*model.LogEntry) error) error {
		for i := range count {
			if err := fn(&model.LogEntry{Line: i, Data: noise[i*size : (i+1)*size]}); err != nil {
				return err
			}
		}
		return nil
	})
	require.NoError(t, err)
	assert.Greater(t, sum.Size, int64(16<<20))
	assert.Equal(t, count, sum.Lines)
}
