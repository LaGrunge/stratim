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
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"go.woodpecker-ci.org/woodpecker/v3/server/explain"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/textfile"
	"go.woodpecker-ci.org/woodpecker/v3/server/view"
)

// OutputOf names an output of an attempt of a step.
type OutputOf struct {
	StepID  int64
	Attempt int
	Name    string
	// other tells that it is not the current attempt.
	other bool
}

// attempt is what a call or an address needs for it besides.
func (of OutputOf) attempt(before string) string {
	if !of.other {
		return ""
	}
	return before + fmt.Sprintf("attempt=%d", of.Attempt)
}

func (of OutputOf) head() string {
	s := fmt.Sprintf("step %d", of.StepID)
	if of.other {
		s += fmt.Sprintf(" attempt %d", of.Attempt)
	}
	return s
}

// ErrNoFile is an output that has no file of the path.
var ErrNoFile = errors.New("no such file")

// callFile answers ci_log for a file of an output, "<output>/<path>", or for the
// files of one, "<output>" or "<output>/<directory>/"; of the current attempt if
// attempt is 0.
func callFile(ctx context.Context, env *Env, stepID int64, attempt int, name string, q explain.WindowQuery) (string, error) {
	outputs, current, err := env.Backend.Outputs(ctx, stepID)
	if err != nil {
		return "", err
	}
	name, path, _ := strings.Cut(strings.TrimPrefix(name, "/"), "/")
	of := OutputOf{StepID: stepID, Attempt: cmp.Or(attempt, current), Name: name}
	of.other = of.Attempt != current
	var output *view.OutputSummary
	var kept []string
	elsewhere := 0 // the last of the other attempts that has its files
	for i, s := range outputs {
		switch isKept := s.State == string(model.OutputKept); {
		case s.Attempt == of.Attempt:
			if s.Name == name {
				output = &outputs[i]
			}
			if isKept {
				kept = append(kept, s.Name)
			}
		case isKept && s.Name == name:
			elsewhere = max(elsewhere, s.Attempt)
		}
	}
	other := ""
	if elsewhere > 0 {
		other = fmt.Sprintf("; that of another attempt has files: attempt=%d", elsewhere)
	}
	if output == nil {
		what := ", nor files in another"
		if len(kept) > 0 {
			what = "; with files are: " + namesOf(kept)
		}
		return "", view.Errorf(view.NotFound, "%s has no output of the name%s%s", of.head(), what, other)
	}
	if err := output.Readable(); err != nil {
		if e, ok := errors.AsType[*view.Error](err); ok {
			e.Msg += other
		}
		return "", err
	}
	if path == "" {
		path = output.Path
	}
	if path == "" || strings.HasSuffix(path, "/") {
		return listFiles(ctx, env, of, path, q)
	}
	w, err := env.Backend.OutputText(ctx, of, path, q)
	if errors.Is(err, ErrNoFile) {
		return "", view.Errorf(view.NotFound, "output %s has no such file; ci_log step=%d%s file=%s lists its files, grep filters them", name, stepID, of.attempt(" "), name)
	}
	if err != nil {
		return "", err
	}
	return fileText(w, of, q), nil
}

// writeFileNames tells which outputs of a step that ended have files, and which
// are being sent.
func (env *Env) writeFileNames(ctx context.Context, o *out, stepID int64) {
	kept, pending := env.currentOutputs(ctx, stepID)
	if len(kept) > 0 {
		names := make([]string, 0, len(kept))
		for _, s := range kept {
			names = append(names, s.Name)
		}
		o.linef("it kept files: %s; ci_log step=%d file=<output> lists or reads them", namesOf(names), stepID)
	}
	writePending(o, pending)
}

// writePending tells in a line which outputs are being sent.
func writePending(o *out, pending []string) {
	if len(pending) > 0 {
		o.linef("files still being sent: %s; ask again in %s", namesOf(pending), view.PendingRetryAfter)
	}
}

// fileText is a window of a file as an answer. The path, which the step chose, is
// not in it: who asked knows it.
func fileText(w *view.OutputText, of OutputOf, q explain.WindowQuery) string {
	var o out
	head := fmt.Sprintf("%s · file of %s · %s", of.head(), w.Output, bytesText(w.Size))
	if w.Gzip {
		head += ", unpacked"
	}
	filtered := q.Grep != "" || q.Regex != nil
	count := ""
	if w.LineCount != nil {
		count = fmt.Sprintf(" of %d", *w.LineCount)
	}
	switch {
	case w.Kind == textfile.KindBinary:
		s := view.OutputSummary{StepID: w.StepID, Name: w.Output, Path: w.Path}
		o.linef("%s · not a text; to download it (%s):", head, DataNote)
		o.dataLine("", 0, "GET "+s.Address()+of.attempt("?"))
		return o.text()
	case len(w.Lines) > 0:
		first, last := w.Lines[0].N, w.Lines[len(w.Lines)-1].N
		from := ""
		if first < 0 {
			from = ", counted from the end"
		}
		o.linef("%s · lines %d to %d%s%s (%s)", head, first, last, count, from, DataNote)
	case w.LineCount != nil && *w.LineCount == 0:
		o.linef("%s · no lines in it", head)
	case filtered && w.EOF:
		o.linef("%s · no line%s matches", head, count)
	case filtered:
		o.linef("%s · no line matches so far", head)
	case count != "":
		o.linef("%s · no lines there; it has%s", head, strings.TrimPrefix(count, " of"))
	default:
		o.linef("%s · no lines there", head)
	}
	for _, l := range w.Lines {
		prefix := ""
		if filtered && l.Match && q.Context > 0 {
			prefix = "*"
		}
		o.dataLine(prefix, l.N, l.Text)
	}
	var more []string
	switch w.StoppedBy {
	case "":
	case explain.StoppedByTime:
		more = append(more, fmt.Sprintf("cut: reading took too long; more: from=%d", w.NextFrom))
	case textfile.StoppedByUnpackLimit:
		more = append(more, "cut: it unpacks to more than is read of a gzip; download it for the rest")
	case textfile.StoppedByDamaged:
		more = append(more, "cut: the gzip is cut off or damaged here")
	default:
		more = append(more, fmt.Sprintf("more: from=%d", w.NextFrom))
	}
	if !filtered && len(w.Lines) > 0 && w.Lines[0].N != 1 {
		more = append(more, fmt.Sprintf("before: to=%d", w.Lines[0].N-1))
	}
	if w.NotSearched > 0 {
		more = append(more, fmt.Sprintf("not searched: what is past the first MiB of a line, in %d", w.NotSearched))
	}
	if len(more) > 0 {
		o.linef("%s", strings.Join(more, " · "))
	}
	return o.text()
}

// listFiles lists the files of an output, or those in a directory of it, as many
// as lines of a log: with grep or regex those whose path matches.
func listFiles(ctx context.Context, env *Env, of OutputOf, dir string, q explain.WindowQuery) (string, error) {
	found, all, err := env.Backend.OutputFiles(ctx, of, dir, q)
	if err != nil {
		return "", err
	}
	var o out
	head := fmt.Sprintf("%s · output %s", of.head(), of.Name)
	if len(found) == 0 {
		o.linef("%s · none of its %d files matches", head, all)
		return o.text(), nil
	}
	o.linef("%s · %d of %d files, by path (%s)", head, len(found), all, DataNote)
	for _, f := range found[:min(len(found), q.Lines)] {
		o.dataLine("", 0, f.Path+" · "+bytesText(f.Size))
	}
	if n := len(found) - q.Lines; n > 0 {
		o.linef("and %d more: narrow with grep, or file=%s/<directory>/", n, of.Name)
	}
	o.linef("next: ci_log step=%d%s file=%s/<path>", of.StepID, of.attempt(" "), of.Name)
	return o.text(), nil
}
