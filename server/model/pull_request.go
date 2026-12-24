// Copyright 2023 Woodpecker Authors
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

// PullRequest is an open pull request as its forge lists it. Index and
// Title are always told; a forge fills the other fields it knows.
type PullRequest struct {
	Index ForgeRemoteID `json:"index"`
	Title string        `json:"title"`
	// Author is the forge login of who opened it; AuthorAvatar the URL of
	// their picture.
	Author       string `json:"author,omitempty"`
	AuthorAvatar string `json:"author_avatar,omitempty"`
	Draft        bool   `json:"draft,omitempty"`
	// HeadSHA is the sha of the newest commit of its source branch.
	HeadSHA      string `json:"head_sha,omitempty"`
	SourceBranch string `json:"source_branch,omitempty"`
	// FromFork: its source branch is one of another repo.
	FromFork     bool   `json:"from_fork,omitempty"`
	TargetBranch string `json:"target_branch,omitempty"`
	// URL is its page on the forge.
	URL string `json:"url,omitempty"`
	// CreatedAt and UpdatedAt are unix seconds, 0 when not told.
	CreatedAt int64 `json:"created_at,omitempty"`
	UpdatedAt int64 `json:"updated_at,omitempty"`
} //	@name	PullRequest
