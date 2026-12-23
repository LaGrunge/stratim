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

package model

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"
)

// PullPerson is somebody who took part in the pull requests of a repo: worked
// on one as its author, was asked for a review or gave one. No bot, and no team.
type PullPerson struct {
	ID     int64 `xorm:"pk autoincr 'id'"`
	RepoID int64 `xorm:"NOT NULL UNIQUE(pull_person) 'repo_id'"`
	// LoginKey is PersonKey of the Login, which is as the forge told it.
	LoginKey string `xorm:"NOT NULL VARCHAR(255) UNIQUE(pull_person) 'login_key'"`
	Login    string `xorm:"NOT NULL VARCHAR(255) 'login'"`
	// Avatar is the URL of their picture, empty when not told.
	Avatar string `xorm:"TEXT 'avatar'"`
	// LastAt is when they last took part, by the forge's clock, unix seconds:
	// no more than PullPersonStep too early.
	LastAt int64 `xorm:"NOT NULL DEFAULT 0 'last_at'"`
}

// TableName returns the database table name for xorm.
func (PullPerson) TableName() string {
	return "pull_people"
}

// PullPersonStep is by how much, in seconds, LastAt of a PullPerson has to grow
// to be written: who takes part all day is not written each time.
const PullPersonStep = 24 * 60 * 60

// LoginKey is what the logins of one account have in common: a forge keeps the
// case one was made with, and takes any.
func LoginKey(login string) string {
	return strings.ToLower(login)
}

// PersonKey is LoginKey in letters every database compares as Go does, whatever
// its collation: two people never have the same.
func PersonKey(login string) string {
	key := url.QueryEscape(LoginKey(login))
	if len(key) > personMax {
		return fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
	}
	return key
}

// personMax is how long the columns of a login are.
const personMax = 255

// People are who took part in the pull request, each once.
func (p *Pull) People() []*PullPerson {
	var people []*PullPerson
	add := func(login, avatar string, at int64) {
		if login == "" || IsBot(login) || utf8.RuneCountInString(login) > personMax {
			return
		}
		key := PersonKey(login)
		for _, known := range people {
			if known.LoginKey == key {
				known.LastAt, known.Avatar = max(known.LastAt, at), cmp.Or(known.Avatar, avatar)
				return
			}
		}
		people = append(people, &PullPerson{RepoID: p.RepoID, LoginKey: key, Login: login, Avatar: avatar, LastAt: at})
	}
	if !p.AuthorBot {
		add(p.Author, p.AuthorAvatar, max(p.CreatedAt, p.LastAuthorAt))
	}
	for _, r := range p.Reviewers {
		at := max(r.RequestedAt, r.ReviewedAt, r.StateAt)
		if r.Requested {
			at = max(at, p.CreatedAt) // asked since then, if not told when
		}
		if !r.Team && at != 0 { // else they only wrote something
			add(r.Login, r.Avatar, at)
		}
	}
	return people
}
