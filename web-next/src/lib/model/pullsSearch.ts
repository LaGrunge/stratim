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

// The filters of the pull requests as URL search params: what the router needs of them on every page.
import type { PullList } from '../api/types';
import type * as G from '../api/generated';
import { firstOf } from '../search';
import { REPO_RE, textParam } from './pipelines';

/** The buckets of Actions v0, in their order: CI only, before the PR store. */
export const BUCKETS = ['fix_ci', 'rerun_ci', 'approve', 'running', 'green'] as const satisfies readonly G.Bucket[];

/** The states of the tabs, in their order: the server's buckets, rerun_ci cut in two by whether the head has a run. */
export const PULL_STATES = ['failing', 'stopped', 'norun', 'approve', 'running', 'passed'] as const;
export type PullState = (typeof PULL_STATES)[number];

export const PULL_SORTS = ['ci', 'updated', 'opened'] as const;
export type PullSort = (typeof PULL_SORTS)[number];

/** The search params of /pulls; what is left out is the default. */
export interface PullsSearch {
  state?: PullState;
  q?: string;
  repo?: string;
  author?: string;
  into?: string;
  /** what it waits for, by its code (pullWaits) */
  waits?: string;
  reviewer?: string;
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
  for (const of of ['author', 'into', 'waits', 'reviewer'] as const) {
    const value = textParam(raw[of]);
    if (value) s[of] = value;
  }
  const sort = firstOf(raw.sort);
  if (sort === 'updated' || sort === 'opened') s.sort = sort;
  return s;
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
