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
import { spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import type { Output, OutputFile, Step } from '../api/types';
import { commonDir, curlAll, fateOf, findFiles, groupRows, treeOf } from './outputFiles';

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
const files = (...paths: string[]): OutputFile[] =>
  paths.map((path, i) => ({ path, size: i + 1, sha256: '', mode: '644' }));

describe('the outputs', () => {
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

describe('the command that gets all files', () => {
  const at = 'https://ci.example.com';
  it('goes over the pages of an output of more than one', () => {
    expect(curlAll(output(), at)).not.toContain('cursor');
    expect(curlAll(output({ file_count: 2000, attempt: 3 }), at)).toContain('?limit=1000&attempt=3$NEXT"');
  });

  /** What zsh ties to something, or keeps for itself. */
  const TAKEN = /\b(path|cdpath|fpath|manpath|mailpath|status|argv|options|commands|functions|signals|prompt)\b/;
  const names = (cmd: string) =>
    [...cmd.matchAll(/^\s*(?:while )?(\w+)=|read -r ([\w ]+);/gm)].flatMap((m) => (m[1] ?? m[2]!).split(' '));

  it('takes no name of a shell', () => {
    for (const n of [2, 2000]) {
      const all = names(curlAll(output({ file_count: n }), at));
      expect(all).toContain('url');
      expect(all.filter((v) => TAKEN.test(v))).toEqual([]);
    }
  });

  const has = (cmd: string) => spawnSync('sh', ['-c', `command -v ${cmd}`]).status === 0;
  /** Runs the commands in a directory of its own, with a curl of ours: two pages if asked for a cursor, a file has its address in it. */
  function run(shell: string, count: number, look: (dir: string, ended: ReturnType<typeof spawnSync>) => void): void {
    const dir = mkdtempSync(join(tmpdir(), 'outputs-'));
    try {
      writeFileSync(
        join(dir, 'curl'),
        `#!/bin/sh
for a; do [ "$to" = . ] && to=$a; [ "$a" = -o ] && to=.; url=$a; done
case $url in *"$LOST"*) echo 'curl: (22) 404' >&2; exit 22 ;; esac
if [ -n "$to" ]; then mkdir -p "$(dirname "$to")"; printf %s "$url" > "$to"; exit; fi
case $url in
  *cursor=2) echo '{"files":[{"path":"b/3.log"}]}' ;;
  *) echo '{"files":[{"path":"a b/it'"'"'s 1.log"},{"path":"b/2.log"}],"next":"2"}' ;;
esac`,
        { mode: 0o755 },
      );
      const cmd = curlAll(output({ file_count: count, attempt: 2 }), at);
      look(
        dir,
        spawnSync(shell, ['-c', `${cmd}\ncode=$?\nprintf %s "$PATH"\nexit $code`], {
          cwd: dir,
          env: { PATH: `${dir}:${process.env.PATH}`, LOST: lost },
          encoding: 'utf8',
          timeout: 10_000,
        }),
      );
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  }
  let lost = 'nothing';

  for (const shell of ['bash', 'zsh'])
    describe.skipIf(!has(shell) || !has('jq'))(`in ${shell}`, () => {
      it('gets every file of the attempt, and leaves the terminal as it was', () => {
        lost = 'nothing';
        for (const n of [2, 2000])
          run(shell, n, (dir, ended) => {
            expect(ended).toMatchObject({ status: 0, stdout: `${dir}:${process.env.PATH}`, stderr: '' });
            expect(readFileSync(join(dir, "a b/it's 1.log"), 'utf8')).toBe(
              `${at}/api/v2/steps/1/outputs/logs/files/a%20b/it%27s%201.log?attempt=2`,
            );
            if (n > 1000) expect(readFileSync(join(dir, 'b/3.log'), 'utf8')).toMatch(/3\.log\?attempt=2$/);
          });
      });

      it('ends with an error if a file or the list did not come, and tells which', () => {
        for (const [n, what] of [
          [2, 'b/2.log'],
          [2000, 'b/2.log'],
          [2000, 'b/3.log'],
        ] as const) {
          lost = what;
          run(shell, n, (_, ended) => {
            expect(ended.status).toBe(1);
            expect(ended.stderr).toContain('Not received: ' + what);
          });
        }
        for (const [n, what] of [
          [2, 'limit='],
          [2000, 'limit='],
          [2000, 'cursor=2'],
        ] as const) {
          lost = what;
          run(shell, n, (_, ended) => expect(ended.status, what).not.toBe(0));
        }
      });
    });
});
