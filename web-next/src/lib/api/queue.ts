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
// The queue of the server is paused and goes on, and a pipeline is put first in
// it. After each it is read again: that tells what became of one without an answer.
import type { QueryClient } from '@tanstack/react-query';
import { apiPath } from '../base';
import { isLost, whyOf } from './changeHeld';
import { putFirst } from './menu';
import { queueQ } from './queueRead';
import type { QueueView } from './types';
import { sendV1 } from './v1';

/** How it went; none: nothing of the pipeline waits any more. known: it did not come through. */
export type QueueWent = { is: 'done' } | { is: 'none' } | { is: 'failed'; known: boolean; why: string };

const failedBy = (e: unknown): QueueWent => ({
  is: 'failed',
  known: !isLost(e),
  why: whyOf(e, { level: 'server' }),
});

/** As it is now, not as a read before the change tells; undefined when it cannot be read. */
async function readAnew(qc: QueryClient): Promise<QueueView | undefined> {
  const query = queueQ();
  await qc.cancelQueries({ queryKey: query.queryKey });
  return qc.fetchQuery({ ...query, staleTime: 0 }).catch(() => undefined);
}

export async function setPaused(qc: QueryClient, to: boolean): Promise<QueueWent> {
  try {
    await sendV1(qc, 'POST', apiPath(`api/queue/${to ? 'pause' : 'resume'}`));
  } catch (e) {
    const now = await readAnew(qc);
    if (!isLost(e) || !now) return failedBy(e);
    // it may come to the server yet
    return now.paused === to ? { is: 'done' } : failedBy(e);
  }
  // it is so, whether it can be read or not
  if (!(await readAnew(qc))) qc.setQueryData(queueQ().queryKey, (was) => was && { ...was, paused: to });
  return { is: 'done' };
}

export async function first(qc: QueryClient, pipeline: number): Promise<QueueWent> {
  try {
    const moved = await putFirst(qc, pipeline);
    await readAnew(qc);
    return { is: moved ? 'done' : 'none' };
  } catch (e) {
    const now = await readAnew(qc);
    const top = now && [...now.waits, ...now.after_others].find((w) => w.first);
    return isLost(e) && top?.pipeline_id === pipeline ? { is: 'done' } : failedBy(e);
  }
}
