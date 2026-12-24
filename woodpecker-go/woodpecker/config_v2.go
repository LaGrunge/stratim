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

import "fmt"

const pathPipelineConfigV2 = "%s/api/v2/pipelines/%d/config"

// PipelineConfig is the config a pipeline ran with, as it was read when the pipeline was
// made: the twin of the server's view.PipelineConfig. Of secrets it has the names only.
type PipelineConfig struct {
	PipelineID int64  `json:"pipeline_id"`
	RepoID     int64  `json:"repo_id"`
	Number     int64  `json:"number"`
	Repo       string `json:"repo"`
	// Files are sorted by name.
	Files []ConfigFile `json:"files"`
	// Places are the lines the errors and warnings of the pipeline are at, of those whose
	// line is known.
	Places []ConfigPlace `json:"places,omitempty"`
	// RestartOf compares it with that of the pipeline this one restarts, if it does.
	RestartOf *ConfigCompared `json:"restart_of,omitempty"`
}

// ConfigFile is a file of the config of a pipeline.
type ConfigFile struct {
	Name  string `json:"name"`
	Data  string `json:"data"`
	Lines int    `json:"lines"`
}

// ConfigPlace is where in a file of the config an error is: File and Field are those of
// the error, Name is that of the file.
type ConfigPlace struct {
	File  string `json:"file"`
	Field string `json:"field"`
	Name  string `json:"name"`
	Line  int    `json:"line"`
}

// ConfigCompared tells whether a restart ran with the config of the pipeline before.
type ConfigCompared struct {
	Number int64 `json:"number"`
	Same   bool  `json:"same"`
	// Changed are the names of the files that differ, that came or that went.
	Changed []string `json:"changed,omitempty"`
}

// PipelineConfig returns the config the pipeline with the ID ran with.
func (c *client) PipelineConfig(pipelineID int64) (*PipelineConfig, error) {
	out := new(PipelineConfig)
	return out, c.get(fmt.Sprintf(pathPipelineConfigV2, c.addr, pipelineID), out)
}
