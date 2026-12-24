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

// The form that starts a pipeline by hand: what it holds, its address, what of
// it is wrong, and what the server says would run, in words.
import type { RunLeftOut, RunParam, RunPreview, RunRequest, RunWorkflow } from '../api/types';

/** A variable of the form: the value of a parameter, or a free one. */
export interface Variable {
  id: number;
  name: string;
  value: string;
  /** added in the form, where its name is typed: never taken for a parameter meanwhile */
  added?: boolean;
}

export interface RunForm {
  /** undefined: the default one */
  branch?: string;
  /** '': all that run by hand */
  workflow: string;
  vars: Variable[];
}

/** What a form begins with, when nothing is changed: nothing, or the pipeline it repeats. */
export interface RunBase {
  branch?: string;
  workflow: string;
  vars: Record<string, string>;
}

export const EMPTY: RunBase = { workflow: '', vars: {} };

/** The address: a pipeline to repeat, and what differs from it or from the defaults; a variable is v.NAME. */
export type RunSearch = {
  from?: number;
  branch?: string;
  workflow?: string;
  /** the variables of `from` left out, or set to nothing */
  empty?: string[];
} & { [name: `v.${string}`]: string | undefined };

/** All workflows, where the pipeline repeated had one picked. */
const ALL = '*';

/** An address is seen by more people and programs than the page: what looks like a secret is not put there. */
const SECRET = /token|passw|secret|credential|key/i;
export const looksSecret = (name: string) => SECRET.test(name);

const text = (v: unknown): string | undefined => {
  const s = Array.isArray(v) ? v[0] : v;
  return s === undefined || s === null || s === '' ? undefined : String(s);
};

export function validateRunSearch(raw: Record<string, unknown>): RunSearch {
  const from = Number(text(raw.from));
  const empty = text(raw.empty)?.split(',').filter(Boolean);
  const out: RunSearch = {
    from: Number.isSafeInteger(from) && from > 0 ? from : undefined,
    branch: text(raw.branch),
    workflow: text(raw.workflow),
    empty: empty?.length ? empty : undefined,
  };
  for (const [k, v] of Object.entries(raw)) if (k.startsWith('v.') && k.length > 2) out[k as `v.${string}`] = text(v);
  return out;
}

let ids = 0;
export const newVariable = (name = '', value = '', added = false): Variable => ({
  id: ++ids,
  name,
  value,
  ...(added && { added }),
});

/** The form an address opens. */
export function formOf(s: RunSearch, base: RunBase): RunForm {
  const vars = new Map(Object.entries(base.vars));
  for (const n of s.empty ?? []) if (!vars.delete(n)) vars.set(n, '');
  for (const [k, v] of Object.entries(s)) if (k.startsWith('v.') && typeof v === 'string') vars.set(k.slice(2), v);
  return {
    branch: s.branch ?? base.branch,
    workflow: s.workflow === ALL ? '' : (s.workflow ?? base.workflow),
    vars: [...vars].map(([n, v]) => newVariable(n, v)),
  };
}

/** The address of a form: only what differs from what it begins with. */
export function searchOf(f: RunForm, base: RunBase, from?: number): RunSearch {
  const out: RunSearch = {
    from,
    branch: f.branch === base.branch ? undefined : f.branch,
    workflow: f.workflow === base.workflow ? undefined : f.workflow || ALL,
  };
  const left = new Set(Object.keys(base.vars));
  const empty: string[] = [];
  for (const { name, value } of f.vars) {
    if (!name) continue;
    left.delete(name);
    if (looksSecret(name) || base.vars[name] === value) continue;
    if (value) out[`v.${name}`] = value;
    else empty.push(name);
  }
  empty.push(...left);
  if (empty.length) out.empty = empty;
  return out;
}

/** What each variable of the form is to the branch as it was read. */
export interface Sorted {
  /** the value given for a parameter, by its name */
  given: Map<string, Variable>;
  /** those no workflow declares: the steps get them all the same */
  free: Variable[];
  /** parameters of a branch chosen before that this one does not have */
  gone: Variable[];
  /** parameters of the branch that the workflow picked does not take: kept, not sent */
  idle: Variable[];
}

/** seen: the parameters told of each branch so far, whatever was picked. */
export function sortVars(
  f: RunForm,
  p: RunPreview | undefined,
  seen: ReadonlyMap<string, ReadonlySet<string>>,
): Sorted {
  const out: Sorted = { given: new Map(), free: [], gone: [], idle: [] };
  const params = new Set(p?.params.map((x) => x.name));
  const here = p && seen.get(p.branch);
  for (const v of f.vars) {
    if (v.added) out.free.push(v);
    else if (params.has(v.name)) out.given.set(v.name, v);
    else if (here?.has(v.name)) out.idle.push(v);
    // a file that cannot be read may declare it
    else if (p && !unread(p) && [...seen.values()].some((names) => names.has(v.name))) out.gone.push(v);
    else out.free.push(v);
  }
  return out;
}

/** Some file of the branch was not read: it may declare more. */
export const unread = (p: RunPreview): boolean =>
  p.no_config || !p.workflows.length || p.workflows.some((w) => w.state === 'unread');

/** What is wrong with the variables, by the id of one or the name of a parameter; anything in it keeps the form from starting. */
export function varFaults(s: Sorted, p: RunPreview | undefined): Map<number | string, string> {
  const out = new Map<number | string, string>();
  for (const param of p?.params ?? []) {
    const value = s.given.get(param.name)?.value ?? '';
    if (value && param.options && !param.options.includes(value))
      out.set(param.name, `${value} is not one of ${param.options.join(', ')}.`);
    else if (!value && param.required) out.set(param.name, 'It has no default: choose one.');
  }
  for (const v of s.gone)
    out.set(v.id, `${p?.branch ?? 'The branch'} has no parameter ${v.name}${v.value && ` (it was ${v.value})`}.`);
  const names = new Set(p?.params.map((x) => x.name));
  for (const v of s.free) {
    if (!v.name) {
      if (v.value) out.set(v.id, 'It needs a name.');
    } else if (/[\s=]/.test(v.name)) out.set(v.id, 'A name has no spaces and no =.');
    else if (names.has(v.name))
      out.set(
        v.id,
        p!.params.some((x) => x.name === v.name) ? 'It is one of the parameters above.' : 'It is there twice.',
      );
    names.add(v.name);
  }
  return out;
}

/** What is asked of the server before the start: all that has a value, whoever takes it. */
export const askOf = (f: RunForm): RunRequest => ({
  branch: f.branch,
  workflow: f.workflow || undefined,
  variables: Object.fromEntries(f.vars.filter((v) => v.name && v.value).map((v) => [v.name, v.value])),
});

/** What is sent: an empty parameter is left to its default. */
export function requestOf(f: RunForm, s: Sorted): RunRequest {
  const variables: Record<string, string> = {};
  for (const [name, v] of s.given) if (v.value) variables[name] = v.value;
  for (const v of [...s.free, ...s.gone]) if (v.name) variables[v.name] = v.value;
  return {
    ...(f.branch && { branch: f.branch }),
    ...(f.workflow && { workflow: f.workflow }),
    ...(Object.keys(variables).length && { variables }),
  };
}

/** Whether a parameter has another value than its default. */
export const isSet = (param: RunParam, value: string | undefined): boolean =>
  !!value && (!!param.defaults || value !== param.default);

/** What stands without a value. */
export function defaultWords(param: RunParam): string {
  if (param.defaults) return param.defaults.map((d) => `${d.default || 'nothing'} in ${d.workflow}`).join(', ');
  return param.default || 'nothing';
}

const list = (names: readonly string[], last = 'and') =>
  names.length < 2 ? (names[0] ?? '') : `${names.slice(0, -1).join(', ')} ${last} ${names.at(-1)}`;

/** The workflows that come along with one, by what each waits for. */
export function needs(name: string, workflows: readonly RunWorkflow[]): string[] {
  const after = new Map(workflows.map((w) => [w.name, w.after ?? []]));
  const out = new Set<string>();
  const add = (n: string) => {
    for (const x of after.get(n) ?? []) {
      if (x === name || out.has(x)) continue;
      out.add(x);
      add(x);
    }
  };
  add(name);
  return workflows.map((w) => w.name).filter((n) => out.has(n));
}

/** The choices of what to run: all, and each that can run by hand, with what comes along. */
export function choices(p: RunPreview | undefined, picked: string): { value: string; label: string }[] {
  const some = (p?.workflows ?? [])
    .filter((w) => !w.why || !['event', 'branch', 'other'].includes(w.why.kind) || w.name === picked)
    .map((w) => {
      const more = needs(w.name, p!.workflows);
      return { value: w.name, label: w.name + (more.length ? `, and ${list(more)}` : '') };
    });
  if (picked && !some.some((c) => c.value === picked))
    some.push({ value: picked, label: p ? `${picked}, not on this branch` : picked });
  return [{ value: '', label: 'All that run by hand' }, ...some];
}

/** The workflow picked does not run, or is not there. */
export function pickedFault(p: RunPreview): string | undefined {
  if (!p.workflow || !p.workflows.length) return;
  const w = p.workflows.find((x) => x.name === p.workflow);
  if (!w) return `${p.branch} has no workflow ${p.workflow}.`;
  if (w.state === 'left_out') return `${p.workflow} does not run as it is asked for now.`;
}

const EVENTS: Record<string, string> = {
  push: 'pushes',
  pull_request: 'pull requests',
  pull_request_closed: 'closed pull requests',
  pull_request_metadata: 'changes of a pull request',
  tag: 'tags',
  release: 'releases',
  deployment: 'deployments',
  cron: 'crons',
  manual: 'starts by hand',
};

/** Why a workflow is left out: words, and the expression they end with. */
export function whyWords(w: RunLeftOut | undefined): { text: string; code?: string } {
  const want = w?.want ?? [];
  switch (w?.kind) {
    case 'event':
      return { text: `only on ${list(want.map((e) => EVENTS[e] ?? e)) || 'other events'}` };
    case 'branch':
      return { text: want.length ? `only on ${list(want)}` : `not on ${list(w.except ?? [], 'or')}` };
    case 'evaluate':
      return { text: 'only if', code: want.join(' or ') };
    case 'needs':
      return { text: `it needs ${list(want)}` };
    default:
      return { text: 'its conditions are not met' };
  }
}

/** The workflows left out, those of one reason together. */
export function leftOut(p: RunPreview): { names: string[]; text: string; code?: string }[] {
  const out = new Map<string, { names: string[]; text: string; code?: string }>();
  for (const w of p.workflows) {
    if (w.state !== 'left_out') continue;
    const why = whyWords(w.why);
    const key = `${why.text} ${why.code ?? ''}`;
    const same = out.get(key);
    if (same) same.names.push(w.name);
    else out.set(key, { names: [w.name], ...why });
  }
  return [...out.values()];
}

export const running = (p: RunPreview): RunWorkflow[] => p.workflows.filter((w) => w.state === 'runs');
export const errorsOf = (p: RunPreview) => (p.errors ?? []).filter((e) => !e.is_warning);

/** The conclusion of an answer. */
export type Verdict = 'starts' | 'errors' | 'nothing' | 'no_config';
export function verdict(p: RunPreview): Verdict {
  if (p.starts) return 'starts';
  if (p.no_config) return 'no_config';
  return errorsOf(p).length && !pickedFault(p) ? 'errors' : 'nothing';
}

export const count = (n: number) => `${n} workflow${n === 1 ? '' : 's'}`;

/** What the variables given changed in what runs: +a, −b. */
export function change(base: RunPreview | undefined, p: RunPreview): string {
  if (!base) return '';
  const was = running(base).map((w) => w.name);
  const is = running(p).map((w) => w.name);
  const diff = [
    ...is.filter((n) => !was.includes(n)).map((n) => '+' + n),
    ...was.filter((n) => !is.includes(n)).map((n) => '−' + n),
  ];
  return diff.length > 2 ? `${diff.slice(0, 2).join(', ')} and ${diff.length - 2} more` : diff.join(', ');
}

/** The variables that are not as by default, in a word or two. */
export function setWords(s: Sorted, p: RunPreview | undefined): string {
  const params = (p?.params ?? []).filter((x) => isSet(x, s.given.get(x.name)?.value)).map((x) => x.name);
  const names = [...params, ...s.free.filter((v) => v.name).map((v) => v.name)];
  if (!names.length) return '';
  return names.length > 2 ? `${names.length} variables set` : `${list(names)} set`;
}

/** The page of a file at a commit, where the forge's addresses are known: GitHub's. */
export function fileUrl(p: RunPreview, file: string | undefined): string | undefined {
  if (!file || !p.commit_url || !/^https:\/\/github\.[^/]*\//.test(p.commit_url)) return;
  if (!/\.(ya?ml|jsonnet)$/.test(file)) return;
  return (
    p.commit_url.replace(/\/commit\/[^/]+$/, `/blob/${p.commit}/`) + file.split('/').map(encodeURIComponent).join('/')
  );
}

/** Branches with the text in their name, those that begin with it first. */
export function findBranches(all: readonly string[], find: string, max: number): { shown: string[]; found: number } {
  const f = find.trim().toLowerCase();
  if (!f) return { shown: all.slice(0, max), found: all.length };
  const hits = all.filter((b) => b.toLowerCase().includes(f));
  const begins = (b: string) => (b.toLowerCase().startsWith(f) ? 0 : 1);
  return { shown: hits.sort((a, b) => begins(a) - begins(b)).slice(0, max), found: hits.length };
}
