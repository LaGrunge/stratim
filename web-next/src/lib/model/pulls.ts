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

// Open pull requests as Actions v0 and the PR page show them: the buckets of
// CI (the server decides them; this orders and names them), the next moves,
// and the causes of the failed steps.
import { type Bucket, type Cause, type Pipeline, type PullView, type Step } from '../api/types';
import { BUCKETS } from './pullsSearch';
import { KIND_WORD } from './words';
import { kindOf, runsStill } from './kind';
import { BUCKET_META, type BucketMeta } from './moves';
import { firstCause } from './firstCause';
import { isReady, READY } from './ready';

/** How a move is coloured (UI-DECISIONS §4): fix = fail, review = accent, merge = ok, waiting = idle. */
export interface BucketGroup {
  bucket: Bucket | string;
  meta: BucketMeta;
  items: PullView[];
}

/** The pull requests by bucket, in the buckets' order; a bucket this client does not know goes last. */
export function groupByBucket(items: readonly PullView[]): BucketGroup[] {
  const by = new Map<string, PullView[]>();
  for (const p of items) {
    const list = by.get(p.bucket);
    if (list) list.push(p);
    else by.set(p.bucket, [p]);
  }
  const known = BUCKETS.filter((b) => by.has(b)).map((b) => ({ bucket: b, meta: BUCKET_META[b], items: by.get(b)! }));
  const other = [...by.keys()]
    .filter((b) => !(BUCKETS as readonly string[]).includes(b))
    .sort()
    .map((b) => ({ bucket: b, meta: { title: b, tone: 'idle' as const, mine: false }, items: by.get(b)! }));
  return [...known, ...other];
}

/** The next move of a row: what its button says, or the text in its place. */
export type NextMove =
  | { t: 'cause'; label: 'Open cause' }
  | { t: 'error'; label: 'Open error' }
  | { t: 'restart'; label: 'Restart from failed' | 'Restart'; failedOnly: boolean }
  | { t: 'run'; label: 'Run CI' }
  | { t: 'approve'; label: 'Approve' }
  | { t: 'text'; label: string };

export function nextMove(p: PullView): NextMove {
  // also where no pipeline ran and the server waits for none
  if (isReady(p)) return { t: 'text', label: READY };
  switch (p.bucket) {
    case 'fix_ci':
      // a cause found: read it first
      if (p.head?.failed_steps?.some((s) => s.cause)) return { t: 'cause', label: 'Open cause' };
      // it stopped before a step failed: its error tells whether to fix the config or to restart it
      if (stopError(p.head)) return { t: 'error', label: 'Open error' };
      // no workflow ran: nothing failed to restart, all of it runs again
      if (!p.workflows?.length) return { t: 'restart', label: 'Restart', failedOnly: false };
      // it runs on and no check of it ended yet: nothing to restart, the log tells why
      if (
        p.head &&
        runsStill(p.head.status) &&
        p.head.failed_steps?.length &&
        !p.workflows.some((w) => kindOf(w.status) === 'fail')
      )
        return { t: 'cause', label: 'Open cause' };
      // no cause: the run may be infra, restart what failed
      return { t: 'restart', label: 'Restart from failed', failedOnly: true };
    case 'rerun_ci':
      // stopped, not failed: run it whole again
      if (p.head) return { t: 'restart', label: 'Restart', failedOnly: false };
      // by hand a branch of the repository is started: not one of a fork, nor one that is not told
      if (p.from_fork || !p.source_branch) return { t: 'text', label: 'Waits for a push' };
      return { t: 'run', label: 'Run CI' };
    case 'approve':
      return { t: 'approve', label: 'Approve' };
    case 'running':
      return { t: 'text', label: 'CI running' };
    case 'green':
      return { t: 'text', label: 'green' };
    default:
      return { t: 'text', label: p.bucket };
  }
}

/**
 * The error of a pipeline that no failed step explains: its config, the forge
 * or the server stopped it. The error itself tells which, the client does not.
 */
export function stopError(p: Pick<Pipeline, 'error' | 'failed_steps'> | null | undefined): string | undefined {
  return p?.failed_steps?.length ? undefined : p?.error || undefined;
}

/** What CI says of the head of a pull request, for the line of its row. */
export type HeadLine =
  /** no run on the head */
  | { t: 'norun' }
  /** it stopped with an error; word: whether any step of it ran */
  | { t: 'error'; error: string; word: 'did not run' | 'failed' }
  | { t: 'failed'; step: Step; cause: Cause | undefined; more: string }
  /** it runs on and failed something; no step: a check failed without one */
  | { t: 'failing'; step?: Step; cause?: Cause; more: string }
  /** it failed, no failed step is known */
  | { t: 'red' }
  | { t: 'stopped'; text: string }
  | { t: 'approve' }
  | { t: 'queued' }
  | { t: 'running' }
  | { t: 'passed' }
  | { t: 'unknown' };

export function headLine(p: PullView): HeadLine {
  const head = p.head;
  if (!head) return { t: p.bucket === 'rerun_ci' ? 'norun' : 'unknown' };
  switch (p.bucket) {
    case 'fix_ci': {
      const first = firstCause(head);
      const more = first ? moreCauses(head, first.more) : '';
      if (runsStill(head.status)) return { t: 'failing', step: first?.step, cause: first?.cause, more };
      const error = stopError(head);
      if (error) return { t: 'error', error, word: head.steps_ok || head.steps_failed ? 'failed' : 'did not run' };
      return first ? { t: 'failed', step: first.step, cause: first.cause, more } : { t: 'red' };
    }
    case 'rerun_ci':
      return { t: 'stopped', text: stoppedText(head) };
    case 'approve':
      return { t: 'approve' };
    case 'running':
      return { t: kindOf(head.status) === 'pend' ? 'queued' : 'running' };
    case 'green':
      return { t: 'passed' };
    default:
      return { t: 'unknown' };
  }
}

/** How many other causes there are; the server names a few failed steps only, so past them the least. */
function moreCauses(head: Pipeline, more: number): string {
  if (head.steps_failed <= (head.failed_steps?.length ?? 0)) return more > 0 ? `+${more} more` : '';
  return more > 0 ? `+${more} or more` : `${head.steps_failed} steps failed`;
}

/** How a run ended or stands, in a word; each of those that ended without a verdict by its own. */
export function runWord(status: string): string {
  const k = kindOf(status);
  return k === 'unknown' || k === 'skip' ? status : KIND_WORD[k];
}

/** Why a run ended without a verdict. */
function stoppedText({ number, status }: Pipeline): string {
  switch (status) {
    case 'declined':
      return `A maintainer declined to run #${number}`;
    case 'skipped':
      return `#${number} was skipped: nothing in it ran`;
    default:
      return `#${number} was ${runWord(status)} before it finished`;
  }
}

export interface CauseGroup {
  /** none: not found (yet) */
  cause: Cause | undefined;
  steps: Step[];
}

/** The failed steps by their cause, those with the same one together, the causes found first. */
export function causeGroups(failed: readonly Step[]): CauseGroup[] {
  const groups = new Map<string, CauseGroup>();
  for (const s of failed) {
    const k = s.cause?.title ?? `${s.workflow} › ${s.name}`;
    const g = groups.get(k);
    if (g) g.steps.push(s);
    else groups.set(k, { cause: s.cause, steps: [s] });
  }
  return [...groups.values()].sort((a, b) => Number(!!b.cause) - Number(!!a.cause));
}
