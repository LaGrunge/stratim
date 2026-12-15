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
		{"reset", header("X-RateLimit-Reset", "1797328800"), time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)},
		{"reset before Retry-After", header("X-RateLimit-Reset", "1797328800", "Retry-After", "60"), time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)},
		{"Retry-After seconds", header("Retry-After", "120"), now.Add(2 * time.Minute)},
		{"Retry-After date", header("Retry-After", "Tue, 15 Dec 2026 11:00:00 GMT"), time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)},
		{"bad reset falls back", header("X-RateLimit-Reset", "soon", "Retry-After", "60"), now.Add(time.Minute)},
		{"bad Retry-After", header("Retry-After", "later"), time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, RateLimitReset(tc.header, now))
		})
	}
}
