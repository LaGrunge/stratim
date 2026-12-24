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

// The default branches and the crons (Main and the strips on Actions): what
// each says in a word, and the bars of its last runs.
import type { HeadBreak, HeadMissed, HeadView, RunCell } from '../api/types';
import { shortAgo } from '../time';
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

/** A run that waits for an agent is told so after this long. */
export const LONG_WAIT_MS = 10 * 60_000;

/** The runs that make a row red are told apart from one red run, which may be a flake (once). */
export type Stand = 'red' | 'once' | 'missed' | 'waits' | 'running' | 'green' | 'off' | 'none';

/** How a row stands. It is red until a run is green, whatever runs now. */
export function standOf(h: HeadView, now: number): Stand {
  if (h.disabled) return 'off';
  if (h.missed) return 'missed';
  if (h.red_since || h.state === 'red') return h.break?.confirmed ? 'red' : 'once';
  if (waitsLong(h, now)) return 'waits';
  if (h.state === 'running') return 'running';
  return h.state === 'green' ? 'green' : 'none';
}

const waitsLong = (h: HeadView, now: number) => !!h.waiting_since && now - Date.parse(h.waiting_since) > LONG_WAIT_MS;

/** What the rail counts: a row that is red or did not start. */
export const isTrouble = (h: HeadView) => !h.disabled && (!!h.missed || !!h.red_since || h.state === 'red');

export interface HeadWord {
  /** the main word: Running #184, Green, Red since #4510 */
  text: string;
  /** under it: runs of the streak, or what the runs said */
  sub: string;
  tone: 'ok' | 'fail' | 'run' | 'warn' | 'idle';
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

/** Why a run did not start, short; the server's words tell what to do about it. */
const MISSED: Record<string, string> = {
  forge: 'the forge did not answer',
  token: 'the forge refused the token',
  branch: 'the forge has no such branch',
  repo: 'the forge has no such repository',
  owner: 'its user is gone',
  store: 'the database failed',
  no_config: 'the branch has no config',
  filtered: 'no workflow runs on it',
  schedule: 'its schedule has no next time',
  stopped: 'the server was stopped',
  late: 'the server has not tried yet',
};

/** Of the last hours by the clock, which stays true as time passes: at 02:00; of before, how long ago. */
const at = (iso: string, now: number) => (lately(iso, now) ? `at ${clockTime(iso)}` : shortAgo(iso, now));
const lately = (iso: string, now: number) => now - Date.parse(iso) < 20 * 3600_000;

/** The same without the word: 02:00, 3d ago. */
export const clockOrAgo = (iso: string, now: number) => (lately(iso, now) ? clockTime(iso) : shortAgo(iso, now));

function missedWord(m: HeadMissed, now: number): HeadWord {
  const then = m.retry_at ? `next try at ${clockTime(m.retry_at)}` : m.code === 'late' ? '' : 'not tried again';
  return {
    text: 'Did not start ' + at(m.at, now),
    sub: [MISSED[m.code] ?? m.text, then].filter(Boolean).join(' · '),
    tone: 'fail',
  };
}

export function headWord(h: HeadView, now: number): HeadWord {
  const unit = h.kind === 'cron' ? 'night' : 'run';
  const newest = h.runs.at(-1);
  const n = streak(h.runs);
  const stand = standOf(h, now);
  const waited = h.waiting_since ? Math.floor((now - Date.parse(h.waiting_since)) / 60_000) : 0;
  const since = waited < 60 ? `${waited} min` : `${Math.floor(waited / 60)}h ${waited % 60}m`;
  const before = n ? `${h.red_since ? 'red' : 'green'} before it` : '';
  switch (stand) {
    case 'off':
      return { text: 'Off', sub: 'disabled', tone: 'idle' };
    case 'missed':
      return missedWord(h.missed!, now);
    case 'red':
    case 'once': {
      const runs = plural(n, unit);
      const age = shortAgo(h.red_since?.finished_at, now);
      // the newest run is not one of those that failed
      const next = waitsLong(h, now)
        ? `#${newest?.number} waits for an agent, ${since}`
        : h.state === 'running' && newest
          ? `#${newest.number} ${kindOf(newest.status) === 'pend' ? 'is queued' : 'runs'}`
          : '';
      return {
        text: `Red ${stand === 'once' && n === 1 ? 'once,' : 'since'} #${h.red_since?.number ?? newest?.number}`,
        sub: [
          stand === 'red' ? [age, runs].filter(Boolean).join(' · ') : h.break ? 'not confirmed, may be a flake' : runs,
          next,
        ]
          .filter(Boolean)
          .join(' · '),
        tone: 'fail',
      };
    }
    case 'waits':
      return {
        text: 'Waits for an agent',
        sub: [`since ${clockTime(h.waiting_since)}, ${since}`, before].filter(Boolean).join(' · '),
        tone: 'warn',
      };
    case 'running':
      return {
        text:
          (newest && kindOf(newest.status) === 'pend' ? 'Queued' : 'Running') + (newest ? ` #${newest.number}` : ''),
        sub: n ? `${before} · ${plural(n, unit)}` : '',
        tone: 'run',
      };
    case 'green':
      return { text: 'Green', sub: plural(n, unit) + ' in a row', tone: 'ok' };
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

/** The page's head line: how many rows stand how, the worst first; trouble is told in red. */
export function headCounts(items: readonly HeadView[], now: number): { text: string; trouble: boolean }[] {
  const n = new Map<Stand, number>();
  for (const h of items) n.set(standOf(h, now), (n.get(standOf(h, now)) ?? 0) + 1);
  const words: [Stand, string, boolean?][] = [
    ['red', 'red', true],
    ['missed', 'did not start', true],
    ['once', 'red once', true],
    ['green', 'green'],
    ['running', 'running'],
    ['waits', n.get('waits') === 1 ? 'waits for an agent' : 'wait for an agent'],
    ['off', 'off'],
  ];
  return words
    .filter(([stand]) => n.has(stand) || stand === 'green')
    .map(([stand, word, trouble]) => ({ text: `${n.get(stand) ?? 0} ${word}`, trouble: !!trouble }));
}

/** The pushes since the last green run, in a few words. */
export function sinceGreen(b: HeadBreak): string {
  if (!b.last_green) return 'no green run is known';
  if (b.last_green.commit === b.red_since.commit) return `the same commit was green in #${b.last_green.number}`;
  if (!b.suspects_total) return `no push is known since the last green #${b.last_green.number}`;
  return `${b.suspects_total} ${b.suspects_total === 1 ? 'push' : 'pushes'} since the last green #${b.last_green.number}`;
}

/** The rows in the order given; those that were there keep their places while held. */
export function inPlace<T>(items: readonly T[], was: readonly string[], key: (x: T) => string, held: boolean): T[] {
  if (!held) return [...items];
  const at = new Map(was.map((k, i) => [k, i]));
  return [...items].sort((a, b) => (at.get(key(a)) ?? was.length) - (at.get(key(b)) ?? was.length));
}
