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
import type { PipelineSummary } from '../api/types';
import {
  actionError,
  canCancel,
  cancelNote,
  noRestart,
  restartableWorkflows,
  restartOffer,
  stillFinishing,
} from './actions';
import { approvalSetting, mayDecide } from './approval';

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

  it('offers a second cancel only while a canceled pipeline still runs', () => {
    const p = (status: string, wf: string, stopping?: boolean, canceled = true) => ({
      status,
      canceled: canceled ? { by: 'user' } : undefined,
      workflows: [
        { id: 1, pid: 1, name: 'a', status: 'success', steps: [] },
        { id: 2, pid: 2, name: 'b', status: wf, steps: [], stopping },
      ],
    });
    expect(stillFinishing(p('killed', 'running', true))).toBe(true);
    expect(stillFinishing(p('killed', 'killed'))).toBe(false);
    expect(stillFinishing(p('running', 'running'))).toBe(false);
    // killed by a workflow, not by a cancel: the server refuses
    expect(stillFinishing(p('killed', 'running', true, false))).toBe(false);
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

  it('tells what a cancel does to other pipelines', () => {
    const reused = (name: string, status: string, pipeline_number: number, awaits_rerun?: boolean) => ({
      name,
      status,
      pipeline_number,
      awaits_rerun,
    });
    expect(cancelNote({ reused: [reused('a', 'success', 1), reused('b', 'running', 1, true)] })).toBeUndefined();
    expect(cancelNote({ waited_for_by: [{ id: 57, number: 3, workflows: ['A'] }] })).toBe(
      '#3 waits for A here and will not pass',
    );
    expect(
      cancelNote({
        waited_for_by: [
          { id: 57, number: 3, workflows: ['A'] },
          { id: 58, number: 4, workflows: ['A', 'B', 'C'] },
        ],
      }),
    ).toBe('#3, #4 wait for it and will not pass');
    expect(cancelNote({ reused: [reused('A', 'running', 2)] })).toBe('A runs on in #2');
    expect(
      cancelNote({ reused: [{ ...reused('m', 'pending', 2), variant: 'GO=1.26' }, reused('B', 'running', 1)] }),
    ).toBe('m GO=1.26 and B run on in #2, #1');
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

  it('tells who may approve, and what became of one that does not wait', () => {
    const rights = (push: boolean, state: 'fresh' | 'stale' | 'unknown') =>
      mayDecide({ repo: 'o/r', rights: { pull: true, push, admin: false, state } }, 'GitHub');
    expect(rights(true, 'fresh')).toEqual({ may: true });
    expect(rights(true, 'stale')).toEqual({ may: true });
    expect(rights(false, 'fresh').why).toBe('You may not push to o/r: somebody who may approves or declines it.');
    expect(rights(false, 'stale').why).toBe('Asking GitHub whether you may push to o/r…');
    expect(rights(false, 'unknown').may).toBe(false);
    expect(approvalSetting('forks')).toBe('Wait for approval: Forks');
    expect(approvalSetting('all_events')).toBe('Wait for approval: Everything');

    const why = 'the pipeline does not wait for an approval: anna declined it already';
    expect(actionError('approve', 'o/r', new HttpError(409, 'conflict', why))).toBe(
      'The pipeline does not wait for an approval: anna declined it already.',
    );
    expect(actionError('approve', 'o/r', new HttpError(503, 'unavailable', 'the forge is away'))).toBe(
      'It still waits: the forge is away. Try again in a moment.',
    );
    expect(actionError('decline', 'o/r', new HttpError(403, 'forbidden', 'x'))).toMatch(/you need push access to o\/r/);
  });
});

describe('why it may not be restarted', () => {
  const p = (push: boolean, more = {}) =>
    ({
      number: 7,
      repo: 'a/b',
      rights: { pull: true, push, admin: false, state: 'fresh' },
      ...more,
    }) as PipelineSummary;

  it.each([
    ['who may only read', p(false, { deploy: { to: 'prod' } }), 'To restart it you need push access to a/b.'],
    [
      'a deployment of a fork',
      p(true, { from_fork: true }),
      '#7 is of a fork: a pipeline of a fork cannot be deployed.',
    ],
    [
      'the repository allows none',
      p(true, { deploy: { to: 'prod' } }),
      '#7 is a deployment to prod, and the repo does not allow deployments. Who administers the repo can allow them in its settings.',
    ],
    [
      'without a target',
      p(true, { deploy: { to: '' } }),
      '#7 is a deployment, and the repo does not allow deployments. Who administers the repo can allow them in its settings.',
    ],
  ])('%s', (_, of, want) => expect(noRestart(of)).toBe(want));
});
