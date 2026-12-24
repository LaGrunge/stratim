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

// Invented outputs of the fixture's steps, as the API tells them: of #4518
// each kind of file and fate, of #4519 those sent while it runs, of #4509 the
// large and the odd, of #4502 those whose term is over or near.
import type {
  Output,
  OutputFile,
  OutputsPage,
  OutputText,
  PipelineSummary,
  Step,
  TextLine,
} from '../src/lib/api/types.ts';
import { WORKFLOWS } from './data.ts';

const KB = 1024;
const MB = 1024 * KB;
const GB = 1024 * MB;
const HOUR = 3_600_000;
const DAY = 24 * HOUR;
/** How long the agents of the running pipeline send the files of a step that ended. */
const SENDING_MS = 4000;

interface Kept {
  o: Output;
  files: OutputFile[];
  /** its step is at a later attempt, which ended before it had any output */
  over?: boolean;
}

const rnd = (n: number) => {
  let x = (n ^ 0x9e3779b9) >>> 0;
  x = Math.imul(x ^ (x >>> 16), 0x85ebca6b) >>> 0;
  x = Math.imul(x ^ (x >>> 13), 0xc2b2ae35) >>> 0;
  return (x ^ (x >>> 16)) >>> 0;
};
const sha = (s: string) => {
  let h = 0;
  for (const c of s) h = (Math.imul(h, 31) + c.codePointAt(0)!) >>> 0;
  return Array.from({ length: 8 }, (_, i) =>
    rnd(h + i * 7919)
      .toString(16)
      .padStart(8, '0'),
  ).join('');
};
const file = (path: string, size: number, mode = '644'): OutputFile => ({
  path,
  size: Math.round(size),
  sha256: sha(path + size),
  mode,
});

interface Told {
  when?: Output['when'];
  state?: string;
  reason?: string;
  attempt?: number;
  over?: boolean;
  /** how long from now it is kept */
  left?: number;
}

function kept(s: Step, now: number, name: string, files: OutputFile[], told: Told = {}): Kept {
  const { left = 14 * DAY - HOUR, when = 'always', state = files.length ? 'kept' : 'empty', attempt = 1 } = told;
  const o: Output = {
    step_id: s.id,
    attempt,
    name,
    when,
    state,
    reason: told.reason,
    file_count: files.length,
    size: files.reduce((n, f) => n + f.size, 0),
    path: files.length === 1 ? files[0]!.path : undefined,
    created_at: new Date(now - HOUR).toISOString(),
  };
  if (state === 'kept' || state === 'expired') o.expires_at = new Date(now + left).toISOString();
  return { o, files: state === 'kept' ? files : [], over: told.over };
}

const SUITE = 'join_order union_charset having_alias window_range json_value cte_recursive spill decimal nulls'.split(
  ' ',
);
const testLogs = (seed: number) =>
  Array.from({ length: 103 }, (_, i) => {
    const id = i === 58 ? 5512 : 4100 + i * 17;
    const dir = `test-logs/worker-${1 + (i % 4)}/eng-${id}_${SUITE[i % SUITE.length]}/`;
    return [
      file(dir + 'server.1.err', (2 + (rnd(i + seed) % 900) / 100) * MB),
      file(dir + 'server.2.err', (1 + (rnd(i * 3 + seed) % 500) / 100) * MB),
      file(dir + 'testrun.log', (4 + (rnd(i * 5) % 90)) * KB),
      id === 5512 ? file(dir + 'eng-5512.reject', 214) : file(dir + 'warnings.txt', rnd(i * 7) % 3000),
    ];
  })
    .flat()
    .sort((a, b) => (a.path < b.path ? -1 : 1));
const unitLogs = (seed: number) =>
  Array.from({ length: 38 }, (_, i) => {
    const name = ['Aggregate', 'JoinPushdown', 'RowGroup', 'Collation', 'Decimal'][i % 5];
    return file(`build/Testing/Temporary/${name}.${i + 1}.log`, (3 + (rnd(i + seed) % 240)) * KB);
  });

/** What the steps of a pipeline left, by step. */
function outputsOf(p: PipelineSummary, now: number): Kept[] {
  const out: Kept[] = [];
  const put = (wf: string, step: string, name: string, files: OutputFile[], told?: Told) => {
    const s = p.workflows.find((w) => w.name === wf)?.steps.find((s) => s.name === step);
    if (s) out.push(kept(s, now, name, files, told));
  };
  // what the steps a restart does not run again left
  for (const c of p.workflows.flatMap((w) => w.restart?.credited ?? [])) {
    if (c.name !== 'build' && c.name !== 'pkg') continue;
    const s: Step = { id: c.step_id, name: c.name, workflow: '', workflow_id: 0, status: c.status };
    const files = [file(c.name === 'pkg' ? 'pkg/server.deb' : 'build/ninja.log', c.name === 'pkg' ? 214 * MB : 2 * MB)];
    const k = kept(s, now, c.name === 'pkg' ? 'packages' : 'build-log', files);
    k.o.pipeline_number = c.pipeline_number;
    out.push(k);
  }
  if (p.id === 9118) {
    WORKFLOWS.slice(0, 5).forEach((wf, w) => {
      const arch = wf.includes('arm') ? 'aarch64' : 'x86_64';
      const crashed = w === 0;
      if (w === 1) {
        put(wf, 'build', 'symbols', [], {
          state: 'failed',
          reason: 'the step may keep 5.0 GiB at most, and build/symbols/server.debug was too much',
        });
        const config = [
          file('build/config/CMakeCache.txt', 148 * KB),
          file('build/config/compile_commands.json', 6.3 * MB),
        ];
        put(wf, 'build', 'config', config, {
          reason: 'symbolic links are not followed: 3, as build/config/current',
        });
      } else put(wf, 'build', 'symbols', [file('build/symbols.tar.zst', (612 + w * 9) * MB)], { left: 7 * DAY - HOUR });
      put(wf, 'build', 'build-log', [file('build/ninja.log', 2.1 * MB)]);
      put(wf, 'unit-tests', 'reports', [file('build/reports/unit-tests.xml', (412 + w) * KB)]);
      put(wf, 'unit-tests', 'test-logs', unitLogs(w));
      put(wf, 'unit-tests', 'cores', crashed ? [file('build/core.unit-tests.4711', 1.41 * GB, '600')] : [], {
        when: 'failure',
        state: crashed ? 'kept' : 'skipped',
      });
      put(wf, 'cmapi-build', 'coverage', []);
      put(wf, 'cmapi-build', 'cores', [], { when: 'failure', state: 'skipped' });
      put(wf, 'cmapi-build', 'reports', [file('api/report.xml', 88 * KB)]);
      const pkg = wf.startsWith('rocky')
        ? `storage-engine-server-23.10.7-1.el9.${arch}.rpm`
        : `storage-engine-server_23.10.7_${arch === 'aarch64' ? 'arm64' : 'amd64'}.deb`;
      put(wf, 'pkg', 'packages', [file('build/pkg/' + pkg, (214 + w * 3.4) * MB)], {
        when: 'success',
        left: 30 * DAY - HOUR,
      });
      if (w === 1 || w === 3) {
        put(wf, 'mtr: columnstore/bugfixes', 'test-logs', testLogs(w));
        put(wf, 'mtr: columnstore/bugfixes', 'reports', [file('reports/bugfixes.xml', 1.2 * MB)]);
        put(
          wf,
          'mtr: columnstore/bugfixes',
          'cores',
          w === 3
            ? [file('var/core.4911', 1.2 * GB, '600'), file('var/core.4919', 1.3 * GB, '600')]
            : [file('var/core.812', 990 * MB, '600')],
          { when: 'failure' },
        );
      }
      put(wf, 'publish-logs', 'links', [file('links.txt', 900)]);
      put(wf, 'smoke', 'server-log', [file('var/log/server.err', 240 * KB)]);
    });
    // the first attempt lost its agent
    put('ubuntu26.04-amd64', 'mtr: columnstore/autopilot', 'test-logs', testLogs(9).slice(0, 40));
    put('ubuntu26.04-amd64', 'mtr: columnstore/autopilot', 'test-logs', testLogs(9), { attempt: 2 });
    put('packaging', 'source-tarball', 'source', [file('dist/storage-engine-23.10.7.tar.gz', 96 * MB)], {
      left: 30 * DAY,
    });
    put('packaging', 'checksums', 'checksums', [file('dist/SHA256SUMS', 2.1 * KB)], { left: 30 * DAY });
    put('packaging', 'sbom', 'sbom', [file('dist/sbom.spdx.json', 3.4 * MB)], { left: 30 * DAY });
    // its agent was lost, and it was stopped before another took it
    put('debian12-amd64', 'mtr: columnstore/setup', 'test-logs', testLogs(5).slice(0, 12), { over: true });
    // it did not run
    put('packaging', 'announce', 'receipt', [], { state: 'skipped' });
  }
  if (p.id === 9119)
    for (const s of p.workflows.flatMap((w) => w.steps)) {
      if (!/^(unit-tests|pkg|mtr: .*)$/.test(s.name) || !s.started_at) continue;
      const sent = s.finished_at && now - Date.parse(s.finished_at) > SENDING_MS;
      const files = s.name === 'pkg' ? [file('build/pkg/storage-engine.rpm', 214 * MB)] : unitLogs(s.id);
      out.push(
        sent
          ? kept(s, now, s.name === 'pkg' ? 'packages' : 'test-logs', files)
          : kept(s, now, s.name === 'pkg' ? 'packages' : 'test-logs', [], { state: 'pending' }),
      );
    }
  if (p.id === 9109) {
    const failed: [string, string] = ['debian12-amd64', 'cmapi-build'];
    put(
      ...failed,
      'traces',
      Array.from({ length: 2000 }, (_, i) =>
        file(`traces/request-${String(i).padStart(4, '0')}.json`, 900 + (rnd(i) % 90_000)),
      ),
    );
    put(...failed, 'cores', [file('var/core.77', 700 * MB, '600')], {
      when: 'failure',
      state: 'expired',
      left: -2 * HOUR,
    });
    put(...failed, 'odd-names', [
      file("odd/it's (1) 100% + a#b?.log", 1200),
      file('odd/отчёт о прогоне.txt', 5300),
      file(`odd/${'a-very-long-name-that-goes-on-'.repeat(6)}end.log`, 40 * KB),
      file(`odd/${'deep/'.repeat(24)}inside.txt`, 12),
      file('odd/server.log.gz', 30 * KB),
      file('odd/photo\u202Egnp.exe', 7),
      file('odd/<script>alert(1)</script>.html', 80),
      file('odd/nobreaksatall' + 'x'.repeat(120), 99),
    ]);
    // an agent of before the outputs
    put('rocky9-arm64', 'build', 'symbols', [], {
      state: 'failed',
      reason: 'the agent is of a version that keeps no outputs',
    });
  }
  if (p.id === 9102) {
    put('rocky9-amd64', 'pkg', 'test-packages', [file('build/pkg/storage-engine-test-23.10.7.rpm', 341 * MB)], {
      state: 'expired',
      left: -1.5 * DAY,
    });
    put('rocky9-amd64', 'pkg', 'packages', [file('build/pkg/storage-engine-server-23.10.7.rpm', 214 * MB)], {
      left: 5.4 * HOUR,
    });
  }
  return out;
}

export function outputsPage(p: PipelineSummary, now: number): OutputsPage {
  return {
    outputs: outputsOf(p, now).map((k) => k.o),
    taken_over:
      p.id === 9109
        ? [{ workflow: 'rocky9-amd64', workflow_id: 91020, pipeline_number: 4502, file_count: 1, size: 214 * MB }]
        : undefined,
  };
}

/** An output with a page of its files, as the server gives them. */
export function outputPage(p: PipelineSummary, step: number, name: string, u: URL, now: number) {
  const attempt = Number(u.searchParams.get('attempt')) || undefined;
  const all = outputsOf(p, now).filter((k) => k.o.step_id === step && k.o.name === name);
  // without its number, that of the attempt which is now: it may have none
  const k = attempt ? all.find((k) => k.o.attempt === attempt) : all.filter((k) => !k.over).at(-1);
  if (!k) return undefined;
  const from = Number(u.searchParams.get('cursor')) || 0;
  const to = from + Number(u.searchParams.get('limit') || 100);
  return { ...k.o, files: k.files.slice(from, to), next: to < k.files.length ? String(to) : undefined };
}

/** The bytes of a file, which are not those it is told to have. */
export function outputFile(p: PipelineSummary, step: number, name: string, path: string, u: URL, now: number) {
  const page = outputPage(
    p,
    step,
    name,
    new URL('?limit=5000&attempt=' + (u.searchParams.get('attempt') ?? ''), u),
    now,
  );
  return page?.files.find((f) => f.path === path);
}

/** The bytes of a line of a file on average: so many lines it has. */
const LINE = 120;
/** The lines of a larger file are not counted. */
const COUNTED = 7 * MB;

function textLine(f: OutputFile, n: number): string {
  if (n % 97 === 0)
    return `2026-12-24  9:14:${String(n % 60).padStart(2, '0')} ${n} [ERROR] storage engine: ${'segment file is short; '.repeat(1 + (n % 9))}`;
  if (n % 31 === 0) return `2026-12-24  9:14:${String(n % 60).padStart(2, '0')} ${n} [Warning] Aborted connection ${n}`;
  if (n % 50 === 7) return '<script>alert(1)</script> <b>is a line as any</b>';
  return `2026-12-24  9:14:${String(n % 60).padStart(2, '0')} ${n} [Note] ${f.path.slice(f.path.lastIndexOf('/') + 1)}: page ${rnd(n) % 90_000} read`;
}

/** A window of the text of a file, as the server gives it: a .gz cut off, a .reject that is no text. */
export function outputText(o: { step: number; attempt: number; name: string }, f: OutputFile, u: URL): OutputText {
  const p = u.searchParams;
  const about = { step_id: o.step, attempt: o.attempt, output: o.name, path: f.path, size: f.size, untrusted: true };
  if (f.path.endsWith('.reject')) return { ...about, kind: 'binary', lines: [], eof: false };
  const gzip = f.path.endsWith('.gz') || undefined;
  const all = Math.ceil(f.size / LINE);
  const counted = f.size <= COUNTED;
  const around = Number(/^line:(-?\d+)$/.exec(p.get('around') ?? '')?.[1]) || undefined;
  const most = Number(p.get('lines') ?? 100);
  const real = (n: number) => (n < 0 ? Math.max(1, all + n + 1) : n);
  const fromEnd = !counted && (around ?? Number(p.get('from') ?? 1)) < 0;
  const told = (n: number) => (fromEnd ? n - all - 1 : n);
  const from = around ? Math.max(1, real(around) - (most >> 1)) : real(Number(p.get('from') ?? 1));
  const text = p.get('grep') ?? p.get('regex');
  const re =
    text === null
      ? undefined
      : new RegExp(p.has('regex') ? text.replace('(?i)', '') : text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'i');
  const lines: TextLine[] = [];
  // a search stops after so many lines, as one that takes long
  const stop = re ? Math.min(all, from + 19_999) : all;
  let n = from;
  for (; n <= stop && lines.length < most; n++) {
    const t = textLine(f, n);
    if (re?.test(t) ?? true) lines.push({ n: told(n), text: t, ...(re && { match: true }) });
  }
  const eof = n > all;
  return {
    ...about,
    kind: 'text',
    gzip,
    lines,
    line_count: counted && !gzip ? all : undefined,
    next_from: eof ? undefined : told(n),
    eof: eof && !gzip,
    stopped_by: eof ? gzip && 'damaged' : lines.length === most ? 'lines' : 'timeout',
    around: around && told(real(around)),
  };
}
