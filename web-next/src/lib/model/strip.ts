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

// The bars of a strip of runs, on Main, on Actions and in Stats.
import type { RunCell } from '../api/types';
import { kindOf, type Kind } from './kind';

export interface StripBar {
  run: RunCell;
  kind: Kind;
  /** 0..1 of the strip's height */
  h: number;
}

/** Lowest bar, so that a short run still shows its colour. */
export const MIN_BAR = 0.3;

/**
 * The bars of a strip: height is the run's duration against the longest of
 * the strip (MIN_BAR at least); a run without a duration (running, queued)
 * stands at full height.
 */
export function stripBars(runs: readonly RunCell[], last?: number): StripBar[] {
  const shown = last !== undefined ? runs.slice(-last) : runs;
  const max = Math.max(0, ...shown.map((r) => r.duration_s ?? 0));
  return shown.map((run) => {
    const kind = kindOf(run.status);
    const d = run.duration_s;
    const h = d === undefined || max === 0 ? 1 : MIN_BAR + (1 - MIN_BAR) * (d / max);
    return { run, kind, h };
  });
}
