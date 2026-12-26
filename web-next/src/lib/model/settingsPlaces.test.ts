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
import type { Org } from '../api/types';
import { firstPlace, groupsOf, openPlace, readPlace, samePlace, type ListedRepo } from './settingsPlaces';

const org = (id: number, name: string) => ({ id, name }) as Org;
const repo = (full_name: string, org_id?: number): ListedRepo => ({ full_name, org_id });
const told = (...of: Parameters<typeof groupsOf>) =>
  groupsOf(...of).map((g) => `${g.mine ? '' : '~'}${g.name}: ${g.repos.map((r) => r.full_name).join(' ')}`);

describe('openPlace', () => {
  const REPO = '/_settings/r/$owner/$repo/settings/{-$section}';
  it.each([
    [REPO, { owner: 'acme', repo: 'engine' }, {}, { level: 'repo', name: 'acme/engine' }],
    [
      REPO,
      { owner: 'acme', repo: 'engine', section: 'builds' },
      {},
      { level: 'repo', name: 'acme/engine', section: 'builds' },
    ],
    [
      '/_settings/r/$owner/$repo/settings/crons',
      { owner: 'acme', repo: 'engine' },
      {},
      { level: 'repo', name: 'acme/engine', section: 'crons' },
    ],
    [
      '/_settings/o/$org/settings/{-$section}',
      { org: 'acme', section: 'agents' },
      { forge: 2 },
      { level: 'org', name: 'acme', forge: 2, section: 'agents' },
    ],
    ['/_settings/settings_/$level/{-$section}', { level: 'server' }, {}, { level: 'server', name: '' }],
    // no page is there: nothing is open, nothing is kept
    ['/_settings/settings_/$level/{-$section}', { level: 'moon' }, {}, undefined],
    [REPO, { owner: 'acme', repo: 'engine', section: 'moon' }, {}, undefined],
    ['/_settings/settings', {}, {}, undefined],
  ])('%s %o %o', (routeId, params, search, want) => {
    expect(openPlace({ routeId, params, search })).toEqual(want);
  });
});

describe('groupsOf', () => {
  const repos = [repo('acme/b', 1), repo('zoo/x', 9), repo('acme/a', 1)];

  it('an organization stands where its first repository does, one without them comes last', () => {
    expect(told(repos, [org(5, 'empty'), org(1, 'acme')])).toEqual(['acme: acme/b acme/a', '~zoo: zoo/x', 'empty: ']);
  });

  it('while the organizations are not known, nobody is said to be in one', () => {
    expect(told(repos)).toEqual(['~acme: acme/b acme/a', '~zoo: zoo/x']);
  });

  it('an organization known by its id has its own name, however the forge writes it at a repository', () => {
    expect(told([repo('Acme/a', 1), repo('acme/b', 1)], [org(1, 'acme')])).toEqual(['acme: Acme/a acme/b']);
    const open = { level: 'repo', name: 'Acme/old' } as const;
    expect(told([repo('Acme/a', 1)], [org(1, 'acme')], open)).toEqual(['acme: Acme/old Acme/a']);
  });

  it('an organization of the same id does not come twice', () => {
    expect(told([repo('Acme/a', 1)], [org(1, 'acme')])).toHaveLength(1);
  });

  it('the open repository is there though the list has it not, first of its organization', () => {
    const at = (name: string) => ({ level: 'repo', name }) as const;
    expect(told(repos, [org(1, 'acme')], at('acme/old'))[0]).toBe('acme: acme/old acme/b acme/a');
    expect(told(repos, [org(1, 'acme')], at('other/old'))[0]).toBe('~other: other/old');
    expect(told(repos, [org(1, 'acme')], at('acme/a'))[0]).toBe('acme: acme/b acme/a');
  });

  it('the open organization is a place, also of others and of another forge', () => {
    const at = { level: 'org', name: 'zoo' } as const;
    expect(told(repos, [org(1, 'acme')], at)).toEqual(['acme: acme/b acme/a', 'zoo: zoo/x']);
    expect(told(repos, [org(1, 'acme')], { ...at, name: 'far' })[0]).toBe('far: ');
    const both = groupsOf(repos, [org(1, 'acme')], { level: 'org', name: 'acme', forge: 2 });
    expect(both.map((g) => [g.name, g.forge])).toEqual([
      ['acme', 2],
      ['acme', undefined],
      ['zoo', undefined],
    ]);
  });

  it('what it is given stays as it is', () => {
    const mine = [repo('acme/a', 1)];
    groupsOf(mine, [], { level: 'repo', name: 'acme/b' });
    expect(mine).toEqual([repo('acme/a', 1)]);
  });

  it('the owner of a repository may hold slashes', () => {
    expect(told([repo('acme/team/a')])).toEqual(['~acme/team: acme/team/a']);
  });
});

describe('readPlace', () => {
  it.each([
    [{ level: 'repo', name: 'acme/engine', section: 'crons' }],
    [{ level: 'org', name: 'acme', forge: 2, section: 'agents' }],
    [{ level: 'you', name: '', section: 'tokens' }],
  ])('gives back %o', (place) => {
    expect(readPlace(JSON.stringify(place))).toEqual(place);
  });

  it('a section there is not any more leaves the place', () => {
    expect(readPlace('{"level":"you","name":"","section":"moon"}')).toEqual({ level: 'you', name: '' });
  });

  it.each([
    [null],
    [''],
    ['{'],
    ['null'],
    ['"you"'],
    ['{"level":"moon","name":""}'],
    ['{"level":"toString","name":""}'],
    ['{"level":"repo","name":"acme"}'],
    ['{"level":"repo","name":"acme/"}'],
    ['{"level":"org","name":""}'],
    ['{"level":"you","name":"acme"}'],
    ['{"level":"you"}'],
  ])('%s is no place', (kept) => {
    expect(readPlace(kept)).toBeUndefined();
  });
});

it("the first place is the repository of the newest pipeline, or one's own settings", () => {
  expect(firstPlace([repo('acme/a'), repo('acme/b')])).toEqual({ level: 'repo', name: 'acme/a' });
  expect(firstPlace([{ ...repo('acme/a'), active: false }])?.section).toBe('repository');
  expect(firstPlace([])).toEqual({ level: 'you', name: '' });
  expect(firstPlace(undefined)).toEqual({ level: 'you', name: '' });
});

it('two organizations of one name on two forges are two places', () => {
  const at = { level: 'org', name: 'acme' } as const;
  expect(samePlace(at, { ...at, forge: undefined })).toBe(true);
  expect(samePlace(at, { ...at, forge: 2 })).toBe(false);
  expect(samePlace(at, undefined)).toBe(false);
});
