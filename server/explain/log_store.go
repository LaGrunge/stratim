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
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log"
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
}

func goneOf(step *model.Step) Gone {
	if !step.LogDeleted || step.LogExpired == 0 {
		return Gone{Deleted: step.LogDeleted}
	}
	e := Gone{Deleted: true, ExpiredAt: time.Unix(step.LogExpired, 0).UTC().Format(time.RFC3339)}
	if step.Finished > 0 {
		const day = 24 * time.Hour
		e.KeptDays = int(max(step.LogExpired-step.Finished, 0) / int64(day/time.Second))
	}
	return e
}

// LogMeta is what a step's log is, as told without reading it if the store
// can.
type LogMeta struct {
	StepID int64 `json:"step_id"`
	// StepStatus is the step's.
	StepStatus string `json:"step_status"`
	// LineCount are the lines of the log, 0 of none.
	LineCount int `json:"line_count"`
	// Bytes are the bytes the log takes in the store; its text takes at
	// most as many.
	Bytes int64 `json:"bytes"`
	// LastLineTS is the time of its last line, in seconds since the step
	// started.
	LastLineTS int64 `json:"last_line_t_s"`
	Gone
} //	@name	LogMeta

// Meta tells what the step's log is.
func (w *Windows) Meta(ctx context.Context, step *model.Step) (*LogMeta, error) {
	m, err := log.ReadMeta(ctx, w.logs, step)
	if err != nil {
		return nil, err
	}
	meta := &LogMeta{StepID: step.ID, StepStatus: string(step.State), LineCount: m.Lines, Bytes: m.Bytes, LastLineTS: m.Time}
	if m.Lines == 0 {
		meta.Gone = goneOf(step)
	}
	return meta, nil
}

// Lines are the lines of logs kept beside the log store.
type Lines interface {
	StepLogForget(ctx context.Context, stepID int64) error
}

// ForgetDeleted wraps a log store so that deleting the log of a step drops
// what the explainer keeps of it, and clears the lines kept from it.
func ForgetDeleted(logs log.Service, x *Explainer, kept Lines) log.Service {
	return forgetting{Service: logs, explainer: x, kept: kept}
}

type forgetting struct {
	log.Service
	explainer *Explainer
	kept      Lines
}

// ReadsWhole is that of the store it wraps.
func (f forgetting) ReadsWhole() bool {
	return log.ReadsWhole(f.Service)
}

// LogMeta is that of the store it wraps.
func (f forgetting) LogMeta(ctx context.Context, step *model.Step) (log.Meta, error) {
	return log.ReadMeta(ctx, f.Service, step)
}

func (f forgetting) LogDelete(ctx context.Context, step *model.Step) error {
	// first: once the log is gone, nobody asks to delete it again
	if err := f.kept.StepLogForget(ctx, step.ID); err != nil {
		return err
	}
	err := f.Service.LogDelete(ctx, step)
	f.explainer.Forget(step.ID)
	return err
}
