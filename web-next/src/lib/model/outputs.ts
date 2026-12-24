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

// The files the steps of a pipeline left, as every pipeline page tells of
// them: which are of the current attempt, which is the core of a crash, and the
// addresses of the files. The rest comes with the lists: outputFiles.ts.
import { API_ROOT } from '../base';
import type { Output, OutputsPage, PipelineSummary, TakenOver } from '../api/types';
import { creditedOf } from './credited';
import { TERMINAL } from './kind';
import { stepKind } from './pipeline';
import { num } from './words';

/** What names an output: a step, its attempt, and the name. */
export type OutputRef = Pick<Output, 'step_id' | 'attempt' | 'name'>;

/** A file that is read, for the address: 1:logs/var/log/mariadb.log is of attempt 1, output logs. */
export const fileParam = (o: Pick<OutputRef, 'attempt' | 'name'>, path: string) => `${o.attempt}:${o.name}/${path}`;

/** The outputs of a step: those of its attempt now, and what earlier ones kept. */
export interface StepOutputs {
  now: Output[];
  earlier: Output[];
}

export interface PipelineOutputs {
  /** by the id of the step; one that left nothing to tell of is not in it */
  steps: ReadonlyMap<number, StepOutputs>;
  takenOver: TakenOver[];
}

export const HOUR = 3_600_000;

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
  // the files of a run that was deleted went with it
  for (const s of p.workflows.flatMap((w) => [...creditedOf(w).filter((s) => s.there), ...w.steps])) {
    const own = all.get(s.id) ?? [];
    const kind = stepKind(s);
    const told = kind === 'skip' ? own.filter((o) => o.state === 'kept') : own;
    if (!told.length) continue;
    const last = Math.max(...told.map((o) => o.attempt));
    // it waits for an agent again: its outputs are declared once one takes it. One skipped has kept none itself
    const over = kind === 'skip' || (kind === 'pend' && told.every((o) => o.attempt < last || o.state !== 'pending'));
    const now = over ? [] : told.filter((o) => o.attempt === last);
    const earlier = told
      .filter((o) => (over || o.attempt < last) && o.state === 'kept')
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

/** What a name must not do unseen: turn the letters after it around, or have none of its own. */
const UNSEEN = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/gu;
/** A name with each unseen character told by its number: photo<U+202E>gnp.exe. */
export const plain = (name: string) =>
  name.replace(UNSEEN, (c) => `<U+${c.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0')}>`);

export const baseName = (path: string) => path.slice(path.lastIndexOf('/') + 1);
/** core, core.4711, core.server.4711, server.core */
const CORE_FILE = /^core([._-]|$)|\.core$/i;
/** Not a core, whatever is before it: core_test.log, core-tests.xml, core.js. */
const TEXT_FILE =
  /\.(log|txt|out|err|xml|jsonl?|ya?ml|toml|ini|conf|cfg|csv|tsv|md|html?|css|[cm]?[jt]sx?|py|go|rs|rb|java|sh|sql|c|cc|cpp|cxx|h|hpp|diff|patch)$/i;
const CORE_OUTPUT = /(^|[._-])(cores?|core-?dumps?)$/;

export const coreFile = (name: string) => CORE_FILE.test(name) && !TEXT_FILE.test(name);

/** The core of a crash: kept only of a step that failed, and named so. */
export const isCore = (o: Output) =>
  o.when === 'failure' && ((!!o.path && coreFile(baseName(o.path))) || CORE_OUTPUT.test(o.name));

export const totals = (outputs: readonly Output[]) => ({
  files: outputs.reduce((n, o) => n + o.file_count, 0),
  size: outputs.reduce((n, o) => n + o.size, 0),
});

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
export const day = (iso: string) => {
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

// ---------- addresses and commands ----------

/** A part of a path as an address has it, and a shell takes it unquoted. */
const part = (s: string) =>
  encodeURIComponent(s).replace(/[!'()*]/g, (c) => '%' + c.charCodeAt(0).toString(16).toUpperCase());
/** A path with a step out of it, which no output has, would be another address. */
function parts(path: string): string {
  const all = path.split('/');
  if (all.some((s) => s === '' || s === '.' || s === '..')) throw new Error(`${plain(path)} is no path of a file`);
  return all.map(part).join('/');
}
export const outputPath = (o: OutputRef) => `api/v2/steps/${o.step_id}/outputs/${parts(o.name)}`;
export const outputUrl = (o: Output) => API_ROOT + outputPath(o);

/**
 * The attempt that has it, always: without it the server takes the one that is
 * now, which may have been skipped or canceled before it had any output.
 */
export const attemptOf = (o: OutputRef) => `attempt=${o.attempt}`;

/** Where a file is in the API, to download or, as text, to read. */
export const outputUrlPath = (o: OutputRef, as: 'files' | 'text', path: string) =>
  `${outputPath(o)}/${as}/${parts(path)}?${attemptOf(o)}`;
/** Where a file is, under the origin. */
export const fileUrl = (o: OutputRef, path: string) => API_ROOT + outputUrlPath(o, 'files', path);

/** For a shell: nothing in it is run, and what is no letter is written out. */
export function quoted(s: string): string {
  if (/^[\w./:%@+-]+$/.test(s)) return s;
  if (!/\p{Cc}/u.test(s)) return `'${s.replaceAll("'", String.raw`'\''`)}'`;
  const code = (c: string) => '\\' + (/\p{Cc}/u.test(c) ? 'u' + c.charCodeAt(0).toString(16).padStart(4, '0') : c);
  return `$'${s.replace(/[\p{Cc}'\\]/gu, code)}'`;
}

/** The command that gets a file under its name, told: an older curl takes what is after the ? for a part of it. */
export function curlOf(o: OutputRef, path: string, origin: string): string {
  const url = origin + fileUrl(o, path);
  const name = baseName(path);
  return `curl -fL -H "Authorization: Bearer $STRATIM_TOKEN" -o ${quoted(name)} ${quoted(url)}`;
}
