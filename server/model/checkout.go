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

package model

// Checkout rules: how the revision of a checkout was chosen.
const (
	// CheckoutRuleCommit is a commit the workflow names.
	CheckoutRuleCommit = "commit"
	// CheckoutRuleRef is a branch the workflow names.
	CheckoutRuleRef = "ref"
	// CheckoutRuleSameBranch is the pipeline's branch, which the
	// repository has too.
	CheckoutRuleSameBranch = "same_branch"
	// CheckoutRuleFallback is the workflow's fallback branch.
	CheckoutRuleFallback = "fallback"
	// CheckoutRuleDefault is the repository's default branch.
	CheckoutRuleDefault = "default"
)

// CheckoutRepo is a repository a pipeline checks out beside its own, at
// the revision the server resolved when the pipeline was created: every
// workflow and restart of the pipeline gets that one.
type CheckoutRepo struct {
	// Name is the name the steps' variables have of it, as the first
	// workflow that asked named it.
	Name string `json:"name"`
	// Repo is owner/name.
	Repo string `json:"repo"`
	// Ref and Fallback are what the workflow asked: with Repo, they are
	// what the revision is resolved once for.
	Ref      string `json:"ref,omitempty"`
	Fallback string `json:"fallback,omitempty"`
	// Branch is the branch taken; none for a commit asked for.
	Branch string `json:"branch,omitempty"`
	// Rule is how the revision was chosen, see CheckoutRuleCommit.
	Rule string `json:"rule"`
	SHA  string `json:"sha"`
	// Remote is the URL to clone.
	Remote string `json:"remote"`
	// PrevSHA and PrevNumber are the revision of the same repository and
	// branch the previous pipeline of the line had (the same pull request,
	// cron, or branch and event); none if it had none.
	PrevSHA    string `json:"prev_sha,omitempty"`
	PrevNumber int64  `json:"prev_number,omitempty"`
	// Moved is a revision other than the previous pipeline's.
	Moved bool `json:"moved,omitempty"`
}

// SameAsk tells whether c was resolved for what repo, ref and fallback ask.
func (c *CheckoutRepo) SameAsk(repo, ref, fallback string) bool {
	return c.Repo == repo && c.Ref == ref && c.Fallback == fallback
}
