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

package setup

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServerOf(t *testing.T) {
	t.Setenv("STRATIM_INSECURE_HTTP", "")
	never := func() (string, error) { return "", errors.New("asked") }

	got, err := serverOf("ci.example.com", never)
	require.NoError(t, err)
	assert.Equal(t, "https://ci.example.com", got, "https unless it says otherwise")

	got, err = serverOf("http://localhost:8000", never)
	require.NoError(t, err)
	assert.Equal(t, "http://localhost:8000", got, "http on this machine")

	_, err = serverOf("http://ci.example.com", never)
	assert.ErrorContains(t, err, "is not https", "a remote http server is never saved")

	got, err = serverOf("", func() (string, error) { return "ci.example.com", nil })
	require.NoError(t, err)
	assert.Equal(t, "https://ci.example.com", got, "asked for")

	_, err = serverOf("", func() (string, error) { return "http://ci.example.com", nil })
	assert.ErrorContains(t, err, "is not https", "the server asked for is checked as well")

	_, err = serverOf("", func() (string, error) { return "", nil })
	assert.ErrorContains(t, err, "cannot be empty")
}
