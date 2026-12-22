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

package common

import (
	"net/http"
	"strconv"
)

// MorePages tells whether another page of a list may follow one of got items,
// as the headers of Gitea and Forgejo tell: next is the next page they link to,
// 0 for none, and the count of all items tells that the first page has them
// all. Without either another page may follow.
func MorePages(header http.Header, page, next, got int) bool {
	if next > 0 || got == 0 {
		return next > 0
	}
	if header.Get("Link") != "" {
		return false // it links to the pages before only
	}
	total, err := strconv.Atoi(header.Get("X-Total-Count"))
	return err != nil || page > 1 || total > got
}
