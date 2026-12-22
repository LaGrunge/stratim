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
import { firstOf } from '../search';
import { kindOf, type Kind } from './pipeline';
import { REPO_RE, textParam } from './pipelines';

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

type ErrorHolder = {
  error?: string;
  failed_steps?: readonly unknown[];
  steps_ok: number;
  steps_failed: number;
};

/** The pipeline's own error when no step of it ran: its config stopped it. */
export function configError(p: ErrorHolder | null | undefined): string | undefined {
  if (!p?.error || p.failed_steps?.length || p.steps_ok > 0 || p.steps_failed > 0) return undefined;
  return p.error;
}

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
  configError: string | undefined;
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
  const config = state === 'failing' ? configError(head) : undefined;
  const text = [
    p.title,
    author,
    source,
    target,
    '#' + p.number,
    sha,
    head && '#' + head.number,
    config && 'config error',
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
    configError: config,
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

/** The repositories whose list is not whole, by why. */
export function listTroubles(list: Pick<PullList, 'errors'> | undefined): {
  warming: string[];
  stale: string[];
  down: string[];
} {
  const out = { warming: [] as string[], stale: [] as string[], down: [] as string[] };
  // a code this client does not know: not listed, as the forge not answering
  for (const e of list?.errors ?? [])
    (e.code === 'warming' || e.code === 'stale' ? out[e.code] : out.down).push(e.repo);
  return out;
}

/** Whether every repository was read, if a while ago: an empty list then tells that none is open. */
export function isWhole(list: Pick<PullList, 'errors'>): boolean {
  const { warming, down } = listTroubles(list);
  return !warming.length && !down.length;
}

/** The name of the forge of a pull request's page, to say who does not answer. */
export function forgeName(url: string | undefined): string | undefined {
  const host = /^https?:\/\/([^/]+)/.exec(url ?? '')?.[1] ?? '';
  return ['GitHub', 'GitLab', 'Gitea', 'Forgejo', 'Bitbucket'].find((n) => host.includes(n.toLowerCase()));
}

/** a, b and c */
export function listNames(names: readonly string[]): string {
  return names.length < 2 ? (names[0] ?? '') : `${names.slice(0, -1).join(', ')} and ${names.at(-1)}`;
}

export const repoName = (full: string) => full.slice(full.lastIndexOf('/') + 1);
