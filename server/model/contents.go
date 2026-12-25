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

// OrgContents counts what is lost with an organization: its repos, turned off ones too,
// with their pipelines, and the secrets, registries and agents of its own.
type OrgContents struct {
	Repos, Pipelines, Secrets, Registries, Agents int64
}

// RepoCounts counts repos: the Active ones, for how many of them the forge Refused the
// access, and those turned Off.
type RepoCounts struct {
	Active, Refused, Off int
}
