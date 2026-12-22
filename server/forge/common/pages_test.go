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

//go:build test

package common

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMorePages(t *testing.T) {
	header := func(name, value string) http.Header {
		h := http.Header{}
		h.Set(name, value)
		return h
	}
	for _, tt := range []struct {
		name            string
		header          http.Header
		page, next, got int
		want            bool
	}{
		{"linked", header("Link", "next"), 1, 2, 50, true},
		{"the last, linked", header("Link", "prev"), 2, 0, 50, false},
		{"all on the first", header("X-Total-Count", "50"), 1, 0, 50, false},
		{"counted, not linked", header("X-Total-Count", "60"), 1, 0, 50, true},
		{"not told", header("Date", "now"), 1, 0, 50, true},
		{"empty", header("Date", "now"), 2, 0, 0, false},
	} {
		assert.Equal(t, tt.want, MorePages(tt.header, tt.page, tt.next, tt.got), tt.name)
	}
}
