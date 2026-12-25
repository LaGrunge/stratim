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
	"fmt"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
)

// Gone tells why a log has no lines, if it had some: a step that wrote none has
// nothing of it.
type Gone struct {
	// Deleted tells that the log was deleted: by the server, as it keeps logs for a
	// time only, if there is an expired_at, by somebody if not.
	Deleted bool `json:"deleted,omitempty"`
	// ExpiredAt is when the server deleted it, in RFC 3339.
	ExpiredAt string `json:"expired_at,omitempty"`
	// KeptDays is for how many days it was kept.
	KeptDays int `json:"kept_days,omitempty"`
	// DeletedBy is the login of who deleted it, and DeletedAt when, in RFC 3339: of one
	// that somebody deleted, if it is known.
	DeletedBy string `json:"deleted_by,omitempty"`
	DeletedAt string `json:"deleted_at,omitempty"`
}

// GoneOf tells of the log of the attempt of the step, which has no lines.
func GoneOf(step *model.Step) Gone {
	switch {
	case !step.LogGone(step.Attempt):
		return Gone{}
	case step.LogDeletedBy != "" && max(step.Attempt, 1) <= step.LogDeletedThrough:
		return Gone{Deleted: true, DeletedBy: step.LogDeletedBy, DeletedAt: time.Unix(step.LogDeletedAt, 0).UTC().Format(time.RFC3339)}
	case step.LogExpired == 0:
		return Gone{Deleted: true}
	}
	return Gone{Deleted: true, ExpiredAt: time.Unix(step.LogExpired, 0).UTC().Format(time.RFC3339), KeptDays: step.LogKeptDays}
}

// String is what to say of it in a sentence, "" of a log that was not deleted.
func (g Gone) String() string {
	switch {
	case !g.Deleted:
		return ""
	case g.DeletedBy != "":
		at := g.DeletedAt
		if t, err := time.Parse(time.RFC3339, at); err == nil {
			at = t.Format("2006-01-02 15:04") + " UTC"
		}
		return fmt.Sprintf("%s deleted the log on %s", g.DeletedBy, at)
	case g.ExpiredAt == "":
		return "somebody deleted the log"
	}
	after := ""
	if g.KeptDays > 0 {
		after = fmt.Sprintf(" after %d days", g.KeptDays)
	}
	if g.KeptDays == 1 {
		after = " after 1 day"
	}
	day, _, _ := strings.Cut(g.ExpiredAt, "T")
	return fmt.Sprintf("the log was removed%s, on %s: logs are kept for a time only", after, day)
}

// goneResult is what is known of a step that failed, and whose log is deleted: the
// cause found before, as the rules have nothing to look at any more. They tell
// how it ended if none was found.
func (x *Explainer) goneResult(ctx context.Context, step *model.Step, in *Input) ([]Cause, error) {
	if x.causes != nil {
		kept, err := x.causes.StepCausesOf([]int64{step.ID}, false)
		if err != nil {
			return nil, err
		}
		if c := kept[step.ID]; c != nil {
			// its line is not there to be looked at
			return []Cause{{Kind: c.Kind, Title: c.Title, Confidence: Confidence(c.Confidence), Excerpt: []Line{}}}, nil
		}
	}
	in.Gone = true
	return Analyze(ctx, in)
}
