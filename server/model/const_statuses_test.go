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

package model

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStatusesAreAll: Statuses, which /api/v2/meta tells, has every
// StatusValue declared.
func TestStatusesAreAll(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "const.go", nil, 0)
	require.NoError(t, err)
	var declared []StatusValue
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		if ident, ok := spec.Type.(*ast.Ident); ok && ident.Name == "StatusValue" {
			for _, v := range spec.Values {
				if lit, ok := v.(*ast.BasicLit); ok {
					value, err := strconv.Unquote(lit.Value)
					require.NoError(t, err)
					declared = append(declared, StatusValue(value))
				}
			}
		}
		return true
	})
	require.NotEmpty(t, declared)
	slices.Sort(declared)
	all := slices.Clone(Statuses)
	slices.Sort(all)
	assert.Equal(t, declared, all)
}
