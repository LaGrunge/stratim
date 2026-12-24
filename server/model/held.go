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
	"cmp"
	"slices"
	"strings"
)

// Held is a secret or a registry that holds in a repo, and those of the same name
// further away that it overrides, the nearest first.
type Held[T any] struct {
	Is        T
	Overrides []T
}

// SecretsHeld are the secrets that hold in a repo.
type SecretsHeld struct {
	Secrets []Held[*Secret]
	// External: a service outside the server is asked for more when a pipeline is
	// made, and those override these.
	External bool
}

// RegistriesHeld are the registries that hold in a repo, External as of SecretsHeld.
type RegistriesHeld struct {
	Registries []Held[*Registry]
	External   bool
}

// NearestSecrets are the secrets that hold among those of a repo, its organization and
// the server: of one name, that of the nearest level. Steps ask for a name in any case.
func NearestSecrets(all []*Secret) []Held[*Secret] {
	return heldOf(all, (*Secret).Level, func(s *Secret) string { return strings.ToLower(s.Name) })
}

// NearestRegistries are the registries that hold, as NearestSecrets, by their address.
// Those of a file of the server are further away than all others.
func NearestRegistries(all []*Registry) []Held[*Registry] {
	return heldOf(all, (*Registry).Level, (*Registry).Host)
}

// SettingsServerFile is a level only registries are of: those a file of the server
// tells, which nobody changes here.
const SettingsServerFile SettingsLevel = "server_file"

// Level is the one the secret is set at.
func (s *Secret) Level() SettingsLevel { return listLevel(s.RepoID, s.OrgID) }

// Level is the one the registry is set at.
func (r *Registry) Level() SettingsLevel {
	if r.ReadOnly {
		return SettingsServerFile
	}
	return listLevel(r.RepoID, r.OrgID)
}

func listLevel(repoID, orgID int64) SettingsLevel {
	switch {
	case repoID != 0:
		return SettingsRepo
	case orgID != 0:
		return SettingsOrg
	}
	return SettingsServer
}

var nearestLevels = []SettingsLevel{SettingsRepo, SettingsOrg, SettingsServer, SettingsServerFile}

func heldOf[T any](all []T, level func(T) SettingsLevel, name func(T) string) []Held[T] {
	sorted := slices.Clone(all)
	slices.SortStableFunc(sorted, func(a, b T) int {
		return cmp.Compare(slices.Index(nearestLevels, level(a)), slices.Index(nearestLevels, level(b)))
	})
	held := make([]Held[T], 0, len(sorted))
	at := make(map[string]int, len(sorted))
	for _, x := range sorted {
		i, ok := at[name(x)]
		if !ok {
			at[name(x)] = len(held)
			held = append(held, Held[T]{Is: x})
			continue
		}
		held[i].Overrides = append(held[i].Overrides, x)
	}
	return held
}
