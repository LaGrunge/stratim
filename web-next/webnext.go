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

//go:build !external_web

// Package webnext holds the build of the new UI, web-next/dist, which the
// server serves at {root}/ (the old UI is at {root}/legacy/). Its
// dist/.gitkeep is committed, so that it compiles before pnpm build; without
// dist/index.html the server answers {root}/ with 404.
package webnext

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed all:dist/*
var webFiles embed.FS

// HTTPFS gives the files of the build.
func HTTPFS() (http.FileSystem, error) {
	httpFS, err := fs.Sub(webFiles, "dist")
	if err != nil {
		return nil, err
	}
	return http.FS(httpFS), nil
}
