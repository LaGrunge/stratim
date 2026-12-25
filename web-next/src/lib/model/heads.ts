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
// each says in a word.
import type { HeadMissed, HeadView, MissedCode, RunCell } from '../api/types';
import { clockTime, shortAgo } from '../time';
import { kindOf } from './kind';

/** A run that waits for an agent is told so after this long. */
export const LONG_WAIT_MS = 10 * 60_000;

/** One red run, which may be a flake (once), is told apart from a red row: of several runs, or one that failed as one before. */
export type Stand = 'red' | 'once' | 'missed' | 'waits' | 'queued' | 'running' | 'green' | 'off' | 'none';

/** How a row stands. It is red until a run is green, whatever runs now. */
export function standOf(h: HeadView, now: number): Stand {
  if (h.disabled) return 'off';
  if (h.missed) return 'missed';
  if (h.red_since || h.state === 'red') return !h.break?.confirmed && streak(h.runs) === 1 ? 'once' : 'red';
  if (waitsLong(h, now)) return 'waits';
  if (h.state === 'running') return kindOf(h.runs.at(-1)?.status ?? '') === 'pend' ? 'queued' : 'running';
  return h.state === 'green' ? 'green' : 'none';
}

const waitsLong = (h: HeadView, now: number) => !!h.waiting_since && now - Date.parse(h.waiting_since) > LONG_WAIT_MS;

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
  tone: 'ok' | 'fail' | 'run' | 'warn' | 'idle';
}

/** Whether a run sets a state (as on the server): not one that runs, waits, or was killed or canceled. */
export const isEnded = (r: RunCell) => kindOf(r.status) === 'ok' || kindOf(r.status) === 'fail';
const ended = (runs: readonly RunCell[]) => runs.filter(isEnded).map((r) => kindOf(r.status));

/** How many runs at the end of the strip share the newest finished run's colour. */
export function streak(runs: readonly RunCell[]): number {
  const done = ended(runs);
  return done.length - 1 - done.findLastIndex((k) => k !== done.at(-1));
}

/** The runs a strip has at most. */
const STRIP = 30;

/** The streak as a number: 3, or 30+ when it may be longer than the strip. */
export function streakCount({ runs, red_since }: HeadView): string {
  const n = streak(runs);
  const more = runs.length >= STRIP && n === ended(runs).length && !runs.some((r) => r.id === red_since?.id);
  return n + (more ? '+' : '');
}

/** The streak in words: 3 runs, 1 night. */
function streakWord(h: HeadView): string {
  const n = streak(h.runs);
  const unit = h.kind === 'cron' && DAILY.test(h.schedule ?? '') ? 'night' : 'run';
  return n ? `${streakCount(h)} ${unit}${n === 1 ? '' : 's'}` : '';
}

/** Schedules of once a day: 0 2 * * *, with seconds before it or not, or by name. */
const DAILY = /^(@daily|@midnight|every day .*|(\d+ )?\d+ \d+ \* \* \*)$/;

/** Why a run did not start, short; the server's words tell what to do about it. */
const MISSED: Record<MissedCode, string> = {
  forge: 'the forge did not answer',
  token: 'the forge refused the token',
  branch: 'the forge has no such branch',
  repo: 'the forge has no such repository',
  owner: 'its user is gone',
  unsettled: 'its name or owner on the forge is to be settled',
  store: 'the database failed',
  no_config: 'the branch has no config',
  filtered: 'no workflow runs on it',
  schedule: 'its schedule has no next time',
  stopped: 'the server was stopped',
  late: 'the server has not tried yet',
};

/** Of the last hours by the clock, which stays true as time passes: at 02:00; of before, how long ago. */
const at = (iso: string, now: number) => (lately(iso, now) ? `at ${clockTime(iso)}` : shortAgo(iso, now));
export const lately = (iso: string, now: number) => now - Date.parse(iso) < 20 * 3600_000;

function missedWord(m: HeadMissed, now: number): HeadWord {
  const then = m.retry_at ? `next try at ${clockTime(m.retry_at)}` : m.code === 'late' ? '' : 'not tried again';
  return {
    text: 'Did not start ' + at(m.at, now),
    sub: dots(MISSED[m.code], then),
    tone: 'fail',
  };
}

/** Of a run that has not started: queued, or how it ended before it did: canceled. */
export const notStarted = (status: string) => (kindOf(status) === 'pend' ? 'queued' : status);

/** What the newest run waits for when no agent would help it: an approval, or a place under a limit or in a paused queue. */
export function heldFor(h: HeadView): string | undefined {
  const status = h.runs.at(-1)?.status;
  if (status === 'blocked') return 'for approval';
  return status === 'pending' && !h.waiting_since ? 'to start' : undefined;
}

/** How long the newest run has waited for an agent. */
function waited(h: HeadView, now: number): string {
  const m = h.waiting_since ? Math.floor((now - Date.parse(h.waiting_since)) / 60_000) : 0;
  return m < 60 ? `${m} min` : hours(m);
}

/** What the newest run of a red row does, when it is not one of those that failed. */
export function newestWord(h: HeadView, now: number): string {
  const newest = h.runs.at(-1);
  if (waitsLong(h, now)) return `#${newest?.number} waits for an agent, ${waited(h, now)}`;
  if (h.state !== 'running' || !newest) return '';
  const held = heldFor(h);
  return `#${newest.number} ${kindOf(newest.status) !== 'pend' ? 'runs' : held ? `waits ${held}` : 'is queued'}`;
}

export function headWord(h: HeadView, now: number): HeadWord {
  const newest = h.runs.at(-1);
  const runs = streakWord(h);
  const stand = standOf(h, now);
  const held = heldFor(h);
  const before = runs ? `${h.red_since ? 'red' : 'green'} before it` : '';
  switch (stand) {
    case 'off':
      return { text: 'Off', sub: 'disabled', tone: 'idle' };
    case 'missed':
      return missedWord(h.missed!, now);
    case 'red':
    case 'once': {
      const age = shortAgo(h.red_since?.finished_at, now);
      return {
        text: `Red ${stand === 'once' ? 'once,' : 'since'} #${h.red_since?.number ?? newest?.number}`,
        sub: dots(
          ...(stand === 'red' ? [age, runs, h.break?.confirmed === false && 'not the same failure'] : []),
          stand === 'once' && 'not confirmed, may be a flake',
          newestWord(h, now),
        ),
        tone: 'fail',
      };
    }
    case 'waits':
      return {
        text: 'Waits for an agent',
        sub: dots(`since ${clockTime(h.waiting_since)}, ${waited(h, now)}`, before),
        tone: 'warn',
      };
    case 'queued':
    case 'running':
      return {
        text: held ? `Waiting ${held}` : `${stand === 'queued' ? 'Queued' : 'Running'} #${newest?.number ?? ''}`,
        sub: runs && `${before} · ${runs}`,
        tone: 'run',
      };
    case 'green':
      return { text: 'Green', sub: runs && runs + ' in a row', tone: 'ok' };
    default:
      return { text: 'No runs yet', sub: '', tone: 'idle' };
  }
}

/** 8h 50m */
const hours = (m: number) => `${Math.floor(m / 60)}h ${m % 60}m`;

/** Those there are, with dots between them. */
const dots = (...parts: (string | false | undefined)[]) => parts.filter(Boolean).join(' · ');

/** "in 8h 50m" until a time; "now" once it is past. */
export function until(iso: string | undefined, now: number): string {
  if (!iso) return '';
  const m = Math.round((Date.parse(iso) - now) / 60_000);
  if (m <= 0) return 'now';
  if (m < 60) return `in ${m}m`;
  if (m < 24 * 60) return 'in ' + hours(m);
  return `in ${Math.floor(m / 1440)}d`;
}
