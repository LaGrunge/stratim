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

package config_test

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	forge_types "go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/config"
	"go.woodpecker-ci.org/woodpecker/v3/shared/constant"
)

func TestFetch(t *testing.T) {
	t.Parallel()

	type file struct {
		name string
		data []byte
	}

	dummyData := []byte("TEST")

	testTable := []struct {
		name              string
		repoConfig        string
		files             []file
		expectedFileNames []string
		wantErr           bool
	}{
		{
			name:       "Default config - .woodpecker/",
			repoConfig: "",
			files: []file{{
				name: ".woodpecker/text.txt",
				data: dummyData,
			}, {
				name: ".woodpecker/release.yml",
				data: dummyData,
			}, {
				name: ".woodpecker/image.png",
				data: dummyData,
			}},
			expectedFileNames: []string{
				".woodpecker/release.yml",
			},
			wantErr: false,
		},
		{
			name:       "Default config with .yaml - .woodpecker/",
			repoConfig: "",
			files: []file{{
				name: ".woodpecker/text.txt",
				data: dummyData,
			}, {
				name: ".woodpecker/release.yaml",
				data: dummyData,
			}, {
				name: ".woodpecker/image.png",
				data: dummyData,
			}},
			expectedFileNames: []string{
				".woodpecker/release.yaml",
			},
			wantErr: false,
		},
		{
			name:       "Default config with .yaml, .yml mix - .woodpecker/",
			repoConfig: "",
			files: []file{{
				name: ".woodpecker/text.txt",
				data: dummyData,
			}, {
				name: ".woodpecker/release.yaml",
				data: dummyData,
			}, {
				name: ".woodpecker/other.yml",
				data: dummyData,
			}, {
				name: ".woodpecker/image.png",
				data: dummyData,
			}},
			expectedFileNames: []string{
				".woodpecker/release.yaml",
				".woodpecker/other.yml",
			},
			wantErr: false,
		},
		{
			name:       "Default config check .woodpecker.yaml before .woodpecker.yml",
			repoConfig: "",
			files: []file{{
				name: ".woodpecker.yaml",
				data: dummyData,
			}, {
				name: ".woodpecker.yml",
				data: dummyData,
			}},
			expectedFileNames: []string{
				".woodpecker.yaml",
			},
			wantErr: false,
		},
		{
			name:       "Override via API with custom config",
			repoConfig: "",
			files: []file{{
				name: ".woodpecker.yml",
				data: dummyData,
			}},
			expectedFileNames: []string{
				".woodpecker.yml",
			},
			wantErr: false,
		},
		{
			name:       "Use old config on 204 response",
			repoConfig: "",
			files: []file{{
				name: ".woodpecker.yaml",
				data: dummyData,
			}},
			expectedFileNames: []string{
				".woodpecker.yaml",
			},
			wantErr: false,
		},
		{
			name:              "Default config - Empty repo",
			repoConfig:        "",
			files:             []file{},
			expectedFileNames: []string{},
			wantErr:           true,
		},
		{
			name:       "Default config - Additional sub-folders",
			repoConfig: "",
			files: []file{{
				name: ".woodpecker/test.yml",
				data: dummyData,
			}, {
				name: ".woodpecker/sub-folder/config.yml",
				data: dummyData,
			}},
			expectedFileNames: []string{
				".woodpecker/test.yml",
			},
			wantErr: false,
		},
		{
			name:       "Default config - Additional none .yml files",
			repoConfig: "",
			files: []file{{
				name: ".woodpecker/notes.txt",
				data: dummyData,
			}, {
				name: ".woodpecker/image.png",
				data: dummyData,
			}, {
				name: ".woodpecker/test.yml",
				data: dummyData,
			}},
			expectedFileNames: []string{
				".woodpecker/test.yml",
			},
			wantErr: false,
		},
		{
			name:       "Default config - Empty Folder",
			repoConfig: "",
			files: []file{{
				name: ".woodpecker/.keep",
				data: dummyData,
			}, {
				name: ".woodpecker.yml",
				data: nil,
			}, {
				name: ".woodpecker.yaml",
				data: dummyData,
			}},
			expectedFileNames: []string{
				".woodpecker.yaml",
			},
			wantErr: false,
		},
		{
			name:       "Special config - folder (ignoring default files)",
			repoConfig: ".my-ci-folder/",
			files: []file{{
				name: ".woodpecker/test.yml",
				data: dummyData,
			}, {
				name: ".woodpecker.yml",
				data: dummyData,
			}, {
				name: ".woodpecker.yaml",
				data: dummyData,
			}, {
				name: ".my-ci-folder/test.yml",
				data: dummyData,
			}},
			expectedFileNames: []string{
				".my-ci-folder/test.yml",
			},
			wantErr: false,
		},
		{
			name:       "Special config - folder",
			repoConfig: ".my-ci-folder/",
			files: []file{{
				name: ".my-ci-folder/test.yml",
				data: dummyData,
			}},
			expectedFileNames: []string{
				".my-ci-folder/test.yml",
			},
			wantErr: false,
		},
		{
			name:       "Special config - subfolder",
			repoConfig: ".my-ci-folder/my-config/",
			files: []file{{
				name: ".my-ci-folder/my-config/test.yml",
				data: dummyData,
			}},
			expectedFileNames: []string{
				".my-ci-folder/my-config/test.yml",
			},
			wantErr: false,
		},
		{
			name:       "Special config - file",
			repoConfig: ".config.yml",
			files: []file{{
				name: ".config.yml",
				data: dummyData,
			}},
			expectedFileNames: []string{
				".config.yml",
			},
			wantErr: false,
		},
		{
			name:       "Special config - file inside subfolder",
			repoConfig: ".my-ci-folder/sub-folder/config.yml",
			files: []file{{
				name: ".my-ci-folder/sub-folder/config.yml",
				data: dummyData,
			}},
			expectedFileNames: []string{
				".my-ci-folder/sub-folder/config.yml",
			},
			wantErr: false,
		},
		{
			name:              "Special config - empty repo",
			repoConfig:        ".config.yml",
			files:             []file{},
			expectedFileNames: []string{},
			wantErr:           true,
		},
	}

	for _, tt := range testTable {
		t.Run(tt.name, func(t *testing.T) {
			repo := &model.Repo{Owner: "laszlocph", Name: "multipipeline"}

			f := new(mocks.MockForge)
			dirs := make(map[string][]*forge_types.FileMeta)
			for _, file := range tt.files {
				f.On("File", mock.Anything, mock.Anything, mock.Anything, mock.Anything, file.name).Once().Return(file.data, nil)
				path := filepath.Dir(file.name)
				if path != "." {
					dirs[path] = append(dirs[path], &forge_types.FileMeta{
						Name: file.name,
						Data: file.data,
					})
				}
			}

			for path, files := range dirs {
				f.On("Dir", mock.Anything, mock.Anything, mock.Anything, mock.Anything, path).Once().Return(files, nil)
			}

			// if the previous mocks do not match return not found errors
			f.On("File", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, fmt.Errorf("file not found"))
			f.On("Dir", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, fmt.Errorf("directory not found"))

			configFetcher := config.NewForgeRetryingAfter(
				time.Millisecond,
				time.Second*3,
				3,
				constant.DefaultConfigOrder,
				[]string{".yaml", ".yml"},
			)
			files, err := configFetcher.Fetch(
				t.Context(),
				f,
				&model.User{AccessToken: "xxx"},
				repo,
				tt.repoConfig,
				&model.Pipeline{Commit: "89ab7b2d6bfb347144ac7c557e638ab402848fee"},
				nil,
				false,
			)
			if tt.wantErr {
				require.Error(t, err, "expected an error")
			} else {
				require.NoError(t, err, "error fetching config")
			}

			matchingFiles := make([]string, len(files))
			for i := range files {
				matchingFiles[i] = files[i].Name
			}
			assert.ElementsMatch(t, tt.expectedFileNames, matchingFiles, "expected some other pipeline files")
		})
	}
}

func TestFetchRetriesWithBackoff(t *testing.T) {
	t.Parallel()

	f := mocks.NewMockForge(t)
	f.On("File", mock.Anything, mock.Anything, mock.Anything, mock.Anything, ".woodpecker.yaml").Twice().Return(nil, fmt.Errorf("forge unavailable"))
	f.On("File", mock.Anything, mock.Anything, mock.Anything, mock.Anything, ".woodpecker.yaml").Once().Return([]byte("steps: []"), nil)

	const base = 20 * time.Millisecond
	fetcher := config.NewForgeRetryingAfter(base, time.Second, 3, constant.DefaultConfigOrder, []string{".yaml", ".yml"})
	start := time.Now()
	files, err := fetcher.Fetch(t.Context(), f, &model.User{}, &model.Repo{}, ".woodpecker.yaml", &model.Pipeline{}, nil, false)
	require.NoError(t, err)
	require.Len(t, files, 1)
	assert.GreaterOrEqual(t, time.Since(start), 3*base, "waited base, then twice base")
}

func TestFetchStopsWaitingWithContext(t *testing.T) {
	t.Parallel()

	f := mocks.NewMockForge(t)
	f.On("File", mock.Anything, mock.Anything, mock.Anything, mock.Anything, ".woodpecker.yaml").Once().Return(nil, fmt.Errorf("forge unavailable"))

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	fetcher := config.NewForgeRetryingAfter(time.Hour, time.Second, 3, constant.DefaultConfigOrder, []string{".yaml", ".yml"})
	_, err := fetcher.Fetch(ctx, f, &model.User{}, &model.Repo{}, ".woodpecker.yaml", &model.Pipeline{}, nil, false)
	assert.ErrorContains(t, err, "forge unavailable", "the last failure, not a wait of an hour")
}

// TestFetchFromASlowForge: that the forge took too long is told as such, not as a config
// that is not there.
func TestFetchFromASlowForge(t *testing.T) {
	t.Parallel()

	slow := func(args mock.Arguments) {
		if ctx, ok := args.Get(0).(context.Context); ok {
			<-ctx.Done()
		}
	}
	// what an HTTP client gives then
	late := fmt.Errorf("Get \"https://forge.example/api\": %w", context.DeadlineExceeded)
	fetch := func(ctx context.Context, path string, timeout time.Duration, f *mocks.MockForge) error {
		_, err := config.NewForgeRetryingAfter(time.Millisecond, timeout, 2, constant.DefaultConfigOrder, []string{".yaml", ".yml"}).
			Fetch(ctx, f, &model.User{}, &model.Repo{}, path, &model.Pipeline{}, nil, false)
		return err
	}
	slowForge := func() *mocks.MockForge {
		f := new(mocks.MockForge)
		f.On("File", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(slow).Return(nil, late)
		f.On("Dir", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(slow).Return(nil, late)
		return f
	}

	for path, looked := range map[string]string{
		"":              "'.woodpecker/', '.woodpecker.yaml', '.woodpecker.yml', '.woodpecker.jsonnet'",
		"ci/build.yaml": "'ci/build.yaml'",
	} {
		err := fetch(t.Context(), path, 20*time.Millisecond, slowForge())
		require.EqualError(t, err, "the forge did not answer within 20ms, tried 2 times, when asked for "+looked+
			"; it may be overloaded: try again later. An admin can give it more time with WOODPECKER_FORGE_TIMEOUT")
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.NotErrorIs(t, err, &forge_types.ErrConfigNotFound{})
	}

	// who asked has no more time: that says nothing of the forge
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	err := fetch(ctx, "", time.Minute, slowForge())
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.NotErrorIs(t, err, &forge_types.ErrConfigTimeout{})

	// it did answer, at the last moment: there is none
	f := new(mocks.MockForge)
	f.On("File", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(slow).Return(nil, &forge_types.ErrConfigNotFound{})
	require.ErrorIs(t, fetch(t.Context(), "ci/build.yaml", 20*time.Millisecond, f), &forge_types.ErrConfigNotFound{})
}

func TestRetryDelay(t *testing.T) {
	t.Parallel()

	assert.Equal(t, time.Second, config.RetryDelay(time.Second, 1))
	assert.Equal(t, 2*time.Second, config.RetryDelay(time.Second, 2))
	assert.Equal(t, 8*time.Second, config.RetryDelay(time.Second, 4))
	assert.Equal(t, 10*time.Second, config.RetryDelay(time.Second, 5))
	assert.Equal(t, 10*time.Second, config.RetryDelay(time.Second, 40))
}
