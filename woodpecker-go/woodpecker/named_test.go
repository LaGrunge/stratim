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

package woodpecker

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNamesInPaths(t *testing.T) {
	var got []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.RequestURI)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer s.Close()
	c := NewClient(s.URL, http.DefaultClient)

	calls := map[string]func(name string) error{
		"DELETE /api/secrets/":            c.GlobalSecretDelete,
		"DELETE /api/registries/":         c.GlobalRegistryDelete,
		"DELETE /api/orgs/3/secrets/":     func(n string) error { return c.OrgSecretDelete(3, n) },
		"DELETE /api/orgs/3/registries/":  func(n string) error { return c.OrgRegistryDelete(3, n) },
		"DELETE /api/repos/2/secrets/":    func(n string) error { return c.SecretDelete(2, n) },
		"DELETE /api/repos/2/registries/": func(n string) error { return c.RegistryDelete(2, n) },
		"DELETE /api/users/":              func(n string) error { return c.UserDel(n, 1) },
	}
	for path, call := range calls {
		got = nil
		for _, name := range []string{"", ".", ".."} {
			assert.Error(t, call(name), path+name)
		}
		assert.Empty(t, got, "nothing is asked for")
		for name, is := range map[string]string{
			"a/b?b#c%d": "a%2Fb%3Fb%23c%25d",
			"a+b/c":     "a%2Bb%2Fc",
			"a+b,c":     "a%2Bb%2Cc",
		} {
			got = nil
			assert.NoError(t, call(name))
			if assert.Len(t, got, 1) {
				assert.Contains(t, got[0], path+is)
			}
		}
	}
	for _, call := range []func() error{
		func() error { _, err := c.SecretUpdate(2, &Secret{Name: ".."}); return err },
		func() error { _, err := c.RegistryUpdate(2, &Registry{Address: ".."}); return err },
		func() error { _, err := c.GlobalSecret(".."); return err },
		func() error { _, err := c.UserPatch(&User{Login: ".."}); return err },
	} {
		assert.Error(t, call())
	}
}
