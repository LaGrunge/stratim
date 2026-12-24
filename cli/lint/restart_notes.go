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

package lint

import (
	"fmt"
	"io"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/yaml/linter"
)

// maxNoteNames are the most names a note lists.
const maxNoteNames = 10

// restartNotes are the notes of the workflows of a config on their restart, each once
// for all workflows that have it, as the variants of one do.
type restartNotes struct {
	// details tells of each step, and what to add.
	details bool
	texts   []string            // in the order they came
	of      map[string][]string // the workflows of each
}

func (n *restartNotes) add(workflow string, notes []linter.RestartNote) {
	if n.details {
		for _, note := range notes {
			text := "step " + note.Step + " " + note.Message
			if note.Add != "" {
				text += "\n" + note.Add
			}
			n.note(workflow, text)
		}
		return
	}
	var steps []string
	for _, note := range notes {
		if note.Kind == linter.NoteNoInputs {
			steps = append(steps, note.Step)
		}
	}
	if len(steps) == 0 {
		return
	}
	n.note(workflow, "a restart runs the whole workflow from the start if one of these steps has to run, as they name no `inputs`: "+
		few(steps)+"; --restart-notes tells what to add")
}

func (n *restartNotes) note(workflow, text string) {
	if n.of == nil {
		n.of = make(map[string][]string)
	}
	if _, has := n.of[text]; !has {
		n.texts = append(n.texts, text)
	}
	n.of[text] = append(n.of[text], workflow)
}

func (n *restartNotes) print(w io.Writer) {
	for _, text := range n.texts {
		_, _ = fmt.Fprintf(w, "note: %s: %s\n", few(n.of[text]), strings.ReplaceAll(text, "\n", "\n        "))
	}
}

// few are the names, the first of them if they are many.
func few(names []string) string {
	if more := len(names) - maxNoteNames; more > 0 {
		return strings.Join(names[:maxNoteNames], ", ") + fmt.Sprintf(" and %d more", more)
	}
	return strings.Join(names, ", ")
}
