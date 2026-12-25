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

	"go.woodpecker-ci.org/woodpecker/v3/server/loggroup"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log"
)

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
	// Groups are the commands of the step, the groups they made and its after, by their
	// first line, if they were asked for: at most 2000. Left out if they are not known.
	loggroup.Table
	// GroupsPending tells that they are being found: ask again. Those that are told by then,
	// if any, lack the last ones.
	GroupsPending bool `json:"groups_pending,omitempty"`
	// Untrusted is true if there are groups: their titles are text of the log.
	Untrusted bool `json:"untrusted,omitempty"`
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
		meta.Gone = GoneOf(step)
	}
	return meta, nil
}

// MetaWithGroups is Meta with the groups of the lines.
func (w *Windows) MetaWithGroups(ctx context.Context, step *model.Step) (*LogMeta, error) {
	meta, err := w.Meta(ctx, step)
	if err != nil || meta.LineCount == 0 || step.LogDeleted || w.explainer == nil || w.explainer.groups == nil {
		return meta, err
	}
	table, pending, err := w.explainer.groups.Of(ctx, step, meta.LineCount)
	if err != nil {
		return nil, err
	}
	meta.Table, meta.GroupsPending = table.Of(step, meta.LineCount), pending
	meta.Untrusted = len(meta.Groups) > 0
	return meta, nil
}

// Lines are the lines of logs kept beside the log store.
type Lines interface {
	StepLogForget(ctx context.Context, step *model.Step) error
}

// Told are the events that have lines of logs, as events.Hub keeps them.
type Told interface {
	DropExcerpts(stepID int64, through int)
}

// ForgetDeleted wraps a log store so that deleting the log of a step, whatever for, drops
// what the explainer keeps of it, and clears the lines kept from it, those of the events
// told too.
func ForgetDeleted(logs log.Service, x *Explainer, kept Lines, told Told) log.Service {
	return forgetting{Service: logs, explainer: x, kept: kept, told: told}
}

type forgetting struct {
	log.Service
	explainer *Explainer
	kept      Lines
	told      Told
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
	forgot := f.kept.StepLogForget(ctx, step)
	// after that: a cause found from then on is told without its lines
	f.told.DropExcerpts(step.ID, step.Attempt)
	if forgot != nil {
		return forgot
	}
	err := f.Service.LogDelete(ctx, step)
	f.explainer.Forget(step.ID)
	return err
}
