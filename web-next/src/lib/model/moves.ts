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

// The buckets of the pull requests and whose move each is: the rail counts by them on every page.
import type { Bucket, PullView } from '../api/types';
import { isReady } from './ready';

export type MoveTone = 'bad' | 'warn' | 'acc' | 'good' | 'run' | 'idle';

export interface BucketMeta {
  title: string;
  tone: MoveTone;
  /** the hint at the right of the bucket's head */
  hint?: string;
  /** whose move it is: the author's (counted as "yours" on Actions) */
  mine: boolean;
}

export const BUCKET_META: Record<Bucket, BucketMeta> = {
  fix_ci: { title: 'Fix CI', tone: 'bad', mine: true },
  rerun_ci: { title: 'Rerun CI', tone: 'warn', hint: 'no run on the head commit, or it was stopped', mine: true },
  approve: { title: 'Approve it', tone: 'acc', hint: 'waiting for approval to run', mine: false },
  running: { title: 'Running', tone: 'run', hint: 'nothing to do here yet', mine: false },
  green: { title: 'Green', tone: 'good', hint: 'CI passed on the head commit', mine: false },
};

/** The moves that are the author's: fix CI, rerun CI and merge what is ready. */
export function myMoves(items: readonly PullView[]): number {
  return items.filter((p) => BUCKET_META[p.bucket as Bucket]?.mine || isReady(p)).length;
}
