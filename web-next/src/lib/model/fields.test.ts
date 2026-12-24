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
import type { LevelSettings } from '../api/types';
import {
  added,
  askedAbout,
  faultOf,
  filesIn,
  followers,
  holdsWord,
  idleWord,
  meanwhile,
  overridesText,
  toggled,
  typedValue,
  wordOf,
  type Spec,
} from './fields';

const minutes: Spec = { key: 'timeout_minutes', type: 'minutes', default: 60, max: 480, holds: 'next_pipeline' };
const file: Spec = { key: 'config_file', type: 'text', default: '', holds: 'next_pipeline' };
const events: Spec = {
  key: 'cancel_previous.events',
  type: 'some_of',
  options: [
    { value: 'push', title: 'Push' },
    { value: 'tag', title: 'Tag' },
    { value: 'cron', title: 'Cron' },
  ],
};
const sees: Spec = { key: 'visibility', type: 'one_of', options: [{ value: 'private', title: 'Private' }] };

const of = (settings: LevelSettings['settings']): LevelSettings => ({
  id: 1,
  name: 'acme/engine',
  can_change: true,
  rights_state: 'fresh',
  settings,
});

describe('a value in words', () => {
  it('is told by its type', () => {
    expect(wordOf(minutes, 1)).toBe('1 minute');
    expect(wordOf(minutes, 90)).toBe('90 minutes');
    expect(wordOf(undefined, false)).toBe('Off');
    expect(wordOf(file, '')).toBe('empty');
    expect(wordOf(file, undefined)).toBe('not set');
    expect(wordOf(events, ['push', 'tag'])).toBe('Push, Tag');
    expect(wordOf(events, [])).toBe('none');
    expect(wordOf(sees, 'private')).toBe('Private');
  });
  it('is told as it is when the page does not know it', () => {
    expect(wordOf(sees, 'secret')).toBe('secret');
    expect(wordOf(undefined, { a: 1 })).toBe('another');
  });
  it('names three of a long list, and never "1 more"', () => {
    expect(wordOf(undefined, ['a', 'b', 'c', 'd'])).toBe('a, b, c, d');
    expect(wordOf(undefined, ['a', 'b', 'c', 'd', 'e'])).toBe('a, b, c and 2 more');
  });
});

describe('what is typed', () => {
  it('is whole minutes, 1 or more', () => {
    expect(typedValue(minutes, ' 90 ')).toEqual({ to: 90 });
    for (const wrong of ['', '0', '-5', '1.5', 'an hour', '1e99']) {
      expect(typedValue(minutes, wrong).fault, wrong).toBeTruthy();
      expect(typedValue(minutes, wrong).to, wrong).toBeUndefined();
    }
  });
  it('is of digits alone, up to what the reader may set', () => {
    for (const wrong of ['0x10', '1e2', '+5', '5.0']) expect(typedValue(minutes, wrong).fault, wrong).toBeTruthy();
    expect(typedValue(minutes, '481')).toEqual({ to: 481 });
    expect(typedValue(minutes, '481', 480)).toEqual({ fault: 'Whole minutes, 1 to 480.' });
    expect(typedValue(minutes, '480', 480)).toEqual({ to: 480 });
  });
  it('sets nothing when it is the default of a text', () => {
    expect(typedValue(file, '  ')).toEqual({ to: null });
    expect(typedValue(file, ' .ci/ ')).toEqual({ to: '.ci/' });
  });
  it('is refused at its field', () => {
    const keys = ['timeout_minutes', 'config_file'];
    expect(faultOf('timeout_minutes: want whole minutes, 1 to 480, or null to inherit it', keys)).toEqual({
      key: 'timeout_minutes',
      fault: 'whole minutes, 1 to 480',
    });
    expect(faultOf('no rights', keys)).toEqual({ key: undefined, fault: 'no rights' });
  });
});

describe('a list', () => {
  it('keeps the order of the server as one is picked or not', () => {
    expect(toggled(events, ['cron'], 'push')).toEqual(['push', 'cron']);
    expect(toggled(events, ['push', 'cron'], 'push')).toEqual(['cron']);
  });
  it('takes several at once, and none twice', () => {
    expect(added(['a'], ' b, a  c,b ')).toEqual(['a', 'b', 'c']);
    expect(added(['a'], '  ')).toEqual(['a']);
  });
});

describe('what somebody else changed meanwhile', () => {
  const before = { timeout_minutes: null };
  const is = (own: unknown, by?: string) =>
    of({ timeout_minutes: { value: own ?? 60, own, can_change: true, changed: { at: '2026-12-24T10:00:00Z', by } } });
  it('is told with who and to what', () => {
    expect(meanwhile(is(90, 'bob'), { timeout_minutes: 120 }, before, { settings: [minutes] })).toBe(
      'It was set to 90 minutes by bob meanwhile',
    );
    expect(meanwhile(is(90), { timeout_minutes: 120 }, before)).toBe('It was set to 90 by somebody else meanwhile');
    expect(meanwhile(is(undefined, 'bob'), { timeout_minutes: 120 }, { timeout_minutes: 90 })).toBe(
      'It was made inherited again by bob meanwhile',
    );
    expect(meanwhile(is(90), { gone: 1 }, { gone: 2 })).toBe('It was changed by somebody else meanwhile');
  });
  it('names the one of several that is another now', () => {
    const now = of({
      config_file: { value: '.ci/', own: '.ci/', can_change: true, changed: { at: '', by: 'ann' } },
      timeout_minutes: { value: 90, own: 90, can_change: true, changed: { at: '', by: 'bob' } },
    });
    const schema = {
      settings: [
        { ...file, title: 'Configuration file' },
        { ...minutes, title: 'Timeout' },
      ],
    };
    const patch = { config_file: '.x/', timeout_minutes: 120 };
    expect(meanwhile(now, patch, { config_file: '.ci/', timeout_minutes: null }, schema)).toBe(
      'Timeout was set to 90 minutes by bob meanwhile',
    );
    expect(meanwhile(now, patch, { config_file: '.ci/', timeout_minutes: 90 }, schema)).toBe(
      'Others are changing these settings just now',
    );
  });
});

describe('the repositories of an organization', () => {
  const own = (n: number) => Array.from({ length: n }, (_, i) => ({ repo_id: i }));
  it('are counted', () => {
    expect(overridesText({ repos: 11, own: own(2) })).toBe('2 of 11 repositories set their own');
    expect(overridesText({ repos: 11, own: own(1) })).toBe('1 of 11 repositories sets its own');
    expect(overridesText({ repos: 11, own: [] })).toBe('All 11 repositories follow');
    expect(overridesText({ repos: 1, own: own(1) })).toBe('Its 1 repository sets its own');
    expect(overridesText({ repos: 0 })).toBe('No repository of it is turned on');
  });
  it('that a change reaches too', () => {
    expect(followers({ repos: 11, own: own(2) })).toBe('9 repositories follow it.');
    expect(followers({ repos: 2, own: own(1) })).toBe('1 repository follows it.');
    expect(followers({ repos: 2, own: own(2) })).toBe('No repositories follow it.');
    expect(followers(undefined)).toBe('');
  });
});

it('tells from when changes hold: now, when one of them does', () => {
  expect(holdsWord('repo', [minutes, file])).toBe('Holds from the next pipeline.');
  expect(holdsWord('repo', [minutes, { key: 'visibility', holds: 'at_once' }])).toBe('Holds now.');
  expect(holdsWord('org', [minutes])).toBe(
    'Holds from the next pipeline, in every repository that sets nothing itself.',
  );
});

it('tells of a setting another one makes idle', () => {
  const s = (events: string[], waits: string) =>
    of({
      'cancel_previous.events': { value: events, can_change: true },
      'approval.required_for': { value: waits, can_change: true },
    });
  expect(idleWord('cancel_previous.default_branch', s(['tag'], 'forks'))).toContain('Push is not picked');
  expect(idleWord('cancel_previous.default_branch', s(['push'], 'forks'))).toBeUndefined();
  expect(idleWord('approval.never_for', s([], 'none'))).toContain('no pipeline waits');
  expect(idleWord('approval.never_for', s([], 'forks'))).toBeUndefined();
  expect(idleWord('timeout_minutes', s([], 'none'))).toBeUndefined();
});

it('tells of what is asked of a service that has no address', () => {
  const s = (url: string) => of({ 'extensions.config.url': { value: url, can_change: true } });
  expect(idleWord('extensions.config.only', s(''))).toContain('no address');
  expect(idleWord('extensions.config.netrc', s(''))).toContain('no address');
  expect(idleWord('extensions.config.only', s('https://ci.example.com'))).toBeUndefined();
  expect(idleWord('extensions.config.url', s(''))).toBeUndefined();
});

it('asks before the pipelines are shown to everybody, or run without an approval', () => {
  const s = (key: string, own: string | undefined, inherited: string) =>
    of({ [key]: { value: own ?? inherited, own, inherited, can_change: true } });
  const sees = (own: string | undefined, inherited: string, to: unknown, pending?: Record<string, unknown>) =>
    askedAbout(s('visibility', own, inherited), { visibility: to }, pending);
  expect(sees('private', 'private', 'public')).toBe('visibility');
  // back to the forge, where it is public
  expect(sees('private', 'public', null)).toBe('visibility');
  expect(sees('private', 'private', null)).toBeUndefined();
  expect(sees('public', 'public', null)).toBeUndefined();
  expect(sees(undefined, 'public', 'public')).toBeUndefined();
  // what is on its way is what holds next
  expect(sees('public', 'private', 'public', { visibility: 'private' })).toBe('visibility');
  expect(sees('private', 'private', 'public', { visibility: 'public' })).toBeUndefined();
  const key = 'approval.required_for';
  expect(askedAbout(s(key, 'forks', 'none'), { [key]: null })).toBe(key);
  expect(askedAbout(s(key, 'none', 'forks'), { [key]: 'forks' })).toBeUndefined();
  expect(askedAbout(undefined, { [key]: null })).toBe(key);
  expect(askedAbout(undefined, { timeout_minutes: 5 })).toBeUndefined();
});

it('finds the names of files in the words', () => {
  expect(filesIn('Empty: .woodpecker/, then .woodpecker.yaml and .woodpecker.yml.')).toEqual([
    'Empty: ',
    '.woodpecker/',
    ', then ',
    '.woodpecker.yaml',
    ' and ',
    '.woodpecker.yml',
    '.',
  ]);
  expect(filesIn('No file. None at all.')).toEqual(['No file. None at all.']);
});
