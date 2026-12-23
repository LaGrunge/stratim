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

// Package pulls knows the pull requests of the repos: it keeps them as their
// forges tell them, and tells of an open one what it waits for and whose move
// it is.
//
// Reader keeps them in the store: the open ones of each active repo are read
// whole at first, then again and again, and at once after a webhook of one. A
// pull request no longer listed open, or that a webhook told of, is asked for
// by its number, and kept as merged or closed once the forge tells so; a forge
// that does not answer changes none. Writer is the one way their rows are
// written.
//
// The calls with one token are the calls of one owner: the forge limits them
// together, so the repos of an owner share a pace, and none is read while the
// forge takes no more. While it does not answer, one read at a time asks it.
//
// Of a forge that lists them, those that ended in the last HistoryFor are read
// too, with their reviews, behind the open ones.
//
// Fold makes the review of a pull request, its timeline and threads as the
// forge has them, into an Activity. Classify makes the facts about it and the
// time into a Verdict. Both are pure: no store, no forge, no clock.
//
// Times are unix seconds, 0 when unknown. Logins are compared by sameLogin and
// told as they are given.
package pulls
