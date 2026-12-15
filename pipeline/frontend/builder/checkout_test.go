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

package builder

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

// fakeCheckout resolves every checkout to a commit of its repository and
// ref, and counts what it was asked.
type fakeCheckout struct {
	asked [][]yaml_types.Checkout
	err   error
}

func (f *fakeCheckout) Resolve(checkouts []yaml_types.Checkout) ([]ResolvedCheckout, error) {
	f.asked = append(f.asked, checkouts)
	if f.err != nil {
		return nil, f.err
	}
	var resolved []ResolvedCheckout
	for _, c := range checkouts {
		ref := c.Ref
		if ref == "" {
			ref = "main"
		}
		resolved = append(resolved, ResolvedCheckout{
			Name: c.EnvName(), Repo: c.Repo, Ref: ref, SHA: "sha-of-" + c.Repo + "@" + ref,
			Remote: "https://forge/" + c.Repo + ".git",
		})
	}
	return resolved, nil
}

const checkoutConfig = `
when:
  event: manual
skip_clone: true
params:
  SERVER_REF: '11.8'
checkout:
  - repo: MariaDB/server
    ref: ${SERVER_REF}
  - repo: o/tools
    name: t
steps:
  - name: build
    image: alpine
    commands: [echo]
  - name: publish
    image: plugins/s3
    settings: { target: x }
`

func buildCheckout(t *testing.T, resolver CheckoutResolver, config string, listOnly bool) ([]*Item, error) {
	t.Helper()
	m := &testMetadata{pipelineEvent: "manual", branch: "main"}
	b := PipelineBuilder{
		GetWorkflowMetadata: m.GetWorkflowMetadata,
		RepoTrusted:         &metadata.TrustedConfiguration{},
		Yamls:               []*YamlFile{{Name: ".woodpecker.yaml", Data: []byte(config)}},
		Checkout:            resolver,
		ListOnly:            listOnly,
	}
	return b.Build()
}

func TestCheckoutEnviron(t *testing.T) {
	t.Parallel()
	f := &fakeCheckout{}
	items, err := buildCheckout(t, f, checkoutConfig, false)
	require.NoError(t, err)
	require.Len(t, f.asked, 1)
	assert.Equal(t, "11.8", f.asked[0][0].Ref, "a parameter in ref is substituted before it is resolved")
	steps := stepsByName(items)
	for _, name := range []string{"build", "publish"} {
		env := steps[name].Environment
		assert.Equal(t, "sha-of-MariaDB/server@11.8", env["CI_CHECKOUT_SERVER_SHA"], name)
		assert.Equal(t, "11.8", env["CI_CHECKOUT_SERVER_REF"], name)
		assert.Equal(t, "https://forge/MariaDB/server.git", env["CI_CHECKOUT_SERVER_REMOTE"], name)
		assert.Equal(t, "MariaDB/server", env["CI_CHECKOUT_SERVER_REPO"], name)
		assert.Equal(t, "sha-of-o/tools@main", env["CI_CHECKOUT_T_SHA"], "%s: the pipeline's branch by the rule", name)
	}
}

func TestCheckoutNotResolved(t *testing.T) {
	t.Parallel()
	f := &fakeCheckout{}
	_, err := buildCheckout(t, f, checkoutConfig, true)
	require.False(t, pipeline_errors.HasBlockingErrors(err), "%v", err)
	assert.Empty(t, f.asked, "listing the workflows resolves nothing")

	_, err = buildCheckout(t, f, "when:\n  event: push\n"+checkoutConfig[len("\nwhen:\n  event: manual\n"):], false)
	require.False(t, pipeline_errors.HasBlockingErrors(err), "%v", err)
	assert.Empty(t, f.asked, "a workflow that does not run resolves nothing")
}

func TestCheckoutFails(t *testing.T) {
	t.Parallel()
	_, err := buildCheckout(t, &fakeCheckout{err: errors.New("ref 12.0 not found in MariaDB/server")}, checkoutConfig, false)
	require.Error(t, err)
	assert.True(t, pipeline_errors.HasBlockingErrors(err), "the pipeline does not run on another revision")
	assert.ErrorContains(t, err, "workflow 'woodpecker': checkout: ref 12.0 not found in MariaDB/server")
}

func TestCheckoutWithoutServer(t *testing.T) {
	t.Parallel()
	items, err := buildCheckout(t, nil, checkoutConfig, false)
	require.Error(t, err)
	assert.False(t, pipeline_errors.HasBlockingErrors(err), "a warning: a local run goes on")
	assert.ErrorContains(t, err, "checkout is resolved by the server")
	assert.NotContains(t, stepsByName(items)["build"].Environment, "CI_CHECKOUT_SERVER_SHA")
}

// TestCheckoutMatrix: every axis of a matrix gets the checkout.
func TestCheckoutMatrix(t *testing.T) {
	t.Parallel()
	f := &fakeCheckout{}
	items, err := buildCheckout(t, f, `
when:
  event: manual
skip_clone: true
matrix:
  OS: [noble, trixie]
checkout:
  - repo: MariaDB/server
steps:
  - name: build
    image: alpine
    commands: [echo]
`, false)
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Len(t, f.asked, 2, "asked per axis; the server's resolver answers once")
	for _, item := range items {
		env := item.Config.Stages[0].Steps[0].Environment
		assert.Equal(t, "sha-of-MariaDB/server@main", env["CI_CHECKOUT_SERVER_SHA"], item.Workflow.Environ)
	}
}
