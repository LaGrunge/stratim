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

package api

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// TestSettingsTold: every setting there is is in the answer and in the documented
// body of a change, and nothing else is.
func TestSettingsTold(t *testing.T) {
	want := model.SettingKeys()
	slices.Sort(want)
	for _, of := range []reflect.Type{reflect.TypeFor[view.SettingsValues](), reflect.TypeFor[SettingsPatch]()} {
		var keys []string
		for f := range of.Fields() {
			key, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			keys = append(keys, key)
		}
		slices.Sort(keys)
		assert.Equal(t, want, keys, of)
	}
}
