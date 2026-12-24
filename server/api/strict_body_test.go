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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestStrictBody(t *testing.T) {
	read := func(body string) (string, error) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		var to struct {
			Name string `json:"name"`
		}
		err := strictBody(c, &to)
		return to.Name, err
	}
	room := strings.Repeat("a", maxStrictBody-len(`{"name":""}`))
	name, err := read(`{"name":"` + room + `"}`)
	assert.NoError(t, err)
	assert.Equal(t, room, name)
	_, err = read(`{"name":"` + room + `a"}`)
	assert.ErrorContains(t, err, "too large")
	_, err = read(`{"nam":"a"}`)
	assert.ErrorContains(t, err, "nam: there is no such field")
	_, err = read("{\"name\":\"a\"}\n ")
	assert.NoError(t, err)
	for _, more := range []string{`{}`, `x`, `}`} {
		_, err = read(`{"name":"a"} ` + more)
		assert.ErrorContains(t, err, "nothing after it")
	}
	_, err = read(``)
	assert.ErrorContains(t, err, "body: ")
}
