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

package view

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// TestCheckoutView: the revisions a pipeline checks out, without the clone
// URL, which the steps get, nor what the workflow asked.
func TestCheckoutView(t *testing.T) {
	p := &model.Pipeline{Checkout: []*model.CheckoutRepo{
		{
			Name: "SERVER", Repo: "MariaDB/server", Ref: "", Fallback: "11.8", Branch: "11.8", Rule: model.CheckoutRuleFallback,
			SHA: "abc", Remote: "https://github.com/MariaDB/server.git", PrevSHA: "def", PrevNumber: 41, Moved: true,
		},
		nil,
	}}
	v := newPipelineView(&model.Repo{FullName: "o/r"}, p, pipelineInputs{})
	assert.Equal(t, []CheckoutView{{
		Name: "SERVER", Repo: "MariaDB/server", Branch: "11.8", Rule: "fallback", SHA: "abc", PrevSHA: "def", PrevNumber: 41, Moved: true,
	}}, v.Checkout)

	data, err := json.Marshal(newPipelineView(&model.Repo{FullName: "o/r"}, &model.Pipeline{}, pipelineInputs{}))
	require.NoError(t, err)
	assert.NotContains(t, string(data), "checkout", "a pipeline without one tells none")
}
