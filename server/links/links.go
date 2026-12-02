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

// Package links builds the links to pages of the web UI that the server
// hands out, such as those of commit statuses: the one place of their
// format. It imports nothing but the standard library, so any package may
// use it.
package links

import (
	"fmt"
	"net/url"
	"sync/atomic"
)

// LegacyPath is where the old UI is served, under the root path, since the
// new UI, web-next, took its place at the root.
const LegacyPath = "/legacy"

// NextPath is where the new UI was served while it stood beside the old
// one; its links still lead there and are sent on to the root.
const NextPath = "/next"

// nextNotServed tells the web server found no new UI to serve; until it
// says so, the new UI is taken to be served.
var nextNotServed atomic.Bool

// SetNextServed records whether the web server serves the new UI: when it
// does not, links lead to the pages of the old UI.
func SetNextServed(served bool) { nextNotServed.Store(!served) }

// NextServed tells whether the new UI is served.
func NextServed() bool { return !nextNotServed.Load() }

// PipelineURL is the link of a pipeline's page in the new UI, opened on the
// workflow with the pid if it is not 0. The host is the server's, with its
// root path.
func PipelineURL(host, owner, name string, number int64, workflowPID int) string {
	link := fmt.Sprintf("%s/r/%s/%s/p/%d", host, url.PathEscape(owner), url.PathEscape(name), number)
	if workflowPID == 0 {
		return link
	}
	return fmt.Sprintf("%s?workflow=%d", link, workflowPID)
}

// OldPipelineURL is the link of a pipeline's page in the old UI, opened on
// the workflow with the pid if it is not 0.
func OldPipelineURL(host string, repoID, number int64, workflowPID int) string {
	link := fmt.Sprintf("%s%s/repos/%d/pipeline/%d", host, LegacyPath, repoID, number)
	if workflowPID == 0 {
		return link
	}
	return fmt.Sprintf("%s/%d", link, workflowPID)
}

// PipelinePageURL is the link of a pipeline's page the server hands out, in
// commit statuses, API v2 and badges: in the new UI when it is served, else
// in the old one.
func PipelinePageURL(host string, repoID int64, owner, name string, number int64, workflowPID int) string {
	return PageURL(!NextServed(), host, repoID, owner, name, number, workflowPID)
}

// PageURL is the link of a pipeline's page: in the old UI if old, else in
// the new one.
func PageURL(old bool, host string, repoID int64, owner, name string, number int64, workflowPID int) string {
	if old {
		return OldPipelineURL(host, repoID, number, workflowPID)
	}
	return PipelineURL(host, owner, name, number, workflowPID)
}
