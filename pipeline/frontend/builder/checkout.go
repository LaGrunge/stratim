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
	"fmt"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	yaml_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/types"
)

// CheckoutResolver gives the revisions of a workflow's checkouts. The
// server's resolves each repository and ref once a pipeline: every
// workflow, matrix axis and restart of it gets the same.
type CheckoutResolver interface {
	Resolve(checkouts []yaml_types.Checkout) ([]ResolvedCheckout, error)
}

// ResolvedCheckout is a checkout at the revision the server resolved: what
// the steps get of it. The builder knows no model of the server's, which
// keeps more of it.
type ResolvedCheckout struct {
	// Name is the checkout's part of the steps' variables.
	Name string
	// Repo is owner/name.
	Repo string
	// Ref is the branch taken, or the commit asked for.
	Ref string
	// SHA is the commit.
	SHA string
	// Remote is the URL to clone.
	Remote string
}

// CheckoutEnviron gives the steps' variables of the checkouts:
// CI_CHECKOUT_<NAME>_SHA, _REF, _REMOTE and _REPO.
func CheckoutEnviron(resolved []ResolvedCheckout) map[string]string {
	env := make(map[string]string, 4*len(resolved))
	for _, c := range resolved {
		prefix := yaml_types.CheckoutEnvPrefix(c.Name)
		env[prefix+"SHA"] = c.SHA
		env[prefix+"REF"] = c.Ref
		env[prefix+"REMOTE"] = c.Remote
		env[prefix+"REPO"] = c.Repo
	}
	return env
}

// checkoutError is the PipelineError of a checkout that is not resolved, with the
// cause for those who tell an outage from a config that is wrong.
type checkoutError struct {
	*pipeline_errors.PipelineError
	cause error
}

func (e *checkoutError) Unwrap() []error { return []error{e.PipelineError, e.cause} }

// resolveCheckout gives the steps' variables of the workflow's checkouts;
// none, with a warning, where no server resolves them (a local exec).
func (b *PipelineBuilder) resolveCheckout(checkouts []yaml_types.Checkout, name string) (map[string]string, error) {
	if len(checkouts) == 0 {
		return nil, nil
	}
	if b.Checkout == nil {
		return nil, &pipeline_errors.PipelineError{
			Type:      pipeline_errors.PipelineErrorTypeGeneric,
			IsWarning: true,
			Message:   fmt.Sprintf("workflow '%s': checkout is resolved by the server: its steps get no CI_CHECKOUT_ variables here", name),
		}
	}
	resolved, err := b.Checkout.Resolve(checkouts)
	if err != nil {
		if perr, ok := errors.AsType[*pipeline_errors.PipelineError](err); ok {
			return nil, perr
		}
		return nil, &checkoutError{PipelineError: &pipeline_errors.PipelineError{
			Type:    pipeline_errors.PipelineErrorTypeGeneric,
			Message: fmt.Sprintf("workflow '%s': checkout: %s", name, err),
		}, cause: err}
	}
	return CheckoutEnviron(resolved), nil
}
