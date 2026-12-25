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
import { joined, nearest, sameHost, type Registry, type Secret } from './held';
import {
  aimOf,
  askedOn,
  askedWord,
  changedIn,
  draftFields,
  endsLine,
  eventsOf,
  eventsWord,
  hasImages,
  hidesWord,
  listed,
  registryDraft,
  registryFaults,
  secretDraft,
  secretFaults,
  secretFields,
  unsureWord,
} from './heldForm';

const secret = (name: string, of: Partial<Secret> = {}): Secret => ({
  name,
  source: 'repo',
  mine: true,
  hides: [],
  events: ['push'],
  images: [],
  note: '',
  by: [],
  ...of,
});
const by = (workflow: string, branch = 'main') => ({ workflow, branch, steps: ['run'] });
const EVERY = ['push', 'tag', 'release', 'pull_request', 'deployment', 'cron', 'manual'];

it('has the nearest of one name, in any case, and tells what it hides', () => {
  const above = [secret('TOKEN', { source: 'server', mine: false }), secret('B', { source: 'server', mine: false })];
  const all = nearest([secret('token', { source: 'org' }), secret('c', { source: 'org' })], above);
  expect(all.map((s) => [s.name, s.source, s.hides])).toEqual([
    ['B', 'server', []],
    ['c', 'org', []],
    ['token', 'org', ['server']],
  ]);
  expect(hidesWord(all[2]!, 'acme')).toBe('instead of the server');
  expect(hidesWord(secret('a', { hides: ['org', 'server'] }), 'acme')).toBe('instead of acme and the server');
  expect(hidesWord(secret('a'), 'acme')).toBe('');
});

it('joins names, and counts those past the most', () => {
  expect(joined([])).toBe('');
  expect(joined(['a'])).toBe('a');
  expect(joined(['a', 'b', 'c'])).toBe('a, b and c');
  expect(joined(['a', 'b', 'c', 'd'], 2)).toBe('a, b and 2 more');
});

it('tells the events in one order, and keeps those it does not offer', () => {
  expect(eventsWord([...EVERY].reverse())).toBe('every event');
  expect(eventsWord(['cron', 'pull_request', 'push'])).toBe('push, pull request, cron');
  expect(eventsWord(['pull_request_closed', 'push'])).toBe('push, pull request closed');
  expect(eventsOf(['pull_request_closed']).at(-1)).toEqual(['pull_request_closed', 'Pull request closed']);
  expect(secretFields(secret('a', { events: ['pull_request_closed', 'push'] })).events).toEqual([
    'push',
    'pull_request_closed',
  ]);
});

describe('who asks', () => {
  it('names the workflows of the default branch, else those of others with it', () => {
    const asked = 'yes';
    expect(askedWord(secret('a', { asked, by: [by('mtr'), by('old', '11.4')] }), 'main')).toBe('mtr');
    expect(askedWord(secret('a', { asked, by: [by('mtr', '11.4')] }), 'main')).toBe('mtr on 11.4');
    expect(askedWord(secret('a', { asked, by: ['a', 'b', 'c', 'd'].map((w) => by(w)) }), 'main')).toBe(
      'a, b, c and 1 more',
    );
    expect(askedOn(secret('a', { by: [by('mtr'), by('old', '11.4'), by('docs')] }))).toEqual([
      { branch: 'main', workflows: ['mtr', 'docs'] },
      { branch: '11.4', workflows: ['old'] },
    ]);
  });
  it('tells nobody apart from not known, and nothing where it is not asked', () => {
    expect(askedWord(secret('a', { asked: 'no' }))).toBe('nobody asks for it');
    expect(askedWord(secret('a', { asked: 'unknown' }))).toBe('not known who asks for it');
    expect(askedWord(secret('a'))).toBe('');
  });
  it('has words for each reason, and for one it does not know', () => {
    const all = (['not_read', 'variables', 'names', 'broken', 'extension', 'branches'] as const).map((reason) =>
      unsureWord({ reason, branch: 'main' }),
    );
    expect(new Set(all).size).toBe(6);
    expect(unsureWord({ reason: 'other' as never })).toBe('not all files could be read');
  });
});

describe('the form', () => {
  it('begins with what is told of one, but for the note of an inherited one', () => {
    const own = secret('A', { events: ['tag'], images: ['a/b', 'c'], note: 'for us' });
    expect(secretDraft(own)).toEqual({ name: 'A', value: '', events: ['tag'], images: 'a/b, c', note: 'for us' });
    expect(secretDraft({ ...own, mine: false }).note).toBe('');
    expect(changedIn(secretFields(own), draftFields(secretDraft(own)))).toEqual([]);
    expect(changedIn(secretFields(own), draftFields({ ...secretDraft(own), images: 'c' }))).toEqual(['images']);
  });
  it('takes images one after another, however they are parted', () => {
    expect(listed(' a/b, c\n d,,')).toEqual(['a/b', 'c', 'd']);
    expect(listed('')).toEqual([]);
  });
  it('tells what is wrong by the field', () => {
    const d = secretDraft(secret('A'));
    expect(secretFaults(d, false)).toEqual({});
    expect(Object.keys(secretFaults({ ...d, name: ' ', events: [] }, true))).toEqual(['name', 'value', 'events']);
    expect(secretFaults({ ...d, images: 'plugins/docker-buildx reg.example.com:5000/a/b:1_2' }, false)).toEqual({});
    for (const bad of ['.', ' .. ']) expect(secretFaults({ ...d, name: bad }, true).name).toContain('“.” or “..”');
    for (const good of ['...', '.a', 'a..b', 'a\\b', 'a/b'])
      expect(secretFaults({ ...d, name: good }, false), good).toEqual({});
    // as the server has it: no dot in a tag
    for (const bad of ['a b:1.2', 'a//b!', 'https://x/y'])
      expect(secretFaults({ ...d, images: bad }, false).images).toBeTruthy();
  });
});

describe('the login of a registry', () => {
  const registry = (name: string, of: Partial<Registry> = {}): Registry => ({
    name,
    source: 'repo',
    mine: true,
    hides: [],
    username: 'bot',
    ...of,
  });
  it('is one for both addresses of Docker Hub', () => {
    const all = nearest(
      [registry('docker.io', { source: 'org' })],
      [registry('index.docker.io', { source: 'server', mine: false })],
      sameHost,
    );
    expect(all.map((r) => [r.name, r.hides])).toEqual([['docker.io', ['server']]]);
    expect(sameHost('ghcr.io', 'docker.io')).toBe(false);
  });
  it('is of an address an image can begin with', () => {
    for (const good of [
      'docker.io',
      'ghcr.io',
      'localhost',
      'localhost:5000',
      'registry:5000',
      '10.0.1.32:5000',
      '[::1]:80',
    ])
      expect(hasImages(good), good).toBe(true);
    for (const bad of ['https://index.docker.io/v1/', 'ghcr.io/acme', 'registry', 'a b.c', '', '.', '..'])
      expect(hasImages(bad), bad).toBe(false);
  });
  it('begins without that of another level, and tells what is wrong', () => {
    expect(registryDraft(registry('a.b', { mine: false }))).toEqual({ address: 'a.b', username: '', password: '' });
    const d = registryDraft(registry('a.b'));
    expect(registryFaults(d, false)).toEqual({});
    expect(Object.keys(registryFaults({ address: ' ', username: ' ', password: '' }, true))).toEqual([
      'address',
      'username',
      'password',
    ]);
    for (const bad of ['.', '..', 'https://a.b'])
      expect(registryFaults({ ...d, address: bad, password: 'x' }, true).address, bad).toBeTruthy();
    for (const fresh of [true, false])
      expect(registryFaults({ ...d, password: ' ' }, fresh).password).toContain('white space');
    // one that is there keeps the address it has
    expect(registryFaults({ ...d, address: 'registry' }, false)).toEqual({});
  });
});

it('reads the address of one and of a field of it, and names one that is gone', () => {
  const aim = (hash: string) => aimOf(hash, ['TOKEN', 'a/value', 'a', '+new', 'x%2Fy'], ['value', 'events', 'note']);
  expect(aim('')).toBeUndefined();
  expect(aim('+new')).toEqual({ name: '+new' });
  expect(aim('token')).toEqual({ name: 'TOKEN' });
  expect(aim('TOKEN/events')).toEqual({ name: 'TOKEN', field: 'events' });
  expect(aim('a/value')).toEqual({ name: 'a/value' });
  expect(aim('a%2Fvalue/note')).toEqual({ name: 'a/value', field: 'note' });
  expect(aim('x%2Fy')).toEqual({ name: 'x%2Fy' });
  expect(aim('gone')).toEqual({ gone: 'gone' });
  expect(aim('gone/value')).toEqual({ gone: 'gone' });
  // of a name with a slash, not a field of another
  expect(aim('a/b')).toEqual({ gone: 'a/b' });
  expect(aim('%')).toEqual({ gone: '%' });
});

it('refuses a value of white space alone, and tells of a line that ends with a break', () => {
  const of = (value: string, fresh = false) => secretFaults({ ...secretDraft(), name: 'A', value }, fresh).value;
  expect(of(' \n')).toContain('white space');
  expect(of('')).toBeUndefined();
  expect(of('', true)).toBe('It needs a value.');
  for (const ends of ['x\n', 'x y\r\n']) expect([of(ends), endsLine(ends)]).toEqual([undefined, true]);
  for (const not of ['x', 'a\nb\n', '\n', 'x\n\n']) expect(endsLine(not), JSON.stringify(not)).toBe(false);
});
