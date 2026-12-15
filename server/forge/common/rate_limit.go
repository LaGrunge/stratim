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
	"time"
)

// RateLimitReset is when a forge that limits the calls takes them again, as
// its answer's headers at now tell: X-RateLimit-Reset (unix seconds), else
// Retry-After (seconds or a date); zero if neither does.
func RateLimitReset(header http.Header, now time.Time) time.Time {
	if v := header.Get("X-RateLimit-Reset"); v != "" {
		if secs, err := strconv.ParseInt(v, 10, 64); err == nil && secs > 0 {
			return time.Unix(secs, 0).UTC()
		}
	}
	v := header.Get("Retry-After")
	if v == "" {
		return time.Time{}
	}
	if secs, err := strconv.ParseInt(v, 10, 64); err == nil && secs >= 0 {
		return now.Add(time.Duration(secs) * time.Second).UTC()
	}
	if at, err := http.ParseTime(v); err == nil {
		return at.UTC()
	}
	return time.Time{}
}
