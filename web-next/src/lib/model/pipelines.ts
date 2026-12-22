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

// The pipelines list: its filters as URL search params and API queries, the
// sections it is shown in (Running, Queued, then a day at a time), its counts
// and the keyboard selection. Pure, so it is tested without a browser.
import type { Pipeline, PipelinesQuery } from '../api/types';
import { firstOf } from '../search';
import { kindOf } from './pipeline';

export const EVENTS = [
  'push',
  'pull_request',
  'pull_request_closed',
  'pull_request_metadata',
  'tag',
  'release',
  'deployment',
  'cron',
  'manual',
] as const;
export const STATUSES = [
  'running',
  'pending',
  'blocked',
  'success',
  'failure',
  'error',
  'killed',
  'canceled',
  'declined',
  'skipped',
] as const;
/** The quick scopes beside the filters; All is no scope. */
export const SCOPES = ['mine', 'failed-today', 'default', 'crons'] as const;
export type Scope = (typeof SCOPES)[number];

export const EVENT_LABEL: Record<string, string> = {
  push: 'Push',
  pull_request: 'Pull request',
  pull_request_closed: 'Pull request closed',
  pull_request_metadata: 'Pull request edited',
  release: 'Release',
  tag: 'Tag',
  deployment: 'Deployment',
  cron: 'Cron',
  manual: 'Manual',
};
export const STATUS_LABEL: Record<string, string> = {
  running: 'Running',
  pending: 'Queued',
  blocked: 'Blocked',
  success: 'Passed',
  failure: 'Failed',
  error: 'Error',
  killed: 'Killed',
  canceled: 'Canceled',
  declined: 'Declined',
  skipped: 'Skipped',
};

/** The search params of /pipelines; every filter lives in the URL. */
export interface ListSearch {
  repo?: string[];
  /** the branch by its whole name, as the API tells it; branch_contains has the place of it */
  branch?: string;
  /** a part of the name of the branch a pipeline is of, or its pull request is from */
  branch_contains?: string;
  event?: string[];
  author?: string;
  status?: string[];
  scope?: Scope;
}

/**
 * A repository's full name as the API takes it: two segments or more (a
 * group's nesting, e.g. group/sub/proj), none empty, of any letters but no
 * white space, control characters or commas (which separate a list).
 */
export const REPO_RE = /^[^\s\p{Cc},/]+(?:\/[^\s\p{Cc},/]+)+$/u;
/** How many repositories one list asks the API for at most (the server's MaxRepos). */
export const MAX_REPOS = 20;
export const MAX_TEXT = 200;

/**
 * A list param: an array (a repeated key) of strings of comma-separated
 * values; only the allowed ones, sorted, once each, max of them at most.
 */
function listParam(v: unknown, ok: (s: string) => boolean, max = Infinity): string[] | undefined {
  const raw = (Array.isArray(v) ? v : [v]).flatMap((x) => (typeof x === 'string' ? x.split(',') : []));
  const out = [...new Set(raw.map((x) => x.trim()))]
    .filter((x) => x && ok(x))
    .sort()
    .slice(0, max);
  return out.length ? out : undefined;
}

/** A scalar param: of a repeated key, the first (lib/search.ts). */
export function textParam(v: unknown): string | undefined {
  const first = firstOf(v);
  const s = typeof first === 'string' || typeof first === 'number' ? String(first).trim() : '';
  return s && s.length <= MAX_TEXT ? s : undefined;
}

/** The router's validateSearch of /pipelines: what is not understood is dropped. */
export function validateListSearch(raw: Record<string, unknown>): ListSearch {
  const s: ListSearch = {};
  const repo = listParam(raw.repo, (x) => REPO_RE.test(x), MAX_REPOS);
  if (repo) s.repo = repo;
  const branch = textParam(raw.branch);
  const contains = textParam(raw.branch_contains);
  if (contains) s.branch_contains = contains;
  else if (branch) s.branch = branch;
  const event = listParam(raw.event, (x) => (EVENTS as readonly string[]).includes(x));
  if (event) s.event = event;
  const author = textParam(raw.author);
  if (author) s.author = author;
  const status = listParam(raw.status, (x) => (STATUSES as readonly string[]).includes(x));
  if (status) s.status = status;
  const scope = firstOf(raw.scope);
  if ((SCOPES as readonly unknown[]).includes(scope)) s.scope = scope as Scope;
  return s;
}

const FAILED = ['error', 'failure'];

/**
 * The API query of a list: the filters with the scope folded in. undefined
 * when it cannot be asked yet: no repository, or Mine before the user is known.
 */
export function listQuery(s: ListSearch, scopeRepos: readonly string[], me?: string) {
  const repo = s.repo ?? [...scopeRepos].sort();
  if (!repo.length) return undefined;
  const out: Omit<PipelinesQuery, 'cursor'> = { repo };
  if (s.branch) out.branch = s.branch;
  if (s.branch_contains) out.branch_contains = s.branch_contains;
  let author = s.author;
  let status = s.status;
  let event = s.event;
  switch (s.scope) {
    case 'mine':
      if (!me) return undefined;
      author = me;
      break;
    case 'failed-today':
      status = status ? status.filter((x) => FAILED.includes(x)) : FAILED;
      if (!status.length) status = FAILED;
      break;
    case 'crons':
      event = ['cron'];
      break;
    case 'default':
      event = event ? event.filter((x) => x === 'push' || x === 'cron') : ['cron', 'push'];
      if (!event.length) event = ['cron', 'push'];
      break;
  }
  if (author) out.author = author;
  if (status) out.status = status;
  if (event) out.event = event;
  return out;
}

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

/** The branch a pipeline is of: of a pull request, the one it is from. */
const workBranch = (p: Pipeline) => (p.trigger.startsWith('pull_request') ? p.source_branch : p.branch) ?? '';

/** Whether a pipeline belongs in a list of the query, as the server tells it (the live layer places new ones by it). */
export function matchesQuery(p: Pipeline, q: Omit<PipelinesQuery, 'cursor'>): boolean {
  if (!q.repo.includes(p.repo)) return false;
  if (q.branch && p.branch !== q.branch) return false;
  if (q.branch_contains && !workBranch(p).toLowerCase().includes(q.branch_contains.toLowerCase())) return false;
  if (q.author && p.author !== q.author) return false;
  if (q.pull_request && p.pull_request !== q.pull_request) return false;
  if (q.status?.length && !q.status.includes(p.status)) return false;
  if (q.event?.length && !q.event.includes(p.trigger)) return false;
  return true;
}

// ---------- time, without Intl (its first call loads ICU data: slow on the first render) ----------
const WEEKDAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
const MONTHS = [
  'January',
  'February',
  'March',
  'April',
  'May',
  'June',
  'July',
  'August',
  'September',
  'October',
  'November',
  'December',
];

export function dayStart(ms: number): number {
  if (!Number.isFinite(ms)) return NaN;
  const d = new Date(ms);
  return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
}

/** "Today", "Yesterday", or the weekday of the last week, else the date. */
export function dayLabel(day: number, now: number): string {
  const today = dayStart(now);
  if (day === today) return 'Today';
  const yesterday = dayStart(today - 12 * 3600_000);
  if (day === yesterday) return 'Yesterday';
  const d = new Date(day);
  if (today - day < 7 * 86400_000) return WEEKDAYS[d.getDay()]!;
  return `${d.getDate()} ${MONTHS[d.getMonth()]}`;
}

/** "Tuesday, 1 December" */
export function longDate(day: number): string {
  const d = new Date(day);
  return `${WEEKDAYS[d.getDay()]}, ${d.getDate()} ${MONTHS[d.getMonth()]}`;
}

/** 16:39 */
export function hhmm(iso: string | undefined): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}

/** 19 min ago, 1h 05m ago, 2d ago */
export function agoLong(iso: string | undefined, now: number): string {
  if (!iso) return '';
  const m = Math.max(0, Math.floor((now - Date.parse(iso)) / 60_000));
  if (m < 1) return 'just now';
  if (m < 60) return `${m} min ago`;
  if (m < 24 * 60) return `${Math.floor(m / 60)}h ${String(m % 60).padStart(2, '0')}m ago`;
  return `${Math.floor(m / 1440)}d ago`;
}

// ---------- sections ----------
export type Section = 'running' | 'queued' | 'day';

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

/**
 * The rows of the list: Running and Queued in the first card, then a card a
 * day, newest first. Queued pipelines know their place in line (the oldest
 * goes first).
 */
export function listRows(
  items: readonly Pipeline[],
  now: number,
  more: { hasMore: boolean; loading: boolean },
): ListRow[] {
  const running: Pipeline[] = [];
  const queued: Pipeline[] = [];
  const days = new Map<number, Pipeline[]>();
  for (const p of items) {
    const k = kindOf(p.status);
    if (k === 'run') running.push(p);
    else if (k === 'pend') queued.push(p);
    else {
      const d = dayOf(p);
      const list = days.get(d);
      if (list) list.push(p);
      else days.set(d, [p]);
    }
  }
  const rows: ListRow[] = [];
  const pipes = (ps: Pipeline[], section: Section, inLine?: Map<number, number>) =>
    ps.forEach((p, i) =>
      rows.push({ t: 'pipe', key: 'p' + p.id, p, section, last: i === ps.length - 1, inLine: inLine?.get(p.id) }),
    );
  if (running.length) {
    rows.push({
      t: 'head',
      key: 'h-running',
      section: 'running',
      label: 'Running',
      count: running.length,
      note: 'live · durations tick',
      first: true,
    });
    pipes(running, 'running');
    if (queued.length) (rows[rows.length - 1] as { last: boolean }).last = false;
  }
  if (queued.length) {
    const order = [...queued].sort((a, b) => Date.parse(a.created_at ?? '') - Date.parse(b.created_at ?? ''));
    const inLine = new Map(order.map((p, i) => [p.id, i + 1]));
    rows.push({
      t: 'head',
      key: 'h-queued',
      section: 'queued',
      label: 'Queued',
      count: queued.length,
      note: 'waiting for agents',
      first: !running.length,
    });
    pipes(queued, 'queued', inLine);
  }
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
  const state = more.loading ? 'loading' : more.hasMore ? 'more' : items.length ? 'end' : 'empty';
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
    else if (k === 'pend') c.queued++;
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

/** "owner/name" → its route params. */
export function repoParams(full: string): { owner: string; repo: string } {
  // the owner may hold slashes, as GitLab's groups do: the name is the last part
  const i = full.lastIndexOf('/');
  return { owner: full.slice(0, i), repo: full.slice(i + 1) };
}

/** The first cause of a pipeline's failed steps, and how many other causes there are. */
export function firstCause(p: Pipeline) {
  const failed = p.failed_steps ?? [];
  const first = failed.find((s) => s.cause) ?? failed[0];
  if (!first) return undefined;
  const titles = new Set(failed.map((s) => s.cause?.title ?? `${s.workflow}/${s.name}`));
  return { step: first, cause: first.cause, more: titles.size - 1 };
}
