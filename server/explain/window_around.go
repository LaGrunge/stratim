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

package explain

import (
	"context"
	"errors"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// causeLine is the line of the first cause of the step at a line, 0 if it
// has none, or none in the part asked for.
func (w *Windows) causeLine(ctx context.Context, step *model.Step, part model.StepPart) (int, error) {
	if w.explainer == nil || part != "" && step.FailedPart() != "" && part != step.FailedPart() {
		return 0, nil
	}
	r, err := w.explainer.Explain(ctx, step)
	if err != nil {
		return 0, err
	}
	for _, c := range r.Causes {
		if c.Line > 0 {
			return c.Line, nil
		}
	}
	return 0, nil
}

// around is a window around the line n: the lines asked before and after
// it, as many as fit its bytes, the line itself always. Of a log that ends
// before n, it is around the last line of those asked, and has none when
// the log ends before them all.
func (w *Windows) around(ctx context.Context, step *model.Step, q WindowQuery, n int) (*Window, error) {
	window := &Window{StepID: step.ID, Lines: []WindowLine{}, Around: n, Untrusted: true}
	from := max(n-(q.Lines-1)/2, 1)
	var got []WindowLine
	more, cut := false, false
	var buf []byte
	styler := q.styler()
	err := w.logs.LogStreamFrom(ctx, step, from-1, func(entry *model.LogEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(got) == q.Lines {
			more = true
			return errWindowFull
		}
		buf = styler.StripLine(buf[:0], entry.Data)
		got = append(got, windowLine(entry.Line+1, entry.Time, buf, spansOf(nil, styler, buf), false))
		return nil
	})
	switch {
	case err == nil, errors.Is(err, errWindowFull):
	case ctx.Err() != nil && len(got) > 0:
		more, cut = true, true
	default:
		return nil, err
	}
	if len(got) == 0 {
		return window, nil
	}
	at := len(got) - 1 // the line n, or the last before it
	for at > 0 && got[at].N > n {
		at--
	}
	cost := func(l WindowLine) int { return lineCost(l.Text) }
	first := got[at]
	first.cut(q.MaxBytes - WindowLineBytes)
	got[at] = first
	lo, hi, used := at, at, cost(first)
	for grew := true; grew; {
		grew = false
		if hi+1 < len(got) && used+cost(got[hi+1]) <= q.MaxBytes {
			hi++
			used += cost(got[hi])
			grew = true
		}
		if lo > 0 && used+cost(got[lo-1]) <= q.MaxBytes {
			lo--
			used += cost(got[lo])
			grew = true
		}
	}
	window.Lines = got[lo : hi+1]
	switch {
	case hi+1 < len(got):
		window.NextFrom, window.StoppedBy = got[hi].N+1, StoppedByBytes
	case cut:
		window.NextFrom, window.StoppedBy = got[hi].N+1, StoppedByTime
	case more:
		window.NextFrom, window.StoppedBy = got[hi].N+1, StoppedByLines
	}
	return window, nil
}
