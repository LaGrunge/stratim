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

// The budgets of the JS and the CSS (pnpm size, .size-limit.mjs): one of what
// every page loads, and one of each part loaded on demand: a screen, with the
// files it shares with other screens, as who opens it first loads them all. A
// part with no budget, a new screen's, fails the check, as does a budget of
// no part.
import { readdirSync, readFileSync } from 'node:fs';

/** The chunk index.html loads. */
const ENTRY = 'index';

export interface Budget {
  name: string;
  js: number;
  /** of a part that has CSS */
  css?: number;
  /**
   * the chunk of the only part that loads it, or of the route it is nested in, which is loaded with it: what
   * that one has loaded is not counted again
   */
  within?: string;
  /** of a route within another: of all that its address loads besides every page, as that is what the reader waits for */
  whole?: { js: number; css: number };
}

/** kB of gzip by the name of the chunk: the size when it was set and about 5 %. */
export const BUDGETS: Record<string, Budget> = {
  [ENTRY]: { name: 'every page', js: 127.2, css: 5.95 },
  routes: { name: 'Actions', js: 26.1, css: 2.55 },
  ListNotes: { name: 'what is missing on Actions', js: 1.55, css: 0.3, within: 'routes' },
  PeopleMenu: { name: 'the people to view Actions as', js: 1.55, css: 1.05, within: 'routes' },
  NoQueue: { name: 'a queue of nobody on Actions', js: 0.55, within: 'routes' },
  pulls: { name: 'Pull requests', js: 37.6, css: 4.05 },
  'r._owner._repo.pull._number': { name: 'a pull request', js: 12.7, css: 1.5 },
  main: { name: 'Main', js: 10.9, css: 1.75 },
  pipelines: { name: 'Pipelines', js: 24.05, css: 2.2 },
  'r._owner._repo.p._number': { name: 'a pipeline', js: 66.1, css: 7.7 },
  _settings: { name: 'the list of places in the settings', js: 17.1, css: 1.2 },
  '_settings.r._owner._repo.settings.crons': {
    name: 'the crons of a repository',
    js: 17.7,
    css: 4.1,
    within: '_settings',
    whole: { js: 34.4, css: 5.25 },
  },
  'r._owner._repo.settings.crons_.new': { name: 'the form of a new cron', js: 33.4, css: 3.12 },
  'r._owner._repo.settings.crons_._cron': { name: 'the form of a cron', js: 33.4, css: 3.12 },
  '_settings.settings': {
    name: 'the page of all settings',
    js: 2.05,
    css: 2.05,
    within: '_settings',
    whole: { js: 19, css: 3.15 },
  },
  'settings_.turn-on': { name: 'the page that turns on a repository', js: 9.6, css: 4.6 },
  '_settings.settings_._level._-_section_': {
    name: 'the settings of the user and of the server',
    js: 13.4,
    css: 2.3,
    within: '_settings',
    whole: { js: 30.4, css: 3.4 },
  },
  '_settings.r._owner._repo.settings._-_section_': {
    name: 'the settings of a repository',
    js: 13.4,
    css: 2.3,
    within: '_settings',
    whole: { js: 30.4, css: 3.4 },
  },
  '_settings.o._org.settings._-_section_': {
    name: 'the settings of an organization',
    js: 13.4,
    css: 2.3,
    within: '_settings',
    whole: { js: 30.4, css: 3.4 },
  },
  login: { name: 'the page of the login', js: 3.75, css: 0.6 },
  flakes: { name: 'Flakes', js: 27.8, css: 6.1 },
  stats: { name: 'Stats', js: 20.7, css: 4.3 },
  TimeMap: { name: 'the map of time in Stats', js: 7.5, css: 2.3, within: 'stats' },
  'r._owner._repo.run': { name: 'the form that starts a pipeline', js: 18.6, css: 1.74 },
  Branches: { name: 'the branches to choose of', js: 1.12, within: 'r._owner._repo.run' },
  team: { name: 'Team', js: 22.6, css: 4.5 },
  Files: { name: 'the files of a pipeline', js: 6.75, css: 1.55, within: 'r._owner._repo.p._number' },
  TextFile: { name: 'a text file of an output', js: 4.15, css: 1.2, within: 'Files' },
  Config: { name: 'the config of a pipeline', js: 2.4, css: 2, within: 'r._owner._repo.p._number' },
  brief: { name: 'the brief for an agent', js: 3.8, within: 'r._owner._repo.p._number' },
  Restarted: { name: 'what a restart has besides', js: 1, css: 0.5, within: 'r._owner._repo.p._number' },
  Restart: { name: 'what a restart would do', js: 6, within: 'r._owner._repo.p._number' },
  DeleteLog: { name: 'the question before a log is deleted', js: 1.3, css: 0.5, within: 'r._owner._repo.p._number' },
  WhyItWaits: { name: 'why a pipeline waits for an approval', js: 1.45, css: 0.5, within: 'r._owner._repo.p._number' },
  WaitsForAgent: { name: 'why a pipeline waits for an agent', js: 1.65, css: 0.75, within: 'r._owner._repo.p._number' },
  Fields: {
    name: 'Builds, Access and Extensions in the settings',
    js: 7.1,
    css: 1.7,
    within: '_settings.r._owner._repo.settings._-_section_',
  },
  Secrets: {
    name: 'the secrets in the settings',
    js: 13.65,
    css: 1.7,
    within: '_settings.r._owner._repo.settings._-_section_',
  },
  Registries: {
    name: 'the registries in the settings',
    js: 12.8,
    css: 1.7,
    within: '_settings.r._owner._repo.settings._-_section_',
  },
  Tokens: { name: 'the tokens in the settings', js: 12.9, css: 2.7, within: '_settings.settings_._level._-_section_' },
  'cli.auth': { name: 'the page a login of the CLI opens', js: 5.05, css: 0.6 },
  Agents: {
    name: 'the agents in the settings',
    js: 18.2,
    css: 2.75,
    within: '_settings.o._org.settings._-_section_',
  },
  AgentForm: { name: 'the form of an agent', js: 3, within: 'Agents' },
  Queue: { name: 'the queue in the settings', js: 11, css: 2.4, within: '_settings.settings_._level._-_section_' },
  About: { name: 'the version in the settings', js: 1.4, css: 0.7, within: '_settings.settings_._level._-_section_' },
  Forges: {
    name: 'the forges in the settings',
    js: 13.75,
    css: 1.45,
    within: '_settings.settings_._level._-_section_',
  },
  ForgeForm: { name: 'the form of a forge', js: 5.1, within: 'Forges' },
  Repository: {
    name: 'the repository in the settings',
    js: 13.1,
    css: 1.95,
    within: '_settings.r._owner._repo.settings._-_section_',
  },
  Users: { name: 'the users in the settings', js: 14.7, css: 2.45, within: '_settings.settings_._level._-_section_' },
  Orgs: {
    name: 'the organizations in the settings',
    js: 13,
    css: 2.45,
    within: '_settings.settings_._level._-_section_',
  },
  Repos: {
    name: 'the repositories in the settings',
    js: 5.5,
    css: 2.45,
    within: '_settings.settings_._level._-_section_',
  },
  HandOver: { name: 'the repositories to hand over', js: 17.2 },
  UserForm: { name: 'the form of a user', js: 2.55, within: 'Users' },
  RegistryForm: { name: 'the form of a registry', js: 2.5, within: 'Registries' },
  SecretForm: { name: 'the form of a secret', js: 2.95, within: 'Secrets' },
  ScopeList: { name: 'the repositories to choose of', js: 1.45, css: 0.3 },
  ThemeList: { name: 'the themes to choose of', js: 0.55 },
  flap: { name: 'the bird that flaps its wings', js: 10.4 },
  tabTitle: { name: 'the title of the tab', js: 1.9 },
  JumpTo: { name: 'Jump to', js: 8.35, css: 1.35 },
  RunTip: { name: 'a run of a strip, told to a finger', js: 1.65, css: 0.46 },
  pullsLive: { name: 'the lists of pull requests, by the events', js: 1.55 },
  tabLive: { name: 'the event stream of the tab', js: 4.6 },
};

/**
 * kB of gzip of the CSS a narrow window loads besides, by the name of its file:
 * index.html or the loader of a route asks for it, beside the CSS of its part.
 */
export const NARROW_BUDGETS: Record<string, { name: string; css: number }> = {
  ShellPhone: { name: 'every page', css: 2.55 },
  ActionsPhone: { name: 'Actions', css: 0.8 },
  PullsPhone: { name: 'Pull requests', css: 1.5 },
  MainPhone: { name: 'Main', css: 0.82 },
  RunPhone: { name: 'the form that starts a pipeline', css: 0.7 },
  TeamPhone: { name: 'Team', css: 1.45 },
  PipelinePhone: { name: 'a pipeline', css: 3.7 },
  FilesPhone: { name: 'the files of a pipeline', css: 0.8 },
  PullPhone: { name: 'a pull request', css: 0.36 },
  CronsPhone: { name: 'the crons of a repository', css: 0.8 },
  CronFormPhone: { name: 'the form of a cron', css: 0.56 },
  SettingsPhone: { name: 'the settings', css: 2.2 },
  StatsPhone: { name: 'Stats', css: 0.24 },
  FlakesPhone: { name: 'Flakes', css: 0.2 },
  PipelinesPhone: { name: 'Pipelines', css: 1 },
};

export interface Sheet {
  file: string;
  name: string;
  css: number;
}

/** ShellPhone-TNtkPTmK.css → ShellPhone */
const sheetOf = (file: string) => file.replace(/-[\w-]{8}\.css$/, '');
const isNarrow = (file: string) => sheetOf(file).endsWith('Phone');

/** The CSS of narrow windows among the files, each with its budget. */
export function narrowSheets(files: readonly string[], budgets = NARROW_BUDGETS): Sheet[] {
  const sheets = files.filter(isNarrow).map((file) => {
    const budget = budgets[sheetOf(file)];
    if (!budget) throw new Error(`${file} has no budget: give it one in NARROW_BUDGETS of scripts/size-parts.ts`);
    return { file, ...budget };
  });
  const gone = Object.keys(budgets).filter((n) => !files.some((f) => sheetOf(f) === n));
  if (gone.length) throw new Error('a budget of what is not in the build: ' + gone.join(', '));
  return sheets;
}

export interface Part {
  /** of its chunk, as in BUDGETS */
  chunk: string;
  budget: Budget;
  js: string[];
  css: string[];
  /** of a route within another: with those around it */
  whole?: { js: string[]; css: string[] };
}

/** flakes-TNtkPTmK.js → flakes */
export const chunkOf = (file: string) => file.replace(/-[\w-]{8}\.js$/, '');

const imports = (code: string, form: RegExp) => [...code.matchAll(form)].map((m) => m[1]!);
const STATIC = /\b(?:from|import)\s*["'`]\.\/([^"'`]+\.js)["'`]/g;
const DYNAMIC = /\bimport\(\s*["'`]\.\/([^"'`]+\.js)["'`]\s*\)/g;

/**
 * The CSS that vite loads with a chunk: import(`./x.js`),__vite__mapDeps([0,2]), numbers of the list m.f;
 * import(`./x.js`).then(e=>e.t) when another chunk imports x too, or with a short then() of the code.
 */
function cssWith(file: string, code: Readonly<Record<string, string>>): string[] {
  const css = new Set<string>();
  for (const from of Object.values(code)) {
    const list = JSON.parse(/\bm\.f\s*=\s*(\[[^\]]*\])/.exec(from)?.[1] ?? '[]') as string[];
    for (const m of from.matchAll(
      /\bimport\(\s*["'`]\.\/([^"'`]+)["'`]\s*\)(?:\.then\([^()]*(?:\([^()]*\))?\))?\s*,\s*__vite__mapDeps\(\[([\d,]*)\]/g,
    ))
      if (m[1] === file)
        for (const n of m[2]!.split(',')) if (n && list[+n]?.endsWith('.css')) css.add(list[+n]!.replace(/^.*\//, ''));
  }
  return [...css];
}

/** The parts of a build, from the code of its chunks by file name, its CSS files and those index.html loads. */
export function partsOf(
  code: Readonly<Record<string, string>>,
  sheets: readonly string[],
  first: readonly string[],
  budgets = BUDGETS,
): Part[] {
  const files = Object.keys(code);
  const lazy = new Set(files.flatMap((f) => imports(code[f]!, DYNAMIC)));
  const entry = files.find((f) => chunkOf(f) === ENTRY && !lazy.has(f));
  if (!entry) throw new Error('the build has no chunk ' + ENTRY);
  // two chunks of one name would share a budget, and one of them pass for the other
  const named = new Map<string, string>();
  for (const f of [entry, ...lazy]) {
    const other = named.get(chunkOf(f));
    if (other && other !== f) throw new Error(`${other} and ${f} have one name, so one budget: rename one`);
    named.set(chunkOf(f), f);
  }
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
    if (!budget) throw new Error(`${file} has no budget: give it one in BUDGETS of scripts/size-parts.ts`);
    const outer = budget.within === undefined ? undefined : named.get(budget.within);
    if (budget.within !== undefined && !outer) throw new Error(`${file} is within ${budget.within}, which is no part`);
    // and what that one is within itself, if it is
    const outers: string[] = [];
    for (let o = outer; o; o = named.get(budgets[chunkOf(o)]?.within ?? '')) outers.push(o);
    const had = new Set(outers.flatMap((o) => [...load(o, shared)]));
    // loaded by another part as well, it would cost that one more than is counted here
    const nested = chunkOf(file).startsWith(budget.within + '.');
    const other =
      outer &&
      files.find((f) => !had.has(f) && !(nested && shared.has(f)) && imports(code[f]!, DYNAMIC).includes(file));
    if (other) throw new Error(`${file} is counted within ${budget.within}, but ${other} loads it too`);
    const read = [...first, ...outers.flatMap((o) => cssWith(o, code))];
    const css = file === entry ? [...first] : cssWith(file, code).filter((f) => !read.includes(f));
    if (!!css.length !== (budget.css !== undefined))
      throw new Error(
        `${file} has ${css.length ? 'CSS but no budget' : 'a budget but no CSS'}: see BUDGETS of scripts/size-parts.ts`,
      );
    if (nested !== !!budget.whole)
      throw new Error(`${file}: a route within another, and no other part, has the budget "whole" in BUDGETS`);
    const js = [...(file === entry ? shared : load(file, new Set([...shared, ...had])))];
    const around = outers.flatMap((o) => cssWith(o, code)).filter((f) => !first.includes(f));
    const whole = nested ? { js: [...had, ...js], css: [...new Set([...around, ...css])] } : undefined;
    return { chunk: chunkOf(file), budget, js, css, whole };
  });
  const counted = new Set(parts.flatMap((p) => [...p.js, ...p.css]));
  const missed = [...files, ...sheets].filter((f) => !counted.has(f));
  if (missed.length) throw new Error('in no part, so in no budget: ' + missed.join(', '));
  const gone = Object.keys(budgets).filter((c) => !named.has(c));
  if (gone.length) throw new Error('a budget of what is not in the build: ' + gone.join(', '));
  return parts;
}

/** The CSS of narrow windows in a directory, dist/. */
export const builtSheets = (dist: string) => narrowSheets(readdirSync(`${dist}/assets`));

/** The parts of the build in a directory, dist/. */
export function builtParts(dist: string): Part[] {
  const files = readdirSync(`${dist}/assets`).filter((f) => !isNarrow(f));
  const js = files.filter((f) => f.endsWith('.js'));
  const html = readFileSync(`${dist}/index.html`, 'utf8');
  return partsOf(
    Object.fromEntries(js.map((f) => [f, readFileSync(`${dist}/assets/${f}`, 'utf8')])),
    files.filter((f) => f.endsWith('.css')),
    [...html.matchAll(/\/assets\/([^"/]+\.css)"/g)].map((m) => m[1]!).filter((f) => !isNarrow(f)),
  );
}
