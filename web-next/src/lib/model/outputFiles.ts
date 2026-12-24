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

// What the lists of files need besides (Files.tsx, loaded when they are asked
// for): the groups and their order, what became of each output, the directories
// of its files, and the command that gets them all.
import { creditedOf } from './credited';
import type { Output, OutputFile, PipelineSummary, Step } from '../api/types';
import { TERMINAL } from './kind';
import {
  attemptOf,
  baseName,
  bytes,
  coreFile,
  day,
  filesText,
  HOUR,
  isCore,
  outputState,
  outputUrl,
  type PipelineOutputs,
} from './outputs';
import { stepKind } from './pipeline';

/** What fileParam told of, if it may be a file of an output: anybody may write an address. */
export function parseFile(s: string): { attempt: number; name: string; path: string } | undefined {
  const m = /^(\d{1,9}):([a-z0-9][a-z0-9._-]*)\/(\P{Cc}+)$/u.exec(s);
  if (!m || m[3]!.split('/').some((x) => x === '' || x === '.' || x === '..')) return undefined;
  return { attempt: Number(m[1]), name: m[2]!, path: m[3]! };
}
/** The line of a file an address has, negative if from its end; of a range the first. */
export const parseLine = (s = '') => Number(/^-?\d{1,15}(?=$|-)/.exec(s)?.[0]) || undefined;

export interface OutputRow {
  o: Output;
  s: Step;
}

/** Files of which it is known by the name that nobody reads them; what the others are the server tells once they are opened. */
const NO_TEXT =
  /\.(tgz|tar(\.\w+)?|t[bx]z2?|zip|7z|rar|xz|bz2|zst|lz4|deb|rpm|apk|pkg|msi|dmg|jar|whl|so(\.\d+)*|dylib|dll|exe|[ao]|bin|iso|img|png|jpe?g|gif|webp|ico|pdf|woff2?|ttf|sqlite3?|db|gc(da|no)|pyc|class|wasm|dmp|profraw|pprof|mp4|webm)$/i;
export const mayBeText = (path: string) => !NO_TEXT.test(path) && !coreFile(baseName(path));

const PACKAGE_FILE = /\.(rpm|deb|apk|pkg|msi|dmg|whl|jar)$/i;
const isPackage = (o: Output) => /(^|[._-])(packages?|pkgs?)([._-]|$)/.test(o.name) || PACKAGE_FILE.test(o.path ?? '');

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
    [...creditedOf(w), ...w.steps].flatMap((s) => {
      const of = all.steps.get(s.id);
      return of ? [...of.now, ...of.earlier].map((o) => ({ o, s })) : [];
    }),
  );
}

// ---------- in words ----------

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

// ---------- the command ----------

/** The files a page of the API has at most. */
const PAGE = 1000;

/**
 * The commands that get all files of an output into the same directories, for
 * bash and zsh: `path` is no name for a variable, zsh ties it to PATH. In a
 * shell of their own, which ends with an error at the first file that did not
 * come, and leaves the terminal as it was.
 */
export function curlAll(o: Output, origin: string): string {
  const attempt = attemptOf(o);
  const get = (from: string) => [
    `${from} |`,
    `  jq -r '.files[].path | "\\(.)\\t\\(split("/") | map(@uri) | join("/"))"' |`,
    `  while IFS=$'\\t' read -r f url; do`,
    `    curl -fsSL --retry 3 -H "$A" --create-dirs -o "$f" "$U/files/$url?${attempt}" ||`,
    `      { echo "Not received: $f" >&2; exit 1; }`,
    `  done`,
  ];
  const page = `"$U?limit=${PAGE}&${attempt}`;
  const all =
    o.file_count <= PAGE
      ? get(`curl -fsS -H "$A" ${page}"`)
      : [
          `NEXT=`,
          `while P=$(curl -fsS -H "$A" ${page}$NEXT") || exit 1; do`,
          ...get(`printf '%s' "$P"`).map((l) => '  ' + l),
          `  [ $? = 0 ] || exit 1`,
          `  NEXT=$(printf '%s' "$P" | jq -r '.next // empty | "&cursor=" + .')`,
          `  [ -n "$NEXT" ] || break`,
          `done`,
        ];
  return [
    '(',
    ...['set -o pipefail', `U=${origin}${outputUrl(o)}`, `A="Authorization: Bearer $STRATIM_TOKEN"`, ...all].map(
      (l) => '  ' + l,
    ),
    ')',
  ].join('\n');
}
