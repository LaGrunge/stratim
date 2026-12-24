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

package view

import (
	"bytes"
	"cmp"
	"errors"
	"slices"
	"strconv"

	pipeline_errors "go.woodpecker-ci.org/woodpecker/v3/pipeline/errors"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/jsonnet"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

// PipelineConfig is the config a pipeline ran with, as it was read when the pipeline was
// made: before jsonnet, variables and secrets, which it has by name only.
type PipelineConfig struct {
	PipelineID int64  `json:"pipeline_id"`
	RepoID     int64  `json:"repo_id"`
	Number     int64  `json:"number"`
	Repo       string `json:"repo"`
	// Files are sorted by name; none if the config could not be read.
	Files []ConfigFile `json:"files"`
	// Places are the lines the errors and warnings of the pipeline are at, of those whose
	// line is known.
	Places []ConfigPlace `json:"places,omitempty"`
	// RestartOf compares it with that of the pipeline this one restarts; absent of others,
	// and once that one was deleted.
	RestartOf *ConfigCompared `json:"restart_of,omitempty"`
} //	@name	PipelineConfig

// ConfigFile is a file of a config, whose text is of who wrote it.
type ConfigFile struct {
	// Name is its path in the repo, or as the service that gave it calls it.
	Name  string `json:"name"`
	Data  string `json:"data"`
	Lines int    `json:"lines"`
} //	@name	PipelineConfigFile

// ConfigPlace is where in the files an error of the pipeline is.
type ConfigPlace struct {
	// File and Field are those of the error, as the summary of the pipeline tells it.
	File  string `json:"file"`
	Field string `json:"field"`
	// Name is that of the file of the config, Line the line in it, from 1.
	Name string `json:"name"`
	Line int    `json:"line"`
} //	@name	PipelineConfigPlace

// ConfigCompared tells whether a restart ran with the config of the pipeline before.
type ConfigCompared struct {
	Number int64 `json:"number"`
	Same   bool  `json:"same"`
	// Changed are the names of the files that differ, that came or that went.
	Changed []string `json:"changed,omitempty"`
} //	@name	PipelineConfigCompared

// Config is the config of a pipeline that the user may read.
func (s *Service) Config(a *Access, id int64) (*PipelineConfig, error) {
	st := a.Store()
	p, err := st.GetPipeline(id)
	if err != nil {
		return nil, notFoundOr(err)
	}
	repo, err := a.FindRepo(strconv.FormatInt(p.RepoID, 10))
	if err != nil {
		return nil, err
	}
	stored, err := st.ConfigsForPipeline(p.ID)
	if err != nil {
		return nil, err
	}
	config := newPipelineConfig(repo, p, stored)
	if p.Parent == 0 {
		return config, nil
	}
	before, err := st.GetPipelineNumber(repo, p.Parent)
	if errors.Is(err, types.ErrRecordNotExist) {
		return config, nil
	}
	if err != nil {
		return nil, err
	}
	was, err := st.ConfigsForPipeline(before.ID)
	if err != nil {
		return nil, err
	}
	config.RestartOf = compareConfigs(before.Number, was, stored)
	return config, nil
}

func newPipelineConfig(repo *model.Repo, p *model.Pipeline, stored []*model.Config) *PipelineConfig {
	stored = slices.SortedFunc(slices.Values(stored), func(a, b *model.Config) int { return cmp.Compare(a.Name, b.Name) })
	config := &PipelineConfig{PipelineID: p.ID, RepoID: repo.ID, Number: p.Number, Repo: repo.FullName, Files: make([]ConfigFile, len(stored))}
	for i, f := range stored {
		config.Files[i] = ConfigFile{Name: f.Name, Data: string(f.Data), Lines: linesOf(f.Data)}
	}
	config.Places = placesOf(p.Errors, stored)
	return config
}

func linesOf(data []byte) int {
	n := bytes.Count(data, []byte{'\n'})
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++
	}
	return n
}

// placesOf finds the errors in the files. An error is of a workflow, which a file of YAML
// is named after; what jsonnet makes is in none.
func placesOf(errs []*pipeline_errors.PipelineError, files []*model.Config) []ConfigPlace {
	told, _ := pipelineErrors(errs)
	parsed := make(map[string]yaml.Lines) // by the name of the file
	var places []ConfigPlace
	for _, e := range told {
		if e.File == "" || e.Field == "" && e.line == 0 || slices.ContainsFunc(places, func(p ConfigPlace) bool { return p.File == e.File && p.Field == e.Field }) {
			continue
		}
		for _, f := range files {
			if jsonnet.WorkflowName(f.Name) != e.File {
				continue
			}
			line := e.line
			if line == 0 {
				lines, ok := parsed[f.Name]
				if !ok {
					lines = yaml.ParseLines(f.Data)
					parsed[f.Name] = lines
				}
				line = lines.Of(e.Field)
			}
			if line > 0 {
				places = append(places, ConfigPlace{File: e.File, Field: e.Field, Name: f.Name, Line: line})
			}
			break
		}
	}
	return places
}

func compareConfigs(number int64, was, is []*model.Config) *ConfigCompared {
	hashes := func(configs []*model.Config) map[string]string {
		of := make(map[string]string, len(configs))
		for _, c := range configs {
			of[c.Name] = c.Hash
		}
		return of
	}
	before, now := hashes(was), hashes(is)
	c := &ConfigCompared{Number: number}
	for name, hash := range now {
		if before[name] != hash {
			c.Changed = append(c.Changed, name)
		}
	}
	for name := range before {
		if _, ok := now[name]; !ok {
			c.Changed = append(c.Changed, name)
		}
	}
	slices.Sort(c.Changed)
	c.Same = len(c.Changed) == 0
	return c
}
