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

import type { Repo } from '../api/types';
import { repoTag } from './kind';
import { REPO_RE } from './pipelines';

/** How many repositories a search shows: of more the reader types on. */
export const FOUND = 50;

/**
 * The repositories by a part of their name or their tag: those in scope first, then
 * the user's others in the API's order; more: how many are left out. Unless mine are
 * all of them (whole), an owner/name that is none of these is offered last, as typed.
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
  const repos = found.slice(0, FOUND);
  if (!whole && REPO_RE.test(text) && !found.some((r) => r.toLowerCase() === t)) repos.push(text);
  return { repos, more: Math.max(0, found.length - FOUND) };
}
