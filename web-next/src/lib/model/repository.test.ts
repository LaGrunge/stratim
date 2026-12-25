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
import type { ForgeRepo } from '../api/changeRepo';
import { repositoryMark } from './repositoryMark';
import {
  BADGE,
  badgePath,
  badgeText,
  canConnect,
  findRepos,
  forgeSays,
  forgeTitle,
  lossOf,
  unfinishedText,
  repoNameIn,
  turnState,
} from './repository';

describe('how it stands with its forge', () => {
  const now = Date.parse('2026-12-25T12:00:00Z');
  const told = (state: string, more = {}) => forgeTitle({ state, ...more }, 'GitHub', now);
  it('is told in a few words', () => {
    expect(told('ok', { last_event_at: '2026-12-25T11:55:00Z' })).toBe('GitHub connected, last event 5m ago');
    expect(told('ok')).toBe('GitHub connected, no event in a week');
    expect(told('restored', { restored_at: '2026-12-25T10:00:00Z' })).toBe('Restored by the server 2h ago');
    expect(told('restored')).toBe('Restored by the server');
    expect(told('not_found')).toBe('Not connected to GitHub');
    expect(told('no_access')).toBe('GitHub does not let the server in');
    expect(told('unsettled')).toBe('Somebody has to decide');
    expect(told('unchecked')).toBe('Not known whether GitHub is connected');
  });
  it('is connected by hand only where the server did not manage, or does not look', () => {
    const by = (state: string) => canConnect({ state });
    expect(['ok', 'restored', 'not_found', 'no_access', 'unsettled', 'unchecked'].filter(by)).toEqual([
      'not_found',
      'no_access',
      'unsettled',
      'unchecked',
    ]);
    expect(canConnect(undefined)).toBe(false);
    expect(forgeSays({ state: 'unchecked' }, 'GitHub')).toBe('');
    expect(forgeSays({ state: 'no_access' }, 'GitHub')).toContain('may start no pipelines');
  });
  it('marks the section when somebody is needed', () => {
    expect(repositoryMark({ active: true, forge: { state: 'no_access' } })).toEqual({ text: 'needs you', bad: true });
    expect(repositoryMark({ active: false })).toEqual({ text: 'turned off', plain: true });
    expect(repositoryMark({ active: true, forge: { state: 'restored' } })).toBeUndefined();
    expect(repositoryMark(undefined)).toBeUndefined();
  });
});

describe('the badge', () => {
  it('has in its address only what is not so by itself', () => {
    expect(badgePath(2, BADGE)).toBe('api/badges/2/status.svg');
    expect(badgePath(2, { ...BADGE, events: [] })).toBe('api/badges/2/status.svg');
    expect(badgePath(2, { ...BADGE, step: 'test' })).toBe('api/badges/2/status.svg');
    expect(badgePath(2, { branch: ' a/b (c) ', events: ['push', 'cron'], workflow: 'mtr & co', step: 'test' })).toBe(
      'api/badges/2/status.svg?branch=a%2Fb%20%28c%29&events=push%2Ccron&workflow=mtr%20%26%20co&step=test',
    );
  });
  it('leads to the pipelines of the repository, or of its branch', () => {
    const root = 'https://ci.example.com/';
    expect(badgeText('url', root, 'o/n', 2, BADGE)).toBe(root + 'api/badges/2/status.svg');
    expect(badgeText('markdown', root, 'o/n', 2, BADGE)).toBe(
      `[![Pipelines](${root}api/badges/2/status.svg)](${root}r/o/n)`,
    );
    const of = { ...BADGE, branch: 'dev', workflow: 'w' };
    expect(badgeText('html', root, 'o/n', 2, of)).toBe(
      `<a href="${root}pipelines?repo=o%2Fn&amp;branch=dev"><img src="${root}api/badges/2/status.svg?branch=dev&amp;workflow=w" alt="Pipelines"></a>`,
    );
  });
});

it('tells what a deletion takes with it', () => {
  expect(lossOf({ pipelines: 1482, secrets: 34, registries: 3, crons: 8 }, 4)).toEqual([
    '1,482 pipelines with their logs and files',
    '34 secrets, 3 registries and 8 crons made here',
    '4 settings set here',
  ]);
  expect(lossOf({ pipelines: 1, crons: 1 }, 0)).toEqual(['1 pipeline with its logs and files', '1 cron made here']);
  expect(lossOf({}, 0)).toEqual(['no pipelines yet']);
});

it('takes a name or the address of a page', () => {
  for (const of of ['o/n', ' o/n ', 'https://github.com/o/n', 'https://github.com/o/n.git', 'https://github.com/o/n/'])
    expect(repoNameIn(of), of).toBe('o/n');
  expect(repoNameIn('group/sub/n')).toBe('group/sub/n');
  for (const of of ['', 'n', 'o/', 'o n/x', 'https://github.com/']) expect(repoNameIn(of), of).toBeUndefined();
});

it('tells what can be done with each of the forge', () => {
  const r = (more: Partial<ForgeRepo>) => ({ forge_remote_id: '1', full_name: 'o/n', ...more });
  expect(turnState(r({}))).toBe('new');
  expect(turnState(r({ id: 0, active: false }))).toBe('new');
  expect(turnState(r({ id: 3, active: false }))).toBe('off');
  expect(turnState(r({ id: 3, active: true }))).toBe('on');
  expect(turnState(r({ id: 3, active: true, has_no_forge_repo: true }))).toBe('gone');
  expect(turnState(r({ id: 3, has_forge_name_conflict: true }))).toBe('conflict');
  const all = ['b/two', 'a/one', 'a/two'].map((full_name) => r({ full_name }));
  expect(findRepos(all, 'TWO a').map((x) => x.full_name)).toEqual(['a/two']);
  expect(findRepos(all, '').map((x) => x.full_name)).toEqual(['a/one', 'a/two', 'b/two']);
});

it('tells what of its pipelines is not over', () => {
  const [runs, stops] = [{ id: 1 }, { id: 2, canceled: true }];
  expect(unfinishedText([runs], 'deleted')).toBe('1 pipeline has not finished: it can be deleted once that is over.');
  expect(unfinishedText([runs, stops], 'turned off')).toMatch(
    /^2 pipelines have not finished: it can be turned off once/,
  );
  expect(unfinishedText([stops], 'deleted')).toMatch(/^1 canceled pipeline is still to stop on its agent/);
  expect(unfinishedText([stops, stops], 'deleted')).toMatch(/^2 canceled pipelines are still to stop on the agents/);
});
