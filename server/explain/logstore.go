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

	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/services/log"
)

// LogMeta is what a step's log is, as told without reading it if the store
// can.
type LogMeta struct {
	StepID int64 `json:"step_id"`
	// Status is the step's.
	Status string `json:"status"`
	// Lines are the lines of the log, 0 of none.
	Lines int `json:"lines"`
	// Bytes are the bytes the log takes in the store; its text takes at
	// most as many.
	Bytes int64 `json:"bytes"`
	// Time is the time of its last line, in seconds since the step started.
	Time int64 `json:"time"`
} //	@name	LogMeta

// Meta tells what the step's log is.
func (w *Windows) Meta(ctx context.Context, step *model.Step) (*LogMeta, error) {
	m, err := log.ReadMeta(ctx, w.logs, step)
	if err != nil {
		return nil, err
	}
	return &LogMeta{StepID: step.ID, Status: string(step.State), Lines: m.Lines, Bytes: m.Bytes, Time: m.Time}, nil
}

// ForgetDeleted wraps a log store so that deleting the log of a step drops
// what the explainer keeps of it.
func ForgetDeleted(logs log.Service, x *Explainer) log.Service {
	return forgetting{Service: logs, explainer: x}
}

type forgetting struct {
	log.Service
	explainer *Explainer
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
	err := f.Service.LogDelete(ctx, step)
	f.explainer.Forget(step.ID)
	return err
}
