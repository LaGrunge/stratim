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

import { describe, expect, it } from 'vitest';
import type { PullView } from '../api/types';
import { myMoves } from './moves';
import { nextMove } from './pulls';
import { isReady, READY, readyWhy } from './ready';

const pull = (group: string | undefined, extra: Partial<PullView> = {}): PullView => ({
  repo: 'o/r',
  repo_id: 1,
  number: 1,
  title: 't',
  draft: false,
  head_sha: 'a',
  attempt: 1,
  bucket: 'green',
  head: null,
  workflows: [],
  group: group as PullView['group'],
  mover_role: 'author',
  mergeable: 'yes',
  ...extra,
});

describe('ready to merge', () => {
  it('is the author’s move, approved or not', () => {
    for (const unreviewed of [true, undefined]) {
      const p = pull('approved_merge', { unreviewed });
      expect(isReady(p)).toBe(true);
      expect(nextMove(p)).toEqual({ t: 'text', label: READY });
      expect(myMoves([p])).toBe(1);
    }
    expect(readyWhy(pull('approved_merge', { unreviewed: true }))).toBe('No review is required here');
    expect(readyWhy(pull('approved_merge'))).toBe('Approved');
  });

  it('is one no pipeline runs for, too: the server waited for one', () => {
    expect(nextMove(pull('approved_merge', { bucket: 'rerun_ci', unreviewed: true })).label).toBe(READY);
  });

  it('is none that the forge blocks, that is behind, waits for a reviewer or was never judged', () => {
    for (const group of ['approved_blocked', 'approved_behind', 'no_reviewer', 'awaiting_review', undefined]) {
      const p = pull(group, { unreviewed: group?.startsWith('approved') || undefined });
      expect(isReady(p), group).toBe(false);
      expect(nextMove(p).label).toBe('green');
      expect(myMoves([p])).toBe(0);
    }
  });

  it('is none whose head no run is of, while another ran: CI is to run', () => {
    const p = pull('approved_merge', { bucket: 'rerun_ci', also: ['ci_outdated'], source_branch: 'fix' });
    expect(isReady(p)).toBe(false);
    expect(nextMove(p)).toEqual({ t: 'run', label: 'Run CI' });
    // with no branch told it would be one of the default branch
    expect(nextMove({ ...p, source_branch: undefined })).toEqual({ t: 'text', label: 'Waits for a push' });
    // the branch of a fork is not one of the repository: nothing here can start it
    expect(nextMove({ ...p, from_fork: true })).toEqual({ t: 'text', label: 'Waits for a push' });
    expect(myMoves([p])).toBe(1);
    // one that never had any may be
    expect(isReady(pull('approved_merge', { bucket: 'rerun_ci', also: ['no_ci'] }))).toBe(true);
  });

  it('is none while the forge does not tell that it merges', () => {
    for (const mergeable of ['unknown', 'no', undefined])
      expect(isReady(pull('approved_merge', { mergeable })), mergeable).toBe(false);
  });
});
