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
import type { Output, OutputFile, PipelineSummary, Step } from '../api/types';
import {
  bytes,
  commonDir,
  curlAll,
  curlOf,
  fateOf,
  fileUrl,
  findFiles,
  groupRows,
  isCore,
  outputRows,
  outputsOf,
  outputsPoll,
  outputState,
  treeOf,
  untilText,
} from './outputs';

const NOW = Date.parse('2026-12-23T12:00:00Z');
const later = (hours: number) => new Date(NOW + hours * 3_600_000).toISOString();
const output = (o: Partial<Output> = {}): Output => ({
  step_id: 1,
  attempt: 1,
  name: 'logs',
  state: 'kept',
  when: 'always',
  file_count: 2,
  size: 10,
  expires_at: later(24 * 14),
  ...o,
});
const step = (s: Partial<Step> = {}): Step => ({
  id: 1,
  name: 'test',
  workflow: 'linux',
  workflow_id: 1,
  status: 'success',
  ...s,
});
const pipeline = (...steps: Step[]) =>
  ({ id: 7, workflows: [{ id: 1, name: 'linux', status: 'running', steps }] }) as unknown as PipelineSummary;
const files = (...paths: string[]): OutputFile[] =>
  paths.map((path, i) => ({ path, size: i + 1, sha256: '', mode: '644' }));

describe('the outputs of a pipeline', () => {
  it('has the attempt now, a core first, and what earlier ones kept', () => {
    const p = pipeline(step());
    const all = outputsOf(
      {
        outputs: [
          output({ attempt: 1 }),
          output({ attempt: 1, name: 'gone', state: 'failed' }),
          output({ attempt: 2, name: 'b' }),
          output({ attempt: 2, name: 'cores', when: 'failure' }),
        ],
      },
      p,
    );
    expect(all.steps.get(1)!.now.map((o) => o.name)).toEqual(['cores', 'b']);
    expect(all.steps.get(1)!.earlier.map((o) => [o.name, o.earlier])).toEqual([['logs', true]]);
    expect(outputRows(all, p)).toHaveLength(3);
  });

  it('tells nothing of a step that did not run, and nothing as of now of one that waits for an agent again', () => {
    const p = pipeline(
      step({ id: 1, status: 'skipped' }),
      step({ id: 2, status: 'pending' }),
      step({ id: 3, status: 'pending' }),
    );
    const all = outputsOf(
      {
        outputs: [
          output({ step_id: 1, state: 'skipped' }),
          output({ step_id: 2 }),
          output({ step_id: 3, state: 'pending' }),
          output({ step_id: 99 }),
        ],
      },
      p,
    );
    expect([...all.steps.keys()]).toEqual([2, 3]);
    expect(all.steps.get(2)).toMatchObject({ now: [], earlier: [{ name: 'logs' }] });
    expect(all.steps.get(3)!.now).toHaveLength(1);
  });

  it('is read again only while files of a step that ended are sent', () => {
    const poll = (state: string, s: Partial<Step>) => {
      const p = pipeline(step(s));
      return outputsPoll(outputsOf({ outputs: [output({ state })] }, p), p, NOW);
    };
    expect(poll('pending', { status: 'running' })).toBe(false);
    expect(poll('pending', { finished_at: later(0) })).toBe(2000);
    expect(poll('pending', { finished_at: later(1) })).toBe(2000); // the clock of the browser is behind
    expect(poll('pending', { finished_at: later(-0.1) })).toBe(10_000);
    expect(poll('pending', { finished_at: later(-5) })).toBe(false);
    expect(poll('pending', { status: 'skipped' })).toBe(false);
    expect(poll('kept', { finished_at: later(0) })).toBe(false);
    expect(outputsPoll(undefined, pipeline(step()), NOW)).toBe(false);
  });

  it('knows a core by when it is kept and by its name', () => {
    const core = (o: Partial<Output>) => isCore(output({ when: 'failure', name: 'crash', ...o }));
    for (const path of ['core', 'a/core.4711', 'build/core.unit-tests.4711', 'server.core'])
      expect(core({ path })).toBe(true);
    for (const path of ['a/core/x.log', 'corelib.a', 'score', 'hardcore']) expect(core({ path })).toBe(false);
    for (const name of ['core', 'cores', 'server-cores', 'coredump']) expect(core({ name })).toBe(true);
    expect(core({ name: 'scores' })).toBe(false);
    expect(isCore(output({ name: 'cores', path: 'core.1' }))).toBe(false);
    expect(isCore(output({ name: 'cores', when: undefined }))).toBe(false);
  });

  it('groups cores first, then packages, then what is kept longest', () => {
    const rows = [
      output({ name: 'logs' }),
      output({ name: 'sbom', expires_at: later(24 * 30) }),
      output({ name: 'out', path: 'x.rpm', expires_at: later(5) }),
      output({ name: 'cores', when: 'failure', expires_at: later(3) }),
      output({ name: 'logs', step_id: 2 }),
    ].map((o) => ({ o, s: step({ id: o.step_id, workflow: 'w' + o.step_id }) }));
    expect(groupRows(rows, 'output').map((g) => [g.name, g.rows.length])).toEqual([
      ['cores', 1],
      ['out', 1],
      ['sbom', 1],
      ['logs', 2],
    ]);
    expect(groupRows(rows, 'workflow').map((g) => [g.name, g.rows.length])).toEqual([
      ['w1', 4],
      ['w2', 1],
    ]);
  });
});

describe('the words', () => {
  it('tells sizes', () => {
    expect([0, 999, 1000, 1024, 10_189, 1_022_976, 3.4 * 1048576, 1.41 * 2 ** 30, 2 ** 41].map(bytes)).toEqual([
      '0 B',
      '999 B',
      '1.0 kB',
      '1.0 kB',
      '10 kB',
      '999 kB',
      '3.4 MB',
      '1.4 GB',
      '2.0 TB',
    ]);
  });

  it('tells how long it is kept', () => {
    const until = (h: number) => untilText(output({ expires_at: later(h) }), NOW);
    expect(until(24 * 14)).toBe('until Jan 6');
    expect(until(47)).toBe('for 47 hours more');
    expect(until(1.2)).toBe('for an hour more');
    expect(untilText(output({ expires_at: undefined }), NOW)).toBe('');
    expect(outputState(output({ expires_at: later(-1) }), NOW)).toBe('expired');
  });

  it('tells what became of the rest', () => {
    const fate = (o: Partial<Output>, s: Partial<Step> = {}) => fateOf(output(o), step(s), NOW);
    expect(fate({ state: 'pending' }, { status: 'running' }).word).toBe('Not there yet');
    expect(fate({ state: 'pending' }).word).toBe('Being sent');
    expect(fate({ state: 'empty' }).word).toBe('No such file');
    expect(fate({ state: 'empty', reason: 'symbolic links are not followed: 1' }).text).toMatch(/^Symbolic/);
    expect(fate({ state: 'skipped', when: 'failure' }).text).toBe('Kept only when the step fails.');
    expect(fate({ state: 'skipped', when: undefined }).text).toBe('Kept only when the step fails.');
    expect(fate({ state: 'skipped', when: undefined }, { status: 'killed' }).text).toBe(
      'Kept only when the step passes.',
    );
    expect(fate({ state: 'failed', reason: 'build/x was too much' })).toEqual({
      word: 'Could not be kept',
      text: 'build/x was too much',
      bad: true,
    });
    expect(fate({ expires_at: later(-24), file_count: 1 }).word).toBe('Expired Dec 22');
    expect(fate({ state: 'lost', reason: 'the disk' })).toEqual({ word: 'lost', text: 'The disk' });
  });
});

describe('the files', () => {
  it('has them as directories, those with one in them together', () => {
    const list = files('out/a/b/c/1', 'out/a/b/c/2', 'out/d/3', 'out/d/e/4', 'out/5');
    const dir = commonDir(list);
    expect(dir).toBe('out/');
    const root = treeOf(list, dir);
    expect(root.dirs.map((d) => [d.name, d.path, d.count, d.size])).toEqual([
      ['a/b/c', 'a/b/c/', 2, 3],
      ['d', 'd/', 2, 7],
    ]);
    expect(root.dirs[1]!.dirs.map((d) => d.name)).toEqual(['e']);
    expect(root.files.map((f) => f.path)).toEqual(['out/5']);
    expect(commonDir(files('a/x', 'ab/x'))).toBe('');
    expect(commonDir([])).toBe('');
  });

  it('is quick with many', () => {
    const list = files(...Array.from({ length: 50_000 }, (_, i) => `d${i % 5000}/e/${i}`));
    const start = performance.now();
    expect(treeOf(list, '').dirs).toHaveLength(5000);
    expect(performance.now() - start).toBeLessThan(1000);
  });

  it('finds by a part of the path, the largest first if asked', () => {
    const list = files('a/One', 'a/two', 'ONE/x');
    expect(findFiles(list, ' one ', false).map((f) => f.path)).toEqual(['a/One', 'ONE/x']);
    expect(findFiles(list, '', true).map((f) => f.size)).toEqual([3, 2, 1]);
  });
});

describe('the addresses and the commands', () => {
  const at = 'https://ci.example.com';
  it('has every letter of a path, and the attempt unless there is one', () => {
    expect(fileUrl(output(), "a b/it's (1)#?%+ü.log")).toBe(
      '/api/v2/steps/1/outputs/logs/files/a%20b/it%27s%20%281%29%23%3F%25%2B%C3%BC.log',
    );
    expect(fileUrl(output({ attempt: 2 }), 'a')).toBe('/api/v2/steps/1/outputs/logs/files/a?attempt=2');
    expect(fileUrl(output({ earlier: true }), 'a')).toBe('/api/v2/steps/1/outputs/logs/files/a?attempt=1');
  });

  it('saves a file under its own name', () => {
    expect(curlOf(output(), 'a/core.1', at)).toBe(
      'curl -fL -H "Authorization: Bearer $STRATIM_TOKEN" -O https://ci.example.com/api/v2/steps/1/outputs/logs/files/a/core.1',
    );
    expect(curlOf(output({ attempt: 2 }), "it's", at)).toContain(
      `-o 'it'\\''s' 'https://ci.example.com/api/v2/steps/1/outputs/logs/files/it%27s?attempt=2'`,
    );
  });

  it('goes over the pages of an output of more than one', () => {
    expect(curlAll(output(), at)).not.toContain('cursor');
    expect(curlAll(output({ file_count: 2000, attempt: 3 }), at)).toContain('?limit=1000&attempt=3$NEXT"');
  });
});
