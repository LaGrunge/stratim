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
)

// PipelineURL is the link of a pipeline's page in the web UI, opened on the
// workflow with the pid if it is not 0. The host is the server's, with its
// root path.
func PipelineURL(host, owner, name string, number int64, workflowPID int) string {
	link := fmt.Sprintf("%s/r/%s/%s/p/%d", host, url.PathEscape(owner), url.PathEscape(name), number)
	if workflowPID == 0 {
		return link
	}
	return fmt.Sprintf("%s?workflow=%d", link, workflowPID)
}
