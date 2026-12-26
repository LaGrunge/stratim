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
import schema from '../../../fixtures/settings-schema.json';
import type { Org } from '../api/types';
import type { SettingsPlace } from './settingsPlaces';
import {
  atWord,
  calledOf,
  choicesOf,
  findSettings,
  inOrder,
  marked,
  placeOf,
  type Around,
  type Found,
  type Rights,
} from './settingsSearch';

const STR = 'LaGrunge/stratim';
const COL = 'acme/columnstore';
const REPOS = [STR, COL, 'acme/server'];
const find = (typed: string, { admin = true, repos = REPOS } = {}) => findSettings(schema, typed, repos, admin);
const keys = (...of: Parameters<typeof find>) => find(...of).map((f) => f.key);
const one = (typed: string, key: string, admin = true) => find(typed, { admin }).find((f) => f.key === key)!;
const around = (of: Partial<Around> = {}): Around => ({ hidden: [], scope: [STR, COL], repos: REPOS, ...of });
const repo = (name: string): SettingsPlace => ({ level: 'repo', name });
const org = (name: string): SettingsPlace => ({ level: 'org', name });
const YOU: SettingsPlace = { level: 'you', name: '' };
const SERVER: SettingsPlace = { level: 'server', name: '' };

describe('findSettings', () => {
  it('nothing typed, or no word, finds nothing', () => {
    expect(keys('')).toEqual([]);
    expect(keys(' … ')).toEqual([]);
    expect(keys('время')).toEqual([]);
    // a word that fits nothing, in letters of any script
    expect(keys('timeout ыекфе')).toEqual([]);
    expect(keys('timeout é')).toEqual([]);
  });

  it('a section found by a word alone is left out beside its own setting', () => {
    expect(keys('time')).toEqual(['timeout_minutes', 'crons']);
    expect(one('time', 'crons').why).toBe('timers');
    expect(one('time', 'timeout_minutes').why).toBeUndefined();
    // of two such words the first that was typed
    const s = { sections: [{ key: 'builds', title: 'Builds', words: ['moon', 'sun'], levels: [{ level: 'repo' }] }] };
    expect(findSettings(s, 'su mo', REPOS, true)).toMatchObject([{ key: 'builds', why: 'sun' }]);
  });

  it('a section whose whole name is typed comes first', () => {
    expect(keys('builds')[0]).toBe('builds');
    expect(keys('Pull requests').slice(0, 2)).toEqual(['pull-requests', 'accept.pull_requests']);
    expect(keys('access')[0]).toBe('access');
  });

  it('the name of a section counts only with a word of the setting', () => {
    expect(keys('builds timeout')).toEqual(['timeout_minutes']);
    expect(keys('access')).not.toContain('trusted.network');
  });

  it('a title that begins with it, one that has it, a word alone; those alike as on the pages', () => {
    const found = find('con');
    const at = (key: string) => found.findIndex((f) => f.key === key);
    expect(at('config_file')).toBe(0);
    expect(at('extensions.config.url')).toBeLessThan(at('extensions.config.only'));
    expect(at('extensions.config.only')).toBeLessThan(at('registries'));
    const levels = [{ level: 'repo' }];
    const set = (key: string, title: string) => ({ key, title, section: 'builds', levels });
    const two = {
      sections: [{ key: 'builds', levels }],
      settings: [set('a', 'Cancel old runs'), set('b', 'Old runs')],
    };
    expect(findSettings(two, 'old', REPOS, true).map((f) => f.key)).toEqual(['b', 'a']);
    // Access is before Extensions on the page, and after it in the registry
    expect(at('trusted.network')).toBeLessThan(at('extensions.config.url'));
    expect(keys('tokens').slice(0, 3)).toEqual(['tokens', 'secrets', 'agents']);
  });

  it('what only the server has is for its admins', () => {
    for (const typed of ['queue', 'organizations', 'forges', 'version']) {
      expect(keys(typed)).not.toEqual([]);
      expect(keys(typed, { admin: false })).toEqual([]);
    }
    expect(one('secrets', 'secrets').levels).toEqual(['repo', 'org', 'you', 'server']);
    expect(one('secrets', 'secrets', false).levels).toEqual(['repo', 'org', 'you']);
  });

  it('the rest names a repository, where the words alone find nothing', () => {
    expect(find('timeout strat')).toMatchObject([{ key: 'timeout_minutes', repo: ['strat'] }]);
    expect(find('strat timeout')).toMatchObject([{ key: 'timeout_minutes', repo: ['strat'] }]);
    // stuck is a word of it
    expect(find('timeout st')).toMatchObject([{ key: 'timeout_minutes', repo: [] }]);
    expect(keys('timeout nowhere')).toEqual([]);
    expect(keys('strat')).toEqual([]);
    // no repository has these
    expect(keys('queue strat')).toEqual([]);
  });

  it('a schema with less than this page knows, or more', () => {
    expect(findSettings({}, 'timeout', REPOS, true)).toEqual([]);
    const sections = [{ key: 'moon', title: 'Moon', levels: [{ level: 'repo' }] }, { key: 'builds' }];
    expect(findSettings({ sections }, 'moon', REPOS, true)).toEqual([]);
    expect(findSettings({ sections }, 'builds', REPOS, true)).toEqual([]);
  });
});

describe('placeOf', () => {
  const timeout = one('timeout', 'timeout_minutes');
  const secrets = one('secrets', 'secrets');
  const agents = one('agents', 'agents');

  it('the open place, if it has the setting', () => {
    expect(placeOf(timeout, around({ here: repo(COL) }))).toEqual(repo(COL));
    expect(placeOf(timeout, around({ here: org('acme') }))).toEqual(org('acme'));
    expect(placeOf(secrets, around({ here: YOU }))).toEqual(YOU);
    expect(placeOf(timeout, around({ here: YOU }))).toBe('ask');
    expect(placeOf(one('yaml', 'config_file'), around({ here: org('acme') }))).toBe('ask');
  });

  it('one repository in scope, or one in all: straight there', () => {
    expect(placeOf(timeout, around())).toBe('ask');
    expect(placeOf(timeout, around({ scope: [COL] }))).toEqual(repo(COL));
    expect(placeOf(timeout, around({ scope: [], repos: [COL] }))).toEqual(repo(COL));
    expect(placeOf(timeout, around({ scope: [], repos: [] }))).toBe('ask');
    expect(placeOf(one('yaml', 'config_file'), around({ scope: [], repos: [] }))).toBeUndefined();
  });

  it('a repository that is named goes before all that', () => {
    const at = { here: repo(COL), scope: [COL] };
    expect(placeOf(one('timeout strat', 'timeout_minutes'), around(at))).toEqual(repo(STR));
    expect(placeOf(one('timeout acme', 'timeout_minutes'), around(at))).toBe('ask');
    // by its full name, though that is a part of others too
    const repos = ['acme/old-server', 'acme/server-docs', 'acme/server', COL];
    const typed = (text: string) => placeOf(find(text, { repos })[0]!, around({ ...at, repos }));
    expect(typed('timeout acme/server')).toEqual(repo('acme/server'));
    expect(typed('timeout server')).toBe('ask');
  });

  it('what no repository has opens at once', () => {
    expect(placeOf(agents, around())).toEqual(SERVER);
    expect(placeOf(one('agents', 'agents', false), around())).toEqual(YOU);
    expect(placeOf(agents, around({ here: org('acme') }))).toEqual(org('acme'));
    expect(placeOf(agents, around({ here: repo(COL) }))).toEqual(SERVER);
    expect(placeOf(one('tokens', 'tokens'), around({ here: repo(COL) }))).toEqual(YOU);
  });

  it('a section the open place does not show leads elsewhere', () => {
    const access = one('visibility', 'visibility');
    const at = around({ here: repo(COL), hidden: ['access'] });
    expect(placeOf(access, at)).toBe('ask');
    expect(placeOf(access, { ...at, scope: [COL] })).toBe('ask');
    expect(placeOf(access, { ...at, scope: [COL], repos: [COL] })).toBeUndefined();
    expect(placeOf(timeout, at)).toEqual(repo(COL));
  });

  describe('by the rights of the reader', () => {
    const access = one('approvals', 'approval.required_for');
    const orgs = [{ id: 1, name: 'LaGrunge' }] as Org[];
    const may = (of: Record<string, Rights>) => ({ rights: ({ name }: SettingsPlace) => of[name] });
    const none = { push: false, admin: false, state: 'fresh' };
    const push = { ...none, push: true };
    const admin = { ...push, admin: true };
    const is = (f: Found, of: Record<string, Rights>, more: Partial<Around> = {}) =>
      placeOf(f, around({ repos: [STR, COL], orgs, ...may({ LaGrunge: none, ...of }), ...more }));

    it('a place whose section is not for them is left out', () => {
      expect(is(access, { [STR]: push, [COL]: admin })).toEqual(repo(COL));
      expect(is(access, { [STR]: push, [COL]: push })).toBeUndefined();
      expect(is(access, { [STR]: push, [COL]: push, LaGrunge: admin })).toBe('ask');
      expect(is(access, { [COL]: push, [STR]: admin }, { here: repo(COL) })).toEqual(repo(STR));
      expect(is(one('privileged strat', 'trusted.security'), { [STR]: push })).toBeUndefined();
      expect(is(one('secrets', 'secrets', false), { [STR]: none, [COL]: push })).toEqual(repo(COL));
      expect(is(one('secrets', 'secrets', false), { [STR]: none, [COL]: none })).toEqual(YOU);
    });

    it('one whose rights are not known, or are old, stays', () => {
      expect(is(access, { [STR]: { ...none, state: 'stale' }, [COL]: { ...none, state: 'unknown' } })).toBe('ask');
      expect(is(access, {})).toBe('ask');
    });

    it('what a reader is shown stays, the crons too', () => {
      expect(is(timeout, { [STR]: none, [COL]: none })).toBe('ask');
      expect(is(one('schedule', 'crons'), { [STR]: none, [COL]: none })).toBe('ask');
    });

    it('nor is it one to pick', () => {
      const { choices } = choicesOf(access, '', around({ orgs, ...may({ LaGrunge: none, [COL]: push }) }), {});
      expect(choices.map((c) => c.to.name)).toEqual([STR, 'acme/server']);
      const typed = choicesOf(access, COL, around(may({ [COL]: push })), { whole: false });
      expect(typed.choices).toEqual([]);
    });
  });
});

describe('choicesOf', () => {
  const orgs = [
    { id: 1, name: 'LaGrunge' },
    { id: 2, name: 'acme' },
  ] as Org[];
  const mine = [
    { full_name: STR, org_id: 1 },
    { full_name: COL, org_id: 2 },
    { full_name: 'acme/server', org_id: 2 },
    { full_name: 'acme/server-docs', org_id: 2 },
    { full_name: 'acme/old-server', org_id: 2 },
    { full_name: 'zoo/x', org_id: 9 },
  ];
  const repos = mine.map((r) => r.full_name);
  const of = (f: Found, text = '', more: Partial<Around> = {}, whole = true) => {
    const { choices, ...rest } = choicesOf(f, text, around({ repos, orgs, ...more }), { mine, whole });
    const say = choices.map(({ to, under }) => (under ? under + ' > ' : '') + (to.name || to.level));
    return { say, ...rest };
  };
  const timeout = one('timeout', 'timeout_minutes');
  const secrets = one('secrets', 'secrets');

  it('those in scope, then the organizations with the others', () => {
    expect(of(timeout)).toEqual({
      say: [
        STR,
        COL,
        'LaGrunge',
        'acme',
        'acme > acme/server',
        'acme > acme/server-docs',
        'acme > acme/old-server',
        'zoo > zoo/x',
      ],
      first: 0,
      more: 0,
    });
  });

  it('an organization is one to pick only where the setting has that level', () => {
    expect(of(one('yaml', 'config_file')).say).toEqual([
      STR,
      COL,
      ...repos.slice(2, 5).map((r) => 'acme > ' + r),
      'zoo > zoo/x',
    ]);
  });

  it('one’s own and the server come before, and the cursor begins after them', () => {
    expect(of(secrets)).toMatchObject({ first: 2 });
    expect(of(secrets).say.slice(0, 3)).toEqual(['you', 'server', STR]);
    expect(of(one('secrets', 'secrets', false)).say.slice(0, 2)).toEqual(['you', STR]);
    // there is none yet
    expect(of(timeout, '', { repos: [], scope: [] }).first).toBe(-1);
  });

  it('typed: the exact name, those that begin with it, those that have it', () => {
    expect(of(timeout, 'server')).toEqual({
      say: ['acme/server', 'acme/server-docs', 'acme/old-server'],
      first: 0,
      more: 0,
    });
    expect(of(secrets, 'server').say[0]).toBe('server');
    // the words of a full name, in the order of the list otherwise
    const repos = ['acme/old-server', 'acme/server-docs', 'acme/server'];
    expect(of(timeout, 'acme server', { repos }).say[0]).toBe('acme/server');
    expect(of(timeout, 'acme/server', { repos }).say[0]).toBe('acme/server');
    expect(of(timeout, 'lagr').say).toEqual([STR, 'LaGrunge']);
    expect(of(timeout, 'lagrunge').say).toEqual(['LaGrunge', STR]);
    expect(of(timeout, 'acme old').say).toEqual(['acme/old-server']);
    expect(of(timeout, 'nothing').say).toEqual([]);
  });

  it('a full name that is not in a list cut short may be typed', () => {
    expect(of(timeout, 'far/away', {}, false).say).toEqual(['far/away']);
    expect(of(timeout, 'far/away').say).toEqual([]);
    expect(of(timeout, COL.toUpperCase(), {}, false).say).toEqual([COL]);
  });

  it('of very many the first ones, and how many are left', () => {
    const many = Array.from({ length: 60 }, (_, i) => `acme/r${i}`);
    expect(of(timeout, '', { repos: many, scope: [] }).more).toBe(10);
    expect(of(timeout, 'r', { repos: many, scope: [] })).toMatchObject({ more: 10 });
    expect(of(timeout, 'r', { repos: many, scope: [] }).say).toHaveLength(50);
    // five of those in scope come first, the others under their organization
    const scope = many.slice(10, 17);
    const { say } = of(timeout, '', { repos: [...new Set([...scope, ...many])], scope });
    expect(say.slice(0, 7)).toEqual([...scope.slice(0, 5), 'acme', 'acme > acme/r15']);
    // the exact one is among the first, however late it is in the list
    expect(of(timeout, 'r59', { repos: many, scope: [] }).say).toEqual(['acme/r59']);
    expect(of(timeout, 'r5', { repos: many, scope: [] }).say[0]).toBe('acme/r5');
  });

  it('the open place is none of them when it does not show the section', () => {
    const access = one('approvals', 'approval.required_for');
    const at = (here: SettingsPlace) => of(access, '', { here, hidden: ['access'] }).say;
    expect(at(repo(COL))).not.toContain(COL);
    expect(at(org('acme'))).not.toContain('acme');
    expect(at(org('acme'))).toContain(COL);
  });
});

it('a repository is told by its name, one of two of that name by its owner too', () => {
  const at = around({ repos: [STR, 'acme/server', 'zoo/server'] });
  expect([STR, 'acme/server', 'zoo/server'].map((r) => calledOf(r, at))).toEqual([
    'stratim',
    'acme/server',
    'zoo/server',
  ]);
});

it('the groups: one with a match at the beginning of a word is above one without', () => {
  const group = (title: string, texts: string[], typed: string) => ({
    title,
    items: texts,
    atWord: texts.some((t) => atWord(t, typed)),
  });
  const order = (typed: string, ...of: [string, string[]][]) =>
    inOrder(of.map(([title, texts]) => group(title, texts, typed))).map((g) => g.title);
  expect(order('time', ['Repositories', ['acme/runtime-images']], ['Settings', ['Timeout']])).toEqual([
    'Settings',
    'Repositories',
  ]);
  expect(order('time', ['Repositories', ['acme/time-images']], ['Settings', ['Timeout']])).toEqual([
    'Repositories',
    'Settings',
  ]);
  expect(order('st', ['Screens', []], ['Repositories', ['a/st']])).toEqual(['Repositories']);
});

it('atWord: also a text of several words', () => {
  expect(atWord('LaGrunge/stratim', 'grunge')).toBe(false);
  expect(atWord('LaGrunge/stratim', 'lagrunge/str')).toBe(true);
  expect(atWord('a.b(c', 'b(')).toBe(true);
});

it('marked: every other piece is what was typed', () => {
  expect(marked('Run pull requests', 'pull')).toEqual(['Run ', 'pull', ' requests']);
  expect(marked('runtime', 'time')).toEqual(['runtime']);
  expect(marked('runtime', 'time', true)).toEqual(['run', 'time', '']);
  expect(marked('Timeout', '')).toEqual(['Timeout']);
  expect(marked('acme/a.b', 'a.b')).toEqual(['', 'a', 'cme/', 'a', '.', 'b', '']);
});
