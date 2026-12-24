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

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/cmd/server/openapi"
)

// The contract of API v2 is its part of the OpenAPI document: its routes and
// the definitions they use, the events among them. It is kept in
// contractFile; a change that breaks a client of it fails the test.
const contractFile = "testdata/api-v2.contract.json"

var updateContract = flag.Bool("update-contract", false, "write the contract of API v2 as it is now; only for changes that keep it compatible, or on purpose")

// contract is the part of a swagger document of API v2.
type contract struct {
	Paths       map[string]map[string]operation `json:"paths"`
	Definitions map[string]schema               `json:"definitions"`
}

type operation struct {
	Produces   []string           `json:"produces,omitempty"`
	Parameters []parameter        `json:"parameters,omitempty"`
	Responses  map[string]respond `json:"responses"`
}

type parameter struct {
	Name     string  `json:"name"`
	In       string  `json:"in"`
	Type     string  `json:"type,omitempty"`
	Format   string  `json:"format,omitempty"`
	Required bool    `json:"required,omitempty"`
	Default  any     `json:"default,omitempty"`
	Enum     []any   `json:"enum,omitempty"`
	Schema   *schema `json:"schema,omitempty"`
}

type respond struct {
	Schema *schema `json:"schema,omitempty"`
}

type schema struct {
	Type                 string            `json:"type,omitempty"`
	Ref                  string            `json:"$ref,omitempty"`
	Items                *schema           `json:"items,omitempty"`
	AllOf                []schema          `json:"allOf,omitempty"`
	AdditionalProperties *schema           `json:"additionalProperties,omitempty"`
	Properties           map[string]schema `json:"properties,omitempty"`
	Required             []string          `json:"required,omitempty"`
	Enum                 []any             `json:"enum,omitempty"`
	// Nullable: its value may be null; NullableItems: those of the list may;
	// NullableValues: those of the map may.
	Nullable       bool `json:"x-nullable,omitempty"`
	NullableItems  bool `json:"x-nullable-items,omitempty"`
	NullableValues bool `json:"x-nullable-values,omitempty"`
}

// shapeOf is the shape of a schema that may be none.
func shapeOf(s *schema) string {
	if s == nil {
		return "none"
	}
	return s.shape()
}

// shape is what a schema says of the values it takes, without its words.
func (s schema) shape() string {
	switch {
	case s.Ref != "":
		return "ref " + strings.TrimPrefix(s.Ref, "#/definitions/")
	case len(s.AllOf) == 1:
		return s.AllOf[0].shape()
	case s.Items != nil:
		return s.Type + " of " + s.Items.shape()
	case s.AdditionalProperties != nil:
		return s.Type + " to " + s.AdditionalProperties.shape()
	}
	return s.Type
}

// v2Contract is the contract of API v2 in the swagger document.
func v2Contract(t *testing.T, doc string) *contract {
	t.Helper()
	var all contract
	require.NoError(t, json.Unmarshal([]byte(doc), &all))
	c := &contract{Paths: make(map[string]map[string]operation), Definitions: make(map[string]schema)}
	var refs []string
	for path, ops := range all.Paths {
		if strings.HasPrefix(path, "/v2/") {
			c.Paths[path] = ops
			refs = append(refs, refsOf(ops)...)
		}
	}
	for len(refs) > 0 {
		name := refs[0]
		refs = refs[1:]
		if _, ok := c.Definitions[name]; ok {
			continue
		}
		def, ok := all.Definitions[name]
		require.True(t, ok, "definition %s", name)
		c.Definitions[name] = def
		refs = append(refs, refsOf(def)...)
	}
	return c
}

// refsOf are the definitions v refers to.
func refsOf(v any) []string {
	data, err := json.Marshal(v)
	if err != nil {
		return nil // of what was read from JSON: never
	}
	var generic any
	_ = json.Unmarshal(data, &generic)
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			if ref, ok := v["$ref"].(string); ok {
				out = append(out, strings.TrimPrefix(ref, "#/definitions/"))
			}
			for _, child := range v {
				walk(child)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(generic)
	return out
}

// breaks are the changes from was to is that break a client of was: a
// route, a response or a field gone, a type changed, a parameter or field
// newly required, an enum value gone. Fields, routes, responses, optional
// parameters and enum values may be added.
func breaks(was, is *contract) []string {
	var out []string
	for _, path := range slices.Sorted(maps.Keys(was.Paths)) {
		for _, method := range slices.Sorted(maps.Keys(was.Paths[path])) {
			at := strings.ToUpper(method) + " " + path
			op, ok := is.Paths[path][method]
			if !ok {
				out = append(out, at+": gone")
				continue
			}
			for _, produced := range was.Paths[path][method].Produces {
				if !slices.Contains(op.Produces, produced) {
					out = append(out, fmt.Sprintf("%s: no longer produces %s", at, produced))
				}
			}
			out = append(out, parameterBreaks(at, was.Paths[path][method].Parameters, op.Parameters)...)
			for _, code := range slices.Sorted(maps.Keys(was.Paths[path][method].Responses)) {
				resp, ok := op.Responses[code]
				switch {
				case !ok:
					out = append(out, fmt.Sprintf("%s: response %s gone", at, code))
				case shapeOf(was.Paths[path][method].Responses[code].Schema) != shapeOf(resp.Schema):
					out = append(out, fmt.Sprintf("%s: response %s is %s, was %s", at, code,
						shapeOf(resp.Schema), shapeOf(was.Paths[path][method].Responses[code].Schema)))
				}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(was.Definitions)) {
		def, ok := is.Definitions[name]
		if !ok {
			out = append(out, name+": gone")
			continue
		}
		out = append(out, schemaBreaks(name, was.Definitions[name], def)...)
	}
	return out
}

func parameterBreaks(at string, was, is []parameter) []string {
	var out []string
	key := func(p parameter) string { return p.In + " " + p.Name }
	now := make(map[string]parameter)
	for _, p := range is {
		now[key(p)] = p
	}
	before := make(map[string]bool)
	for _, p := range was {
		before[key(p)] = true
		q, ok := now[key(p)]
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("%s: parameter %s gone", at, key(p)))
		case q.Type != p.Type || q.Format != p.Format || shapeOf(p.Schema) != shapeOf(q.Schema):
			out = append(out, fmt.Sprintf("%s: parameter %s changed its type", at, key(p)))
		case q.Required && !p.Required:
			out = append(out, fmt.Sprintf("%s: parameter %s is required now", at, key(p)))
		case fmt.Sprint(q.Default) != fmt.Sprint(p.Default):
			out = append(out, fmt.Sprintf("%s: parameter %s defaults to %v, was %v", at, key(p), q.Default, p.Default))
		default:
			out = append(out, enumBreaks(at+": parameter "+key(p), p.Enum, q.Enum)...)
		}
	}
	for _, p := range is {
		if p.Required && !before[key(p)] {
			out = append(out, fmt.Sprintf("%s: new parameter %s is required", at, key(p)))
		}
	}
	return out
}

func schemaBreaks(name string, was, is schema) []string {
	var out []string
	if was.shape() != is.shape() {
		out = append(out, fmt.Sprintf("%s: is %s, was %s", name, is.shape(), was.shape()))
	}
	for _, field := range slices.Sorted(maps.Keys(was.Properties)) {
		f, ok := is.Properties[field]
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("%s.%s: gone", name, field))
		case was.Properties[field].shape() != f.shape():
			out = append(out, fmt.Sprintf("%s.%s: is %s, was %s", name, field, f.shape(), was.Properties[field].shape()))
		default:
			// an inline object or the items of a list, field by field
			out = append(out, schemaBreaks(name+"."+field, was.Properties[field], f)...)
		}
	}
	if is.Nullable && !was.Nullable || is.NullableItems && !was.NullableItems || is.NullableValues && !was.NullableValues {
		out = append(out, name+": may be null now")
	}
	if was.Items != nil && is.Items != nil {
		out = append(out, schemaBreaks(name+"[]", *was.Items, *is.Items)...)
	}
	for _, field := range is.Required {
		if !slices.Contains(was.Required, field) {
			out = append(out, fmt.Sprintf("%s.%s: required now", name, field))
		}
	}
	return append(out, enumBreaks(name, was.Enum, is.Enum)...)
}

func enumBreaks(at string, was, is []any) []string {
	var out []string
	if len(was) > 0 && len(is) == 0 {
		return nil // open now
	}
	for _, v := range was {
		if !slices.Contains(is, v) {
			out = append(out, fmt.Sprintf("%s: enum value %v gone", at, v))
		}
	}
	return out
}

// TestAPIV2Contract: the API v2 the server serves keeps the contract in
// contractFile. A change that breaks a client fails; one that does not is
// written to the file with -update-contract, so that it is reviewed.
func TestAPIV2Contract(t *testing.T) {
	is := v2Contract(t, openapi.SwaggerInfo.ReadDoc())
	current, err := json.MarshalIndent(is, "", "  ")
	require.NoError(t, err)
	current = append(current, '\n')

	if *updateContract {
		require.NoError(t, os.MkdirAll(filepath.Dir(contractFile), 0o755))
		require.NoError(t, os.WriteFile(contractFile, current, 0o644))
	}
	frozen, err := os.ReadFile(contractFile)
	require.NoError(t, err, "run the test with -update-contract to write the contract")
	var was contract
	require.NoError(t, json.Unmarshal(frozen, &was))

	assert.Empty(t, breaks(&was, is), "API v2 changed in a way that breaks its clients; if that is meant, "+
		"say so in the change, update woodpecker-go, the CLI and the docs, and run the test with -update-contract")
	assert.Equal(t, string(frozen), string(current), "API v2 changed compatibly: run the test with -update-contract "+
		"and commit "+contractFile)
}

// TestContractBreaks: what breaks a client is told, what does not is not.
func TestContractBreaks(t *testing.T) {
	str := schema{Type: "string"}
	base := func() *contract {
		return &contract{
			Paths: map[string]map[string]operation{"/v2/x": {"get": {
				Produces:   []string{"text/event-stream"},
				Parameters: []parameter{{Name: "limit", In: "query", Type: "integer", Default: 20}},
				Responses:  map[string]respond{"200": {Schema: &schema{Ref: "#/definitions/X"}}},
			}}},
			Definitions: map[string]schema{"X": {Type: "object", Properties: map[string]schema{
				"a": str, "list": {Type: "array", Items: &str}, "kind": {Type: "string", Enum: []any{"one", "two"}},
				"inner": {Type: "object", Properties: map[string]schema{"b": str}},
			}}},
		}
	}
	assert.Empty(t, breaks(base(), base()))

	added := base()
	added.Definitions["X"].Properties["b"] = str
	added.Paths["/v2/y"] = map[string]operation{"get": {}}
	op := added.Paths["/v2/x"]["get"]
	op.Parameters = append(op.Parameters, parameter{Name: "cursor", In: "query", Type: "string"})
	added.Paths["/v2/x"]["get"] = op
	added.Definitions["X"].Properties["kind"] = schema{Type: "string", Enum: []any{"one", "two", "three"}}
	assert.Empty(t, breaks(base(), added), "fields, routes, optional parameters and enum values may be added")

	for name, change := range map[string]func(c *contract){
		"a field gone":   func(c *contract) { delete(c.Definitions["X"].Properties, "a") },
		"a type changed": func(c *contract) { c.Definitions["X"].Properties["a"] = schema{Type: "integer"} },
		"a field null":   func(c *contract) { c.Definitions["X"].Properties["a"] = schema{Type: "string", Nullable: true} },
		"an item null": func(c *contract) {
			c.Definitions["X"].Properties["list"] = schema{Type: "array", Items: &str, NullableItems: true}
		},
		"an item changed": func(c *contract) {
			c.Definitions["X"].Properties["list"] = schema{Type: "array", Items: &schema{Type: "integer"}}
		},
		"an enum value gone": func(c *contract) { c.Definitions["X"].Properties["kind"] = schema{Type: "string", Enum: []any{"one"}} },
		"a route gone":       func(c *contract) { delete(c.Paths, "/v2/x") },
		"a response gone": func(c *contract) {
			c.Paths["/v2/x"]["get"] = operation{Parameters: c.Paths["/v2/x"]["get"].Parameters}
		},
		"a required parameter": func(c *contract) {
			op := c.Paths["/v2/x"]["get"]
			op.Parameters = append(slices.Clone(op.Parameters), parameter{Name: "repo", In: "query", Type: "string", Required: true})
			c.Paths["/v2/x"]["get"] = op
		},
		"a parameter gone": func(c *contract) {
			op := c.Paths["/v2/x"]["get"]
			op.Parameters = nil
			c.Paths["/v2/x"]["get"] = op
		},
		"a parameter retyped": func(c *contract) {
			op := c.Paths["/v2/x"]["get"]
			op.Parameters = []parameter{{Name: "limit", In: "query", Type: "string"}}
			c.Paths["/v2/x"]["get"] = op
		},
		"a default changed": func(c *contract) {
			op := c.Paths["/v2/x"]["get"]
			op.Parameters = []parameter{{Name: "limit", In: "query", Type: "integer", Default: 10}}
			c.Paths["/v2/x"]["get"] = op
		},
		"a media type gone": func(c *contract) {
			op := c.Paths["/v2/x"]["get"]
			op.Produces = []string{"application/json"}
			c.Paths["/v2/x"]["get"] = op
		},
		"a definition gone": func(c *contract) { delete(c.Definitions, "X") },
		"a response retyped": func(c *contract) {
			op := c.Paths["/v2/x"]["get"]
			op.Responses = map[string]respond{"200": {Schema: &schema{Ref: "#/definitions/Y"}}}
			c.Paths["/v2/x"]["get"] = op
		},
		"a nested field gone": func(c *contract) {
			c.Definitions["X"].Properties["inner"] = schema{Type: "object", Properties: make(map[string]schema)}
		},
		"a required field": func(c *contract) {
			def := c.Definitions["X"]
			def.Required = []string{"a"}
			c.Definitions["X"] = def
		},
	} {
		changed := base()
		change(changed)
		assert.NotEmpty(t, breaks(base(), changed), name)
	}
}
