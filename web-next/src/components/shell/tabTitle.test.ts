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
import type { PipelineSummary } from '../../lib/api/types';
import { stateWord, titleParts, type Shown } from './tabTitle';

const at = (
  routeId: string,
  params: Shown['params'] = {},
  search: Shown['search'] = {},
  p?: Partial<PipelineSummary>,
) => titleParts({ routeId, params, search }, p as PipelineSummary)?.join(' · ');
const repo = { owner: 'acme', repo: 'engine' };

describe('the title of the tab', () => {
  it('of a pipeline begins with its state and its number', () => {
    const is = { ...repo, number: '7' };
    const p = { status: 'failure', number: 7, title: 'MCOL-1 Fix', branch: 'main', commit: 'abcdef0123' };
    expect(at('/r/$owner/$repo/p/$number', is, {}, p)).toBe('Failed #7 · MCOL-1 Fix · engine');
    expect(at('/r/$owner/$repo/p/$number', is, {}, { ...p, title: '' })).toBe('Failed #7 · main · engine');
    expect(at('/r/$owner/$repo/p/$number', is), 'not read').toBe('#7 · engine');
  });

  it.each([
    ['running', undefined, 'Running'],
    ['blocked', undefined, 'Needs approval'],
    ['killed', { by: 'user', user: 'anna' }, 'Canceled'],
    ['killed', undefined, 'Killed'],
    ['canceled', undefined, 'Canceled'],
    ['novel', undefined, 'novel'],
  ])('%s, canceled by %o: %s', (status, canceled, word) => {
    expect(stateWord({ status, canceled })).toBe(word);
  });

  it.each<[string, Shown['params'], Shown['search'], string | undefined]>([
    ['/', {}, {}, 'Actions'],
    ['/', {}, { as: 'anna' }, 'Actions of anna'],
    ['/pipelines', {}, { repo: ['acme/engine'] }, 'Pipelines · engine'],
    ['/pipelines', {}, { repo: ['acme/engine', 'acme/docs'] }, 'Pipelines'],
    ['/r/$owner/$repo/pull/$number', { ...repo, number: '12' }, {}, 'PR #12 · engine'],
    ['/r/$owner/$repo/run', repo, { deploy: 4 }, 'Deploy · engine'],
    ['/r/$owner/$repo/settings/crons_/$cron', { ...repo, cron: '3' }, {}, 'Cron · engine'],
    ['/r/$owner/$repo/settings/crons_/new', repo, {}, 'New cron · engine'],
    ['/_settings/r/$owner/$repo/settings/crons', repo, {}, 'Crons · engine · Settings'],
    [
      '/_settings/r/$owner/$repo/settings/{-$section}',
      { ...repo, section: 'pull-requests' },
      {},
      'Pull requests · engine · Settings',
    ],
    ['/_settings/o/$org/settings/{-$section}', { org: 'acme' }, {}, 'acme · Settings'],
    ['/_settings/settings_/$level/{-$section}', { level: 'server', section: 'queue' }, {}, 'Queue · Server · Settings'],
    ['/_settings/settings', {}, {}, 'Settings'],
    ['/settings_/turn-on', {}, {}, 'Turn on a repository'],
    ['/login', {}, {}, undefined],
  ])('%s %o %o', (routeId, params, search, want) => {
    expect(at(routeId, params, search)).toBe(want);
  });
});
