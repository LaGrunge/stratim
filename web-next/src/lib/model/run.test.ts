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
  change,
  choices,
  defaultWords,
  EMPTY,
  fileUrl,
  filled,
  findBranches,
  formOf,
  leftOut,
  looksSecret,
  needs,
  optionsOf,
  newVariable,
  pickedFault,
  requestOf,
  searchOf,
  setWords,
  sortVars,
  touchedOf,
  unsaid,
  varFaults,
  verdict,
  whyWords,
  type RunBase,
  type RunForm,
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
const plain = (vars: { name: string; value: string }[]) => vars.map((v) => `${v.name}=${v.value}`);

describe('the address of the form', () => {
  const base: RunBase = { branch: 'fix', workflow: 'mtr', vars: { TIER: 'full', B: '1' } };
  const round = (s: RunSearch, b: RunBase = EMPTY) => searchOf(formOf(s, b), b, s.from);

  it('is read of strings and gives nothing for what is not there', () => {
    const raw = { from: '12', branch: ['a', 'b'], 'v.A': 'x,y', 'v.': 'z', empty: 'P,Q', without: 'R', other: '1' };
    expect(validateRunSearch(raw)).toEqual({ from: 12, branch: 'a', empty: ['P', 'Q'], without: ['R'], 'v.A': 'x,y' });
    // the router reads what was read once more
    expect(validateRunSearch(validateRunSearch(raw))).toEqual(validateRunSearch(raw));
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
    const all = { from: 7, workflow: '*', without: ['B'] } as RunSearch;
    expect(formOf(all, base).workflow).toBe('');
    expect(plain(formOf(all, base).vars)).toEqual(['TIER=full']);
    expect(round(all, base)).toEqual(all);
    // set to nothing is not taken out
    const none = { from: 7, empty: ['B', 'NEW'] } as RunSearch;
    expect(plain(formOf(none, base).vars)).toEqual(['TIER=full', 'B=', 'NEW=']);
    expect(round(none, base)).toEqual(none);
  });

  it('waits for a name that is still typed', () => {
    const half = newVariable('NPM_TOK', 'hush', true);
    const f = { ...formOf({}, EMPTY), vars: [half, newVariable('A', '1')] };
    expect(searchOf(f, EMPTY, undefined, half.id)).toEqual({ 'v.A': '1' });
    // one of the pipeline repeated is not taken out by it
    const b = formOf({}, base);
    expect(searchOf(b, base, 7, b.vars[1]!.id)).toEqual({ from: 7 });
  });

  it('never has what looks like a secret, however it is set', () => {
    const secret = ['API_TOKEN', 'db_password', 'MY_SECRET', 'SSH_KEY', 'passwd', 'KEY', 'SSHKEY', 'PRIVATEKEY'];
    secret.push(
      'privateKey',
      'accessKey',
      'AWS_ACCESSKEY',
      'DB_PWD',
      'BASIC_AUTH',
      'DB_PASS',
      'MYSQL_PASS',
      'SSHPASS',
      'PASSPHRASE',
      'Signature',
      'TLS_CERT',
      'credentials',
    );
    for (const n of secret.flatMap((x) => [x, x.toUpperCase(), x.toLowerCase()])) {
      expect(looksSecret(n), n).toBe(true);
      const typed = { ...formOf({}, EMPTY), vars: [newVariable(n, 'hush')] };
      expect(JSON.stringify(searchOf(typed, EMPTY)), n).not.toContain('hush');
    }
    for (const n of ['TIER', 'SANITIZER', 'BUILD_TYPE']) expect(looksSecret(n), n).toBe(false);
    const f = { ...formOf({}, EMPTY), vars: [newVariable('API_TOKEN', 'x'), newVariable('A', '1')] };
    expect(searchOf(f, EMPTY)).toEqual({ 'v.A': '1' });
    const from: RunBase = { ...EMPTY, vars: { API_TOKEN: 'was' } };
    const is = (value: string, base = from) => unsaid({ name: 'API_TOKEN', value }, base);
    expect([is('x'), is('was'), is(''), is('was', EMPTY)]).toEqual([true, false, false, true]);
    expect(unsaid({ name: 'A', value: 'x' }, from)).toBe(false);
    expect(JSON.stringify(searchOf(f, from, 7))).not.toContain('TOKEN');
  });
});

describe('the variables of the form', () => {
  const p = preview({ params: [TIER, NOTE] });
  const form = (vars: Record<string, string>, more = {}) => ({ ...formOf({}, { ...EMPTY, vars }), ...more });

  it('are parameters, and free ones: of nobody, of another workflow or another branch', () => {
    const s = sortVars(form({ TIER: 'full', X: '1' }), p);
    expect(s.given.get('TIER')?.value).toBe('full');
    expect(plain(s.free)).toEqual(['X=1']);
    expect(varFaults(s, p).size).toBe(0);
    expect(plain(sortVars(form({ TIER: 'full' }), undefined).free)).toEqual(['TIER=full']);
  });

  it('one typed in is not taken for a parameter meanwhile, and is told to be one', () => {
    const vars = [newVariable('TIER', 'x', true), newVariable('A', '1', true), newVariable('A', '2', true)];
    const s = sortVars({ ...form({}), vars }, p);
    expect(s.given.size).toBe(0);
    expect([...varFaults(s, p).values()]).toEqual(['It is one of the parameters above.', 'It is there twice.']);
    const bad = [newVariable('', 'x', true), newVariable('', '', true), newVariable('A B', '', true)];
    expect([...varFaults(sortVars({ ...form({}), vars: bad }, p), p).values()]).toEqual([
      'It needs a name.',
      'A name has no spaces and no =.',
    ]);
  });

  it('are wrong outside of the options, or missing where there is no default', () => {
    const outside = sortVars(form({ TIER: 'tsan', NOTE: 'anything' }), p);
    expect([...varFaults(outside, p)]).toEqual([['TIER', 'tsan is not one of light, full.']]);
    const must = preview({ params: [{ ...TIER, default: '', required: true }] });
    expect([...varFaults(sortVars(form({}), must), must).keys()]).toEqual(['TIER']);
    expect(varFaults(sortVars(form({ TIER: 'full' }), must), must).size).toBe(0);
  });

  it('offer no empty value where that would be the default', () => {
    const of = (more: object) => optionsOf({ ...TIER, options: ['', 'full'], ...more });
    expect(of({ default: 'full' })).toEqual(['full']);
    expect(of({ default: '' })).toEqual(['', 'full']);
    expect(of({ default: '', required: true })).toEqual(['full']);
    expect(of({ default: '', defaults: [{ workflow: 'a', default: 'full' }] })).toEqual(['full']);
  });

  it('are all sent, whatever is known of them', () => {
    const f = form({ TIER: '', NOTE: 'n', X: '', SAN: 'asan' }, { workflow: 'mtr' });
    expect(requestOf(f)).toEqual({ workflow: 'mtr', variables: { TIER: '', NOTE: 'n', X: '', SAN: 'asan' } });
    expect(requestOf({ ...form({}), vars: [newVariable('', 'x', true)] })).toEqual({});
    // changed and changed back in another order it is the same request
    const sent = (vars: Record<string, string>) => JSON.stringify(requestOf(form(vars)));
    expect(sent({ B: '1', A: '2', a: '3' })).toBe(sent({ a: '3', A: '2', B: '1' }));
  });

  it('tell their defaults, and which are not as by default', () => {
    expect(defaultWords({ ...NOTE, default: '' })).toBe('nothing');
    const two = [
      { workflow: 'a', default: 'x' },
      { workflow: 'b', default: '' },
    ];
    expect(defaultWords({ ...NOTE, defaults: two })).toBe('x in a, nothing in b');
    const words = (vars: Record<string, string>) => setWords(sortVars(form(vars), p), p);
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
    const warnings = [{ ...errors[0]!, is_warning: true }];
    expect(verdict(preview({ errors: warnings }))).toBe('starts');
    expect(verdict(preview({ starts: false, errors: warnings }))).toBe('nothing');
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

describe('a form filled later', () => {
  const later = { branch: 'b', workflow: 'w', vars: { A: '1', B: '2', C: '3' } };
  const names = (f: RunForm) => Object.fromEntries(f.vars.map((v) => [v.name, v.value]));

  it('has all of the pipeline where nobody changed anything', () => {
    const f = filled(formOf({}, EMPTY), later, touchedOf({}));
    expect([f.branch, f.workflow, names(f)]).toEqual(['b', 'w', later.vars]);
  });

  it('keeps what was changed, and what the address said', () => {
    const opened = { from: 1, workflow: '*', without: ['A'], 'v.B': 'mine' };
    const f = filled(formOf(opened, EMPTY), later, touchedOf(opened));
    expect([f.branch, f.workflow, names(f)]).toEqual(['b', '', { B: 'mine', C: '3' }]);
    const g = filled({ branch: 'x', workflow: 'v', vars: [] }, later, { workflow: true, vars: new Set(['C']) });
    expect([g.branch, g.workflow, names(g)]).toEqual(['x', 'v', { A: '1', B: '2' }]);
  });
});

describe('a deployment', () => {
  const base: RunBase = { workflow: '', vars: { CHANNEL: 'stable' } };
  const at = (raw: Record<string, unknown>) => validateRunSearch(raw);

  it('is told by its address, which has no branch and no workflow then', () => {
    const s = at({ deploy: 4519, to: 'production', task: ' canary', from: 7, branch: 'main', workflow: 'mtr' });
    expect(s).toMatchObject({ deploy: 4519, to: 'production' });
    expect([s.from, s.branch, s.workflow]).toEqual([undefined, undefined, undefined]);
    expect(searchOf(formOf(s, base), base)).toEqual({ deploy: 4519, to: 'production', task: 'canary' });
    expect(at({ deploy: 'x', from: 7 })).toMatchObject({ from: 7 });
    // the longest the server takes
    expect(at({ deploy: 1, to: 'x'.repeat(250), task: 'y'.repeat(250) })).toMatchObject({
      to: 'x'.repeat(250),
      task: 'y'.repeat(250),
    });
    // a target of digits is a text
    expect(at({ deploy: 1, to: 12 }).to).toBe('12');
  });

  it.each(['abc', 0, -1, 1.5])('is none for %s, which does not stay in the address', (deploy) => {
    const s = at({ deploy, to: 'prod', task: 'x', from: 4505 });
    expect(s).toMatchObject({ from: 4505 });
    // the router leaves what is not told as it was
    for (const key of ['deploy', 'to', 'task'] as const) {
      expect(s).toHaveProperty(key);
      expect(s[key]).toBeUndefined();
    }
  });

  it.each<[string, Record<string, unknown>, unknown]>([
    ['whole', { to: ' prod ', task: 'x' }, { pipeline: 5, to: 'prod', task: 'x' }],
    ['without a task', { to: 'prod' }, { pipeline: 5, to: 'prod' }],
    ['without a target yet', {}, { pipeline: 5, to: '' }],
  ])('is asked for %s, with its variables', (_, raw, deploy) =>
    expect(requestOf(formOf(at({ deploy: 5, ...raw }), base))).toEqual({ deploy, variables: base.vars }),
  );

  it('keeps its target when the pipeline is read later', () => {
    const s = at({ deploy: 5, to: 'prod' });
    expect(filled(formOf(s, EMPTY), base, touchedOf(s))).toMatchObject({ deploy: { pipeline: 5, to: 'prod' } });
  });
});
