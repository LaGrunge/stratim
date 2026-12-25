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

package webhook

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pipeline"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	store_types "go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// result is how an attempt at a delivery went.
type result struct {
	state model.WebhookDeliveryState
	// pipeline is the one made, if any.
	pipeline int64
	err      error
	// retry tells the attempt failed before a pipeline was stored: another
	// may succeed, until giveUp after the delivery was received.
	retry  bool
	giveUp time.Duration
	// queued tells the pipeline was made and its workflows queued.
	queued bool
}

func retry(err error) result { return result{err: err, retry: true, giveUp: giveUpAfter} }

func ignored(why string) result {
	return result{state: model.DeliveryIgnored, err: errors.New(why)}
}

func failed(err error) result { return result{state: model.DeliveryFailed, err: err} }

func ofAnother(repo *model.Repo) result {
	return failed(fmt.Errorf("the webhook is of another repo than %s, its token's", repo.FullName))
}

// process makes the pipeline of the delivery, as the forge parses it.
func (in *Inbox) process(ctx context.Context, d *model.WebhookDelivery) result {
	if d.PipelineID != 0 {
		// an attempt stored it and stopped
		return in.settleStored(ctx, d, false)
	}

	repo, err := in.store.GetRepo(d.RepoID)
	if errors.Is(err, store_types.ErrRecordNotExist) {
		return ignored("the repo was deleted")
	}
	if err != nil {
		return retry(err)
	}
	if !repo.IsActive {
		return ignored("the repo is not active")
	}
	_forge, err := in.forgeOf(repo)
	if err != nil {
		return retry(fmt.Errorf("cannot get the forge of the repo: %w", err))
	}

	body, err := gunzipped(d.Body)
	if err != nil {
		return failed(fmt.Errorf("cannot read the webhook kept: %w", err))
	}
	request := func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/api/hook", bytes.NewReader(body))
		if err == nil {
			req.Header = d.Header
		}
		return req, err
	}
	req, err := request()
	if err != nil {
		return failed(err)
	}
	in.branchDeleted(d, repo, _forge, request)
	hooked := in.pullHook(repo, _forge, request)
	repoFromForge, pipelineFromForge, err := _forge.Hook(ctx, req)
	if err != nil {
		if errors.Is(err, &types.ErrIgnoreEvent{}) {
			return ignored(err.Error())
		}
		// the forge may not answer the calls parsing makes, for now; or the
		// webhook never parses, holding back the repo's next ones: tried
		// for a shorter while
		res := retry(fmt.Errorf("the forge cannot parse the webhook: %w", err))
		res.giveUp = giveUpParsingAfter
		return res
	}
	if pipelineFromForge == nil {
		return ignored("the webhook makes no pipeline")
	}
	if repoFromForge == nil {
		return failed(errors.New("the forge tells no repo of the webhook"))
	}
	if repo.ForgeRemoteID != repoFromForge.ForgeRemoteID {
		return ofAnother(repo)
	}
	switch {
	case in.pulls == nil:
	case pipelineFromForge.IsPullRequest() && !hooked:
		// opened, pushed to, closed: whatever comes of the webhook
		number, _ := strconv.ParseInt(model.PullRequestOf(pipelineFromForge.Event, pipelineFromForge.Ref), 10, 64)
		in.pulls.Changed(model.PullAsk{
			RepoID: repo.ID, Number: number,
			Closed: pipelineFromForge.Event == model.EventPullClosed, UpdatedAt: pipelineFromForge.PullUpdatedAt,
		})
	case pipelineFromForge.Event == model.EventPush:
		in.pulls.BasePushed(repo, pipelineFromForge.Branch)
	}
	if repo.UserID == 0 {
		return ignored("the repo has no owner")
	}

	user, err := in.store.GetUser(repo.UserID)
	if err != nil {
		return retry(err)
	}
	forge.Refresh(ctx, _forge, in.store, user)

	if other, err := in.tellsOther(repo, repoFromForge); err != nil {
		return retry(err)
	} else if other {
		if err := in.askForge(ctx, _forge, user, repo, repoFromForge); err != nil {
			if _, ok := errors.AsType[*OwnerRefused](err); ok {
				return failed(err) // a person is to settle it: the next ones do not wait
			}
			return retry(err)
		}
	}
	// it may have been turned off or connected again meanwhile
	repo, err = in.store.GetRepo(repo.ID)
	switch {
	case errors.Is(err, store_types.ErrRecordNotExist):
		return ignored("the repo was deleted")
	case err != nil:
		return retry(err)
	case !repo.IsActive:
		return ignored("the repo is not active")
	case repo.ForgeRemoteID != repoFromForge.ForgeRemoteID:
		return ofAnother(repo)
	}

	is, err := store.SettingsOf(in.store, repo)
	if err != nil {
		return retry(err)
	}
	if pipelineFromForge.IsPullRequest() && !model.AcceptPulls.In(is) {
		return ignored("pull requests are disabled for the repo")
	}
	if superseded, err := in.superseded(d, repo, pipelineFromForge); err != nil {
		return retry(err)
	} else if superseded {
		return ignored("came late: a later pipeline of its branch was made meanwhile")
	}

	stored := pipeline.OnStored(func(p *model.Pipeline) {
		d.PipelineID = p.ID
		if _, err := in.store.WebhookDeliveryUpdate(d); err != nil {
			log.Error().Err(err).Str("delivery", d.GUID).Msg("webhook inbox: cannot record the pipeline of a delivery")
		}
	})
	created, err := pipeline.Create(ctx, in.store, repo, pipelineFromForge, stored)
	switch {
	case errors.Is(err, pipeline.ErrFiltered):
		// a pipeline stored is deleted again
		d.PipelineID = 0
		return ignored(err.Error())
	case err != nil && d.PipelineID == 0:
		return retry(err)
	case err != nil:
		// stored, not started: it ends in error, to be restarted
		res := in.settleStored(ctx, d, true)
		if res.retry {
			return res
		}
		return result{state: model.DeliveryFailed, pipeline: d.PipelineID, err: err}
	case created != nil:
		return result{state: model.DeliveryDone, pipeline: created.ID, queued: true}
	default:
		// the pipeline was stored and ended in error: its config, say
		return result{state: model.DeliveryDone, pipeline: d.PipelineID}
	}
}

// errConnecting has a webhook tried again soon: waiting for the lock would hold back
// those of other repos.
var errConnecting = errors.New("the repo is being connected with its forge just now")

// askForge has the forge tell of the repo what the webhook tells otherwise than it is
// here, and writes the answer: a webhook may be from before a change, and is no answer of
// the forge. The caller reads the repo again.
func (in *Inbox) askForge(ctx context.Context, f forge.Forge, user *model.User, was, hooked *model.Repo) error {
	lock := repoLock(was.ID)
	if !lock.TryLock() {
		return errConnecting
	}
	defer lock.Unlock()
	// people who connect the repo wait meanwhile
	ctx, cancel := context.WithTimeout(ctx, repoTimeout)
	defer cancel()

	repo, err := in.store.GetRepo(was.ID)
	switch {
	case errors.Is(err, store_types.ErrRecordNotExist):
		return nil
	case err != nil:
		return err
	case !repo.IsActive || repo.ForgeRemoteID != was.ForgeRemoteID:
		return nil // the caller tells
	case repo.UserID != was.UserID:
		return errConnecting // the next time as its new user
	}
	if other, err := in.tellsOther(repo, hooked); err != nil || !other {
		return err
	}
	told, err := repoToldBy(ctx, f, user, repo, hooked.Owner, hooked.Name)
	if err != nil {
		return fmt.Errorf("cannot tell how the repo is on the forge now: %w", err)
	}
	if err := Follow(ctx, in.store, f, user, repo, told, model.ByServer); err != nil {
		return err
	}
	repo.Update(told)
	return in.store.RepoTold(repo)
}

// tellsOther tells whether the webhook says anything of the repo that is not so here: of
// its place, its default branch, its addresses or who may see it. What a webhook leaves
// out, as some forges do, it does not tell.
func (in *Inbox) tellsOther(repo, hooked *model.Repo) (bool, error) {
	for _, of := range [][2]string{
		{hooked.Branch, repo.Branch},
		{hooked.ForgeURL, repo.ForgeURL},
		{hooked.Clone, repo.Clone},
		{hooked.CloneSSH, repo.CloneSSH},
		{string(hooked.ForgeVisibility), string(repo.ForgeVisibility)},
	} {
		if of[0] != "" && of[0] != of[1] {
			return true, nil
		}
	}
	return in.tellsAnother(repo, hooked)
}

// tellsAnother tells whether the webhook says that the repo has another name or owner
// than here, an ID of the owner that is not known here, or its place was refused before.
func (in *Inbox) tellsAnother(repo, hooked *model.Repo) (bool, error) {
	if repo.Owner != hooked.Owner || repo.Name != hooked.Name || repo.FullName != hooked.FullName || repo.ForgeCheck.State == model.ForgeUnsettled {
		return true, nil
	}
	if !hooked.OwnerRemoteID.IsValid() {
		return false, nil
	}
	org, err := in.store.OrgGet(repo.OrgID)
	if errors.Is(err, store_types.ErrRecordNotExist) {
		return true, nil
	}
	return org.ForgeRemoteID != hooked.OwnerRemoteID, err
}

// branchDeleted forgets what is kept of a branch that the webhook tells was deleted.
func (in *Inbox) branchDeleted(d *model.WebhookDelivery, repo *model.Repo, f forge.Forge, request func() (*http.Request, error)) {
	hooker, ok := f.(forge.BranchDeletedHooker)
	if !ok {
		return
	}
	req, err := request()
	if err != nil {
		return
	}
	of, branch, err := hooker.BranchDeletedHook(req)
	if err == nil && branch != "" && of == repo.ForgeRemoteID {
		at := d.Received
		if d.Sent != 0 {
			at = d.Sent // it may have been made again since
		}
		err = in.store.SecretAsksForget(repo, branch, at)
	}
	if err != nil {
		log.Warn().Err(err).Str("repo", repo.FullName).Msg("webhook inbox: cannot forget a deleted branch")
	}
}

// pullHook tells what the webhook tells of a pull request, before anything
// else comes of it: its pipeline is of the row then, and no failure to make one
// holds it back. It tells whether the forge does tell that; what fails is read
// of the forge later, and does not hold back the pipeline.
func (in *Inbox) pullHook(repo *model.Repo, f forge.Forge, request func() (*http.Request, error)) bool {
	hooker, ok := f.(forge.PullRequestHooker)
	if !ok || in.pulls == nil {
		return false
	}
	req, err := request()
	if err != nil {
		return false
	}
	hook, err := hooker.PullRequestHook(req)
	if err != nil {
		log.Warn().Err(err).Str("repo", repo.FullName).Msg("webhook inbox: the forge cannot tell what a webhook tells of a pull request")
		return false
	}
	if hook != nil {
		in.pulls.Hooked(repo, hook)
	}
	return hook != nil
}

// lateAfter is how much later than sent a delivery is received for it to
// be late: missed by the server, delivered again.
const lateAfter = time.Minute

// superseded tells whether a late delivery's pipeline, p, is superseded: a
// pipeline of its event and branch (of its pull request) was made after it
// was sent. Made now, it would cancel that later one.
func (in *Inbox) superseded(d *model.WebhookDelivery, repo *model.Repo, p *model.Pipeline) (bool, error) {
	if d.Sent == 0 || time.Unix(d.Received, 0).Sub(time.Unix(d.Sent, 0)) < lateAfter {
		return false, nil
	}
	filter := &model.PipelineFilter{After: d.Sent - 1, Events: []model.WebhookEvent{p.Event}}
	switch p.Event {
	case model.EventPush:
		filter.Branch = p.Branch
	case model.EventPull, model.EventPullMetadata:
		filter.RefContains = p.Ref
		filter.Events = []model.WebhookEvent{model.EventPull, model.EventPullMetadata}
	default:
		return false, nil
	}
	later, err := in.store.GetPipelineList(repo, &model.ListOptionsWithAll{ListOptions: &model.ListOptions{Page: 1, PerPage: 1}}, filter)
	return len(later) > 0, err
}

// settleStored settles a delivery whose pipeline an attempt stored before
// the server stopped: a pipeline its creation left unfinished ends in error,
// to be restarted, rather than another being made. With failed, creating it is
// known to have failed.
func (in *Inbox) settleStored(ctx context.Context, d *model.WebhookDelivery, failed bool) result {
	p, err := in.store.GetPipeline(d.PipelineID)
	if errors.Is(err, store_types.ErrRecordNotExist) {
		// deleted, filtered
		return ignored("the pipeline made was deleted")
	}
	if err != nil {
		return retry(err)
	}
	if err := pipeline.EndUnstarted(ctx, in.end, p.ID, failed, errStopped); err != nil {
		return retry(err)
	}
	if p.Status == model.StatusCreated {
		return result{state: model.DeliveryDone, pipeline: p.ID, err: errStopped}
	}
	return result{state: model.DeliveryDone, pipeline: p.ID}
}
