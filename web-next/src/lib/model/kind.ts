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

// What every page tells of a status and of a repository: small, as it loads with the first of them.
import type { HeadView, Status, WorkflowCell } from '../api/types';

/** The look of a status: each has its own glyph shape, not only a color. */
export type Kind = 'ok' | 'fail' | 'run' | 'pend' | 'skip' | 'killed' | 'flaky' | 'unknown';

/** Kinds of steps that ended: their status no longer changes but by a retry. */
export const TERMINAL: ReadonlySet<Kind> = new Set<Kind>(['ok', 'fail', 'skip', 'killed', 'flaky']);

export function kindOf(status: Status, attempts?: number): Kind {
  switch (status) {
    case 'success':
      return attempts !== undefined && attempts > 1 ? 'flaky' : 'ok';
    case 'failure':
    case 'error':
    case 'timeout':
      return 'fail';
    case 'running':
      return 'run';
    case 'killed':
      return 'killed';
    case 'skipped':
    case 'canceled':
    case 'declined':
      return 'skip';
    case 'pending':
    case 'created':
    case 'blocked':
      return 'pend';
    default:
      // a status added after this client: shown as the server names it
      return 'unknown';
  }
}

/** Whether a run is still under way, or waits to be. */
export const runsStill = (status: Status): boolean => ['run', 'pend'].includes(kindOf(status));

/** The short tag of a repository: col for ColumnStore, str for Stratim. */
export function repoTag(repo: string): string {
  const name = repo.slice(repo.lastIndexOf('/') + 1).toLowerCase();
  if (name.includes('columnstore')) return 'col';
  if (name.includes('stratim')) return 'str';
  return name.slice(0, 3);
}

/** What tells apart the repositories of a list that have one tag between them: their names, whole where those are alike too. */
export function sameTagged(repos: readonly string[]): Map<string, string> {
  const all = [...new Set(repos)];
  const short = (r: string) => r.slice(r.lastIndexOf('/') + 1);
  const twin = (r: string, of: (r: string) => string) => all.some((x) => x !== r && of(x) === of(r));
  return new Map(all.filter((r) => twin(r, repoTag)).map((r) => [r, twin(r, short) ? r : short(r)]));
}

/** owner/name → name */
export const repoName = (full: string) => full.slice(full.lastIndexOf('/') + 1);

/** Whether the rail counts a branch or a cron: it is red, or did not start. */
export const isTrouble = (h: HeadView) => !h.disabled && (!!h.missed || !!h.red_since || h.state === 'red');

/** What a check is by now: failed as soon as a step of it did, though the others still run. */
export function kindOfCell(cell: Pick<WorkflowCell, 'status' | 'failed_step'>): Kind {
  const kind = kindOf(cell.status);
  return kind === 'run' && cell.failed_step ? 'fail' : kind;
}
