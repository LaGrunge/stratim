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

// The words and the numbers every screen says of a run: the kinds of a status,
// how long it took, and the ticket of a title.
import type { Status } from '../api/types';
import type { Kind } from './kind';

/** The words of the kinds: alone, as a label, and inside a sentence or a count. */
const WORDS: Record<Kind, { label: string; said: string }> = {
  ok: { label: 'Passed', said: 'passed' },
  fail: { label: 'Failed', said: 'failed' },
  run: { label: 'Running', said: 'running' },
  pend: { label: 'Pending', said: 'waiting' },
  skip: { label: 'Skipped', said: 'skipped' },
  killed: { label: 'Killed', said: 'stopped' },
  flaky: { label: 'Passed on retry', said: 'passed on retry' },
  unknown: { label: 'Unknown', said: 'unknown' },
};
const wordsOf = (w: 'label' | 'said') =>
  Object.fromEntries(Object.entries(WORDS).map(([k, v]) => [k, v[w]])) as Record<Kind, string>;

export const STATUS_WORD = wordsOf('label');
export const KIND_WORD = wordsOf('said');

/** The word for a status: an unknown one is shown as the server names it. */
export function statusWord(status: Status, kind: Kind): string {
  return kind === 'unknown' ? status : STATUS_WORD[kind];
}

export function spanSeconds(from?: string, to?: string, now = Date.now()): number | undefined {
  if (!from) return undefined;
  const end = to ? Date.parse(to) : now;
  return Math.max(0, Math.round((end - Date.parse(from)) / 1000));
}

/** 6:41, 47:12, 1:02:03 */
export function clock(seconds: number | undefined): string {
  if (seconds === undefined || !Number.isFinite(seconds)) return '';
  const s = Math.max(0, Math.round(seconds));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = s % 60;
  const ss = String(sec).padStart(2, '0');
  return h ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`;
}

/** 47m 12s */
export function human(seconds: number | undefined): string {
  if (seconds === undefined || !Number.isFinite(seconds)) return '';
  const s = Math.max(0, Math.round(seconds));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = s % 60;
  if (h) return `${h}h ${m}m`;
  if (m) return `${m}m ${sec}s`;
  return `${sec}s`;
}

/** What to say of a log that the server deleted by its age, nothing of another. */
export function removedLog(log: { line_count: number; expired_at?: string; kept_days?: number } | undefined) {
  if (!log?.expired_at || log.line_count > 0) return undefined;
  const after = log.kept_days ? ` after ${log.kept_days} day${log.kept_days === 1 ? '' : 's'}` : '';
  return { short: `removed${after}`, full: `The log was removed${after}, on ${log.expired_at.slice(0, 10)}.` };
}

/** 18402 → "18 402": thin-space groups, as the mockups write line numbers. */
export function num(n: number): string {
  // not toLocaleString: its first call loads ICU data, 30 ms on a slow CPU
  return String(n).replace(/\B(?=(\d{3})+(?!\d))/g, '\u2009');
}

/** MCOL-5512 Fix join… → ["MCOL-5512", "Fix join…"]; a key alone is the title. */
export function splitTicket(title: string | undefined): [string, string] {
  const t = title ?? '';
  const m = /^([A-Z][A-Z0-9]+-\d+)[:\s]+([^:\s].*)$/.exec(t);
  return m ? [m[1]!, m[2]!] : ['', t];
}
