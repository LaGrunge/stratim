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
import type { RunPreview, RunWorkflow } from '../api/types';
import {
  askOf,
  change,
  choices,
  defaultWords,
  EMPTY,
  fileUrl,
  findBranches,
  formOf,
  leftOut,
  looksSecret,
  needs,
  newVariable,
  pickedFault,
  requestOf,
  searchOf,
  setWords,
  sortVars,
  varFaults,
  verdict,
  whyWords,
  type RunBase,
} from './run';
import { validateRunSearch, type RunSearch } from './runSearch';

const preview = (p: Partial<RunPreview> = {}): RunPreview => ({
  branch: 'main',
  commit: 'abc',
  starts: true,
  workflows: [{ name: 'build', state: 'runs' }],
  params: [],
  ...p,
});
const TIER = { name: 'TIER', default: 'light', options: ['light', 'full'], workflows: ['mtr'] };
const NOTE = { name: 'NOTE', default: 'none', workflows: ['mtr'] };
const seen = (...of: [string, string[]][]) => new Map(of.map(([b, names]) => [b, new Set(names)]));
const plain = (vars: { name: string; value: string }[]) => vars.map((v) => `${v.name}=${v.value}`);

describe('the address of the form', () => {
  const base: RunBase = { branch: 'fix', workflow: 'mtr', vars: { TIER: 'full', B: '1' } };
  const round = (s: RunSearch, b: RunBase = EMPTY) => searchOf(formOf(s, b), b, s.from);

  it('is read of strings and gives nothing for what is not there', () => {
    const raw = { from: '12', branch: ['a', 'b'], 'v.A': 'x,y', 'v.': 'z', empty: 'P,Q', other: '1' };
    expect(validateRunSearch(raw)).toEqual({ from: 12, branch: 'a', empty: ['P', 'Q'], 'v.A': 'x,y' });
    for (const from of ['0', '-1', 'x', '1.5']) expect(validateRunSearch({ from }).from).toBeUndefined();
  });

  it('has only what differs from the defaults', () => {
    expect(searchOf(formOf({}, EMPTY), EMPTY)).toEqual({});
    const s = { branch: 'fix', workflow: 'mtr', 'v.TIER': 'full' } as RunSearch;
    expect(round(s)).toEqual(s);
  });

  it('has only what differs from the pipeline repeated', () => {
    expect(round({ from: 7 }, base)).toEqual({ from: 7 });
    expect(plain(formOf({ from: 7, 'v.TIER': 'light' }, base).vars)).toEqual(['TIER=light', 'B=1']);
    const all = { from: 7, workflow: '*', empty: ['B'] } as RunSearch;
    expect(formOf(all, base).workflow).toBe('');
    expect(plain(formOf(all, base).vars)).toEqual(['TIER=full']);
    expect(round(all, base)).toEqual(all);
  });

  it('never has what looks like a secret, however it is set', () => {
    for (const n of ['API_TOKEN', 'db_password', 'MY_SECRET', 'SSH_KEY', 'passwd']) expect(looksSecret(n)).toBe(true);
    expect(looksSecret('TIER')).toBe(false);
    const f = { ...formOf({}, EMPTY), vars: [newVariable('API_TOKEN', 'x'), newVariable('A', '1')] };
    expect(searchOf(f, EMPTY)).toEqual({ 'v.A': '1' });
    const from: RunBase = { ...EMPTY, vars: { API_TOKEN: 'was' } };
    expect(JSON.stringify(searchOf(f, from, 7))).not.toContain('TOKEN');
  });
});

describe('the variables of the form', () => {
  const p = preview({ params: [TIER, NOTE] });
  const form = (vars: Record<string, string>, more = {}) => ({ ...formOf({}, { ...EMPTY, vars }), ...more });

  it('are parameters, free ones, and those of another branch', () => {
    const known = seen(['main', ['TIER', 'NOTE', 'SAN']], ['old', ['GONE']]);
    const s = sortVars(form({ TIER: 'full', X: '1', SAN: 'asan', GONE: 'y' }), p, known);
    expect(s.given.get('TIER')?.value).toBe('full');
    expect(plain(s.free)).toEqual(['X=1']);
    expect(plain(s.idle)).toEqual(['SAN=asan']);
    expect(plain(s.gone)).toEqual(['GONE=y']);
    expect([...varFaults(s, p).values()]).toEqual(['main has no parameter GONE (it was y).']);
    // a file that cannot be read may declare it
    const broken = preview({ params: [TIER], workflows: [{ name: 'mtr', state: 'unread' }] });
    expect(sortVars(form({ GONE: 'y' }), broken, known).gone).toEqual([]);
  });

  it('one typed in is not taken for a parameter meanwhile, and is told to be one', () => {
    const vars = [newVariable('TIER', 'x', true), newVariable('A', '1', true), newVariable('A', '2', true)];
    const s = sortVars({ ...form({}), vars }, p, seen());
    expect(s.given.size).toBe(0);
    expect([...varFaults(s, p).values()]).toEqual(['It is one of the parameters above.', 'It is there twice.']);
    const bad = [newVariable('', 'x', true), newVariable('', '', true), newVariable('A B', '', true)];
    expect([...varFaults(sortVars({ ...form({}), vars: bad }, p, seen()), p).values()]).toEqual([
      'It needs a name.',
      'A name has no spaces and no =.',
    ]);
  });

  it('are wrong outside of the options, or missing where there is no default', () => {
    const outside = sortVars(form({ TIER: 'tsan', NOTE: 'anything' }), p, seen());
    expect([...varFaults(outside, p)]).toEqual([['TIER', 'tsan is not one of light, full.']]);
    const must = preview({ params: [{ ...TIER, default: '', required: true }] });
    expect([...varFaults(sortVars(form({}), must, seen()), must).keys()]).toEqual(['TIER']);
    expect(varFaults(sortVars(form({ TIER: 'full' }), must, seen()), must).size).toBe(0);
  });

  it('are sent but for the empty parameters and those of other workflows', () => {
    const f = form({ TIER: '', NOTE: 'n', X: '', SAN: 'asan' }, { workflow: 'mtr' });
    const s = sortVars(f, p, seen(['main', ['TIER', 'NOTE', 'SAN']]));
    expect(requestOf(f, s)).toEqual({ workflow: 'mtr', variables: { NOTE: 'n', X: '' } });
    expect(askOf(f)).toEqual({ workflow: 'mtr', variables: { NOTE: 'n', SAN: 'asan' } });
    expect(requestOf(form({}), sortVars(form({}), p, seen()))).toEqual({});
  });

  it('tell their defaults, and which are not as by default', () => {
    expect(defaultWords({ ...NOTE, default: '' })).toBe('nothing');
    const two = [
      { workflow: 'a', default: 'x' },
      { workflow: 'b', default: '' },
    ];
    expect(defaultWords({ ...NOTE, defaults: two })).toBe('x in a, nothing in b');
    const words = (vars: Record<string, string>) => setWords(sortVars(form(vars), p, seen()), p);
    expect(words({ TIER: 'light', NOTE: '' })).toBe('');
    expect(words({ TIER: 'full' })).toBe('TIER set');
    expect(words({ TIER: 'full', X: '' })).toBe('TIER and X set');
    expect(words({ TIER: 'full', X: '1', Y: '2' })).toBe('3 variables set');
  });
});

describe('what would run', () => {
  const out = (name: string, kind: string, want?: string[], except?: string[]): RunWorkflow => ({
    name,
    state: 'left_out',
    why: { kind, want, except },
  });
  const p = preview({
    workflows: [
      { name: 'build', state: 'runs' },
      { name: 'mtr', state: 'runs', after: ['build'] },
      { name: 'pkg', state: 'runs', after: ['mtr', 'build'] },
      out('full', 'evaluate', ['TIER == "full"']),
      out('a', 'event', ['cron']),
      out('b', 'event', ['cron']),
    ],
  });

  it('names what comes along, and survives a circle', () => {
    expect(needs('pkg', p.workflows)).toEqual(['build', 'mtr']);
    const circle: RunWorkflow[] = [
      { name: 'x', state: 'runs', after: ['y'] },
      { name: 'y', state: 'runs', after: ['x'] },
    ];
    expect(needs('x', circle)).toEqual(['y']);
  });

  it('offers what can run by hand, and keeps the one picked', () => {
    const labels = ['All that run by hand', 'build', 'mtr, and build', 'pkg, and build and mtr', 'full'];
    expect(choices(p, '').map((c) => c.label)).toEqual(labels);
    expect(choices(p, 'gone').at(-1)?.label).toBe('gone, not on this branch');
    expect(choices(p, 'a').map((c) => c.value)).toContain('a');
    expect(choices(undefined, 'a').at(-1)?.label).toBe('a');
  });

  it('says why each is left out, those of one reason together', () => {
    expect(leftOut(p)).toEqual([
      { names: ['full'], text: 'only if', code: 'TIER == "full"' },
      { names: ['a', 'b'], text: 'only on crons' },
    ]);
    expect(whyWords({ kind: 'branch', want: ['a', 'b'] }).text).toBe('only on a and b');
    expect(whyWords({ kind: 'branch', except: ['a', 'b'] }).text).toBe('not on a or b');
    expect(whyWords({ kind: 'needs', want: ['a'] }).text).toBe('it needs a');
    expect(whyWords({ kind: 'later' }).text).toBe('its conditions are not met');
    expect(whyWords(undefined).text).toBe('its conditions are not met');
  });

  it('comes to one conclusion', () => {
    const errors = [{ type: 'compiler', message: 'x' }];
    expect(verdict(p)).toBe('starts');
    expect(verdict(preview({ starts: false }))).toBe('nothing');
    expect(verdict(preview({ starts: false, errors }))).toBe('errors');
    expect(verdict(preview({ starts: false, no_config: true, workflows: [] }))).toBe('no_config');
    // the server's error of the workflow picked is told at the field
    const gone = preview({ starts: false, workflow: 'gone', errors });
    expect(verdict(gone)).toBe('nothing');
    expect(pickedFault(gone)).toBe('main has no workflow gone.');
    expect(pickedFault({ ...p, workflow: 'full' })).toContain('does not run');
    expect(pickedFault({ ...p, workflow: 'mtr' })).toBeUndefined();
  });

  it('tells what the variables changed', () => {
    const of = (...names: string[]) => preview({ workflows: names.map((name) => ({ name, state: 'runs' })) });
    expect(change(undefined, p)).toBe('');
    expect(change(of('a', 'b'), of('a', 'b'))).toBe('');
    expect(change(of('a', 'b'), of('a', 'c'))).toBe('+c, −b');
    expect(change(of('a'), of('a', 'b', 'c', 'd'))).toBe('+b, +c and 1 more');
  });

  it('links a file on GitHub only', () => {
    const at = { ...p, commit_url: 'https://github.com/o/r/commit/abc' };
    expect(fileUrl(at, '.woodpecker/a b.yaml')).toBe('https://github.com/o/r/blob/abc/.woodpecker/a%20b.yaml');
    expect(fileUrl(at, 'build')).toBeUndefined();
    expect(fileUrl({ ...p, commit_url: 'https://gitlab.com/o/r/-/commit/abc' }, 'a.yaml')).toBeUndefined();
  });
});

it('finds a branch, those that begin with the text first', () => {
  const all = ['main', 'x/mcol-1', 'MCOL-1', 'MCOL-2'];
  expect(findBranches(all, ' mcol ', 2)).toEqual({ shown: ['MCOL-1', 'MCOL-2'], found: 3 });
  expect(findBranches(all, '', 1)).toEqual({ shown: ['main'], found: 4 });
  expect(findBranches(all, 'zz', 5)).toEqual({ shown: [], found: 0 });
});
