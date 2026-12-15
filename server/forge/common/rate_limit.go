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

// maxRateLimitAhead bounds how far ahead a Retry-After may set the reset of
// a rate limit: one further is not told.
const maxRateLimitAhead = 24 * time.Hour

// RateLimitReset is when a forge that limits the calls takes them again, as
// its answer's headers at now tell: Retry-After (seconds or a date, up to a
// day ahead), else X-RateLimit-Reset (unix seconds) when X-RateLimit-Remaining
// is 0, as GitHub sends the reset of its primary limit on every answer; zero
// if neither tells a time after now.
func RateLimitReset(header http.Header, now time.Time) time.Time {
	if at, ok := retryAfterAt(header, now); ok {
		if at.After(now) && at.Sub(now) <= maxRateLimitAhead {
			return at.UTC()
		}
		return time.Time{}
	}
	if header.Get("X-RateLimit-Remaining") != "0" {
		return time.Time{}
	}
	secs, err := strconv.ParseInt(header.Get("X-RateLimit-Reset"), 10, 64)
	if err != nil {
		return time.Time{}
	}
	if at := time.Unix(secs, 0); at.After(now) {
		return at.UTC()
	}
	return time.Time{}
}

// maxRetryAfterSecs bounds the seconds of a Retry-After read, so that a huge
// one does not overflow a time.Duration.
const maxRetryAfterSecs = 10 * 365 * 24 * 60 * 60

// retryAfterAt is when a Retry-After header asks to call again, read at now:
// now and its seconds, or its date; false if it has none, or one that can
// not be read or is negative.
func retryAfterAt(header http.Header, now time.Time) (time.Time, bool) {
	v := header.Get("Retry-After")
	if v == "" {
		return time.Time{}, false
	}
	if secs, err := strconv.ParseInt(v, 10, 64); err == nil {
		if secs < 0 {
			return time.Time{}, false
		}
		return now.Add(time.Duration(min(secs, maxRetryAfterSecs)) * time.Second), true
	}
	if at, err := http.ParseTime(v); err == nil {
		return at, true
	}
	return time.Time{}, false
}
