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

// Where the rows of the pages lead, as the router's Link and navigate take it.
import type { PullView } from './api/types';
import { firstCause } from './model/firstCause';
import { repoParams } from './model/pipelines';
import { stopError } from './model/pulls';

export const pullLink = (repo: string, number: number) => ({
  to: '/r/$owner/$repo/pull/$number' as const,
  params: { ...repoParams(repo), number: String(number) },
});

export const runLink = (repo: string, number: number, step?: number, line?: number) => ({
  to: '/r/$owner/$repo/p/$number' as const,
  params: { ...repoParams(repo), number: String(number) },
  search: { step, L: line ? String(line) : undefined },
});

/** A cron in the settings of its repository. */
export const cronLink = (repo: string, cron: string) => ({
  to: '/r/$owner/$repo/settings/crons' as const,
  params: repoParams(repo),
  search: { cron },
});

/** Where the first cause is read: the log of its step, or the run that tells why it stopped. */
export function causeLink(p: PullView) {
  const head = p.head;
  if (!head) return undefined;
  if (stopError(head)) return runLink(p.repo, head.number);
  const first = firstCause(head);
  return first && runLink(p.repo, head.number, first.step.id);
}
