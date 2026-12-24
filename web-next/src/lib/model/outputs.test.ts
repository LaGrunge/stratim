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
import type { Output, PipelineSummary, Step } from '../api/types';
import {
  bytes,
  curlOf,
  fileUrl,
  isCore,
  outputsOf,
  outputsPoll,
  outputState,
  plain,
  untilText,
  totals,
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

  it('takes what a step has that was skipped now for that of the attempt before', () => {
    const p = pipeline(step({ status: 'skipped' }));
    const all = outputsOf({ outputs: [output({ attempt: 1 }), output({ attempt: 2, state: 'skipped' })] }, p);
    expect(all.steps.get(1)).toMatchObject({ now: [], earlier: [{ name: 'logs', attempt: 1 }] });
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
    for (const path of ['core.4711.zst', 'core.py3.11']) expect(core({ path })).toBe(true);
    for (const path of ['a/core/x.log', 'corelib.a', 'score', 'hardcore']) expect(core({ path })).toBe(false);
    for (const path of ['core_test.log', 'a/core-tests.xml', 'core.js', 'core.c', 'core.yml', 'Core.HTML'])
      expect(core({ path })).toBe(false);
    for (const name of ['core', 'cores', 'server-cores', 'coredump']) expect(core({ name })).toBe(true);
    expect(core({ name: 'scores' })).toBe(false);
    expect(isCore(output({ name: 'cores', path: 'core.1' }))).toBe(false);
    expect(isCore(output({ name: 'cores', when: undefined }))).toBe(false);
  });
});

describe('the sums', () => {
  it('counts the files and their size', () => {
    expect(totals([output({ file_count: 2, size: 10 }), output({ file_count: 3, size: 0.5 * 2 ** 30 })])).toEqual({
      files: 5,
      size: 10 + 0.5 * 2 ** 30,
    });
    expect(totals([])).toEqual({ files: 0, size: 0 });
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
});

describe('a name', () => {
  it('is told with what it hides', () => {
    expect(plain('a/photo\u202Egnp.exe')).toBe('a/photo<U+202E>gnp.exe');
    expect(plain('\u2066x\u2069\u200B\n\u{E0001}')).toBe('<U+2066>x<U+2069><U+200B><U+000A><U+E0001>');
    expect(plain('отчёт (1) תוצאה %.log')).toBe('отчёт (1) תוצאה %.log');
  });
});

describe('the addresses and the commands', () => {
  const at = 'https://ci.example.com';
  it('has every letter of a path, and the attempt that has it', () => {
    expect(fileUrl(output(), "a b/it's (1)#?%+ü.log")).toBe(
      '/api/v2/steps/1/outputs/logs/files/a%20b/it%27s%20%281%29%23%3F%25%2B%C3%BC.log?attempt=1',
    );
    expect(fileUrl(output({ attempt: 2 }), 'a')).toBe('/api/v2/steps/1/outputs/logs/files/a?attempt=2');
    expect(fileUrl(output({ earlier: true }), 'a')).toBe('/api/v2/steps/1/outputs/logs/files/a?attempt=1');
  });

  it('saves a file under its own name', () => {
    expect(curlOf(output(), 'a/core.1', at)).toBe(
      'curl -fL -H "Authorization: Bearer $STRATIM_TOKEN" -o core.1 \'https://ci.example.com/api/v2/steps/1/outputs/logs/files/a/core.1?attempt=1\'',
    );
    expect(curlOf(output({ attempt: 2 }), "it's", at)).toContain(
      `-o 'it'\\''s' 'https://ci.example.com/api/v2/steps/1/outputs/logs/files/it%27s?attempt=2'`,
    );
  });
});

describe('a path that is none', () => {
  it('makes no address', () => {
    for (const path of ['..', '../a', 'a/../b', './a', 'a//b', '/a', 'a/', ''])
      expect(() => fileUrl(output(), path), path).toThrow('is no path');
    for (const name of ['..', '.', '']) expect(() => fileUrl(output({ name }), 'a'), name).toThrow('is no path');
    expect(fileUrl(output(), '%2e%2e/..a')).toContain('/files/%252e%252e/..a?');
  });

  it('is written out in a command, whatever it has', () => {
    expect(curlOf(output(), "a'b\nrm \u001b[2K\\x", 'https://ci')).toContain(
      String.raw`-o $'a\'b\u000arm \u001b[2K\\x' `,
    );
  });
});
