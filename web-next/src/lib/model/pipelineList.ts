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

// The rows of the pipelines list: the sections it is shown in (To approve, Running,
// Queued, then a day at a time), its counts and the keyboard selection. Pure,
// so it is tested without a browser.
import { folded } from './fold';
import type { ApprovalList, Pipeline, PipelinesQuery } from '../api/types';
import { dayLabel, dayStart, longDate } from './days';
import { kindOf } from './kind';
import { matchesQuery, type ListSearch } from './pipelines';

/**
 * Default branches by name: for a repository whose default branch the API
 * did not tell, "Default branches" keeps the usual names.
 */
export const DEFAULT_BRANCH = /^(main|master|trunk|develop|stable-[\w.]+)$/;

/**
 * What a scope keeps of what the API answered: the parts the API cannot ask.
 * defaults are the default branches of repositories, by full name.
 */
export function scopeFilter(
  s: ListSearch,
  now: number,
  defaults?: ReadonlyMap<string, string>,
): ((p: Pipeline) => boolean) | undefined {
  if (s.scope === 'failed-today') {
    const today = dayStart(now);
    return (p) => dayStart(Date.parse(p.created_at ?? p.started_at ?? '')) === today;
  }
  if (s.scope === 'default')
    return (p) => {
      const branch = defaults?.get(p.repo);
      return branch ? p.branch === branch : DEFAULT_BRANCH.test(p.branch ?? '');
    };
  return undefined;
}

/** What a list without a row says of its filters. */
export function noneText(s: ListSearch): string {
  const name = s.branch_contains ?? s.branch;
  if (!name) return 'No pipelines match these filters';
  const others = s.event || s.author || s.status || s.scope;
  return (
    (s.branch_contains
      ? `No pipelines of a branch with “${name}” in its name`
      : `No pipelines of the branch “${name}”`) + (others ? ' match the other filters' : '')
  );
}

// ---------- sections ----------
/** held: those that wait for an approval, of the user or of somebody else */
export type Section = 'running' | 'held' | 'queued' | 'day';

export type ListRow =
  | {
      t: 'head';
      key: string;
      section: Section;
      label: string;
      sub?: string;
      count?: number;
      note?: string;
      /** starts a card */
      first: boolean;
    }
  | { t: 'pipe'; key: string; p: Pipeline; section: Section; last: boolean; inLine?: number }
  /** the rest of a section that is folded: so many more */
  | { t: 'fold'; key: string; more: number; last: boolean }
  | { t: 'tail'; key: string; state: 'loading' | 'more' | 'end' | 'empty' };

/** The day a pipeline belongs to: when it was created. */
const dayOf = (p: Pipeline) => dayStart(Date.parse(p.created_at ?? p.started_at ?? p.finished_at ?? ''));

/** Items of the pages once each (a new pipeline shifts the pages after it), newest first as the API gives them. */
export function uniqueItems(pages: readonly { items: readonly Pipeline[] }[]): Pipeline[] {
  const seen = new Set<number>();
  const out: Pipeline[] = [];
  for (const page of pages)
    for (const p of page.items) {
      if (seen.has(p.id)) continue;
      seen.add(p.id);
      out.push(p);
    }
  return out;
}

/** Those of a list that wait for the user's approval, and how many there are. */
export interface ToApprove {
  items: readonly Pipeline[];
  total: number;
  /** that not all that wait were told, and which these are */
  note?: string;
}

/**
 * Those the user is to approve that a list with the query and the scope (keep) is of: all
 * of them, however far down the list they are. loaded are the rows it has, which events
 * reach sooner.
 */
export function toApprove(
  told: ApprovalList | undefined,
  query: Omit<PipelinesQuery, 'cursor'> | undefined,
  keep: ((p: Pipeline) => boolean) | undefined,
  loaded: readonly Pipeline[],
): ToApprove {
  if (!told || !query) return { items: [], total: 0 };
  const now = new Map(loaded.map((p) => [p.id, p]));
  const items = told.items
    .map((p) => now.get(p.id) ?? p)
    .filter((p) => p.status === 'blocked' && matchesQuery(p, { ...query, repo: [p.repo] }) && (!keep || keep(p)));
  // there may be more than were told, which no filter can be asked of
  const [total, among] = items.length === told.items.length ? [told.total, ''] : [items.length, 'among '];
  const all = told.items.length;
  return { items, total, note: told.total > all ? `${among}the ${all} that wait longest of ${told.total}` : undefined };
}

/**
 * The rows of the list: those the user is to approve, Running, those that wait for
 * somebody else's approval, and Queued in the first card, then a card a day, newest
 * first. Queued pipelines know their place in line (the oldest goes first).
 */
export function listRows(
  items: readonly Pipeline[],
  now: number,
  more: { hasMore: boolean; loading: boolean; unfolded?: boolean },
  mine: ToApprove = { items: [], total: 0 },
): ListRow[] {
  const running: Pipeline[] = [];
  const held: Pipeline[] = [];
  const queued: Pipeline[] = [];
  const days = new Map<number, Pipeline[]>();
  const asked = new Set(mine.items.map((p) => p.id));
  for (const p of items) {
    if (asked.has(p.id)) continue;
    const k = kindOf(p.status);
    if (k === 'run') running.push(p);
    else if (p.status === 'blocked') held.push(p);
    else if (k === 'pend') queued.push(p);
    else {
      const d = dayOf(p);
      const list = days.get(d);
      if (list) list.push(p);
      else days.set(d, [p]);
    }
  }
  const rows: ListRow[] = [];
  const pipes = (ps: readonly Pipeline[], section: Section, closes = true, inLine?: Map<number, number>) =>
    ps.forEach((p, i) =>
      rows.push({
        t: 'pipe',
        key: 'p' + p.id,
        p,
        section,
        last: closes && i === ps.length - 1,
        inLine: inLine?.get(p.id),
      }),
    );
  const shown = folded(mine.items, !!more.unfolded);
  const order = [...queued].sort((a, b) => Date.parse(a.created_at ?? '') - Date.parse(b.created_at ?? ''));
  const inLine = new Map(order.map((p, i) => [p.id, i + 1]));
  const first: [key: string, Section, readonly Pipeline[], label: string, note: string, count?: number][] = [
    ['h-approve', 'held', mine.items, 'To approve', mine.note ?? 'waiting for you, longest first', mine.total],
    ['h-running', 'running', running, 'Running', 'live · durations tick', running.length],
    ['h-held', 'held', held, 'Waiting for approval', 'until somebody decides'],
    ['h-queued', 'queued', queued, 'Queued', 'waiting for agents', queued.length],
  ];
  const there = first.filter(([, , ps]) => ps.length);
  there.forEach(([key, section, ps, label, note, count], i) => {
    rows.push({ t: 'head', key, section, label, count, note, first: i === 0 });
    const last = i === there.length - 1;
    if (ps === mine.items && shown.length < ps.length) {
      pipes(shown, section, false);
      rows.push({ t: 'fold', key: 'fold', more: ps.length - shown.length, last });
    } else pipes(ps, section, last, section === 'queued' ? inLine : undefined);
  });
  let firstDay = true;
  for (const [day, ps] of [...days].sort((a, b) => b[0] - a[0])) {
    rows.push({
      t: 'head',
      key: 'h-' + day,
      section: 'day',
      label: Number.isNaN(day) ? 'Earlier' : dayLabel(day, now),
      sub: Number.isNaN(day) ? undefined : longDate(day),
      note: firstDay ? 'newest first · older ones load as you scroll' : undefined,
      first: true,
    });
    firstDay = false;
    pipes(ps, 'day');
  }
  const state = more.loading ? 'loading' : more.hasMore ? 'more' : items.length || mine.items.length ? 'end' : 'empty';
  rows.push({ t: 'tail', key: 'tail', state });
  return rows;
}

export interface ListCounts {
  running: number;
  queued: number;
  finishedToday: number;
  redToday: number;
  mine: number;
  failedToday: number;
}

export function listCounts(items: readonly Pipeline[], now: number, me?: string): ListCounts {
  const today = dayStart(now);
  const c: ListCounts = { running: 0, queued: 0, finishedToday: 0, redToday: 0, mine: 0, failedToday: 0 };
  for (const p of items) {
    const k = kindOf(p.status);
    if (k === 'run') c.running++;
    else if (k === 'pend') c.queued += p.status === 'blocked' ? 0 : 1;
    else if (dayStart(Date.parse(p.finished_at ?? p.created_at ?? '')) === today) {
      c.finishedToday++;
      if (k === 'fail' || k === 'killed') c.redToday++;
    }
    if (me && p.author === me) c.mine++;
    if (k === 'fail' && dayOf(p) === today) c.failedToday++;
  }
  return c;
}

/**
 * The selection moved by delta pipeline rows (j/k), kept as a pipeline id so
 * that it stays on its pipeline as rows come and go. Nothing selected starts
 * at the top; it stops at either end.
 */
export function moveSelection(rows: readonly ListRow[], id: number | undefined, delta: number): number | undefined {
  const ids: number[] = [];
  for (const r of rows) if (r.t === 'pipe') ids.push(r.p.id);
  if (!ids.length) return undefined;
  const at = id === undefined ? -1 : ids.indexOf(id);
  if (at < 0) return ids[0];
  return ids[Math.min(ids.length - 1, Math.max(0, at + delta))];
}
