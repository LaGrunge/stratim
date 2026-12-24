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

package mcp

import (
	"fmt"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// maxHeld is of how many secrets or registries a call tells.
const maxHeld = 100

func (e *Env) secrets(repo string) (string, error) {
	list, err := e.Backend.Secrets(repo)
	if err != nil {
		return "", err
	}
	var o out
	o.linef("%s · %d secrets hold", oneLine(list.Repo), len(list.Items))
	for _, s := range list.Items[:min(len(list.Items), maxHeld)] {
		line := oneLine(s.Name) + " · " + placeOf(s.Source, s.Overrides) + " · " + askedBy(s.AskedBy, s.Asked, list.DefaultBranch)
		if len(s.Events) > 0 {
			events := make([]string, len(s.Events))
			for i, event := range s.Events {
				events[i] = string(event)
			}
			line += " · for " + names(events)
		}
		if len(s.Images) > 0 {
			line += " · only plugins " + names(s.Images)
		}
		o.linef("%s", line)
	}
	moreHeld(&o, len(list.Items))
	if list.External {
		o.linef("a service outside gives more, which are not told and come first")
	}
	for _, why := range list.Unsure {
		line := "more steps may ask: " + unsureWords[why.Reason]
		if why.Branch != "" && why.Reason != model.SecretAsksNotRead {
			line += " (" + oneLine(why.Branch)
			if why.Pipeline != 0 {
				line += fmt.Sprintf(" #%d", why.Pipeline)
			}
			line += ")"
		}
		o.linef("%s", line)
	}
	return o.text(), nil
}

var unsureWords = map[model.SecretAsksUnsure]string{
	model.SecretAsksNotRead:   "no pipeline of the default branch read its config yet",
	model.SecretAsksVariables: "the jsonnet config reads the variables of a run",
	model.SecretAsksNames:     "a step asks by a name made of variables",
	model.SecretAsksBroken:    "the config of a branch has errors",
	model.SecretAsksExtension: "a service gives the config, maybe another each time",
	model.SecretAsksBranches:  "there are more branches than the configs of the last 100 tell of",
}

func askedBy(by []view.SecretAskedBy, asked, defaultBranch string) string {
	if len(by) == 0 {
		if asked == "unknown" {
			return "not known who asks for it"
		}
		return "nobody asks for it"
	}
	workflows := make([]string, len(by))
	for i, b := range by {
		workflows[i] = b.Workflow
		if b.Branch != defaultBranch {
			workflows[i] += " on " + b.Branch
		}
	}
	return "asked for by " + names(workflows)
}

func (e *Env) registries(repo string) (string, error) {
	list, err := e.Backend.Registries(repo)
	if err != nil {
		return "", err
	}
	var o out
	o.linef("%s · %d registries hold", oneLine(list.Repo), len(list.Items))
	for _, r := range list.Items[:min(len(list.Items), maxHeld)] {
		line := oneLine(r.Address) + " · " + placeOf(r.Source, r.Overrides)
		if r.NeverUsed {
			line += " · never used: no image is of this address"
		}
		o.linef("%s", line)
	}
	moreHeld(&o, len(list.Items))
	if list.External {
		o.linef("a service outside gives more, which are not told and come first")
	}
	return o.text(), nil
}

func moreHeld(o *out, all int) {
	if all > maxHeld {
		o.linef("%d more", all-maxHeld)
	}
}

var levelWords = map[model.SettingsLevel]string{
	model.SettingsRepo: "of the repo", model.SettingsOrg: "of the org",
	model.SettingsServer: "of the server", model.SettingsServerFile: "of a file of the server",
}

// placeOf tells where one is set, and where those it overrides are.
func placeOf(source model.SettingsLevel, overrides []model.SettingsLevel) string {
	var place strings.Builder
	place.WriteString(levelWords[source])
	for i, level := range overrides {
		if i == 0 {
			place.WriteString(", over that ")
		} else {
			place.WriteString(" and that ")
		}
		place.WriteString(levelWords[level])
	}
	return place.String()
}
