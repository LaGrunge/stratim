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
import { HttpError } from '../api/client';
import { actionError, canCancel, restartableWorkflows, restartOffer } from './actions';

describe('header actions', () => {
  it('offers cancel while a pipeline has not ended, restart once it has', () => {
    for (const s of ['pending', 'running', 'blocked']) {
      expect(canCancel(s)).toBe(true);
      expect(restartOffer(s, 0)).toBeUndefined();
    }
    expect(canCancel('failure')).toBe(false);
    // the server cancels only running, pending and blocked pipelines
    expect(canCancel('created')).toBe(false);
    expect(restartOffer('created', 0)).toBeUndefined();
    expect(restartOffer('failure', 3)).toBe('failed');
    expect(restartOffer('killed', 0)).toBe('failed');
    // it did not run: no workflow to restart the failed ones of
    expect(restartOffer('error', 0, 0)).toBe('all');
    expect(restartOffer('failure', 0, 0)).toBe('all');
    expect(restartOffer('success', 0)).toBe('all');
    expect(restartOffer('canceled', 0)).toBe('all');
  });

  it('offers the restart of the failed workflows while the others run', () => {
    const wf = (status: string, superseded_by?: number) => ({
      id: 1,
      pid: 1,
      name: 'w',
      status,
      steps: [],
      superseded_by,
    });
    const count = (trigger: string, ...workflows: ReturnType<typeof wf>[]) =>
      restartableWorkflows({ trigger, workflows });
    expect(count('push', wf('failure'), wf('running'))).toBe(1);
    expect(count('push', wf('running'), wf('success'))).toBe(0);
    // restarted already, and a deployment, which the server refuses
    expect(count('push', wf('failure', 13), wf('running'))).toBe(0);
    expect(count('deployment', wf('failure'), wf('running'))).toBe(0);
    // one failed since the restart: it joins it
    expect(count('push', wf('failure', 13), wf('failure'), wf('running'))).toBe(1);
    const reused = (status: string, awaits_rerun?: boolean, superseded_by?: number) => ({
      name: 's',
      pipeline_number: 12,
      status,
      awaits_rerun,
      superseded_by,
    });
    const taken = (...r: ReturnType<typeof reused>[]) =>
      restartableWorkflows({ trigger: 'push', workflows: [wf('running')], reused: r });
    expect(taken(reused('failure'))).toBe(1);
    expect(taken(reused('killed'))).toBe(1);
    expect(taken(reused('running'), reused('failure', true))).toBe(0);
    expect(taken(reused('failure', undefined, 14))).toBe(0);
    expect(restartOffer('running', 1, 2, 1)).toBe('failed');
    expect(restartOffer('running', 1, 2, 0)).toBeUndefined();
    expect(restartOffer('pending', 0, 2, 1)).toBe('failed');
    expect(restartOffer('pending', 0, 2, 0)).toBeUndefined();
  });

  it('says why an action failed, in a line', () => {
    expect(actionError('restart', 'o/r', new HttpError(403, 'forbidden', 'x'))).toBe(
      'To restart it you need push access to o/r.',
    );
    expect(actionError('cancel', 'o/r', new HttpError(409, 'conflict', 'x'))).toBe(
      'It has already finished: nothing to cancel.',
    );
    expect(actionError('restart', 'o/r', new HttpError(409, 'conflict', 'no workflows'))).toBe(
      'It cannot be restarted: no workflows.',
    );
    expect(actionError('cancel', 'o/r', new HttpError(404, 'http_404', 'Not Found'))).toMatch(/cannot cancel/);
    expect(actionError('cancel', 'o/r', new TypeError('Failed to fetch'))).toMatch(/Could not reach the server/);
  });
});
