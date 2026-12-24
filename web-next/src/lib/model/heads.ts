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

// The default branches and the crons (Main v0 and the strips on Actions):
// what each says in a word, and the bars of its last runs.
import type { HeadView, RunCell } from '../api/types';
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

/** The median of the durations of the finished runs. */
export function median(runs: readonly RunCell[]): number | undefined {
  const d = runs
    .map((r) => r.duration_s)
    .filter((x): x is number => x !== undefined)
    .sort((a, b) => a - b);
  return d.length ? d[Math.floor(d.length / 2)] : undefined;
}

export interface HeadWord {
  /** the main word: Running #184, Green, Red since #4510 */
  text: string;
  /** under it: runs of the streak, or what the runs said */
  sub: string;
  tone: 'ok' | 'fail' | 'run' | 'idle';
}

/** How many runs at the end of the strip share the newest finished run's colour. */
export function streak(runs: readonly RunCell[]): number {
  // killed runs set no state (as the server): they are passed over
  const done = runs.filter((r) => !['run', 'pend', 'killed'].includes(kindOf(r.status)));
  const last = done.at(-1);
  if (!last) return 0;
  const k = kindOf(last.status) === 'ok' ? 'ok' : 'bad';
  let n = 0;
  for (let i = done.length - 1; i >= 0; i--) {
    const ki = kindOf(done[i]!.status) === 'ok' ? 'ok' : 'bad';
    if (ki !== k) break;
    n++;
  }
  return n;
}

const plural = (n: number, w: string) => `${n} ${w}${n === 1 ? '' : 's'}`;

export function headWord(h: HeadView): HeadWord {
  const unit = h.kind === 'cron' ? 'night' : 'run';
  const newest = h.runs.at(-1);
  const n = streak(h.runs);
  if (h.disabled) return { text: 'Off', sub: '', tone: 'idle' };
  switch (h.state) {
    case 'running':
      return {
        text: newest ? `Running #${newest.number}` : 'Running',
        sub: n
          ? `${kindOf(h.runs.filter((r) => kindOf(r.status) !== 'run').at(-1)?.status ?? '') === 'ok' ? 'green' : 'red'} before it · ${plural(n, unit)}`
          : '',
        tone: 'run',
      };
    case 'red':
      return {
        text: h.red_since ? `Red since #${h.red_since.number}` : 'Red',
        sub: plural(n, unit) + (h.last_green ? ` · last green #${h.last_green.number}` : ''),
        tone: 'fail',
      };
    case 'green':
      return { text: 'Green', sub: plural(n, unit), tone: 'ok' };
    default:
      return { text: 'No runs yet', sub: '', tone: 'idle' };
  }
}

/** "in 8h 50m" until a time; "now" once it is past. */
export function until(iso: string | undefined, now: number): string {
  if (!iso) return '';
  const m = Math.round((Date.parse(iso) - now) / 60_000);
  if (m <= 0) return 'now';
  if (m < 60) return `in ${m}m`;
  if (m < 24 * 60) return `in ${Math.floor(m / 60)}h ${m % 60}m`;
  return `in ${Math.floor(m / 1440)}d`;
}

/** 03:00, the local time of a moment. */
export function clockTime(iso: string | undefined): string {
  if (!iso) return '';
  const d = new Date(iso);
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}

/** Counts of the page's head line: red, running, green. */
export function headCounts(items: readonly HeadView[]): { red: number; running: number; green: number } {
  const c = { red: 0, running: 0, green: 0 };
  for (const h of items) {
    if (h.state === 'red') c.red++;
    else if (h.state === 'running') c.running++;
    else if (h.state === 'green') c.green++;
  }
  return c;
}
