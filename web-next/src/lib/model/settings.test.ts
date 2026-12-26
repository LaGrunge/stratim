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
import type { HeadView, LevelSettings } from '../api/types';
import {
  brokenCrons,
  cronsNote,
  holds,
  madeAnew,
  ownIn,
  PULLS_KEYS,
  repoCount,
  reviewWord,
  SECTIONS,
  setHere,
  summaryOf,
} from './settings';

const of = (own?: string, inherited = 'required'): LevelSettings => ({
  id: 2,
  name: 'acme/engine',
  can_change: true,
  rights_state: 'fresh',
  settings: {
    review_before_merge: { value: own ?? inherited, from: own ? 'repo' : 'default', own, inherited, can_change: true },
  },
});

// a test of server/model keeps the fixture as the server tells it: one added in one place only fails here
it('has the sections of the server, by the same keys and titles in the same order', () => {
  const levels = new Set(schema.sections.flatMap((s) => s.levels.map((l) => l.level)));
  expect([...levels].sort()).toEqual(Object.keys(SECTIONS).sort());
  for (const [level, here] of Object.entries(SECTIONS)) {
    const there = schema.sections.filter((s) => s.levels.some((l) => l.level === level));
    // the server has one order for all levels, with the agents after the registries; of the user they are second
    if (level === 'you')
      there.splice(
        1,
        0,
        ...there.splice(
          there.findIndex((s) => s.key === 'agents'),
          1,
        ),
      );
    expect(
      here.map((s) => `${s.key}: ${s.title}`),
      level,
    ).toEqual(there.map((s) => `${s.key}: ${s.title}`));
  }
});

describe('summaryOf', () => {
  const none = { secrets: 0, registries: 0 };
  it('counts what is set here of each kind, without those there are none of', () => {
    expect(summaryOf(of('required'), { secrets: 33, registries: 3 })).toEqual([
      '33 secrets, 3 registries and 1 setting are set here.',
      'The rest is inherited.',
    ]);
    expect(summaryOf(of('required'), none)[0]).toBe('1 setting is set here.');
    expect(summaryOf(of(), { ...none, secrets: 1 })[0]).toBe('1 secret is set here.');
    expect(summaryOf(of(), { ...none, secrets: 21 })[0]).toBe('21 secrets are set here.');
    expect(setHere(of('required'), PULLS_KEYS)?.text).toBe('1 set here');
  });
  it('tells that nothing is set, but not to who does not see all', () => {
    expect(summaryOf(of(), none)).toEqual(['Nothing is set here.', 'Everything is inherited.']);
    expect(summaryOf(of(), { ...none, secrets: undefined })).toEqual(['No setting is set here.', '']);
    expect(summaryOf(of(), { registries: 1, secrets: undefined })).toEqual(['1 registry is set here.', '']);
    expect(setHere(of(), PULLS_KEYS)).toBeUndefined();
    expect(setHere(undefined, PULLS_KEYS)).toBeUndefined();
  });
  it('counts the settings of whatever section, and the entries of a map', () => {
    const s = of('not_required');
    s.settings.timeout_minutes = { value: 240, from: 'repo', own: 240, inherited: 60, can_change: true };
    s.settings['accept.pull_requests'] = { value: false, from: 'repo', own: false, inherited: true, can_change: true };
    s.settings.map = { can_change: true, entries: { A: { value: 1, own: 1, can_change: true } } };
    expect(summaryOf(s, none)[0]).toBe('4 settings are set here.');
    // only its own are of the section
    expect(setHere(s, PULLS_KEYS)?.text).toBe('1 set here');
  });
  it('counts the trackers, also those that are turned off', () => {
    const jira = { url: 'https://a.example/{key}' };
    const off = { off: true };
    const can_change = true;
    const s = of();
    s.settings.trackers = {
      can_change,
      entries: {
        TEST: { value: off, own: off, inherited: jira, can_change },
        SAME: { value: jira, own: jira, inherited: jira, can_change },
        MCOL: { value: jira, from: 'org', inherited: jira, can_change },
      },
    };
    expect(summaryOf(s, none)[0]).toBe('2 settings are set here.');
    expect(setHere(s, PULLS_KEYS)?.text).toBe('2 set here');
  });
});

const head = (h: Partial<HeadView>) => ({ kind: 'cron', state: 'green', runs: [], ...h }) as HeadView;
const missed = { at: '2026-12-21T07:00:00Z', code: 'branch' as const, text: '' };

describe('brokenCrons', () => {
  it('counts what the list of crons calls broken', () => {
    const red = { state: 'red', break: { confirmed: true } } as Partial<HeadView>;
    const once = { state: 'red', runs: [{ id: 1, number: 1, status: 'failure' }] } as unknown as Partial<HeadView>;
    const all = [head(red), head(once), head({ missed }), head({ missed, disabled: true }), head({})];
    expect(brokenCrons([...all, head({ ...red, kind: 'branch' })])).toEqual({ text: '2 broken', bad: true });
  });
  it('is silent when none is', () => {
    expect(brokenCrons([head({})])).toBeUndefined();
    expect(brokenCrons(undefined)).toBeUndefined();
  });
});

describe('the page of all settings', () => {
  it('tells the red crons and those that did not start apart', () => {
    expect(cronsNote({ crons_red: 1, crons_missed: 2 })).toBe('1 cron red, 2 crons did not start');
    expect(cronsNote({ crons_red: 0, crons_missed: 1 })).toBe('1 cron did not start');
    expect(cronsNote({ crons_red: 0, crons_missed: 0 })).toBe('');
    expect(cronsNote(undefined)).toBe('');
  });
  it('counts the repositories of an organization', () => {
    const r = (org_id: number) => ({ org_id }) as never;
    expect(repoCount([r(1), r(2), r(1)], 1)).toBe('2 repositories');
    expect(repoCount([r(1)], 1)).toBe('1 repository');
    expect(repoCount([], 1)).toBe('0 repositories');
  });
});

it('names a value it does not know as the server does', () => {
  expect(reviewWord('not_required')).toBe('Not required');
  expect(reviewWord('two')).toBe('two');
});

it('tells what a change brings back, and whether it holds', () => {
  const s = of('not_required');
  const url = 'https://a.example/{key}';
  const can_change = true;
  s.settings.list = { value: ['a'], from: 'repo', own: ['a'], inherited: [], can_change };
  s.settings.map = {
    can_change,
    entries: {
      AB: { value: { url }, own: { url }, can_change },
      CD: { value: { url }, inherited: { url }, can_change },
    },
  };
  expect(ownIn(s, { review_before_merge: null, list: [], none: 1 })).toEqual({
    review_before_merge: 'not_required',
    list: ['a'],
    none: null,
  });
  expect(ownIn(s, { map: { AB: null, CD: { off: true }, EF: { url } } })).toEqual({
    map: { AB: { url }, CD: null, EF: null },
  });
  expect(holds(s, { review_before_merge: 'not_required', list: ['a'] })).toBe(true);
  expect(holds(s, { review_before_merge: null })).toBe(false);
  expect(holds(s, { map: { AB: { url }, CD: null, EF: null } })).toBe(true);
  // what is inherited is not what the level sets
  expect(holds(s, { map: { CD: { url } } })).toBe(false);
  expect(holds(s, { map: { AB: null } })).toBe(false);
});

describe('a list that is changed again after somebody else changed it', () => {
  const s = (never: string[]) =>
    ({ settings: { never: { value: never, can_change: true } } }) as unknown as LevelSettings;
  it('gets what was added, and loses what was removed', () => {
    expect(madeAnew({ never: ['bob'] }, s([]), s(['ann']))).toEqual({ never: ['ann', 'bob'] });
    expect(madeAnew({ never: ['b'] }, s(['a', 'b']), s(['a', 'b', 'c']))).toEqual({ never: ['b', 'c'] });
    expect(madeAnew({ never: ['a', 'b'] }, s(['a']), s(['a', 'b']))).toEqual({ never: ['a', 'b'] });
  });
  it('is changed as asked when nobody did, and other values are', () => {
    expect(madeAnew({ never: ['a'] }, s(['a', 'b']), s(['a', 'b']))).toEqual({ never: ['a'] });
    expect(madeAnew({ never: null }, s(['a']), s(['b']))).toEqual({ never: null });
    expect(madeAnew({ minutes: 5 }, undefined, undefined)).toEqual({ minutes: 5 });
  });
});
