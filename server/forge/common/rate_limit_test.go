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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestRateLimitReset(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	header := func(kv ...string) http.Header {
		h := http.Header{}
		for i := 0; i < len(kv); i += 2 {
			h.Set(kv[i], kv[i+1])
		}
		return h
	}
	for _, tc := range []struct {
		name   string
		header http.Header
		want   time.Time
	}{
		{"none", nil, time.Time{}},
		{"reset", header("X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "1797330600"), time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)},
		{"reset while calls remain", header("X-RateLimit-Remaining", "42", "X-RateLimit-Reset", "1797330600"), time.Time{}},
		{"reset without remaining", header("X-RateLimit-Reset", "1797330600"), time.Time{}},
		{"Retry-After before reset", header("X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "1797330600", "Retry-After", "60"), now.Add(time.Minute)},
		{"Retry-After while calls remain", header("X-RateLimit-Remaining", "4000", "X-RateLimit-Reset", "1797330600", "Retry-After", "60"), now.Add(time.Minute)},
		{"reset 0", header("X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "0"), time.Time{}},
		{"reset negative", header("X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "-5"), time.Time{}},
		{"reset past", header("X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "1797327000"), time.Time{}},
		{"reset now", header("X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "1797328800"), time.Time{}},
		{"bad reset", header("X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "soon"), time.Time{}},
		{"Retry-After seconds", header("Retry-After", "120"), now.Add(2 * time.Minute)},
		{"Retry-After date", header("Retry-After", "Tue, 15 Dec 2026 11:00:00 GMT"), time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)},
		{"Retry-After past date", header("Retry-After", "Tue, 15 Dec 2026 09:00:00 GMT"), time.Time{}},
		{"Retry-After 0", header("Retry-After", "0"), time.Time{}},
		{"Retry-After negative", header("Retry-After", "-5"), time.Time{}},
		{"Retry-After a day", header("Retry-After", "86400"), now.Add(24 * time.Hour)},
		{"Retry-After over a day", header("Retry-After", "86401"), time.Time{}},
		{"Retry-After huge", header("Retry-After", "99999999999999999"), time.Time{}},
		{"Retry-After year 9999", header("Retry-After", "Fri, 31 Dec 9999 23:59:59 GMT"), time.Time{}},
		{"bad Retry-After falls back to the reset", header("Retry-After", "later", "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "1797330600"), time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)},
		{"bad Retry-After", header("Retry-After", "later"), time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, RateLimitReset(tc.header, now))
		})
	}
}
