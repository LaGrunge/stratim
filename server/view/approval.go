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

package view

import (
	"errors"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/metadata"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline/line"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// ApprovalView tells why a pipeline does not run, or did not, until somebody who
// may push to its repo approves it: the setting approval.required_for as it was
// when the pipeline was made.
type ApprovalView struct {
	// RequiredFor are the pipelines that wait: forks, pull_requests or all_events.
	RequiredFor string `json:"required_for"`
	// Level is where that was set, repo, org, or default when nobody set it and the
	// server decides, and SetBy the name of the repo or
	// the organization.
	Level string `json:"level"`
	SetBy string `json:"set_by,omitempty"`
	// Reason is why this one waits, a sentence for people.
	Reason string `json:"reason"`
	// ChangesURL is the page of the forge with what is approved: all that the commit
	// of the pipeline changes against the branch it goes into, or its pull request.
	// With LastCommitOnly it is of that commit alone, and there may be more before it.
	ChangesURL     string `json:"changes_url,omitempty"`
	LastCommitOnly bool   `json:"last_commit_only,omitempty"`
	// NewerPipeline is the number of one that takes the place of a pipeline that
	// waits, which cannot be approved any more. Told of a pipeline read by itself.
	NewerPipeline int64 `json:"newer_pipeline,omitempty"`
	// NewerCommit is the newest commit of the pull request when the pipeline waits
	// and is of an older one: it cannot be approved any more. Told of a pipeline read
	// by itself, as far as the server knows; the forge is asked at the approval.
	NewerCommit string `json:"newer_commit,omitempty"`
	// By approved it, or declined it if its status is declined, at At.
	By string `json:"by,omitempty"`
	At string `json:"at,omitempty"`
} //	@name	ApprovalView

func approvalOf(l repoLinks, repo *model.Repo, p *model.Pipeline) *ApprovalView {
	if p.Approval == nil {
		return nil
	}
	v := &ApprovalView{
		RequiredFor: string(p.Approval.RequiredFor), Level: string(p.Approval.Level),
		Reason: ApprovalReason(p.Approval.RequiredFor), By: p.Reviewer, At: TimeAt(p.Reviewed),
	}
	switch p.Approval.Level {
	case model.SettingsOrg:
		v.SetBy = repo.Owner
	case model.SettingsRepo:
		v.SetBy = repo.FullName
	}
	v.changes(l, repo, p)
	return v
}

// changes tells where to see what is approved.
func (v *ApprovalView) changes(l repoLinks, repo *model.Repo, p *model.Pipeline) {
	if p.Commit == "" {
		return
	}
	number := p.AnyPullNumber()
	hasPage := number != 0 && l.pullURL != nil
	// whatever the event is now: a deployment made out of a pull request is of it still
	_, target := metadata.SourceTargetBranches(p.Refspec)
	switch {
	case hasPage && p.Event == model.EventPullClosed:
		// once merged, its branch has nothing the other has not
		v.ChangesURL = l.pullURL(repo, number)
	case target != "" && l.compareURL != nil:
		v.ChangesURL = l.compareURL(repo, target, p.Commit)
	case hasPage:
		v.ChangesURL = l.pullURL(repo, number)
	case l.commitURL != nil:
		v.ChangesURL, v.LastCommitOnly = l.commitURL(repo, p.Commit), true
	}
}

// outdated tells of a pipeline that waits for an approval what took its place.
func (v *ApprovalView) outdated(st store.Store, repo *model.Repo, p *model.Pipeline) {
	if v == nil || p.Status != model.StatusBlocked {
		return
	}
	var newer *model.Pipeline
	is, err := store.SettingsOf(st, repo)
	if err == nil {
		newer, err = line.Newer(st, repo, is, p)
	}
	if err != nil {
		log.Error().Err(err).Int64("pipeline", p.ID).Msg("view: cannot read whether a pipeline is newer than one that waits for an approval")
	}
	if newer != nil {
		v.NewerPipeline = newer.Number
	}
	v.NewerCommit = newerCommit(st, repo, p)
}

// newerCommit is the head of the pull request of a pipeline that waits for an
// approval, "" unless the server read since it was made that it is another commit. A
// restart is of the commit of the first of its chain, as old as that.
func newerCommit(st store.Store, repo *model.Repo, p *model.Pipeline) string {
	// that of a merged one may be of the base, whose commits are not the head's
	if model.PullRequestOf(model.EventPull, p.Ref) == "" {
		return ""
	}
	pull, err := st.PullFind(p.RepoID, p.AnyPullNumber())
	if err != nil {
		if !errors.Is(err, types.ErrRecordNotExist) {
			log.Error().Err(err).Int64("pipeline", p.ID).Msg("view: cannot read the pull request of a pipeline that waits for an approval")
		}
		return ""
	}
	if newerHead(pull, p, 0) == "" {
		return ""
	}
	made := p.Created
	if p.FirstNumber != 0 {
		first, err := st.GetPipelineNumber(repo, p.FirstNumber)
		switch {
		case err == nil:
			made = first.Created
		case !errors.Is(err, types.ErrRecordNotExist):
			log.Error().Err(err).Int64("pipeline", p.ID).Msg("view: cannot read the first pipeline of a restart that waits for an approval")
		}
	}
	return newerHead(pull, p, made)
}

// newerHead is the head of the pull request of a pipeline, whose commit was the newest
// at made: "" unless it was read since that it is another.
func newerHead(pull *model.Pull, p *model.Pipeline, made int64) string {
	if p.IsCommit(pull.HeadSHA) || pull.ForgeUpdatedAt <= made {
		return ""
	}
	return pull.HeadSHA
}

// ApprovalReason is why a pipeline waits by the setting, a sentence for people.
func ApprovalReason(mode model.ApprovalMode) string {
	switch mode {
	case model.RequireApprovalForks:
		return "It comes from a fork, and pipelines from forks wait."
	case model.RequireApprovalPullRequests:
		return "It is of a pull request, and those wait."
	default:
		return "All pipelines wait here but those of crons and those started by hand."
	}
}
