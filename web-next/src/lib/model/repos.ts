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

// The repositories in scope, as data: the viewer's choice, else the user's
// own from GET /api/v2/repos, the first AUTO_SCOPE of them in the API's order
// (the one of the newest pipeline first). Pure, so it is tested without a
// browser; lib/scope.ts wires it to the query cache and the preferences.
import type { Repo, RepoList } from '../api/types';
import { repoTag } from './kind';
import { MAX_REPOS, REPO_RE } from './pipelines';

/** How many of the user's repositories a list shows: as many as one API query takes. */
export const AUTO_SCOPE = MAX_REPOS;

/** Repositories as "owner/name", comma-separated: the valid ones, once each, sorted, MAX_REPOS at most. */
export function parseRepos(s: string | null | undefined): string[] {
  return [...new Set((s ?? '').split(',').map((x) => x.trim()))]
    .filter((x) => REPO_RE.test(x))
    .sort()
    .slice(0, MAX_REPOS);
}

/** The user's first AUTO_SCOPE repositories, sorted as the list query wants them. */
export function autoScope(list: RepoList | undefined): string[] {
  return (list?.items ?? [])
    .map((r) => r.full_name)
    .filter((r) => REPO_RE.test(r))
    .slice(0, AUTO_SCOPE)
    .sort();
}

/**
 * The repositories in scope: the chosen ones, else the user's, read only
 * then. A server that cannot tell them leaves the scope empty, and the list
 * says so.
 */
export async function scopeOf(chosen: string[] | null, repos: () => Promise<RepoList>): Promise<string[]> {
  if (chosen) return chosen;
  try {
    return autoScope(await repos());
  } catch {
    return [];
  }
}

/** The default branch of each repository the API told of, by full name. */
export function defaultBranches(repos: readonly Repo[] | undefined): Map<string, string> {
  const m = new Map<string, string>();
  for (const r of repos ?? []) if (r.default_branch) m.set(r.full_name, r.default_branch);
  return m;
}

/** How many repositories a search shows: of more the reader types on. */
const FOUND = 50;

/**
 * The repositories by a part of their name or their tag: those in scope first, then
 * the user's others in the API's order; more: how many are left out. Unless mine are
 * all of them (whole), an owner/name that is none of these is offered as it is typed.
 */
export function findRepos(
  text: string,
  scope: readonly string[],
  mine: readonly Repo[] = [],
  whole = false,
): { repos: string[]; more: number } {
  const all = [...new Set([...scope, ...mine.map((r) => r.full_name)])];
  const t = text.toLowerCase();
  const found = t ? all.filter((r) => r.toLowerCase().includes(t) || repoTag(r).includes(t)) : all;
  if (!found.length && !whole && REPO_RE.test(text)) return { repos: [text], more: 0 };
  return { repos: found.slice(0, FOUND), more: Math.max(0, found.length - FOUND) };
}
