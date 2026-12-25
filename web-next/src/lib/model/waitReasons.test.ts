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
import type { PipelineSummary, Waiting, Workflow } from '../api/types';
import { workflow } from '../testing';
import { noAgent } from './noAgent';
import { mayStart } from './pipeline';
import { waitForOthers, waitGroups, waitsSince } from './waitReasons';

const waits = (id: number, reason: string, more: Partial<Waiting> = {}, status = 'pending') => ({
  ...workflow(id, [], status),
  name: 'w' + id,
  waiting: { reason, title: reason, message: 'so', ...more },
});

const NOW = Date.parse('2026-12-24T10:05:00Z');

describe('waitGroups', () => {
  it('those with one reason are together, those no agent will take first', () => {
    const groups = waitGroups(
      {
        workflows: [
          waits(1, 'all_busy', { message: '3 before it', since: '2026-12-24T10:02:00Z' }),
          waits(2, 'workflow'),
          waits(3, 'agents_offline', { since: '2026-12-24T10:01:00Z' }),
          waits(4, 'all_busy', { message: '4 before it' }),
          { ...waits(5, 'agents_offline'), variant: 'GO=1.26' },
          waits(6, 'agents_offline', { message: 'another box' }),
          waits(7, 'agents_offline', {}, 'running'),
          workflow(8, [], 'pending'),
        ],
      },
      NOW,
    );
    expect(groups.map((g) => [g.none, g.names])).toEqual([
      [true, ['w3', 'w5 GO=1.26']],
      [true, ['w6']],
      [false, ['w1', 'w4']],
    ]);
    expect(groups[2]!.why.message).toBe('3 before it');
  });
});

describe('waitsSince', () => {
  it('is that of the pipeline until it ran, then that of the first workflow', () => {
    const p = { created_at: '2026-12-24T09:00:00Z', workflows: [] as Workflow[] } as unknown as PipelineSummary;
    p.workflows = [
      // queued before the pause, or before its reason was another one
      waits(1, 'all_busy', { since: '2026-12-24T10:02:00Z', queued_at: '2026-12-24T09:50:00Z' }),
      waits(2, 'agents_offline', { since: '2026-12-24T10:01:00Z' }),
    ];
    const groups = waitGroups(p, NOW);
    expect(waitsSince(p, groups)).toBe('2026-12-24T09:00:00Z');
    expect(waitsSince({ ...p, started_at: '2026-12-24T09:01:00Z' }, groups)).toBe('2026-12-24T09:50:00Z');
    const approval = { ...p.approval!, at: '2026-12-24T09:30:00Z' };
    expect(waitsSince({ ...p, approval }, groups), 'approved').toBe('2026-12-24T09:30:00Z');
  });
});

it('mayStart: one of its workflows waits for no other', () => {
  const p = (status: string, ...ws: [string, string, string?][]) =>
    mayStart({
      status,
      workflows: ws.map(([name, is, after], i) => ({
        ...workflow(i, [], is),
        name,
        ...(after && { waiting: { reason: 'workflow', title: '', message: '', workflows: [after] } }),
      })),
    });
  expect(p('pending', ['a', 'pending']), 'why is not told').toBe(true);
  expect(p('blocked', ['a', 'pending'])).toBe(false);
  expect(p('running', ['a', 'running'], ['b', 'pending', 'a'])).toBe(false);
  expect(p('running', ['a', 'success'], ['b', 'pending', 'a']), 'told before a ended').toBe(true);
  expect(p('success', ['a', 'success'])).toBe(false);
});

describe('noAgent', () => {
  it('one that may be coming is no alarm for three minutes', () => {
    const at = (reason: string, since: string) => noAgent(waits(1, reason, { since }), NOW);
    for (const reason of ['no_matching_agent', 'agents_offline']) {
      expect(at(reason, '2026-12-24T10:02:01Z'), reason).toBe(false);
      expect(at(reason, '2026-12-24T10:02:00Z'), reason).toBe(true);
    }
    expect(at('no_capable_agent', '2026-12-24T10:05:00Z')).toBe(true);
    expect(at('agent_starting', '2026-12-24T09:00:00Z')).toBe(false);
  });
});

describe('waitForOthers', () => {
  const after = (id: number, ...workflows: string[]) => waits(id, 'workflow', { workflows });
  it('names one, counts more', () => {
    expect(waitForOthers({ workflows: [waits(1, 'all_busy')] })).toEqual({ n: 0, text: '' });
    expect(waitForOthers({ workflows: [after(1, 'pkg', 'docs')] })).toEqual({
      n: 1,
      text: 'w1 waits for pkg, docs to end.',
    });
    expect(waitForOthers({ workflows: [after(1, 'a', 'b', 'c', 'd')] }).text).toBe('w1 waits for 4 others to end.');
    expect(waitForOthers({ workflows: [after(1, 'a'), after(2, 'a')] }).n).toBe(2);
  });
});
