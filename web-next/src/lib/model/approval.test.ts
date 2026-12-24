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

import { QueryClient } from '@tanstack/react-query';
import { describe, expect, it } from 'vitest';
import { HttpError, keepAnswer, keys } from '../api/client';
import type { PipelineSummary } from '../api/types';
import { actionError } from './actions';
import { approvalSetting, mayDecide } from './approval';

describe('a pipeline that waits for an approval', () => {
  it('names the setting in the words of the settings', () => {
    expect(['forks', 'pull_requests', 'all_events'].map(approvalSetting)).toEqual([
      'Wait for approval: Forks',
      'Wait for approval: Pull requests',
      'Wait for approval: Everything',
    ]);
    expect(approvalSetting('tags')).toBe('Wait for approval: tags');
  });

  it('tells who may decide', () => {
    const p = (push: boolean, state: string) =>
      ({ repo: 'o/r', rights: { pull: true, push, admin: false, state } }) as Pick<PipelineSummary, 'rights' | 'repo'>;
    expect(mayDecide(p(true, 'fresh'), 'GitHub')).toEqual({ may: true });
    expect(mayDecide(p(false, 'fresh'), 'GitHub').why).toBe(
      'You may not push to o/r: somebody who may approves or declines it.',
    );
    expect(mayDecide(p(false, 'stale'), 'GitHub').why).toBe('Asking GitHub whether you may push to o/r…');
  });

  it('asks one whose login ended to sign in', () => {
    expect(actionError('approve', 'o/r', new HttpError(401, 'unauthorized', 'x'))).toBe(
      'Sign in to approve pipelines.',
    );
    expect(actionError('decline', 'o/r', new HttpError(401, 'unauthorized', 'x'))).toBe(
      'Sign in to decline pipelines.',
    );
  });

  it('keeps an answer unless later events are in what it has', () => {
    const qc = new QueryClient();
    const s = (event_id: number, status: string) => ({ id: 7, event_id, status }) as PipelineSummary;
    const kept = () => qc.getQueryData<PipelineSummary>(keys.pipeline(7))?.status;
    keepAnswer(qc, s(5, 'pending'));
    expect(kept()).toBe('pending');
    qc.setQueryData(keys.pipeline(7), s(9, 'success'));
    keepAnswer(qc, s(6, 'pending'));
    expect(kept()).toBe('success');
    keepAnswer(qc, s(9, 'running'));
    expect(kept()).toBe('running');
  });
});
