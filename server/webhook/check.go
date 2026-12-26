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
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/rs/zerolog/log"

	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	store_types "go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/shared/token"
)

const (
	// CheckEvery is how often a repo is compared with its forge, in two calls. When
	// its deliveries show that the webhook does not work it is at once, as often at
	// most.
	checkEvery = time.Hour
	// RestoreEvery is how often the webhook of a repo is put right at most: one that
	// somebody keeps changing is theirs to settle.
	restoreEvery = 24 * time.Hour
	// AskAgain is how long the server waits after the forge gave no answer.
	askAgain = 15 * time.Minute
	// NoAnswerFor is how long how a repo stood is told while the forge gives no answer.
	noAnswerFor = 3 * time.Hour
)

// What is told of a repo that does not stand well with its forge, and what to do.
const (
	reasonNoCheck   = "The server does not check repositories on this forge. If no webhooks come, press \"Connect again\"."
	reasonNoOwner   = "The repository has no owner here whose access to the forge the server could use. Somebody who administers it on the forge is to press \"Connect again\"."
	reasonNoRepo    = "The forge has no such repository, or its owner here may not see it any more. If it was made anew, press \"Connect again\"; if it is gone, remove it here."
	reasonDenied    = "The forge refused the access of the repository's owner here. They are to sign in here again."
	reasonForbidden = "The forge does not let the repository's owner here read or change the webhook, or the repository is archived. They need to administer it on the forge, and to sign in here again."
	reasonNoID      = "The server does not know the repository's ID on the forge. Press \"Connect again\"."
	reasonNoSecret  = "The server has no secret to make the webhook with. Press \"Connect again\"."
	reasonNoAddress = "The server does not know the address the webhook is to send to. An administrator of the server is to set WOODPECKER_HOST, or WOODPECKER_EXPERT_WEBHOOK_HOST."
	reasonUntold    = "The forge does not tell the address of the webhook in full: the server cannot tell whether it works. If no webhooks come, press \"Connect again\"."
	reasonNoAnswer  = "The forge has not answered the server for hours: how the repository stands with it is not known. The server keeps asking."
)

// HookURL is the URL the forge sends the webhooks of the repo to, of the server at
// host: with the token that Receive's caller checks.
func HookURL(repo *model.Repo, host string) (string, error) {
	t := token.New(token.HookToken)
	t.Set("repo-forge-remote-id", string(repo.ForgeRemoteID))
	t.Set("forge-id", strconv.FormatInt(repo.ForgeID, 10))
	sig, err := t.Sign(repo.WebhookSecret)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%s?access_token=%s", host, hookPath, sig), nil
}

// hookPath is that of the server's API the webhooks go to.
const hookPath = "/api/hook"

// Connected notes that the webhook of the repo was just made: what was wrong before is
// not any more. On a forge the server does not check nothing is known later.
func Connected(s store.Store, f forge.Forge, repo *model.Repo) {
	if _, ok := f.(forge.RepoChecker); !ok {
		return
	}
	is := model.ForgeCheck{State: model.ForgeOK, CheckedAt: time.Now().Unix()}
	if err := s.RepoForgeChecked(repo.ID, is, nil); err != nil {
		log.Error().Err(err).Str("repo", repo.FullName).Msg("cannot note that the webhook of a repo was made")
	}
}

// reasonNotMade is told of a repo whose webhook was taken away to be made anew.
const reasonNotMade = "The webhook could not be made on the forge."

// NotConnected notes that the webhook of the repo was not made: it is looked at again as
// soon as can be.
func NotConnected(s store.Store, f forge.Forge, repo *model.Repo) {
	if _, ok := f.(forge.RepoChecker); !ok {
		return
	}
	is := model.ForgeCheck{State: model.ForgeNotFound, Reason: reasonNotMade, RestoredAt: repo.ForgeCheck.RestoredAt}
	if err := s.RepoForgeChecked(repo.ID, is, nil); err != nil {
		log.Error().Err(err).Str("repo", repo.FullName).Msg("cannot note that the webhook of a repo was not made")
	}
}

// signed is what the token in the address of a webhook is worth to the server.
type signed int

const (
	signedUntold signed = iota // the forge does not tell the token
	signedWrong                // the server refuses it
	signedRight
)

// signedFor tells whether the server takes the webhooks sent to the address as those of
// the repo.
func signedFor(repo *model.Repo, address string) signed {
	at, err := url.Parse(address)
	if err != nil {
		return signedUntold
	}
	ofRepo := false
	_, err = token.Parse([]token.Type{token.HookToken}, at.Query().Get("access_token"), func(t *token.Token) (string, error) {
		if remote := t.Get("repo-forge-remote-id"); remote != "" {
			ofRepo = remote == string(repo.ForgeRemoteID) && t.Get("forge-id") == strconv.FormatInt(repo.ForgeID, 10)
		} else {
			ofRepo = t.Get("repo-id") == strconv.FormatInt(repo.ID, 10)
		}
		return repo.WebhookSecret, nil
	})
	switch {
	case errors.Is(err, jwt.ErrTokenMalformed):
		return signedUntold // none, or one that is hidden
	case err != nil || !ofRepo:
		return signedWrong
	}
	return signedRight
}

// standing is how a webhook to the server does, the one that needs the least first.
type standing int

const (
	hookWorks standing = iota
	hookPartial
	hookOff
	hookUntold // it may be one that works
	hookWrong
)

func (c *checking) standingOf(h *types.Hook) standing {
	switch signedFor(c.repo, h.URL) {
	case signedWrong:
		return hookWrong
	case signedUntold:
		return hookUntold
	}
	switch {
	case !h.Active:
		return hookOff
	case h.Partial:
		return hookPartial
	}
	return hookWorks
}

// fault is what is wrong with the webhook of a repo.
type fault struct {
	is, was string
	// hook is the webhook to edit, "" when there is none.
	hook string
	// readdress has it send to the address with the token of the repo.
	readdress bool
	edit      types.HookEdit
}

// checking is a look at one repo.
type checking struct {
	*Reconciler
	forge forge.Forge
	on    forge.RepoChecker
	user  *model.User
	repo  *model.Repo
	link  string
}

// check compares the repo with its forge and puts right what differs: its name and
// owner here, its webhook there. An error is no answer of the forge: nothing is noted
// then, and it is asked again the next time.
func (c *checking) check(ctx context.Context) error {
	if !c.repo.ForgeRemoteID.IsValid() {
		// not looked for by its name: that may be of another repo by now
		return c.note(model.ForgeUnchecked, reasonNoID)
	}
	told, err := repoToldBy(ctx, c.forge, c.user, c.repo, "", "")
	switch {
	case errors.Is(err, types.ErrRateLimited):
		return err
	case errors.Is(err, types.ErrRepoNotFound):
		return c.note(model.ForgeNotFound, reasonNoRepo)
	case errors.Is(err, types.ErrTokenRefused), errors.Is(err, types.ErrRepoDenied):
		return c.note(model.ForgeNoAccess, reasonDenied)
	case err != nil:
		return err
	}
	err = Follow(ctx, c.store, c.forge, c.user, c.repo, told, model.ByServer)
	if _, ok := errors.AsType[*OwnerRefused](err); ok {
		return c.note(model.ForgeUnsettled, c.repo.ForgeCheck.Reason)
	}
	if err != nil {
		return err
	}
	return c.checkHook(ctx)
}

func (c *checking) checkHook(ctx context.Context) error {
	if at, err := url.Parse(c.link); err != nil || at.Host == "" {
		return c.note(model.ForgeUnchecked, reasonNoAddress)
	}
	hooks, err := c.on.ServerHooks(ctx, c.user, c.repo, c.link)
	if errors.Is(err, types.ErrHookForbidden) {
		return c.note(model.ForgeNoAccess, reasonForbidden)
	}
	if err != nil {
		return err
	}
	if c.repo.WebhookSecret == "" {
		return c.note(model.ForgeNotFound, reasonNoSecret)
	}

	found, untold := c.faultOf(hooks)
	restored := c.repo.ForgeCheck.RestoredAt != 0 && c.now().Sub(time.Unix(c.repo.ForgeCheck.RestoredAt, 0)) < restoreEvery
	switch {
	case untold:
		return c.note(model.ForgeUnchecked, reasonUntold)
	case found == nil && restored && c.repo.ForgeCheck.State == model.ForgeRestored:
		return c.note(model.ForgeRestored, c.repo.ForgeCheck.Reason)
	case found == nil:
		return c.note(model.ForgeOK, "")
	case restored:
		return c.note(model.ForgeNotFound, found.is+", though the server put it right less than a day ago. See who changes it on the forge, and press \"Connect again\".")
	}

	err = c.mend(ctx, found)
	logger := log.With().Str("repo", c.repo.FullName).Str("fault", found.is).Logger()
	switch {
	case errors.Is(err, types.ErrRateLimited):
		return err
	case errors.Is(err, types.ErrHookForbidden):
		logger.Warn().Err(err).Msg("webhook check: the owner of the repo may not put its webhook right")
		return c.note(model.ForgeNoAccess, found.is+". "+reasonForbidden)
	case err != nil:
		logger.Warn().Err(err).Msg("webhook check: cannot put the webhook of a repo right")
		return c.note(model.ForgeNotFound, found.is+", and the forge failed to put it right. The server tries again within an hour.")
	}
	logger.Info().Msg("webhook check: the webhook of a repo is put right")
	at := c.now().Unix()
	return c.store.RepoForgeChecked(c.repo.ID, model.ForgeCheck{
		State: model.ForgeRestored, Reason: found.was + ".", CheckedAt: at, RestoredAt: at,
	}, model.WebhookEntry(found.was))
}

// faultOf is what is wrong with the webhooks to the server, all that is with the one that
// needs the least; nil when one of them works; or it cannot be told.
func (c *checking) faultOf(hooks []*types.Hook) (found *fault, untold bool) {
	if len(hooks) == 0 {
		return &fault{is: "The webhook is missing", was: "The webhook was missing"}, false
	}
	best := slices.MinFunc(hooks, func(a, b *types.Hook) int { return cmp.Compare(c.standingOf(a), c.standingOf(b)) })
	standing := c.standingOf(best)
	switch standing {
	case hookWorks:
		return nil, false
	case hookUntold:
		return nil, true
	}
	found = &fault{hook: best.ID, readdress: standing == hookWrong, edit: types.HookEdit{Activate: !best.Active, Events: best.Partial}}
	var is, was []string
	if found.readdress {
		is, was = append(is, "has a wrong token"), append(was, "had a wrong token")
	}
	if found.edit.Activate {
		is, was = append(is, "is turned off"), append(was, "was turned off")
	}
	if found.edit.Events {
		is, was = append(is, "does not send all events"), append(was, "did not send all events")
	}
	found.is, found.was = "The webhook "+strings.Join(is, " and "), "The webhook "+strings.Join(was, " and ")
	return found, false
}

// mend puts the webhook right, all of it at once.
func (c *checking) mend(ctx context.Context, found *fault) error {
	edit := found.edit
	if found.hook == "" || found.readdress {
		address, err := HookURL(c.repo, c.link)
		if err != nil {
			return err
		}
		if found.hook == "" {
			return c.on.CreateHook(ctx, c.user, c.repo, address)
		}
		edit.URL = address
	}
	return c.on.EditHook(ctx, c.user, c.repo, found.hook, edit)
}

func (c *checking) note(state model.ForgeState, reason string) error {
	return c.noteOf(c.repo, state, reason)
}

// noteOf writes how the repo stands with its forge, keeping when it was put right. What
// a person is to settle stays until Follow finds it settled, whatever else is found.
func (r *Reconciler) noteOf(repo *model.Repo, state model.ForgeState, reason string) error {
	if was := repo.ForgeCheck; was.State != state && state != model.ForgeOK && state != model.ForgeRestored && reason != reasonNoCheck {
		log.Warn().Str("repo", repo.FullName).Str("state", string(state)).Msg("webhook check: " + reason)
	}
	if repo.ForgeCheck.State == model.ForgeUnsettled {
		state, reason = model.ForgeUnsettled, repo.ForgeCheck.Reason
	}
	return r.store.RepoForgeChecked(repo.ID, model.ForgeCheck{
		State: state, Reason: reason, CheckedAt: r.now().Unix(), RestoredAt: repo.ForgeCheck.RestoredAt,
	}, nil)
}

// silence is how long the forge has given no answer about a repo.
type silence struct {
	since time.Time
	asked time.Time // last, zero when it was not
}

// silent notes that the forge gives no answer about the repo, which it was asked for, or
// was not as it limits the calls of its owner.
func (r *Reconciler) silent(repo *model.Repo, asked bool) {
	is := r.unanswered[repo.ID]
	if is.since.IsZero() || is.since.Before(time.Unix(repo.ForgeCheck.CheckedAt, 0)) {
		is = silence{since: r.now()}
	}
	if asked {
		is.asked = r.now()
	}
	r.unanswered[repo.ID] = is
}

// checkDue tells whether the repo is to be compared with its forge again.
func (r *Reconciler) checkDue(repo *model.Repo) bool {
	return r.now().Sub(time.Unix(repo.ForgeCheck.CheckedAt, 0)) >= checkEvery && r.now().Sub(r.unanswered[repo.ID].asked) >= askAgain
}

// outdate notes of a repo that stood well, or was not looked at yet, that it is not known
// how it stands, when the forge did not answer for long.
func (r *Reconciler) outdate(repo *model.Repo) {
	is := repo.ForgeCheck
	switch is.State {
	case model.ForgeOK, model.ForgeRestored, "":
	default:
		return
	}
	since := r.unanswered[repo.ID].since
	if since.IsZero() || since.Before(time.Unix(is.CheckedAt, 0)) || r.now().Sub(since) < noAnswerFor {
		return
	}
	now, err := r.store.GetRepo(repo.ID)
	if err == nil && now.ForgeCheck == is {
		is.State, is.Reason = model.ForgeUnchecked, reasonNoAnswer
		err = r.store.RepoForgeChecked(repo.ID, is, nil)
	}
	if err != nil && !errors.Is(err, store_types.ErrRecordNotExist) {
		log.Error().Err(err).Str("repo", repo.FullName).Msg("webhook check: cannot note that the forge does not answer")
	}
}

// checkEarly tells whether the repo is to be compared before that, as its webhook seems
// not to work: once each checkEvery, and not while that is known.
func (r *Reconciler) checkEarly(repo *model.Repo) bool {
	if state := repo.ForgeCheck.State; state != model.ForgeOK && state != model.ForgeRestored {
		return false
	}
	if r.now().Sub(r.early[repo.ID]) < checkEvery {
		return false
	}
	r.early[repo.ID] = r.now()
	return true
}

// allRefused tells whether the server refused each of the deliveries, as those with a
// wrong token.
func allRefused(deliveries []*types.HookDelivery) bool {
	return len(deliveries) > 0 && !slices.ContainsFunc(deliveries, func(d *types.HookDelivery) bool { return d.StatusCode != http.StatusBadRequest })
}

// repoToldBy asks the forge for the repo by its ID; owner and name are where it may be,
// for a forge that needs them too.
func repoToldBy(ctx context.Context, f forge.Forge, user *model.User, repo *model.Repo, owner, name string) (*model.Repo, error) {
	told, err := f.Repo(ctx, user, repo.ForgeRemoteID, owner, name)
	if err != nil {
		return nil, err
	}
	if told.ForgeRemoteID != repo.ForgeRemoteID || told.Owner == "" || told.Name == "" || told.FullName == "" {
		return nil, fmt.Errorf("the forge told of %q, asked for %s", told.FullName, repo.FullName)
	}
	told.ForgeID = repo.ForgeID
	return told, nil
}
