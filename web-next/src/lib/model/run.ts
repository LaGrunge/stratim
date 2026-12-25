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
import type { RunSearch } from './runSearch';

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
  /** a deployment: of a pipeline, so of no branch and no workflow */
  deploy?: Deploy;
}

export interface Deploy {
  pipeline: number;
  to: string;
  task: string;
}

/** What a form begins with, when nothing is changed: nothing, or the pipeline it repeats. */
export interface RunBase {
  branch?: string;
  workflow: string;
  vars: Record<string, string>;
}

export const EMPTY: RunBase = { workflow: '', vars: {} };

/** All workflows, where the pipeline repeated had one picked. */
const ALL = '*';

/** An address is seen by more people and programs than the page: what looks like a secret is not put there, rather one too many: the form tells which. */
const SECRET = /key|token|pass|pwd|secret|credential|auth|private|signature|cert/i;
export const looksSecret = (name: string) => SECRET.test(name);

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
  for (const n of s.without ?? []) vars.delete(n);
  for (const n of s.empty ?? []) vars.set(n, '');
  for (const [k, v] of Object.entries(s)) if (k.startsWith('v.') && typeof v === 'string') vars.set(k.slice(2), v);
  return {
    branch: s.branch ?? base.branch,
    workflow: s.workflow === ALL ? '' : (s.workflow ?? base.workflow),
    vars: [...vars].map(([n, v]) => newVariable(n, v)),
    ...(s.deploy && { deploy: { pipeline: s.deploy, to: s.to ?? '', task: s.task ?? '' } }),
  };
}

/** What of a form is not as it began, though it may look so: a workflow chosen, the names taken out. */
export interface Touched {
  workflow: boolean;
  vars: Set<string>;
}

export const touchedOf = (s: RunSearch): Touched => ({
  workflow: s.workflow !== undefined,
  vars: new Set(s.without),
});

/** The form with the values of a pipeline that was read after it opened: only where nobody changed anything. */
export function filled(f: RunForm, base: RunBase, touched: Touched): RunForm {
  const there = new Set(f.vars.map((v) => v.name));
  return {
    ...f,
    branch: f.branch ?? base.branch,
    workflow: touched.workflow ? f.workflow : base.workflow,
    vars: [
      ...f.vars,
      ...Object.entries(base.vars)
        .filter(([name]) => !there.has(name) && !touched.vars.has(name))
        .map(([name, value]) => newVariable(name, value)),
    ],
  };
}

/** The address is without this value: it looks like a secret, and is not that of the pipeline repeated. */
export const unsaid = ({ name, value }: Pick<Variable, 'name' | 'value'>, base: RunBase): boolean =>
  !!value && looksSecret(name) && base.vars[name] !== value;

/**
 * The address of a form: only what differs from what it begins with. naming:
 * the variable whose name is being typed, which waits: half a name does not
 * tell yet whether it is that of a secret.
 */
export function searchOf(f: RunForm, base: RunBase, from?: number, naming?: number): RunSearch {
  const { deploy } = f;
  const out: RunSearch = deploy
    ? { deploy: deploy.pipeline, to: deploy.to.trim() || undefined, task: deploy.task.trim() || undefined }
    : {
        from,
        branch: f.branch === base.branch ? undefined : f.branch,
        workflow: f.workflow === base.workflow ? undefined : f.workflow || ALL,
      };
  const left = new Set(Object.keys(base.vars));
  const empty: string[] = [];
  for (const { id, name, value } of f.vars) {
    if (!name) continue;
    left.delete(name);
    if (id === naming || base.vars[name] === value || unsaid({ name, value }, base)) continue;
    if (value) out[`v.${name}`] = value;
    else empty.push(name);
  }
  if (empty.length) out.empty = empty;
  if (left.size) out.without = [...left];
  return out;
}

/** What each variable of the form is to the branch as it was read. */
export interface Sorted {
  /** the value given for a parameter, by its name */
  given: Map<string, Variable>;
  /** those no workflow that runs declares: the steps get them all the same */
  free: Variable[];
}

export function sortVars(f: RunForm, p: RunPreview | undefined): Sorted {
  const out: Sorted = { given: new Map(), free: [] };
  const params = new Set(p?.params.map((x) => x.name));
  for (const v of f.vars) {
    if (!v.added && params.has(v.name)) out.given.set(v.name, v);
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

/** What the preview and the start are asked for: the server leaves an empty parameter to its default. */
/** The same form gives the same request, whatever was changed first in it. */
export function requestOf(f: RunForm): RunRequest {
  const vars = f.vars.filter((v) => v.name).sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
  const task = f.deploy?.task.trim();
  return {
    ...(f.deploy
      ? { deploy: { pipeline: f.deploy.pipeline, to: f.deploy.to.trim(), ...(task && { task }) } }
      : { ...(f.branch && { branch: f.branch }), ...(f.workflow && { workflow: f.workflow }) }),
    ...(vars.length && { variables: Object.fromEntries(vars.map((v) => [v.name, v.value])) }),
  };
}

/** What can be chosen: the server takes an empty value for the default, so nothing is offered only where it is that. */
export const optionsOf = (param: RunParam): string[] =>
  (param.options ?? []).filter((o) => o || (!param.default && !param.defaults && !param.required));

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
export function choices(
  p: RunPreview | undefined,
  picked: string,
  all = 'All that run by hand',
  // a workflow for other events cannot be started by hand alone
  never: readonly RunLeftOut['kind'][] = ['event', 'branch', 'other'],
): { value: string; label: string }[] {
  const some = (p?.workflows ?? [])
    .filter((w) => !w.why || !never.includes(w.why.kind) || w.name === picked)
    .map((w) => {
      const more = needs(w.name, p!.workflows);
      return { value: w.name, label: w.name + (more.length ? `, and ${list(more)}` : '') };
    });
  if (picked && !some.some((c) => c.value === picked))
    some.push({ value: picked, label: p ? `${picked}, not on this branch` : picked });
  return [{ value: '', label: all }, ...some];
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
    case 'cron':
      return want.length
        ? { text: 'only on the cron', code: want.join(' or ') }
        : { text: 'not on the cron', code: (w.except ?? []).join(' or ') };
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
