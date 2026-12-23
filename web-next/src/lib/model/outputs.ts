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

// The files the steps of a pipeline left: which are of the current attempt,
// what became of each output, which is the core of a crash, and the addresses
// and commands to get them.
import { API_ROOT } from '../base';
import type { Output, OutputFile, OutputsPage, PipelineSummary, Step, TakenOver } from '../api/types';
import { TERMINAL } from './kind';
import { stepKind } from './pipeline';
import { num } from './words';

/** The outputs of a step: those of its attempt now, and what earlier ones kept. */
export interface StepOutputs {
  now: Output[];
  earlier: Output[];
}

export interface OutputRow {
  o: Output;
  s: Step;
}

export interface PipelineOutputs {
  /** by the id of the step; one that left nothing to tell of is not in it */
  steps: ReadonlyMap<number, StepOutputs>;
  takenOver: TakenOver[];
}

const HOUR = 3_600_000;

/** kept, until its term: then its files are deleted, whether the server told it yet or not. */
export function outputState(o: Output, now: number): Output['state'] {
  return o.state === 'kept' && o.expires_at && Date.parse(o.expires_at) <= now ? 'expired' : o.state;
}
export const isKept = (o: Output, now: number) => outputState(o, now) === 'kept';

/** The outputs of a pipeline by step, a core first; not those of a step that did not run, unless it kept some. */
export function outputsOf(page: OutputsPage, p: PipelineSummary): PipelineOutputs {
  const core = (o: Output) => isCore(o) && o.state === 'kept';
  const all = new Map<number, Output[]>();
  for (const o of page.outputs) {
    const of = all.get(o.step_id);
    if (of) of.push(o);
    else all.set(o.step_id, [o]);
  }
  const steps = new Map<number, StepOutputs>();
  for (const s of p.workflows.flatMap((w) => w.steps)) {
    const own = all.get(s.id) ?? [];
    const kind = stepKind(s);
    const told = kind === 'skip' ? own.filter((o) => o.state === 'kept') : own;
    if (!told.length) continue;
    const last = Math.max(...told.map((o) => o.attempt));
    // it waits for an agent again: its outputs are declared once one takes it
    const waits = kind === 'pend' && told.every((o) => o.attempt < last || o.state !== 'pending');
    const now = waits ? [] : told.filter((o) => o.attempt === last);
    const earlier = told
      .filter((o) => (waits || o.attempt < last) && o.state === 'kept')
      .map((o) => ({ ...o, earlier: true }));
    if (now.length || earlier.length)
      steps.set(s.id, { now: now.toSorted((a, b) => Number(core(b)) - Number(core(a))), earlier });
  }
  return { steps, takenOver: page.taken_over ?? [] };
}

/** How often the outputs are read again while files are sent: at once after the end of the step, then less. */
const SENDING_MS = 2000;
const SENDING_LONG_MS = 10_000;
/** The agent goes on for an hour at most, the server gives up a while after. */
const GIVE_UP_MS = 3 * HOUR;

/** When to read the outputs again: only while an agent sends files of a step that ended. */
export function outputsPoll(all: PipelineOutputs | undefined, p: PipelineSummary, now: number): number | false {
  if (!all) return false;
  let since = Infinity;
  for (const s of p.workflows.flatMap((w) => w.steps)) {
    if (!TERMINAL.has(stepKind(s)) || !all.steps.get(s.id)?.now.some((o) => o.state === 'pending')) continue;
    since = Math.min(since, Math.max(0, now - Date.parse(s.finished_at ?? '')) || 0);
  }
  return since < 60_000 ? SENDING_MS : since < GIVE_UP_MS ? SENDING_LONG_MS : false;
}

export const baseName = (path: string) => path.slice(path.lastIndexOf('/') + 1);
/** core, core.4711, core.server.4711, server.core */
const CORE_FILE = /^core([._-]|$)|\.core$/i;
const CORE_OUTPUT = /(^|[._-])(cores?|core-?dumps?)$/;

/** The core of a crash: kept only of a step that failed, and named so. */
export const isCore = (o: Output) =>
  o.when === 'failure' && ((!!o.path && CORE_FILE.test(baseName(o.path))) || CORE_OUTPUT.test(o.name));

const PACKAGE_FILE = /\.(rpm|deb|apk|pkg|msi|dmg|whl|jar)$/i;
const isPackage = (o: Output) => /(^|[._-])(packages?|pkgs?)([._-]|$)/.test(o.name) || PACKAGE_FILE.test(o.path ?? '');

export const totals = (outputs: readonly Output[]) => ({
  files: outputs.reduce((n, o) => n + o.file_count, 0),
  size: outputs.reduce((n, o) => n + o.size, 0),
});

export interface OutputGroup {
  name: string;
  rows: OutputRow[];
}

/** Rows by the name of the output, cores first, then packages, then what is kept longest; or by workflow, in the order they ran. */
export function groupRows(rows: readonly OutputRow[], by: 'output' | 'workflow'): OutputGroup[] {
  const groups = new Map<string, OutputRow[]>();
  for (const r of rows) {
    const name = by === 'output' ? r.o.name : r.s.workflow;
    const of = groups.get(name);
    if (of) of.push(r);
    else groups.set(name, [r]);
  }
  const list = [...groups].map(([name, rows]) => ({ name, rows }));
  if (by === 'workflow') return list;
  const rank = (g: OutputGroup) => (g.rows.some((r) => isCore(r.o)) ? 0 : g.rows.some((r) => isPackage(r.o)) ? 1 : 2);
  // to the hour: those of one run differ by the time their steps took
  const until = (g: OutputGroup) =>
    Math.round(Math.max(...g.rows.map((r) => Date.parse(r.o.expires_at ?? '') || 0)) / HOUR);
  return list
    .map((g) => ({ g, rank: rank(g), until: until(g) }))
    .sort((a, b) => a.rank - b.rank || b.until - a.until)
    .map((x) => x.g);
}

/** The rows of a pipeline: the outputs of the attempts now, and what earlier ones kept. */
export function outputRows(all: PipelineOutputs, p: PipelineSummary): OutputRow[] {
  return p.workflows.flatMap((w) =>
    w.steps.flatMap((s) => {
      const of = all.steps.get(s.id);
      return of ? [...of.now, ...of.earlier].map((o) => ({ o, s })) : [];
    }),
  );
}

// ---------- in words ----------

/** 214 B, 3.4 MB, 1.5 GB */
export function bytes(n: number): string {
  if (n < 1000) return `${n} B`;
  const units = ['kB', 'MB', 'GB', 'TB'];
  let v = n / 1024;
  let i = 0;
  while (v >= 999.5 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v < 9.95 ? v.toFixed(1) : Math.round(v)} ${units[i]}`;
}

export const filesText = (n: number) => `${num(n)} file${n === 1 ? '' : 's'}`;

const MONTHS = 'Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec'.split(' ');
const day = (iso: string) => {
  const d = new Date(iso);
  return `${MONTHS[d.getMonth()]} ${d.getDate()}`;
};

/** until Jan 6; within two days: for 5 hours more */
export function untilText(o: Output, now: number): string {
  if (!o.expires_at) return '';
  const hours = Math.round((Date.parse(o.expires_at) - now) / HOUR);
  if (hours >= 48) return `until ${day(o.expires_at)}`;
  return hours > 1 ? `for ${hours} hours more` : 'for an hour more';
}

/** The reasons of the server begin as they go on after a colon; a path stays as it is. */
const sentence = (t: string) => (/^[a-z]+ /.test(t) ? t[0]!.toUpperCase() + t.slice(1) : t);

export interface Fate {
  word: string;
  text: string;
  bad?: boolean;
}

/** What became of an output that has no files to give. */
export function fateOf(o: Output, s: Step, now: number): Fate {
  const kind = stepKind(s);
  switch (outputState(o, now)) {
    case 'pending':
      return TERMINAL.has(kind)
        ? { word: 'Being sent', text: 'The step ended, its agent still sends the files.' }
        : { word: 'Not there yet', text: 'The files are taken when the step ends.' };
    case 'empty':
      return o.reason
        ? { word: 'Nothing kept', text: sentence(o.reason) }
        : { word: 'No such file', text: 'The step left no file at the paths of this output.' };
    case 'skipped':
      return {
        word: 'Skipped',
        text:
          (o.when ?? (kind === 'ok' || kind === 'flaky' ? 'failure' : 'success')) === 'failure'
            ? 'Kept only when the step fails.'
            : 'Kept only when the step passes.',
      };
    case 'expired':
      return {
        word: o.expires_at ? `Expired ${day(o.expires_at)}` : 'Expired',
        text: `${filesText(o.file_count)}, ${bytes(o.size)}, deleted. Restart the pipeline to get ${o.file_count === 1 ? 'it' : 'them'} again.`,
      };
    case 'failed':
      return { word: 'Could not be kept', text: sentence(o.reason ?? ''), bad: true };
    default:
      // a state added after this client
      return { word: o.state, text: sentence(o.reason ?? '') };
  }
}

// ---------- the files of an output ----------

export interface Dir {
  /** its name in the one it is in: of several, one in another with nothing beside, together */
  name: string;
  path: string;
  dirs: Dir[];
  files: OutputFile[];
  count: number;
  size: number;
}

/** The directory all files are in, with its slash. */
export function commonDir(files: readonly OutputFile[]): string {
  let dir = files[0]?.path.slice(0, files[0].path.lastIndexOf('/') + 1) ?? '';
  for (const f of files) while (!f.path.startsWith(dir)) dir = dir.slice(0, dir.lastIndexOf('/', dir.length - 2) + 1);
  return dir;
}

/** The files as directories, below the one all are in. */
export function treeOf(files: readonly OutputFile[], common: string): Dir {
  const dir = (name: string, path: string): Dir => ({ name, path, dirs: [], files: [], count: 0, size: 0 });
  const root = dir('', '');
  const byPath = new Map([['', root]]);
  for (const f of files) {
    const rest = f.path.slice(common.length);
    let at = root;
    for (let from = 0; ; ) {
      at.count++;
      at.size += f.size;
      const slash = rest.indexOf('/', from);
      if (slash < 0) break;
      const path = rest.slice(0, slash + 1);
      let next = byPath.get(path);
      if (!next) {
        next = dir(rest.slice(from, slash), path);
        byPath.set(path, next);
        at.dirs.push(next);
      }
      at = next;
      from = slash + 1;
    }
    at.files.push(f);
  }
  const joined = (d: Dir): Dir => {
    let at = d;
    let name = d.name;
    while (at.dirs.length === 1 && !at.files.length) {
      at = at.dirs[0]!;
      name += '/' + at.name;
    }
    return { ...at, name, dirs: at.dirs.map(joined) };
  };
  return { ...root, dirs: root.dirs.map(joined) };
}

/** The files with the text in their path, whatever its case; the largest first if asked so. */
export function findFiles(files: readonly OutputFile[], text: string, largest: boolean): OutputFile[] {
  const t = text.trim().toLowerCase();
  const found = files.filter((f) => f.path.toLowerCase().includes(t));
  return largest ? found.sort((a, b) => b.size - a.size) : found;
}

// ---------- addresses and commands ----------

/** A part of a path as an address has it, and a shell takes it unquoted. */
const part = (s: string) =>
  encodeURIComponent(s).replace(/[!'()*]/g, (c) => '%' + c.charCodeAt(0).toString(16).toUpperCase());
const outputUrl = (o: Output) => `${API_ROOT}api/v2/steps/${o.step_id}/outputs/${part(o.name)}`;

/** The attempt, unless there is one only. */
const attemptOf = (o: Output) => (o.attempt > 1 || o.earlier ? `attempt=${o.attempt}` : '');

/** Where a file is, under the origin. */
export const fileUrl = (o: Output, path: string) =>
  `${outputUrl(o)}/files/${path.split('/').map(part).join('/')}${attemptOf(o) && '?' + attemptOf(o)}`;

const quoted = (s: string) => (/^[\w./:%@+-]+$/.test(s) ? s : `'${s.replaceAll("'", String.raw`'\''`)}'`);

/** The command that gets a file under its name. */
export function curlOf(o: Output, path: string, origin: string): string {
  const url = origin + fileUrl(o, path);
  const name = baseName(path);
  const to = part(name) === name ? '-O' : `-o ${quoted(name)}`;
  return `curl -fL -H "Authorization: Bearer $STRATIM_TOKEN" ${to} ${quoted(url)}`;
}

/** The files a page of the API has at most. */
const PAGE = 1000;

/** The commands that get all files of an output into the same directories. */
export function curlAll(o: Output, origin: string): string {
  const attempt = attemptOf(o);
  const get = (indent: string, from: string) =>
    [
      `${from} |`,
      `  jq -r '.files[].path | "\\(.)\\t\\(split("/") | map(@uri) | join("/"))"' |`,
      `  while IFS=$'\\t' read -r path url; do`,
      `    curl -fsSL -H "$A" --create-dirs -o "$path" "$U/files/$url${attempt && '?' + attempt}"`,
      `  done`,
    ]
      .map((l) => indent + l)
      .join('\n');
  const head = `U=${origin}${outputUrl(o)}\nA="Authorization: Bearer $STRATIM_TOKEN"\n`;
  const page = `"$U?limit=${PAGE}${attempt && '&' + attempt}`;
  if (o.file_count <= PAGE) return head + get('', `curl -fsS -H "$A" ${page}"`);
  return (
    head +
    `NEXT=\nwhile P=$(curl -fsS -H "$A" ${page}$NEXT"); do\n` +
    get('  ', `printf '%s' "$P"`) +
    `\n  NEXT=$(printf '%s' "$P" | jq -r '.next // empty | "&cursor=" + .')\n  [ -n "$NEXT" ] || break\ndone`
  );
}
