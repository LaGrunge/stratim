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

// Where the list of pull requests leads, and its words for the statuses.
import type { Kind } from '../../lib/model/pipeline';
import { firstCause, repoParams } from '../../lib/model/pipelines';
import type { PullItem } from '../../lib/model/pullList';

/** Kinds as this list says them. */
export const KIND_WORD: Record<Kind, string> = {
  ok: 'passed',
  fail: 'failed',
  run: 'running',
  pend: 'waiting',
  killed: 'stopped',
  skip: 'skipped',
  flaky: 'passed on retry',
  unknown: 'unknown',
};

export const pullLink = (repo: string, number: number) => ({
  to: '/r/$owner/$repo/pull/$number' as const,
  params: { ...repoParams(repo), number: String(number) },
});

export const runLink = (repo: string, number: number, step?: number) => ({
  to: '/r/$owner/$repo/p/$number' as const,
  params: { ...repoParams(repo), number: String(number) },
  search: { step },
});

/** Where the first cause is read: the log of its step, or the run whose config stopped it. */
export function causeLink(it: PullItem) {
  const head = it.p.head;
  if (!head) return undefined;
  if (it.configError) return runLink(it.p.repo, head.number);
  const first = firstCause(head);
  return first && runLink(it.p.repo, head.number, first.step.id);
}
