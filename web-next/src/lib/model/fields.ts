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

// How a setting of the server's registry is told and typed: the pages draw the
// settings by their types, with the words the server has for them.
import type * as G from '../api/generated';
import type { LevelSettings, SettingsPatch } from '../api/types';
import { ownIn } from './settings';

export const VISIBILITY_KEY = 'visibility';
export const APPROVAL_KEY = 'approval.required_for';

export type Spec = G.SettingSpec & { key: string };

/** The settings of a section the reader is told of, in the order of the registry. */
export const fieldsOf = (schema: G.SettingsSchema, s: LevelSettings, section: string): Spec[] =>
  (schema.settings ?? []).filter(
    (f): f is Spec => f.section === section && !!f.key && f.type !== 'map' && f.key in s.settings,
  );

/** Whether it is typed, and waits for a button; the others are picked, and hold at once. */
export const isTyped = ({ type }: Spec) => type === 'minutes' || type === 'text';

/** Whether an organization sets it too; one that is not is each repository's own. */
export const isInherited = ({ levels }: Spec) => !!levels?.some((l) => l.level === 'org');

export const isOnlyFor = (spec: Spec, level: string, who: string) =>
  spec.levels?.some((l) => l.level === level && l.change === who) ?? false;

const titleOf = (spec: Spec | undefined, value: unknown) =>
  spec?.options?.find((o) => o.value === value)?.title ?? String(value);

/** Of a list so many are named. */
const NAMED = 3;

/** A value in words; one of a kind this page does not know, as it is. */
export function wordOf(spec: Spec | undefined, value: unknown): string {
  if (value === undefined || value === null) return 'not set';
  if (typeof value === 'boolean') return value ? 'On' : 'Off';
  if (Array.isArray(value)) {
    if (!value.length) return 'none';
    const names = value.map((v) => titleOf(spec, v));
    return names.length > NAMED + 1
      ? `${names.slice(0, NAMED).join(', ')} and ${names.length - NAMED} more`
      : names.join(', ');
  }
  if (spec?.type === 'minutes') return value === 1 ? '1 minute' : `${String(value)} minutes`;
  if (value === '') return 'empty';
  return typeof value === 'object' ? 'another' : titleOf(spec, value);
}

/** What is typed, as the input has it. */
export const textOf = (value: unknown) => (value === undefined || value === null ? '' : String(value));

/** What the text sets; null: nothing here. most: the most the reader may set, if there is one. */
export function typedValue(spec: Spec, text: string, most?: number): { to?: unknown; fault?: string } {
  const t = text.trim();
  if (spec.type !== 'minutes') return { to: t === spec.default ? null : t };
  if (!t) return { fault: 'Give the minutes, or reset it to the inherited.' };
  const n = /^\d+$/.test(t) ? Number(t) : 0;
  return Number.isSafeInteger(n) && n > 0 && !(most && n > most)
    ? { to: n }
    : { fault: `Whole minutes, 1 ${most ? `to ${most}` : 'or more'}.` };
}

/** The key a refusal is about, and what is wrong in it: "timeout_minutes: want …". */
export function faultOf(message: string, keys: readonly string[]): { key?: string; fault: string } {
  const key = keys.find((k) => message.startsWith(k + ': '));
  const fault = (key ? message.slice(key.length + 2) : message)
    .replace(/, or null to inherit it$/, '')
    .replace(/^want (?=whole)/, '');
  return { key, fault };
}

/** Of the options, those with one more or less, in the order the server has them. */
export const toggled = (spec: Spec, is: readonly string[], one: string) =>
  (spec.options ?? []).map((o) => o.value!).filter((v) => (v === one ? !is.includes(v) : is.includes(v)));

/** The entries typed at once, without those there are. */
export const added = (is: readonly string[], text: string) => {
  const more = text.split(/[\s,]+/).filter((v) => v && !is.includes(v));
  return [...is, ...new Set(more)];
};

/**
 * Who changed what a change is about since it was read, in a sentence. before: what was set of it
 * then; of a change of several settings the one that is another now is named.
 */
export function meanwhile(
  now: LevelSettings,
  patch: SettingsPatch,
  before: SettingsPatch | undefined,
  schema?: G.SettingsSchema,
): string {
  const keys = Object.keys(patch);
  const set = ownIn(now, patch);
  const key = keys.find((k) => before && JSON.stringify(set[k]) !== JSON.stringify(before[k]));
  if (!key) return 'Others are changing these settings just now';
  const is = now.settings[key];
  const spec = schema?.settings?.find((f) => f.key === key) as Spec | undefined;
  const it = keys.length > 1 ? (spec?.title ?? key) : 'It';
  // a map tells of its entries
  if (!is || spec?.type === 'map' || is.entries) return `${it} was changed by somebody else meanwhile`;
  const by = `by ${is.changed?.by || 'somebody else'} meanwhile`;
  return is.own === undefined
    ? `${it} was made inherited again ${by}`
    : `${it} was set to ${wordOf(spec, is.own)} ${by}`;
}

/** The values that are asked about before they hold, by the key of their setting. */
const ASKED: Record<string, string> = { [VISIBILITY_KEY]: 'public', [APPROVAL_KEY]: 'none' };

/**
 * The setting that is asked about before the change: one of those above would hold after it and
 * does not now. pending: what is on its way.
 */
export const askedAbout = (s: LevelSettings | undefined, patch: SettingsPatch, pending: SettingsPatch = {}) =>
  Object.keys(patch).find((key) => {
    if (!(key in ASKED)) return false;
    const is = s?.settings[key];
    // it is not known what holds after it
    if (!is) return patch[key] === null || patch[key] === ASKED[key];
    const after = (of: SettingsPatch) => of[key] ?? is.inherited;
    return after(patch) === ASKED[key] && (key in pending ? after(pending) : is.value) !== ASKED[key];
  });

/** 2 of 11 repositories set their own. */
export function overridesText({ repos = 0, own = [] }: G.SettingOverrides): string {
  if (!repos) return 'No repository of it is turned on';
  if (repos === 1) return own.length ? 'Its 1 repository sets its own' : 'Its 1 repository follows';
  if (!own.length) return `All ${repos} repositories follow`;
  return `${own.length} of ${repos} repositories ${own.length === 1 ? 'sets its' : 'set their'} own`;
}

/** The text cut at the names of files in it: each second part is one. */
export const filesIn = (text: string) => text.split(/(\.\w[\w./]*[\w/])/);

/** Why a setting does nothing now, by what another one of its section is. */
export function idleWord(key: string, { settings }: LevelSettings): string | undefined {
  if (key === 'cancel_previous.default_branch') {
    const events = settings['cancel_previous.events']?.value;
    if (Array.isArray(events) && !events.includes('push')) return 'It does nothing now: Push is not picked above.';
  }
  const service = /^(extensions\.\w+)\.(only|netrc)$/.exec(key)?.[1];
  if (service && !settings[service + '.url']?.value) return 'It does nothing now: the service has no address.';
  if (key === 'approval.never_for' && settings[APPROVAL_KEY]?.value === 'none')
    return 'It does nothing now: no pipeline waits.';
  return undefined;
}

/** From when a change of these holds, and where. */
export const holdsWord = (at: 'repo' | 'org', specs: readonly Spec[]) =>
  (specs.every((f) => f.holds === 'next_pipeline') ? 'Holds from the next pipeline' : 'Holds now') +
  (at === 'org' ? ', in every repository that sets nothing itself.' : '.');

/** How many repositories a change of the organization reaches. */
export function followers(of: G.SettingOverrides | undefined): string {
  if (!of?.repos) return '';
  const n = of.repos - (of.own?.length ?? 0);
  return n === 1 ? '1 repository follows it.' : `${n || 'No'} repositories follow it.`;
}
