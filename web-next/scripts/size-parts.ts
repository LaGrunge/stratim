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

// The budgets of the JS (pnpm size, .size-limit.mjs): one of what every page
// loads, and one of each part loaded on demand: a screen, with the chunks it
// shares with other screens, as who opens it first loads them all. A part
// with no budget, a new screen's, fails the check, as does a budget of no
// part.
import { readdirSync, readFileSync } from 'node:fs';

/** The chunk index.html loads. */
const ENTRY = 'index';

/** kB of gzip by the name of the chunk: the size when it was set and about 5 %. */
export const JS_BUDGETS: Record<string, { name: string; limit: number }> = {
  [ENTRY]: { name: 'every page', limit: 131 },
  routes: { name: 'Actions', limit: 8.8 },
  pulls: { name: 'Pull requests', limit: 21.8 },
  'r._owner._repo.pull._number': { name: 'a pull request', limit: 5 },
  main: { name: 'Main', limit: 4.2 },
  pipelines: { name: 'Pipelines', limit: 18 },
  'r._owner._repo.p._number': { name: 'a pipeline', limit: 35.2 },
  flakes: { name: 'Flakes', limit: 21.7 },
  stats: { name: 'Stats', limit: 17.8 },
  _section: { name: 'a screen to come', limit: 0.3 },
  JumpTo: { name: 'Jump to', limit: 1.3 },
};

export interface Part {
  name: string;
  files: string[];
  /** kB */
  limit: number;
}

/** flakes-TNtkPTmK.js → flakes */
const chunkOf = (file: string) => file.replace(/-[\w-]{8}\.js$/, '');

const imports = (code: string, form: RegExp) => [...code.matchAll(form)].map((m) => m[1]!);
const STATIC = /\b(?:from|import)\s*["'`]\.\/([^"'`]+\.js)["'`]/g;
const DYNAMIC = /\bimport\(\s*["'`]\.\/([^"'`]+\.js)["'`]\s*\)/g;

/** The parts of a build, from the code of its chunks by file name. */
export function partsOf(code: Readonly<Record<string, string>>, budgets = JS_BUDGETS): Part[] {
  const files = Object.keys(code);
  const lazy = new Set(files.flatMap((f) => imports(code[f]!, DYNAMIC)));
  const entry = files.find((f) => chunkOf(f) === ENTRY && !lazy.has(f));
  if (!entry) throw new Error('the build has no chunk ' + ENTRY);
  /** A chunk and all it imports, but for what is loaded already. */
  const load = (file: string, loaded: ReadonlySet<string> = new Set()) => {
    const all = new Set<string>();
    const add = (f: string) => {
      if (all.has(f) || loaded.has(f)) return;
      if (code[f] === undefined) throw new Error(`${file} imports ${f}, which is not in the build`);
      all.add(f);
      imports(code[f], STATIC).forEach(add);
    };
    add(file);
    return all;
  };
  const shared = load(entry);
  const parts = [entry, ...[...lazy].filter((f) => !shared.has(f)).sort()].map((file) => {
    const budget = budgets[chunkOf(file)];
    if (!budget) throw new Error(`${file} has no budget: give it one in JS_BUDGETS of scripts/size-parts.ts`);
    return { ...budget, files: [...(file === entry ? shared : load(file, shared))] };
  });
  const counted = new Set(parts.flatMap((p) => p.files));
  const missed = files.filter((f) => !counted.has(f));
  if (missed.length) throw new Error('in no part, so in no budget: ' + missed.join(', '));
  const chunks = new Set([entry, ...lazy].map(chunkOf));
  const gone = Object.keys(budgets).filter((c) => !chunks.has(c));
  if (gone.length) throw new Error('a budget of what is not in the build: ' + gone.join(', '));
  return parts;
}

/** The parts of the build in a directory. */
export function builtParts(dir: string): Part[] {
  const files = readdirSync(dir).filter((f) => f.endsWith('.js'));
  return partsOf(Object.fromEntries(files.map((f) => [f, readFileSync(`${dir}/${f}`, 'utf8')])));
}
