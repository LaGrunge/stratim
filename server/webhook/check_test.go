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

//go:build test

package webhook

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge"
	forge_mocks "go.woodpecker-ci.org/woodpecker/v3/server/forge/mocks"
	"go.woodpecker-ci.org/woodpecker/v3/server/forge/types"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/pulls"
	store_types "go.woodpecker-ci.org/woodpecker/v3/server/store/types"
	"go.woodpecker-ci.org/woodpecker/v3/shared/token"
)

const checkLink = "https://ci.example.com"

// checkedForge is a fake forge with one repo, that keeps its webhooks and deliveries.
type checkedForge struct {
	*forge_mocks.MockForge
	repo       model.Repo
	repoErr    error
	owners     map[string]string                   // the ids of the owners there are, by name
	person     string                              // the one of them that is no organization
	others     map[model.ForgeRemoteID]*model.Repo // those told besides repo, nil of one that is not found
	othersErr  error
	hooks      []*types.Hook
	hooksErr   error
	mendErr    error
	deliveries []*types.HookDelivery
	calls      []string // but those that list deliveries
}

func (f *checkedForge) did(call string) { f.calls = append(f.calls, call) }

func (f *checkedForge) Repo(_ context.Context, _ *model.User, id model.ForgeRemoteID, owner, name string) (*model.Repo, error) {
	f.did("repo " + string(id) + owner + name)
	if other, ok := f.others[id]; ok {
		if f.othersErr != nil {
			return nil, f.othersErr
		}
		if other == nil {
			return nil, types.ErrRepoNotFound
		}
		return other, nil
	}
	told := f.repo
	return &told, f.repoErr
}

func (f *checkedForge) Org(_ context.Context, _ *model.User, name string) (*model.Org, error) {
	id, ok := f.owners[name]
	if !ok {
		return nil, errors.New("bad gateway")
	}
	return &model.Org{Name: name, ForgeRemoteID: model.ForgeRemoteID(id), IsUser: name == f.person}, nil
}

func (f *checkedForge) ServerHooks(context.Context, *model.User, *model.Repo, string) ([]*types.Hook, error) {
	f.did("hooks")
	return f.hooks, f.hooksErr
}

func (f *checkedForge) CreateHook(_ context.Context, _ *model.User, _ *model.Repo, link string) error {
	f.did("create")
	if f.mendErr == nil {
		f.hooks = append(f.hooks, &types.Hook{ID: "new", URL: link, Active: true})
	}
	return f.mendErr
}

func (f *checkedForge) EditHook(_ context.Context, _ *model.User, _ *model.Repo, id string, edit types.HookEdit) error {
	f.did("edit " + id)
	if f.mendErr != nil {
		return f.mendErr
	}
	hook := f.hooks[slices.IndexFunc(f.hooks, func(h *types.Hook) bool { return h.ID == id })]
	if edit.URL != "" {
		hook.URL = edit.URL
	}
	hook.Active = hook.Active || edit.Activate
	hook.Partial = hook.Partial && !edit.Events
	return nil
}

func (f *checkedForge) HookDeliveries(context.Context, *model.User, *model.Repo, string, time.Time) ([]*types.HookDelivery, error) {
	if len(f.hooks) == 0 {
		return nil, types.ErrHookNotFound
	}
	return f.deliveries, nil
}

func (f *checkedForge) RedeliverHook(context.Context, *model.User, *model.Repo, *types.HookDelivery) error {
	return nil
}

type checkFixture struct {
	*fixture
	forge *checkedForge
	r     *Reconciler
	org   *model.Org
}

// What is told of an owner that is another, or not known to be the same.
const (
	toldOther    = "is of another owner of the forge"
	toldNotKnown = "The server cannot tell that the organization"
)

func newCheckFixture(t *testing.T) *checkFixture {
	t.Helper()
	fx := newFixture(t)
	org, err := fx.store.OrgFindByName("owner", 1) // the user's own
	require.NoError(t, err)
	f := &checkedForge{MockForge: fx.forge, repo: *fx.repo, owners: map[string]string{"owner": "5"}}
	f.repo.OwnerRemoteID = "5"
	f.hooks = []*types.Hook{{ID: "1", URL: hookURL(t, fx.repo), Active: true}}
	return &checkFixture{fixture: fx, forge: f, org: org, r: NewReconciler(fx.store, ReconcilerOptions{
		Link: checkLink, Now: fx.clock.Now, ForgeOf: func(*model.Repo) (forge.Forge, error) { return f, nil },
	})}
}

func hookURL(t *testing.T, repo *model.Repo) string {
	t.Helper()
	address, err := HookURL(repo, checkLink)
	require.NoError(t, err)
	return address
}

// look reconciles once, and tells how the repo stands and what the forge was asked.
func (fx *checkFixture) look(t *testing.T) (is model.ForgeCheck, calls []string) {
	t.Helper()
	fx.forge.calls = nil
	fx.r.Once(t.Context())
	return fx.stored(t).ForgeCheck, fx.forge.calls
}

func (fx *checkFixture) stored(t *testing.T) *model.Repo {
	t.Helper()
	repo, err := fx.store.GetRepo(fx.repo.ID)
	require.NoError(t, err)
	return repo
}

func (fx *checkFixture) journal(t *testing.T) []*model.SettingsEntry {
	t.Helper()
	log, err := fx.store.SettingsLog(model.SettingsOf{Level: model.SettingsRepo, ID: fx.repo.ID}, model.SettingsLogQuery{Keys: []string{model.SectionForge}, Limit: 9})
	require.NoError(t, err)
	return log
}

func TestCheckHook(t *testing.T) {
	other := &model.Repo{ID: 1, ForgeID: 1, ForgeRemoteID: "10", WebhookSecret: "another"}
	another := &model.Repo{ID: 2, ForgeID: 1, ForgeRemoteID: "11", WebhookSecret: "secret"}
	limited := &types.RateLimitError{}
	for name, test := range map[string]struct {
		change func(f *checkedForge, right string)
		state  model.ForgeState
		reason string
		calls  []string // after the repo
		mended bool
	}{
		"works":                      {func(*checkedForge, string) {}, model.ForgeOK, "", []string{"hooks"}, false},
		"missing":                    {func(f *checkedForge, _ string) { f.hooks = nil }, model.ForgeRestored, "The webhook was missing.", []string{"hooks", "create"}, true},
		"off":                        {func(f *checkedForge, _ string) { f.hooks[0].Active = false }, model.ForgeRestored, "The webhook was turned off.", []string{"hooks", "edit 1"}, true},
		"signed with another secret": {func(f *checkedForge, _ string) { f.hooks[0].URL = hookURL(t, other) }, model.ForgeRestored, "The webhook had a wrong token.", []string{"hooks", "edit 1"}, true},
		"signed for another repo":    {func(f *checkedForge, _ string) { f.hooks[0].URL = hookURL(t, another) }, model.ForgeRestored, "The webhook had a wrong token.", []string{"hooks", "edit 1"}, true},
		"both":                       {func(f *checkedForge, _ string) { f.hooks[0].URL, f.hooks[0].Active = hookURL(t, other), false }, model.ForgeRestored, "The webhook had a wrong token and was turned off.", []string{"hooks", "edit 1"}, true},
		"not all events":             {func(f *checkedForge, _ string) { f.hooks[0].Partial = true }, model.ForgeRestored, "The webhook did not send all events.", []string{"hooks", "edit 1"}, true},
		"off, and not all events":    {func(f *checkedForge, _ string) { f.hooks[0].Active, f.hooks[0].Partial = false, true }, model.ForgeRestored, "The webhook was turned off and did not send all events.", []string{"hooks", "edit 1"}, true},
		"all of it": {func(f *checkedForge, _ string) {
			f.hooks[0] = &types.Hook{ID: "1", URL: hookURL(t, other), Partial: true}
		}, model.ForgeRestored, "The webhook had a wrong token and was turned off and did not send all events.", []string{"hooks", "edit 1"}, true},
		"the one that needs the least": {func(f *checkedForge, right string) {
			f.hooks = []*types.Hook{{ID: "0", URL: hookURL(t, other), Active: true}, {ID: "2", URL: right}, {ID: "1", URL: right, Active: true, Partial: true}}
		}, model.ForgeRestored, "The webhook did not send all events.", []string{"hooks", "edit 1"}, true},
		"one off before one of a wrong token": {func(f *checkedForge, right string) {
			f.hooks = []*types.Hook{{ID: "0", URL: hookURL(t, other), Active: true}, {ID: "1", URL: right}}
		}, model.ForgeRestored, "The webhook was turned off.", []string{"hooks", "edit 1"}, true},
		"one that is off before one that is hidden": {func(f *checkedForge, right string) {
			f.hooks = []*types.Hook{{ID: "0", URL: checkLink + "/api/hook", Active: true}, {ID: "1", URL: right}}
		}, model.ForgeRestored, "The webhook was turned off.", []string{"hooks", "edit 1"}, true},
		"one of not all events before one that is hidden": {func(f *checkedForge, right string) {
			f.hooks = []*types.Hook{{ID: "0", URL: checkLink + "/api/hook", Active: true}, {ID: "1", URL: right, Active: true, Partial: true}}
		}, model.ForgeRestored, "The webhook did not send all events.", []string{"hooks", "edit 1"}, true},
		"one that is hidden before one of a wrong token": {func(f *checkedForge, _ string) {
			f.hooks = []*types.Hook{{ID: "0", URL: hookURL(t, other), Active: true}, {ID: "1", URL: checkLink + "/api/hook", Active: true}}
		}, model.ForgeUnchecked, reasonUntold, []string{"hooks"}, false},
		"one of two works": {func(f *checkedForge, right string) {
			f.hooks = []*types.Hook{{ID: "0", URL: hookURL(t, other), Active: true}, {ID: "1", URL: right, Active: true}}
		}, model.ForgeOK, "", []string{"hooks"}, false},
		"the token is hidden":   {func(f *checkedForge, _ string) { f.hooks[0].URL = checkLink + "/api/hook?access_token=***" }, model.ForgeUnchecked, reasonUntold, []string{"hooks"}, false},
		"the token is left out": {func(f *checkedForge, _ string) { f.hooks[0].URL = checkLink + "/api/hook" }, model.ForgeUnchecked, reasonUntold, []string{"hooks"}, false},
		"may not be read":       {func(f *checkedForge, _ string) { f.hooksErr = types.ErrHookForbidden }, model.ForgeNoAccess, reasonForbidden, []string{"hooks"}, false},
		"may not be made":       {func(f *checkedForge, _ string) { f.hooks, f.mendErr = nil, types.ErrHookForbidden }, model.ForgeNoAccess, "The webhook is missing. " + reasonForbidden, []string{"hooks", "create"}, false},
		"cannot be made now": {
			func(f *checkedForge, _ string) { f.hooks, f.mendErr = nil, errors.New("bad gateway") }, model.ForgeNotFound,
			"The webhook is missing, and the forge failed to put it right. The server tries again within an hour.",
			[]string{"hooks", "create"},
			false,
		},
		"the calls are limited": {func(f *checkedForge, _ string) { f.hooksErr = limited }, "", "", []string{"hooks"}, false},
		"no answer":             {func(f *checkedForge, _ string) { f.hooksErr = errors.New("bad gateway") }, "", "", []string{"hooks"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newCheckFixture(t)
			right := hookURL(t, fx.repo)
			test.change(fx.forge, right)
			is, calls := fx.look(t)
			assert.Equal(t, test.state, is.State)
			assert.Equal(t, test.reason, is.Reason)
			assert.Equal(t, append([]string{"repo 10"}, test.calls...), calls)
			assert.Equal(t, "secret", fx.stored(t).WebhookSecret, "the secret stays")
			at := fx.clock.Now().Unix()
			if test.state == "" {
				assert.Zero(t, is.CheckedAt, "asked again the next time")
			} else {
				assert.Equal(t, at, is.CheckedAt)
			}
			if !test.mended {
				assert.Zero(t, is.RestoredAt)
				assert.Empty(t, fx.journal(t))
				return
			}
			assert.Equal(t, at, is.RestoredAt)
			if name != "not all events" {
				hook := fx.forge.hooks[len(fx.forge.hooks)-1]
				assert.Equal(t, right, hook.URL)
				assert.True(t, hook.Active)
			}
			log := fx.journal(t)
			require.Len(t, log, 1)
			assert.Equal(t, "webhook", log[0].Name)
			assert.Equal(t, "server", log[0].Login)
			assert.Equal(t, test.reason, log[0].Note+".")
		})
	}
}

func TestCheckRepo(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*testing.T, *checkFixture)
		state  model.ForgeState
		reason string
		calls  []string
	}{
		"gone":        {func(_ *testing.T, fx *checkFixture) { fx.forge.repoErr = types.ErrRepoNotFound }, model.ForgeNotFound, reasonNoRepo, []string{"repo 10"}},
		"denied":      {func(_ *testing.T, fx *checkFixture) { fx.forge.repoErr = types.ErrRepoDenied }, model.ForgeNoAccess, reasonDenied, []string{"repo 10"}},
		"token taken": {func(_ *testing.T, fx *checkFixture) { fx.forge.repoErr = types.ErrTokenRefused }, model.ForgeNoAccess, reasonDenied, []string{"repo 10"}},
		"limited":     {func(_ *testing.T, fx *checkFixture) { fx.forge.repoErr = &types.RateLimitError{} }, "", "", []string{"repo 10"}},
		"no answer":   {func(_ *testing.T, fx *checkFixture) { fx.forge.repoErr = errors.New("bad gateway") }, "", "", []string{"repo 10"}},
		"another":     {func(_ *testing.T, fx *checkFixture) { fx.forge.repo.ForgeRemoteID = "11" }, "", "", []string{"repo 10"}},
		"no owner": {func(t *testing.T, fx *checkFixture) {
			fx.repo.UserID = 0
			require.NoError(t, fx.store.UpdateRepo(fx.repo))
		}, model.ForgeNoAccess, reasonNoOwner, nil},
		"the owner is gone": {func(t *testing.T, fx *checkFixture) {
			fx.repo.UserID = 999
			require.NoError(t, fx.store.UpdateRepo(fx.repo))
		}, model.ForgeNoAccess, reasonNoOwner, nil},
		"no id": {func(t *testing.T, fx *checkFixture) {
			fx.repo.ForgeRemoteID = ""
			require.NoError(t, fx.store.UpdateRepo(fx.repo))
		}, model.ForgeUnchecked, reasonNoID, nil},
		"no secret": {func(t *testing.T, fx *checkFixture) {
			fx.repo.WebhookSecret = ""
			require.NoError(t, fx.store.UpdateRepo(fx.repo))
		}, model.ForgeNotFound, reasonNoSecret, []string{"repo 10", "hooks"}},
		"no address": {func(_ *testing.T, fx *checkFixture) { fx.r.link = "ci" }, model.ForgeUnchecked, reasonNoAddress, []string{"repo 10"}},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newCheckFixture(t)
			test.change(t, fx)
			is, calls := fx.look(t)
			assert.Equal(t, test.state, is.State)
			assert.Equal(t, test.reason, is.Reason)
			assert.Equal(t, test.calls, calls, "never looked for by name, nothing changed")
		})
	}
}

// TestCheckWhen: a repo is compared once an hour, or at once when its webhook seems not
// to work; and put right once a day.
func TestCheckWhen(t *testing.T) {
	fx := newCheckFixture(t)
	both := []string{"repo 10", "hooks"}
	_, calls := fx.look(t)
	assert.Equal(t, both, calls)
	_, calls = fx.look(t)
	assert.Empty(t, calls, "not before an hour passed")

	// it refuses all that is sent
	fx.clock.Add(5 * time.Minute)
	fx.forge.deliveries = []*types.HookDelivery{{ID: "1/1", GUID: "a", StatusCode: 400}, {ID: "1/2", GUID: "b", StatusCode: 202}}
	_, calls = fx.look(t)
	assert.Empty(t, calls, "it took one")
	fx.forge.deliveries = fx.forge.deliveries[:1]
	_, calls = fx.look(t)
	assert.Equal(t, both, calls)
	_, calls = fx.look(t)
	assert.Empty(t, calls, "once")
	fx.forge.deliveries = nil

	// gone: put right
	fx.clock.Add(time.Hour)
	fx.look(t)
	fx.clock.Add(5 * time.Minute)
	fx.forge.hooks = nil
	is, calls := fx.look(t)
	assert.Equal(t, append(slices.Clone(both), "create"), calls)
	assert.Equal(t, model.ForgeRestored, is.State)
	restored := fx.clock.Now().Unix()

	fx.clock.Add(time.Hour)
	is, _ = fx.look(t)
	assert.Equal(t, model.ForgeCheck{State: model.ForgeRestored, Reason: "The webhook was missing.", CheckedAt: fx.clock.Now().Unix(), RestoredAt: restored}, is, "told for a day")

	fx.forge.hooks = nil
	fx.clock.Add(time.Hour)
	is, calls = fx.look(t)
	assert.Equal(t, both, calls, "not twice a day")
	assert.Equal(t, model.ForgeNotFound, is.State)
	assert.Contains(t, is.Reason, "The webhook is missing, though the server put it right less than a day ago")
	fx.clock.Add(5 * time.Minute)
	_, calls = fx.look(t)
	assert.Empty(t, calls, "known: not asked sooner")

	fx.clock.Add(restoreEvery)
	is, _ = fx.look(t)
	assert.Equal(t, model.ForgeRestored, is.State)
	assert.Len(t, fx.journal(t), 2)
	fx.clock.Add(restoreEvery)
	is, _ = fx.look(t)
	assert.Equal(t, model.ForgeOK, is.State)
	assert.Empty(t, is.Reason)
}

// TestCheckTakesTurns: a repo that somebody connects or turns off just now is left alone,
// and one is looked at as it is after that.
func TestCheckTakesTurns(t *testing.T) {
	fx := newCheckFixture(t)
	unlock := LockRepo(fx.repo.ID)
	is, calls := fx.look(t)
	assert.Empty(t, calls)
	assert.Empty(t, is.State)
	unlock()
	is, _ = fx.look(t)
	assert.Equal(t, model.ForgeOK, is.State)

	// after the repos were listed
	during := func(change func(*model.Repo)) {
		fx.clock.Add(checkEvery)
		fx.r.forgeOf = func(*model.Repo) (forge.Forge, error) {
			repo := fx.stored(t)
			change(repo)
			require.NoError(t, fx.store.UpdateRepo(repo))
			return fx.forge, nil
		}
	}
	during(func(repo *model.Repo) { repo.WebhookSecret = "newer" })
	is, _ = fx.look(t)
	assert.Equal(t, model.ForgeRestored, is.State)
	assert.Equal(t, hookURL(t, fx.stored(t)), fx.forge.hooks[0].URL)
	during(func(repo *model.Repo) { repo.IsActive = false })
	_, calls = fx.look(t)
	assert.Empty(t, calls)
}

// TestCheckAfterRestore: that the webhook was put right is told until something else is
// found.
func TestCheckAfterRestore(t *testing.T) {
	for name, test := range map[string]struct {
		fail, heal func(*checkedForge)
		state      model.ForgeState
	}{
		"no access":             {func(f *checkedForge) { f.repoErr = types.ErrRepoDenied }, func(f *checkedForge) { f.repoErr = nil }, model.ForgeNoAccess},
		"put right by somebody": {func(f *checkedForge) { f.hooks[0].Active = false }, func(f *checkedForge) { f.hooks[0].Active = true }, model.ForgeNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newCheckFixture(t)
			fx.forge.hooks[0].Active = false
			is, _ := fx.look(t)
			require.Equal(t, model.ForgeRestored, is.State)
			fx.clock.Add(checkEvery)
			test.fail(fx.forge)
			is, _ = fx.look(t)
			assert.Equal(t, test.state, is.State)
			fx.clock.Add(checkEvery)
			test.heal(fx.forge)
			is, _ = fx.look(t)
			assert.Equal(t, model.ForgeOK, is.State)
			assert.Empty(t, is.Reason)
			assert.NotZero(t, is.RestoredAt, "still counts for the once a day")
		})
	}
}

// TestCheckWithoutAnswer: the forge is asked again after a while, and how the repo stood
// is told no more once it gave no answer for long, from when it was asked first.
func TestCheckWithoutAnswer(t *testing.T) {
	for _, stood := range []model.ForgeState{model.ForgeOK, ""} {
		fx := newCheckFixture(t)
		looked := int64(0)
		if stood != "" {
			is, _ := fx.look(t)
			looked = is.CheckedAt
		}
		fx.forge.repoErr = errors.New("bad gateway")
		fx.clock.Add(noAnswerFor + checkEvery) // the server was off
		is, calls := fx.look(t)
		assert.Equal(t, []string{"repo 10"}, calls)
		assert.Equal(t, stood, is.State, "asked but once")
		fx.clock.Add(ReconcileEvery)
		_, calls = fx.look(t)
		assert.Empty(t, calls, "not each time")
		fx.clock.Add(askAgain)
		is, calls = fx.look(t)
		assert.Equal(t, []string{"repo 10"}, calls)
		assert.Equal(t, stood, is.State)

		fx.clock.Add(noAnswerFor - askAgain - ReconcileEvery)
		is, _ = fx.look(t)
		assert.Equal(t, model.ForgeCheck{State: model.ForgeUnchecked, Reason: reasonNoAnswer, CheckedAt: looked}, is)
		fx.forge.repoErr = nil
		fx.clock.Add(askAgain)
		is, _ = fx.look(t)
		assert.Equal(t, model.ForgeOK, is.State)

		// the hours count anew
		fx.forge.repoErr = errors.New("bad gateway")
		fx.clock.Add(checkEvery)
		is, _ = fx.look(t)
		assert.Equal(t, model.ForgeOK, is.State)
	}
}

// TestCheckLimitedForLong: a repo that is not asked for as the calls of its owner are
// limited is not told to stand well for ever.
func TestCheckLimitedForLong(t *testing.T) {
	fx := newCheckFixture(t)
	next := &model.Repo{
		ForgeID: 1, ForgeRemoteID: "12", Owner: "owner", Name: "yet", FullName: "owner/yet", OrgID: fx.org.ID, UserID: fx.user.ID, IsActive: true, WebhookSecret: "s",
	}
	require.NoError(t, fx.store.CreateRepo(next))
	well := model.ForgeCheck{State: model.ForgeOK, CheckedAt: fx.clock.Now().Unix()}
	require.NoError(t, fx.store.RepoForgeChecked(next.ID, well, nil))
	fx.forge.repoErr = &types.RateLimitError{}
	of := func() model.ForgeCheck {
		_, calls := fx.look(t)
		assert.NotContains(t, calls, "repo 12")
		repo, err := fx.store.GetRepo(next.ID)
		require.NoError(t, err)
		return repo.ForgeCheck
	}
	fx.clock.Add(checkEvery)
	assert.Equal(t, well, of())
	fx.clock.Add(noAnswerFor)
	assert.Equal(t, model.ForgeCheck{State: model.ForgeUnchecked, Reason: reasonNoAnswer, CheckedAt: well.CheckedAt}, of())
}

// TestUnsettledWithoutCheck: on a forge the server does not check a refusal stays until
// it is settled.
func TestUnsettledWithoutCheck(t *testing.T) {
	fx := newCheckFixture(t)
	f := uncheckedForge{fx.fixture.forge, fx.forge}
	fx.r.forgeOf = func(*model.Repo) (forge.Forge, error) { return f, nil }
	other := &model.Repo{ForgeID: 1, ForgeRemoteID: "11", Owner: "owner", Name: "new", FullName: "owner/new"}
	require.NoError(t, fx.store.CreateRepo(other))
	follow := func() error {
		fx.moved("owner", "", "new")
		told := fx.forge.repo
		return Follow(t.Context(), fx.store, f, fx.user, fx.stored(t), &told, model.ByServer)
	}
	require.Error(t, follow())
	is, _ := fx.look(t)
	assert.Equal(t, model.ForgeUnsettled, is.State)
	assert.Equal(t, nameTaken("owner/new").Error()+thenAgain, is.Reason)
	require.NoError(t, fx.store.DeleteRepo(other))
	require.NoError(t, follow())
	is, _ = fx.look(t)
	assert.Equal(t, []any{model.ForgeUnchecked, reasonNoCheck}, []any{is.State, is.Reason})
}

// TestCheckKeepsUnsettled: what a person is to settle is told, whatever else is found, until
// the forge tells it settled.
func TestCheckKeepsUnsettled(t *testing.T) {
	for name, test := range map[string]struct {
		change  func(*checkFixture)
		settles bool
	}{
		"gone":                                 {change: func(fx *checkFixture) { fx.forge.repoErr = types.ErrRepoNotFound }},
		"denied":                               {change: func(fx *checkFixture) { fx.forge.repoErr = types.ErrRepoDenied }},
		"no user":                              {change: func(fx *checkFixture) { fx.repo.UserID = 0 }},
		"no answer":                            {change: func(fx *checkFixture) { fx.forge.repoErr = errors.New("bad gateway") }},
		"settled":                              {change: func(*checkFixture) {}, settles: true},
		"settled, and its webhook is not told": {change: func(fx *checkFixture) { fx.forge.hooksErr = types.ErrHookForbidden }, settles: true},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newCheckFixture(t)
			test.change(fx)
			require.NoError(t, fx.store.UpdateRepo(fx.repo))
			was := model.ForgeCheck{State: model.ForgeUnsettled, Reason: "settle it"}
			require.NoError(t, fx.store.RepoForgeChecked(fx.repo.ID, was, nil))
			for range 3 {
				is, _ := fx.look(t)
				if test.settles {
					assert.NotEqual(t, model.ForgeUnsettled, is.State)
				} else {
					assert.Equal(t, []any{was.State, was.Reason}, []any{is.State, is.Reason})
				}
				fx.clock.Add(noAnswerFor)
			}
		})
	}
}

// TestCheckLimited: when the forge limits the calls of the owner while a webhook is put
// right, or another repo is asked for, the owner's other repos wait.
func TestCheckLimited(t *testing.T) {
	limited := &types.RateLimitError{}
	for name, limit := range map[string]func(*testing.T, *checkFixture){
		"to put it right": func(_ *testing.T, fx *checkFixture) { fx.forge.hooks, fx.forge.mendErr = nil, limited },
		"to prove the owner": func(t *testing.T, fx *checkFixture) {
			acme := &model.Org{ForgeID: 1, Name: "acme"}
			require.NoError(t, fx.store.OrgCreate(acme))
			fx.other(t, acme, nil)
			fx.forge.othersErr = limited
			fx.moved("acme", "6", "repo")
		},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newCheckFixture(t)
			limit(t, fx)
			require.NoError(t, fx.store.CreateRepo(&model.Repo{
				ForgeID: 1, ForgeRemoteID: "12", Owner: "owner", Name: "yet", FullName: "owner/yet", OrgID: fx.org.ID, UserID: fx.user.ID, IsActive: true, WebhookSecret: "s",
			}))
			is, calls := fx.look(t)
			assert.Empty(t, is.State)
			assert.NotContains(t, calls, "repo 12")
			assert.Equal(t, "owner/repo", fx.stored(t).FullName)
		})
	}
}

func TestReasonsFit(t *testing.T) {
	const most = 500 // of the column
	long := strings.Repeat("x", 200)
	all := "The webhook has a wrong token and is turned off and does not send all events. "
	for _, reason := range []string{
		all + reasonForbidden, nameTaken(long).Error() + thenAgain, orgNameTaken(long).Error() + thenAgain, ownerUntold(long).Error() + thenAgain, nameWentOn(long).Error() + thenAgain,
	} {
		assert.LessOrEqual(t, len(reason), most, reason)
	}
}

func TestCheckOnAnotherForge(t *testing.T) {
	fx := newCheckFixture(t)
	fx.r.forgeOf = func(*model.Repo) (forge.Forge, error) { return fx.fixture.forge, nil }
	is, _ := fx.look(t)
	assert.Equal(t, model.ForgeUnchecked, is.State)
	assert.Equal(t, reasonNoCheck, is.Reason)
	Connected(fx.store, fx.fixture.forge, fx.repo)
	assert.Equal(t, is, fx.stored(t).ForgeCheck)
}

// moved has the forge tell the repo of the owner with the id.
func (fx *checkFixture) moved(owner, id, name string) {
	r := &fx.forge.repo
	r.Owner, r.OwnerRemoteID, r.Name, r.FullName = owner, model.ForgeRemoteID(id), name, owner+"/"+name
}

func (fx *checkFixture) orgOf(t *testing.T, id int64) *model.Org {
	t.Helper()
	org, err := fx.store.OrgGet(id)
	require.NoError(t, err)
	return org
}

func TestCheckLearnsTheOwner(t *testing.T) {
	fx := newCheckFixture(t)
	assert.Empty(t, fx.orgOf(t, fx.org.ID).ForgeRemoteID)
	fx.look(t)
	assert.Equal(t, model.ForgeRemoteID("5"), fx.orgOf(t, fx.org.ID).ForgeRemoteID)

	// the name is another's now
	fx.clock.Add(checkEvery)
	fx.moved("owner", "6", "repo")
	is, _ := fx.look(t)
	assert.Equal(t, model.ForgeUnsettled, is.State)
	assert.Contains(t, is.Reason, toldOther)
	assert.Equal(t, model.ForgeRemoteID("5"), fx.orgOf(t, fx.org.ID).ForgeRemoteID)
}

func TestCheckMove(t *testing.T) {
	const same, made = 0, -1
	acme := func(id string) func(*testing.T, *checkFixture) int64 {
		return func(t *testing.T, fx *checkFixture) int64 {
			org := &model.Org{ForgeID: 1, Name: "acme", ForgeRemoteID: model.ForgeRemoteID(id)}
			require.NoError(t, fx.store.OrgCreate(org))
			return org.ID
		}
	}
	for name, test := range map[string]struct {
		learned   bool // the id of the old owner is kept
		owner, id string
		oldGone   bool
		change    func(*testing.T, *checkFixture) int64 // the organization it is of then
		org       string                                // the name of the one it was of
	}{
		"renamed":               {learned: true, owner: "owner", id: "5", org: "owner"},
		"the case of the owner": {learned: true, owner: "Owner", id: "5", org: "owner"},
		"the owner renamed":     {learned: true, owner: "acme", id: "5", oldGone: true, org: "acme"},
		"the owner renamed, the old name another's": {learned: true, owner: "acme", id: "5", org: "acme"},
		"transferred":                     {learned: true, owner: "acme", id: "6", change: func(*testing.T, *checkFixture) int64 { return made }, org: "owner"},
		"transferred, the old owner gone": {learned: true, owner: "acme", id: "6", oldGone: true, change: func(*testing.T, *checkFixture) int64 { return made }, org: "owner"},
		"the old id is not known":         {owner: "acme", id: "5", oldGone: true, change: func(*testing.T, *checkFixture) int64 { return made }, org: "owner"},
		"the new id is not told":          {learned: true, owner: "acme", oldGone: true, change: func(*testing.T, *checkFixture) int64 { return made }, org: "owner"},
		"to an organization there is":     {learned: true, owner: "acme", id: "6", change: acme("6"), org: "owner"},
		"to one whose id is not known":    {learned: true, owner: "acme", id: "6", change: acme(""), org: "owner"},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newCheckFixture(t)
			if test.learned {
				require.NoError(t, fx.store.OrgSetRemoteID(fx.org.ID, "5"))
			}
			if test.oldGone {
				delete(fx.forge.owners, "owner")
			}
			fx.forge.owners[test.owner] = test.id
			secret := &model.Secret{OrgID: fx.org.ID, Name: "s", Value: "1", Events: []model.WebhookEvent{model.EventPush}}
			require.NoError(t, fx.store.SecretCreate(secret, model.ChangedBy{}))
			want := int64(same)
			if test.change != nil {
				want = test.change(t, fx)
			}
			fx.moved(test.owner, test.id, "engine")
			is, _ := fx.look(t)
			assert.Equal(t, model.ForgeOK, is.State)
			repo := fx.stored(t)
			assert.Equal(t, test.owner+"/engine", repo.FullName)
			old, err := fx.store.GetRepoName("owner/repo")
			require.NoError(t, err)
			assert.Equal(t, repo.ID, old.ID, "the old name leads to it")
			assert.Equal(t, test.org, fx.orgOf(t, fx.org.ID).Name)
			switch want {
			case same:
				assert.Equal(t, fx.org.ID, repo.OrgID)
			case made:
				assert.NotEqual(t, fx.org.ID, repo.OrgID)
				org := fx.orgOf(t, repo.OrgID)
				assert.Equal(t, test.owner, org.Name)
				assert.Equal(t, int64(1), org.ForgeID)
				assert.Equal(t, model.ForgeRemoteID(test.id), org.ForgeRemoteID)
			default:
				assert.Equal(t, want, repo.OrgID)
			}
			secrets, err := fx.store.SecretList(repo, true, &model.ListOptionsWithAll{All: true})
			require.NoError(t, err)
			assert.Len(t, secrets, map[bool]int{true: 1}[want == same], "those of the organization it is of")
			log := fx.journal(t)
			require.Len(t, log, 1)
			assert.Equal(t, "repo", log[0].Name)
		})
	}
}

// TestCheckMoveUntold: nothing is changed of a repo whose new owner the forge does not
// tell of, or whose owner or name is another's here.
func TestCheckMoveUntold(t *testing.T) {
	fx := newCheckFixture(t)
	stays := func() {
		t.Helper()
		assert.Equal(t, "owner/repo", fx.stored(t).FullName)
		assert.Equal(t, fx.org.ID, fx.stored(t).OrgID)
		assert.Empty(t, fx.journal(t))
	}
	fx.moved("acme", "6", "repo")
	is, calls := fx.look(t)
	assert.Empty(t, is.State, "the forge fails to tell of acme")
	assert.Equal(t, []string{"repo 10"}, calls)
	stays()

	acme := &model.Org{ForgeID: 1, Name: "acme", ForgeRemoteID: "7"}
	require.NoError(t, fx.store.OrgCreate(acme))
	fx.clock.Add(askAgain)
	is, _ = fx.look(t)
	assert.Equal(t, model.ForgeUnsettled, is.State)
	assert.Contains(t, is.Reason, toldOther)
	stays()

	fx.clock.Add(checkEvery)
	fx.moved("acme", "7", "repo")
	require.NoError(t, fx.store.CreateRepo(&model.Repo{ForgeID: 1, ForgeRemoteID: "11", Owner: "acme", Name: "repo", FullName: "acme/repo"}))
	is, _ = fx.look(t)
	assert.Equal(t, model.ForgeUnsettled, is.State)
	assert.Equal(t, nameTaken("acme/repo").Error()+thenAgain, is.Reason)
	stays()
}

// TestCheckMoveToOneThereIs: the organization with the name of the new owner takes the
// repo once it is told to be that owner's; else it stays, and that is shown.
func TestCheckMoveToOneThereIs(t *testing.T) {
	acmeIs := func(id string) *model.Repo {
		return &model.Repo{Owner: "Acme", Name: "other", FullName: "Acme/other", OwnerRemoteID: model.ForgeRemoteID(id)}
	}
	for name, test := range map[string]struct {
		change func(*testing.T, *checkFixture, *model.Org)
		id     string // that is told of the owner
		moves  bool
		reason string
		known  string // the id of acme then
	}{
		"it is empty": {change: func(*testing.T, *checkFixture, *model.Org) {}, id: "6", moves: true, known: "6"},
		"another repo of it is of the owner": {change: func(t *testing.T, fx *checkFixture, acme *model.Org) {
			fx.other(t, acme, acmeIs("6"))
		}, id: "6", moves: true, known: "6"},
		"another repo of it is of another by now": {change: func(t *testing.T, fx *checkFixture, acme *model.Org) {
			fx.other(t, acme, &model.Repo{Owner: "renamed", Name: "other", FullName: "renamed/other", OwnerRemoteID: "7"})
		}, id: "6", reason: toldNotKnown},
		"another repo of it is gone": {change: func(t *testing.T, fx *checkFixture, acme *model.Org) {
			fx.other(t, acme, nil)
		}, id: "6", reason: toldNotKnown},
		"the user may not see another repo of it": {change: func(t *testing.T, fx *checkFixture, acme *model.Org) {
			fx.other(t, acme, acmeIs("6"))
			fx.forge.othersErr = types.ErrRepoDenied
		}, id: "6", reason: toldNotKnown},
		"the token is refused of another repo of it": {change: func(t *testing.T, fx *checkFixture, acme *model.Org) {
			fx.other(t, acme, acmeIs("6"))
			fx.forge.othersErr = types.ErrTokenRefused
		}, id: "6", reason: toldNotKnown},
		"the forge fails to tell of another repo of it": {change: func(t *testing.T, fx *checkFixture, acme *model.Org) {
			fx.other(t, acme, acmeIs("6"))
			fx.forge.othersErr = errors.New("bad gateway")
		}, id: "6"},
		"it has a secret": {change: func(t *testing.T, fx *checkFixture, acme *model.Org) {
			require.NoError(t, fx.store.SecretCreate(&model.Secret{OrgID: acme.ID, Name: "s", Value: "1", Events: []model.WebhookEvent{model.EventPush}}, model.ChangedBy{}))
		}, id: "6", reason: toldNotKnown},
		"another organization has the id": {change: func(t *testing.T, fx *checkFixture, _ *model.Org) {
			require.NoError(t, fx.store.OrgCreate(&model.Org{ForgeID: 1, Name: "was", ForgeRemoteID: "6"}))
		}, id: "6", reason: toldOther},
		"no id is told, another repo has the owner": {change: func(t *testing.T, fx *checkFixture, acme *model.Org) {
			fx.other(t, acme, acmeIs(""))
		}, moves: true},
		"no id is told, it has a secret": {change: func(t *testing.T, fx *checkFixture, acme *model.Org) {
			require.NoError(t, fx.store.SecretCreate(&model.Secret{OrgID: acme.ID, Name: "s", Value: "1", Events: []model.WebhookEvent{model.EventPush}}, model.ChangedBy{}))
		}, reason: toldNotKnown},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newCheckFixture(t)
			acme := &model.Org{ForgeID: 1, Name: "acme"}
			require.NoError(t, fx.store.OrgCreate(acme))
			test.change(t, fx, acme)
			fx.moved("acme", test.id, "repo")
			is, _ := fx.look(t)
			assert.Equal(t, model.ForgeRemoteID(test.known), fx.orgOf(t, acme.ID).ForgeRemoteID)
			assert.Contains(t, is.Reason, test.reason)
			if test.moves {
				assert.Equal(t, model.ForgeOK, is.State)
				assert.Equal(t, acme.ID, fx.stored(t).OrgID)
				assert.Equal(t, "acme/repo", fx.stored(t).FullName)
				return
			}
			if test.reason != "" {
				assert.Equal(t, model.ForgeUnsettled, is.State)
			} else {
				assert.Empty(t, is.State, "asked again")
			}
			assert.Equal(t, fx.org.ID, fx.stored(t).OrgID)
			assert.Equal(t, "owner/repo", fx.stored(t).FullName)
		})
	}
}

// other has the organization another repo, which the forge tells to be told.
func (fx *checkFixture) other(t *testing.T, org *model.Org, told *model.Repo) {
	t.Helper()
	require.NoError(t, fx.store.CreateRepo(&model.Repo{ForgeID: 1, ForgeRemoteID: "20", Owner: org.Name, Name: "other", FullName: org.Name + "/other", OrgID: org.ID}))
	if told != nil {
		told.ForgeRemoteID = "20"
	}
	fx.forge.others = map[model.ForgeRemoteID]*model.Repo{"20": told}
}

func TestOrgOfNew(t *testing.T) {
	fx := newCheckFixture(t)
	of := func(owner, id string) (*model.Org, error) {
		return OrgOfNew(t.Context(), fx.store, fx.forge, fx.user, &model.Repo{ForgeID: 1, ForgeRemoteID: "30", Owner: owner, Name: "new", FullName: owner + "/new", OwnerRemoteID: model.ForgeRemoteID(id)})
	}
	fx.forge.owners["acme"] = "6"
	acme, err := of("acme", "6")
	require.NoError(t, err)
	assert.Equal(t, model.ForgeRemoteID("6"), fx.orgOf(t, acme.ID).ForgeRemoteID)
	again, err := of("Acme", "6")
	require.NoError(t, err)
	assert.Equal(t, acme.ID, again.ID)
	again, err = of("renamed", "6")
	require.NoError(t, err)
	assert.Equal(t, acme.ID, again.ID)
	assert.Equal(t, "renamed", fx.orgOf(t, acme.ID).Name)
	fx.forge.owners["acme"] = "6"
	_, err = of("acme", "6")
	require.NoError(t, err)
	_, err = of("acme", "7")
	require.ErrorContains(t, err, toldOther)
	again, err = of("acme", "")
	require.NoError(t, err)
	assert.Equal(t, acme.ID, again.ID, "a forge that tells no id")

	fx.forge.others = map[model.ForgeRemoteID]*model.Repo{"10": nil}
	fx.user.ForgeRemoteID = "5"
	require.NoError(t, fx.store.UpdateUserCols(fx.user, "forge_remote_id"))
	require.NoError(t, fx.store.SecretCreate(&model.Secret{OrgID: fx.org.ID, Name: "s", Value: "1", Events: []model.WebhookEvent{model.EventPush}}, model.ChangedBy{}))
	own, err := of("owner", "5")
	require.NoError(t, err)
	assert.Equal(t, fx.org.ID, own.ID, "that of the user with the ID")
	assert.Equal(t, model.ForgeRemoteID("5"), fx.orgOf(t, own.ID).ForgeRemoteID)
}

// TestFollowAnotherRepo: a person has the repo here follow another one of the forge, that
// was made anew or is chosen, with the name of the owner it had.
func TestFollowAnotherRepo(t *testing.T) {
	fx := newCheckFixture(t)
	told := *fx.repo
	told.ForgeRemoteID, told.OwnerRemoteID = "11", "6"
	follow := func() error {
		return Follow(t.Context(), fx.store, fx.forge, fx.user, fx.stored(t), &told, model.ChangedBy{Login: "alice"})
	}
	require.ErrorContains(t, follow(), toldNotKnown, "it is not told to be the same owner")
	assert.Contains(t, fx.stored(t).ForgeCheck.Reason, toldNotKnown)
	assert.Empty(t, fx.orgOf(t, fx.org.ID).ForgeRemoteID)

	require.NoError(t, fx.store.OrgSetRemoteID(fx.org.ID, "6"))
	told.Name, told.FullName = "anew", "owner/anew"
	require.NoError(t, follow())
	assert.Equal(t, "owner/anew", fx.stored(t).FullName)
	require.Len(t, fx.journal(t), 1)
	assert.Equal(t, "alice", fx.journal(t)[0].Login)
}

// TestProcessAsksTheForge: what a webhook says of the name and the owner is only why the
// forge is asked; when nothing is another it is not.
func TestProcessAsksTheForge(t *testing.T) {
	type place struct{ owner, id, name, fullName string }
	was := place{"owner", "5", "repo", "owner/repo"}
	const asked = "repo 10"
	for name, test := range map[string]struct {
		known  string // the id of the organization
		hooked place
		told   place // by the forge
		asks   bool
		is     string // the name then
		org    string // the id of the organization then
		reason string
	}{
		"nothing is another":                {known: "5", hooked: was, told: was, is: "owner/repo", org: "5"},
		"no id is told":                     {known: "5", hooked: place{"owner", "", "repo", "owner/repo"}, told: was, is: "owner/repo", org: "5"},
		"the id is not known":               {hooked: was, told: was, asks: true, is: "owner/repo", org: "5"},
		"the forge tells another id":        {hooked: place{"owner", "6", "repo", "owner/repo"}, told: was, asks: true, is: "owner/repo", org: "5"},
		"only the webhook has another id":   {known: "5", hooked: place{"owner", "6", "repo", "owner/repo"}, told: was, asks: true, is: "owner/repo", org: "5"},
		"only the webhook has another name": {known: "5", hooked: place{"owner", "5", "x", "owner/x"}, told: was, asks: true, is: "owner/repo", org: "5"},
		"the names of the webhook differ":   {known: "5", hooked: place{"owner", "5", "repo", "acme/repo"}, told: was, asks: true, is: "owner/repo", org: "5"},
		"another owner has the name":        {known: "5", hooked: place{"owner", "6", "repo", "owner/repo"}, told: place{"owner", "6", "repo", "owner/repo"}, asks: true, is: "owner/repo", org: "5", reason: toldOther},
		"the names of the forge differ":     {known: "5", hooked: place{"owner", "5", "x", "owner/x"}, told: place{"owner", "5", "x", "acme/x"}, asks: true, is: "owner/repo", org: "5", reason: "-"},
		"renamed":                           {known: "5", hooked: place{"owner", "5", "x", "owner/x"}, told: place{"owner", "5", "x", "owner/x"}, asks: true, is: "owner/x", org: "5"},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newCheckFixture(t)
			if test.known != "" {
				require.NoError(t, fx.store.OrgSetRemoteID(fx.org.ID, model.ForgeRemoteID(test.known)))
			}
			set := func(r *model.Repo, is place) {
				r.Owner, r.OwnerRemoteID, r.Name, r.FullName = is.owner, model.ForgeRemoteID(is.id), is.name, is.fullName
			}
			set(&fx.forge.repo, test.told)
			hooked := *fx.repo
			set(&hooked, test.hooked)
			fx.inbox.forgeOf = func(*model.Repo) (forge.Forge, error) { return fx.forge, nil }
			fx.fixture.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(&hooked, skipped(), nil).Once()
			fx.receive(t, "one")
			fx.run(t)

			d := fx.delivery(t, "one")
			assert.Zero(t, d.PipelineID)
			if test.reason != "" {
				state := model.DeliveryFailed // a refusal holds back no other
				if test.reason == "-" {
					state = model.DeliveryPending
				}
				assert.Equal(t, state, d.State)
			} else {
				assert.Equal(t, model.DeliveryIgnored, d.State)
			}
			if test.reason != "-" {
				assert.Contains(t, fx.stored(t).ForgeCheck.Reason, test.reason)
				assert.Equal(t, test.reason != "", fx.stored(t).ForgeCheck.State == model.ForgeUnsettled)
			}
			if test.asks {
				require.Len(t, fx.forge.calls, 1)
				assert.Contains(t, fx.forge.calls[0], asked)
			} else {
				assert.Empty(t, fx.forge.calls)
			}
			assert.Equal(t, test.is, fx.stored(t).FullName)
			assert.Equal(t, fx.org.ID, fx.stored(t).OrgID)
			assert.Equal(t, model.ForgeRemoteID(test.org), fx.orgOf(t, fx.org.ID).ForgeRemoteID)
		})
	}
}

// TestProcessToldOfTheRepo: a webhook that tells another branch, address or visibility than
// is known has the forge asked, whose answer is what is written; what it leaves out it
// does not tell.
func TestProcessToldOfTheRepo(t *testing.T) {
	was := model.Repo{
		Branch: "main", ForgeURL: "https://f/r", Clone: "https://f/r.git", CloneSSH: "git@f:r",
		ForgeVisibility: model.VisibilityPrivate, IsSCMPrivate: true,
	}
	set := func(r *model.Repo, is model.Repo) {
		r.Branch, r.ForgeURL, r.Clone, r.CloneSSH = is.Branch, is.ForgeURL, is.Clone, is.CloneSSH
		r.ForgeVisibility, r.IsSCMPrivate = is.ForgeVisibility, is.IsSCMPrivate
	}
	with := func(change func(*model.Repo)) model.Repo {
		is := was
		change(&is)
		return is
	}
	public := with(func(r *model.Repo) { r.ForgeVisibility, r.IsSCMPrivate = model.VisibilityPublic, false })
	trunk := with(func(r *model.Repo) { r.Branch = "trunk" })
	for name, test := range map[string]struct {
		hooked, told, is model.Repo
		asks             bool
	}{
		"nothing is another":                    {hooked: was, told: trunk, is: was},
		"it tells nothing of it":                {told: trunk, is: was},
		"the branch":                            {hooked: trunk, told: trunk, is: trunk, asks: true},
		"only the webhook tells it":             {hooked: trunk, told: was, is: was, asks: true},
		"the visibility":                        {hooked: public, told: public, is: public, asks: true},
		"only the webhook tells the visibility": {hooked: public, told: was, is: was, asks: true},
		"the forge leaves it out": {
			hooked: trunk, told: with(func(r *model.Repo) { r.Branch, r.ForgeVisibility, r.IsSCMPrivate = "trunk", "", false }), is: trunk, asks: true,
		},
		"the address":        {hooked: with(func(r *model.Repo) { r.ForgeURL = "https://x" }), told: was, is: was, asks: true},
		"that to clone":      {hooked: with(func(r *model.Repo) { r.Clone = "https://x" }), told: was, is: was, asks: true},
		"that to clone, ssh": {hooked: with(func(r *model.Repo) { r.CloneSSH = "git@x" }), told: was, is: was, asks: true},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newCheckFixture(t)
			require.NoError(t, fx.store.OrgSetRemoteID(fx.org.ID, "5"))
			set(fx.repo, was)
			require.NoError(t, fx.store.RepoTold(fx.repo))
			hooked := *fx.repo
			set(&hooked, test.hooked)
			set(&fx.forge.repo, test.told)
			fx.inbox.forgeOf = func(*model.Repo) (forge.Forge, error) { return fx.forge, nil }
			fx.fixture.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(&hooked, skipped(), nil).Once()
			fx.receive(t, "one")
			fx.run(t)
			assert.Equal(t, model.DeliveryIgnored, fx.delivery(t, "one").State)
			if test.asks {
				assert.Equal(t, []string{"repo 10ownerrepo"}, fx.forge.calls)
			} else {
				assert.Empty(t, fx.forge.calls)
			}
			var is model.Repo
			set(&is, *fx.stored(t))
			assert.Equal(t, test.is, is)
		})
	}
}

// TestProcessTakesTurns: a webhook that has something to write does not wait for who
// connects the repo just now, and is tried again; another is not held back.
func TestProcessTakesTurns(t *testing.T) {
	fx := newCheckFixture(t)
	require.NoError(t, fx.store.OrgSetRemoteID(fx.org.ID, "5"))
	fx.inbox.forgeOf = func(*model.Repo) (forge.Forge, error) { return fx.forge, nil }
	fx.moved("owner", "5", "engine")
	unlock := LockRepo(fx.repo.ID)

	same := *fx.repo
	fx.fixture.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(&same, skipped(), nil).Once()
	fx.receive(t, "same")
	fx.run(t)
	assert.Equal(t, model.DeliveryIgnored, fx.delivery(t, "same").State)

	renamed := fx.forge.repo
	fx.fixture.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(&renamed, skipped(), nil).Twice()
	fx.receive(t, "renamed")
	fx.run(t)
	d := fx.delivery(t, "renamed")
	assert.Equal(t, model.DeliveryPending, d.State)
	assert.Equal(t, errConnecting.Error(), d.Error)
	assert.Empty(t, fx.forge.calls)
	assert.Equal(t, "owner/repo", fx.stored(t).FullName)

	unlock()
	fx.clock.Add(firstRetryDelay)
	fx.run(t)
	assert.Equal(t, model.DeliveryIgnored, fx.delivery(t, "renamed").State)
	assert.Equal(t, "owner/engine", fx.stored(t).FullName)
	LockRepo(fx.repo.ID)() // it is free again
}

// timedForge tells how long it is waited for.
type timedForge struct {
	*checkedForge
	left time.Duration
}

func (f *timedForge) Repo(ctx context.Context, u *model.User, id model.ForgeRemoteID, owner, name string) (*model.Repo, error) {
	if until, ok := ctx.Deadline(); ok {
		f.left = time.Until(until)
	}
	return f.checkedForge.Repo(ctx, u, id, owner, name)
}

// TestAskForge: the repo is looked at anew once it is locked, and the forge is not asked
// for what was written meanwhile; else it is not waited for longer than a check may take.
func TestAskForge(t *testing.T) {
	fx := newCheckFixture(t)
	require.NoError(t, fx.store.OrgSetRemoteID(fx.org.ID, "5"))
	f := &timedForge{checkedForge: fx.forge}
	was, hooked := *fx.repo, *fx.repo
	hooked.Branch = "trunk"
	fx.forge.repo.Branch = "trunk"
	require.NoError(t, fx.inbox.askForge(t.Context(), f, fx.user, &was, &hooked))
	assert.Len(t, fx.forge.calls, 1)
	assert.Equal(t, "trunk", fx.stored(t).Branch)
	assert.Positive(t, f.left)
	assert.LessOrEqual(t, f.left, repoTimeout)

	require.NoError(t, fx.inbox.askForge(t.Context(), f, fx.user, &was, &hooked))
	assert.Len(t, fx.forge.calls, 1, "it is known by now")
}

// TestProcessAsTheNewUser: the forge is not asked as who the repo was of before.
func TestProcessAsTheNewUser(t *testing.T) {
	fx := newCheckFixture(t)
	was := *fx.repo
	other := &model.User{ForgeID: 1, ForgeRemoteID: "8", Login: "bob", Hash: "b"}
	require.NoError(t, fx.store.CreateUser(other))
	repo := fx.stored(t)
	repo.UserID = other.ID
	require.NoError(t, fx.store.UpdateRepo(repo))
	hooked := was
	hooked.Branch = "trunk"
	require.ErrorIs(t, fx.inbox.askForge(t.Context(), fx.forge, fx.user, &was, &hooked), errConnecting)
	assert.Empty(t, fx.forge.calls)
}

func TestFollowLearnsInAnyCase(t *testing.T) {
	fx := newCheckFixture(t)
	fx.moved("Owner", "5", "repo")
	is, _ := fx.look(t)
	assert.Equal(t, model.ForgeOK, is.State)
	assert.Equal(t, model.ForgeRemoteID("5"), fx.orgOf(t, fx.org.ID).ForgeRemoteID)
	assert.Equal(t, fx.org.ID, fx.stored(t).OrgID)
}

// TestFollowToAnAccount: to the account of a person, whose organization is made; the pull
// requests are judged by its settings.
func TestFollowToAnAccount(t *testing.T) {
	fx := newCheckFixture(t)
	reader := pulls.New(fx.store, nil, nil)
	runner, err := jobs.New(fx.store, jobs.Options{})
	require.NoError(t, err)
	require.NoError(t, reader.Register(runner, nil))
	server.Config.Services.Pulls = reader
	t.Cleanup(func() { server.Config.Services.Pulls = nil })
	judged := func() int {
		queued, err := fx.store.JobsOfKind(pulls.JudgeJobKind)
		require.NoError(t, err)
		return len(queued)
	}
	fx.moved("owner", "5", "engine")
	fx.look(t)
	assert.Zero(t, judged(), "the organization is the same")

	fx.forge.owners["ann"], fx.forge.person = "6", "ann"
	fx.moved("ann", "6", "engine")
	fx.clock.Add(checkEvery)
	fx.look(t)
	assert.True(t, fx.orgOf(t, fx.stored(t).OrgID).IsUser)
	assert.Equal(t, 1, judged())
}

// TestFollowARenamedUser: the organization of a user who has another name by now is told by
// their ID, though that was not kept with it.
func TestFollowARenamedUser(t *testing.T) {
	fx := newCheckFixture(t)
	fx.user.ForgeRemoteID = "7"
	require.NoError(t, fx.store.UpdateUserCols(fx.user, "forge_remote_id"))
	fx.moved("rob", "7", "a")
	hooked := fx.forge.repo
	fx.inbox.forgeOf = func(*model.Repo) (forge.Forge, error) { return fx.forge, nil }
	fx.fixture.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(&hooked, skipped(), nil).Once()
	fx.receive(t, "first")
	fx.run(t)
	is := fx.stored(t)
	assert.Equal(t, "rob/a", is.FullName)
	assert.Equal(t, fx.org.ID, is.OrgID)
	org := fx.orgOf(t, fx.org.ID)
	assert.Equal(t, []string{"rob", "7"}, []string{org.Name, string(org.ForgeRemoteID)})
}

// TestFollowOfTwoOrganizations: a person may have two organizations here, as their login
// was another once. A repo stays in the one it is in, whichever has the ID.
func TestFollowOfTwoOrganizations(t *testing.T) {
	for _, first := range []bool{false, true} {
		fx := newCheckFixture(t)
		was := &model.Org{Name: "was", ForgeID: 1, IsUser: true}
		require.NoError(t, fx.store.OrgCreate(was))
		fx.user.OrgID, fx.user.ForgeRemoteID = was.ID, "5"
		require.NoError(t, fx.store.UpdateUserCols(fx.user, "org_id", "forge_remote_id"))
		if first {
			require.NoError(t, fx.store.OrgSetRemoteID(was.ID, "5"))
		}
		told := *fx.repo
		told.OwnerRemoteID = "5"
		for range 2 {
			require.NoError(t, Follow(t.Context(), fx.store, fx.forge, fx.user, fx.stored(t), &told, model.ByServer))
			assert.Equal(t, fx.org.ID, fx.stored(t).OrgID)
			assert.NotEqual(t, model.ForgeUnsettled, fx.stored(t).ForgeCheck.State)
		}
		assert.Equal(t, "was", fx.orgOf(t, was.ID).Name)
	}
}

func TestFollowNameWentOn(t *testing.T) {
	fx := newCheckFixture(t)
	fx.moved("acme", "6", "repo")
	fx.forge.owners["acme"] = "7"
	is, _ := fx.look(t)
	assert.Equal(t, model.ForgeUnsettled, is.State)
	assert.Equal(t, nameWentOn("acme").Error()+thenAgain, is.Reason)
	_, err := fx.store.OrgFindByName("acme", 1)
	require.ErrorIs(t, err, store_types.ErrRecordNotExist)
}

// TestProcessAfterARefusal: the forge is asked again by the next webhook, though that
// tells nothing new; once it is settled that is told no more, and the repo is looked at.
func TestProcessAfterARefusal(t *testing.T) {
	fx := newCheckFixture(t)
	require.NoError(t, fx.store.OrgSetRemoteID(fx.org.ID, "5"))
	fx.inbox.forgeOf = func(*model.Repo) (forge.Forge, error) { return fx.forge, nil }
	hooked := func(guid, id string) *model.WebhookDelivery {
		fx.moved("owner", id, "repo")
		repo := fx.forge.repo
		fx.forge.calls = nil
		fx.fixture.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(&repo, skipped(), nil).Once()
		fx.receive(t, guid)
		fx.run(t)
		return fx.delivery(t, guid)
	}
	assert.Equal(t, model.DeliveryFailed, hooked("refused", "6").State)
	assert.Equal(t, model.ForgeUnsettled, fx.stored(t).ForgeCheck.State)
	assert.Equal(t, model.DeliveryIgnored, hooked("settled", "5").State)
	assert.Equal(t, []string{"repo 10ownerrepo"}, fx.forge.calls)
	assert.Equal(t, model.ForgeCheck{}, fx.stored(t).ForgeCheck)
	assert.Equal(t, model.DeliveryIgnored, hooked("again", "5").State)
	assert.Empty(t, fx.forge.calls)
	is, _ := fx.look(t)
	assert.Equal(t, model.ForgeOK, is.State)
}

// uncheckedForge is checkedForge as one the server does not check repos on: it tells no
// ids of owners.
type uncheckedForge struct {
	*forge_mocks.MockForge
	of *checkedForge
}

func (f uncheckedForge) Repo(ctx context.Context, u *model.User, id model.ForgeRemoteID, owner, name string) (*model.Repo, error) {
	told, err := f.of.Repo(ctx, u, id, owner, name)
	told.OwnerRemoteID = ""
	return told, err
}

func (f uncheckedForge) Org(ctx context.Context, u *model.User, name string) (*model.Org, error) {
	org, err := f.of.Org(ctx, u, name)
	if err == nil {
		org.ForgeRemoteID = ""
	}
	return org, err
}

// TestProcessMove: a webhook that tells another owner has the repo moved at once, as the
// forge tells it is by now; one from before that does not move it back.
func TestProcessMove(t *testing.T) {
	for _, checks := range []bool{true, false} {
		t.Run(strconv.FormatBool(checks), func(t *testing.T) {
			fx := newCheckFixture(t)
			var f forge.Forge = fx.forge
			if !checks {
				f = uncheckedForge{fx.fixture.forge, fx.forge}
			}
			fx.inbox.forgeOf = func(*model.Repo) (forge.Forge, error) { return f, nil }
			hooked := func(guid, owner, name string) *model.WebhookDelivery {
				repo := *fx.repo
				repo.Owner, repo.Name, repo.FullName = owner, name, owner+"/"+name
				fx.fixture.forge.EXPECT().Hook(mock.Anything, mock.Anything).Return(&repo, skipped(), nil).Once()
				fx.receive(t, guid)
				fx.run(t)
				return fx.delivery(t, guid)
			}

			fx.moved("owner", "5", "engine")
			assert.Equal(t, model.DeliveryIgnored, hooked("name", "owner", "engine").State)
			assert.Equal(t, "owner/engine", fx.stored(t).FullName)
			assert.Equal(t, fx.org.ID, fx.stored(t).OrgID)

			fx.forge.owners["acme"] = "6"
			fx.moved("acme", "6", "engine")
			assert.Equal(t, model.DeliveryIgnored, hooked("new", "acme", "engine").State)
			repo := fx.stored(t)
			assert.Equal(t, "acme/engine", repo.FullName)
			assert.Equal(t, "acme", fx.orgOf(t, repo.OrgID).Name)
			assert.Equal(t, "owner", fx.orgOf(t, fx.org.ID).Name)

			assert.Equal(t, model.DeliveryIgnored, hooked("late", "owner", "engine").State)
			assert.Equal(t, "acme/engine", fx.stored(t).FullName)
			assert.Equal(t, repo.OrgID, fx.stored(t).OrgID)

			// its new owner cannot be told: no pipeline, and it stays where it is
			fx.moved("other", "7", "engine")
			d := hooked("untold", "other", "engine")
			assert.Equal(t, model.DeliveryPending, d.State, "tried again")
			assert.Zero(t, d.PipelineID)
			assert.Equal(t, repo.OrgID, fx.stored(t).OrgID)
			assert.Equal(t, "acme/engine", fx.stored(t).FullName)
			assert.Len(t, fx.journal(t), 2)
		})
	}
}

func TestSignedForOldToken(t *testing.T) {
	repo := &model.Repo{ID: 7, ForgeID: 1, ForgeRemoteID: "10", WebhookSecret: "secret"}
	old := map[string]string{"repo-id": strconv.Itoa(7)}
	assert.Equal(t, signedRight, signedFor(repo, checkLink+"/api/hook?access_token="+signedToken(t, old)))
	old["repo-id"] = "8"
	assert.Equal(t, signedWrong, signedFor(repo, checkLink+"/api/hook?access_token="+signedToken(t, old)))
}

func signedToken(t *testing.T, claims map[string]string) string {
	t.Helper()
	tok := token.New(token.HookToken)
	for key, value := range claims {
		tok.Set(key, value)
	}
	raw, err := tok.Sign("secret")
	require.NoError(t, err)
	return raw
}
