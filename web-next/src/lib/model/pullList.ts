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

// The list of open pull requests: its states (the tabs), its filters as URL
// search params, what the search looks through, the counts and the order.
// Everything is told from one answer of the server, in the browser. Pure, so
// it is tested without one.
import type { PullList, PullView } from '../api/types';
import { forgeName } from '../forge';
import { firstOf } from '../search';
import { kindOf, type Kind } from './pipeline';
import { REPO_RE, textParam } from './pipelines';
import { headLine, type HeadLine } from './pulls';

/** The states of the tabs, in their order: the server's buckets, rerun_ci cut in two by whether the head has a run. */
export const PULL_STATES = ['failing', 'stopped', 'norun', 'approve', 'running', 'passed'] as const;
export type PullState = (typeof PULL_STATES)[number];

export const STATE_META: Record<PullState, { label: string; kind: Kind }> = {
  failing: { label: 'Failing', kind: 'fail' },
  stopped: { label: 'Stopped', kind: 'killed' },
  norun: { label: 'No run', kind: 'skip' },
  approve: { label: 'To approve', kind: 'pend' },
  running: { label: 'Running', kind: 'run' },
  passed: { label: 'Passed', kind: 'ok' },
};

/** The state of a pull request; undefined for a bucket this client does not know: under All only. */
export function stateOf(p: PullView): PullState | undefined {
  switch (p.bucket) {
    case 'fix_ci':
      return 'failing';
    case 'rerun_ci':
      return p.head ? 'stopped' : 'norun';
    case 'approve':
      return 'approve';
    case 'running':
      return 'running';
    case 'green':
      return 'passed';
    default:
      return undefined;
  }
}

export const PULL_SORTS = ['ci', 'updated', 'opened'] as const;
export type PullSort = (typeof PULL_SORTS)[number];

export const SORT_META: Record<
  PullSort,
  { label: string; column: string; time: 'since' | 'updated_at' | 'created_at' }
> = {
  ci: { label: 'CI state', column: 'In state', time: 'since' },
  updated: { label: 'last updated', column: 'Updated', time: 'updated_at' },
  opened: { label: 'newest first', column: 'Opened', time: 'created_at' },
};

/** The search params of /pulls; what is left out is the default. */
export interface PullsSearch {
  state?: PullState;
  q?: string;
  repo?: string;
  author?: string;
  into?: string;
  sort?: Exclude<PullSort, 'ci'>;
}

/** The router's validateSearch of /pulls: what is not understood is dropped. */
export function validatePullsSearch(raw: Record<string, unknown>): PullsSearch {
  const s: PullsSearch = {};
  const state = firstOf(raw.state);
  if ((PULL_STATES as readonly unknown[]).includes(state)) s.state = state as PullState;
  const text = textParam(raw.q);
  if (text) s.q = text;
  const repo = textParam(raw.repo);
  if (repo && REPO_RE.test(repo)) s.repo = repo;
  const author = textParam(raw.author);
  if (author) s.author = author;
  const into = textParam(raw.into);
  if (into) s.into = into;
  const sort = firstOf(raw.sort);
  if (sort === 'updated' || sort === 'opened') s.sort = sort;
  return s;
}

/** Whether anything but the order is set. */
export const isFiltered = (s: PullsSearch): boolean => !!(s.state || s.q || s.repo || s.author || s.into);

/** A pull request as the list shows and searches it. */
export interface PullItem {
  p: PullView;
  key: string;
  state: PullState | undefined;
  /** the glyph of its state; a run still in the queue waits */
  kind: Kind;
  // some forges do not tell these: then the head's pipeline does
  author: string;
  avatar: string | undefined;
  source: string;
  target: string;
  sha: string;
  /** what CI says of its head */
  line: HeadLine;
  /** what the search looks through, in lower case */
  text: string;
}

function makeItem(p: PullView): PullItem {
  const head = p.head ?? undefined;
  const state = stateOf(p);
  const author = p.author || head?.author || '';
  const source = p.source_branch || head?.source_branch || '';
  const target = p.target_branch || head?.target_branch || '';
  const sha = p.head_sha || head?.commit || '';
  const line = headLine(p);
  const text = [
    p.title,
    author,
    source,
    target,
    '#' + p.number,
    sha,
    head && '#' + head.number,
    line.t === 'error' && line.word,
    head?.error,
    ...(head?.failed_steps ?? []).flatMap((s) => [s.workflow, s.name, s.cause?.kind, s.cause?.title]),
  ];
  return {
    p,
    key: `${p.repo}#${p.number}`,
    state,
    kind:
      state === undefined
        ? 'unknown'
        : state === 'running' && head && kindOf(head.status) === 'pend'
          ? 'pend'
          : STATE_META[state].kind,
    author,
    avatar: p.author_avatar || head?.author_avatar,
    source,
    target,
    sha,
    line,
    text: text.filter(Boolean).join('\n').toLowerCase(),
  };
}

const made = new WeakMap<PullView, PullItem>();

/** The items of the pull requests: one that did not change since the last answer keeps its item, and its row. */
export function pullItems(pulls: readonly PullView[]): PullItem[] {
  return pulls.map((p) => {
    let it = made.get(p);
    if (!it) made.set(p, (it = makeItem(p)));
    return it;
  });
}

/** What the search and the menus keep, of every state: every word of the search is somewhere in the item. */
export function matchPulls(items: readonly PullItem[], s: PullsSearch): PullItem[] {
  const words = (s.q ?? '').toLowerCase().split(/\s+/).filter(Boolean);
  return items.filter(
    (it) =>
      (!s.repo || it.p.repo === s.repo) &&
      (!s.author || it.author === s.author) &&
      (!s.into || it.target === s.into) &&
      words.every((w) => it.text.includes(w)),
  );
}

/** How many of the items are in each state, and in all. */
export function stateCounts(items: readonly PullItem[]): Record<PullState | 'all', number> {
  const c = { all: items.length, failing: 0, stopped: 0, norun: 0, approve: 0, running: 0, passed: 0 };
  for (const it of items) if (it.state) c[it.state]++;
  return c;
}

/** The items of a tab in their order: the server's (the CI state, the longest waiting first), or by a time, the newest first. */
export function orderPulls(items: readonly PullItem[], state: PullState | undefined, sort: PullSort): PullItem[] {
  const out = state ? items.filter((it) => it.state === state) : items.slice();
  if (sort === 'ci') return out;
  const at = (it: PullItem) => Date.parse(it.p[SORT_META[sort].time] ?? '') || 0;
  return out.sort((a, b) => at(b) - at(a));
}

export interface FilterOption {
  value: string;
  count: number;
}

/** The values of a menu with how many pull requests have each, by name; the chosen one also when none has it. */
export function optionsOf(
  items: readonly PullItem[],
  of: (it: PullItem) => string,
  chosen: string | undefined,
): FilterOption[] {
  const n = new Map<string, number>();
  if (chosen) n.set(chosen, 0);
  for (const it of items) {
    const v = of(it);
    if (v) n.set(v, (n.get(v) ?? 0) + 1);
  }
  return [...n].map(([value, count]) => ({ value, count })).sort((a, b) => a.value.localeCompare(b.value));
}

/** The repositories whose list is not whole, by why; with only, of that repository. */
export function listTroubles(
  list: Pick<PullList, 'errors'> | undefined,
  only?: string,
): {
  warming: string[];
  stale: string[];
  down: string[];
} {
  const out = { warming: [] as string[], stale: [] as string[], down: [] as string[] };
  // a code this client does not know: not listed, as the forge not answering
  for (const e of list?.errors ?? [])
    if (only === undefined || e.repo === only)
      (e.code === 'warming' || e.code === 'stale' ? out[e.code] : out.down).push(e.repo);
  return out;
}

/** Whether every repository (or only that one) was read, if a while ago: an empty list then tells that none is open. */
export function isWhole(list: Pick<PullList, 'errors'>, only?: string): boolean {
  const { warming, down } = listTroubles(list, only);
  return !warming.length && !down.length;
}

/** The forge of repositories by the pages of their own pull requests; undefined unless it is one, and known for each. */
export function forgeOf(items: readonly PullView[], repos: readonly string[]): string | undefined {
  const names = new Set(repos.map((r) => forgeName(items.find((p) => p.repo === r && p.url)?.url)));
  return names.size === 1 ? [...names][0] : undefined;
}

/** How many checks the server tells of a row at most: with that many there may be more (MaxChipWorkflows). */
export const MAX_LISTED_CHECKS = 12;
/** How many open pull requests of a repository the server keeps at most (MaxPullsPerRepo). */
export const MAX_LISTED_PULLS = 300;

/** The repositories with as many pull requests as the server keeps: they may have more. */
export function fullRepos(items: readonly PullItem[]): string[] {
  return optionsOf(items, (it) => it.p.repo, undefined)
    .filter((o) => o.count >= MAX_LISTED_PULLS)
    .map((o) => o.value);
}

/**
 * Whether a repository is to be asked for by itself: it is not of the scope.
 * No repositories chosen (an empty scope), the server takes the user's own:
 * then its list tells which it has.
 */
export function isOutside(repo: string | undefined, scope: readonly string[], list: PullList | undefined): boolean {
  if (repo === undefined) return false;
  if (scope.length) return !scope.includes(repo);
  return !!list && !list.items.some((p) => p.repo === repo) && !list.errors?.some((e) => e.repo === repo);
}

/** a, b and c */
export function listNames(names: readonly string[]): string {
  return names.length < 2 ? (names[0] ?? '') : `${names.slice(0, -1).join(', ')} and ${names.at(-1)}`;
}

export const repoName = (full: string) => full.slice(full.lastIndexOf('/') + 1);

/** The seconds a run is expected to take still: as told at readAt, less what went by since. 0: none told, or over. */
export function etaLeft(eta: number | undefined, readAt: number, now: number): number {
  return Math.max(0, (eta ?? 0) - Math.max(0, Math.floor((now - readAt) / 1000)));
}
