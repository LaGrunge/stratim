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

// What is set by name in words, and as it is typed. Apart from held.ts, which
// every page of the settings reads for the count.
import type { SecretUnsure } from '../api/types';
import { inPath, joined, sameName, type Held, type Registry, type Secret, type Source } from './held';
import { repoParams } from './pipelines';
import type { Level } from './settings';

/** Where it is set, in words; org: the organization of the repository. */
export const placeWord = (source: Source, org: string) =>
  ({ repo: 'the repository', org, server: 'the server', server_file: 'the file of the server' })[source];

/** The organization a repository has its secrets of; of the other levels it is themselves. */
export const orgOf = (level: Level, name: string) => (level === 'repo' ? repoParams(name).owner : name);

/** Those it hides, in words. */
export const hidesWord = (h: Held, org: string) =>
  h.hides.length ? `instead of ${joined(h.hides.map((s) => placeWord(s, org)))}` : '';

export const EVENTS: readonly (readonly [string, string])[] = [
  ['push', 'Push'],
  ['tag', 'Tag'],
  ['release', 'Release'],
  ['pull_request', 'Pull request'],
  ['deployment', 'Deploy'],
  ['cron', 'Cron'],
  ['manual', 'Manual'],
];
const spoken = (event: string) => event.replaceAll('_', ' ');
const eventWord = (event: string) => (EVENTS.find(([e]) => e === event)?.[1] ?? spoken(event)).toLowerCase();

/** The events to pick of: also those a secret has that are not among the usual. */
export const eventsOf = (has: readonly string[]): (readonly [string, string])[] => [
  ...EVENTS,
  ...has
    .filter((e) => !EVENTS.some(([known]) => known === e))
    .map((e) => [e, spoken(e)[0]!.toUpperCase() + spoken(e).slice(1)] as const),
];

const inOrder = (events: readonly string[]) =>
  eventsOf(events)
    .map(([e]) => e)
    .filter((e) => events.includes(e));

export const eventsWord = (events: readonly string[]) =>
  EVENTS.every(([e]) => events.includes(e)) ? 'every event' : inOrder(events).map(eventWord).join(', ');

/** Workflows a row names. */
const NAMED = 3;

/** Who asks for it, in a row: the workflows by their names. main: the default branch, which goes without saying. */
export function askedWord({ asked, by }: Secret, main?: string): string {
  if (!asked) return '';
  if (asked === 'unknown') return 'not known who asks for it';
  if (asked === 'no') return 'nobody asks for it';
  const here = by.filter((b) => b.branch === main);
  const told = here.length ? here : by;
  const names = joined([...new Set(told.map((b) => b.workflow))], NAMED);
  // what only another branch has may be of a branch that is left
  return names + (here.length ? '' : ` on ${joined([...new Set(told.map((b) => b.branch))], 2)}`);
}

/** Who asks for it by the branch, the default one first. */
export function askedOn({ by }: Secret): { branch: string; workflows: string[] }[] {
  const on = new Map<string, string[]>();
  for (const { branch, workflow } of by) on.set(branch, [...(on.get(branch) ?? []), workflow]);
  return [...on].map(([branch, workflows]) => ({ branch, workflows }));
}

/** Why more steps may ask for a secret than are told. */
export function unsureWord({ reason, branch = 'the default branch' }: SecretUnsure): string {
  switch (reason) {
    case 'not_read':
      return `no pipeline has read the files on ${branch} yet`;
    case 'variables':
      return `the files on ${branch} read the variables of a run`;
    case 'names':
      return `a step on ${branch} makes the name of a secret of variables`;
    case 'broken':
      return `some of the files on ${branch} could not be read`;
    case 'extension':
      return 'an extension gives the files of each pipeline';
    case 'branches':
      return 'there are more branches than are looked at';
    default:
      return 'not all files could be read';
  }
}

/** A secret as it is typed. */
export interface SecretDraft {
  name: string;
  value: string;
  events: readonly string[];
  /** as typed, one after another */
  images: string;
  note: string;
}

/** What of it is told by the server, and compared; the value is not. */
export type Fields = Record<string, unknown>;

export const secretFields = ({ events, images, note }: Pick<Secret, 'events' | 'images' | 'note'>): Fields => ({
  events: inOrder(events),
  images: [...images],
  note,
});

export const listed = (images: string) => images.split(/[\s,]+/).filter(Boolean);
export const draftFields = (d: SecretDraft) => secretFields({ ...d, images: listed(d.images) });

/** The form of one's own, of another one to hide an inherited one, or of a new one. */
export const secretDraft = (of?: Secret, name = ''): SecretDraft => ({
  name: of?.name ?? name,
  value: '',
  events: of?.events ?? ['push'],
  images: of?.images.join(', ') ?? '',
  note: of?.mine ? of.note : '',
});

/** What the server takes for the name of an image: a repository, perhaps with its host, tag and digest. */
const IMAGE = /^([\w.-]+(:\d+)?\/)?([\w.-][\w./-]*\/)?[\w.-]+(:[\w-]+)?(@sha256:[a-f\d]{64})?$/;

const valueFault = (value: string, fresh: boolean) =>
  value ? !value.trim() && { value: 'It is nothing but white space.' } : fresh && { value: 'It needs a value.' };
/** A line that was copied with its end: rarely meant. Of several, as those of a key, the last one has it too. */
export const endsLine = (value: string) => /^[^\r\n]*\S[^\r\n]*\r?\n$/.test(value);

/** What is wrong with a field of it, by the field. fresh: it is new, so it needs a value. */
export function secretFaults(d: SecretDraft, fresh: boolean): Partial<Record<keyof SecretDraft, string>> {
  const image = listed(d.images).find((i) => !IMAGE.test(i));
  return {
    ...(!d.name.trim() && { name: 'It needs a name: steps ask for it by that.' }),
    ...(!inPath(d.name.trim()) && { name: 'It cannot be named “.” or “..”.' }),
    ...valueFault(d.value, fresh),
    ...(!d.events.length && { events: 'Pick one at least: without any, no pipeline gets it.' }),
    ...(image && { images: `“${image}” is not the name of an image.` }),
  };
}

/** The login of a registry as it is typed. */
export interface RegistryDraft {
  address: string;
  username: string;
  password: string;
}

export const registryFields = ({ username }: Pick<Registry, 'username'>): Fields => ({ username });
export const registryDraft = (of?: Registry): RegistryDraft => ({
  address: of?.name ?? '',
  username: of?.mine ? of.username : '',
  password: '',
});

/** What the name of an image may begin with, but for one of Docker Hub: a host with a dot or a port. */
const HOST = /^(localhost|\[[a-f\d:]+\]|[a-z\d-]+(\.[a-z\d-]+)+|[a-z\d-]+(?=:))(:\d+)?$/i;
/** Whether an image can be of the address: none is of one with a scheme or a path. */
export const hasImages = (address: string) => HOST.test(address);

export function registryFaults(d: RegistryDraft, fresh: boolean): Partial<Record<keyof RegistryDraft, string>> {
  const address = d.address.trim();
  return {
    // one that is there may have an address of old
    ...(fresh &&
      !hasImages(address) && {
        address: address
          ? 'No image is of this address. Write the host as it stands before the name of an image, without https:// and a path.'
          : 'It needs an address: the host before the name of an image.',
      }),
    ...(!d.username.trim() && { username: 'It needs a login.' }),
    ...(d.password
      ? !d.password.trim() && { password: 'It is nothing but white space.' }
      : fresh && { password: 'It needs a password.' }),
  };
}

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

/** The fields that differ. */
export const changedIn = (from: Fields, to: Fields): string[] =>
  Object.keys(to).filter((key) => !same(from[key], to[key]));

/** What the address after # names: one, or a field of it, whose form is to be open. */
export interface Aim {
  name?: string;
  field?: string;
  /** there is none of that name */
  gone?: string;
}

/** names, fields: those there are. */
export function aimOf(hash: string, names: readonly string[], fields: readonly string[]): Aim | undefined {
  let text = hash;
  try {
    text = decodeURIComponent(hash);
  } catch {
    // as it is
  }
  if (!text) return undefined;
  const name = (n: string) => names.find((x) => sameName(x, n));
  const whole = name(hash) ?? name(text);
  if (whole) return { name: whole };
  const at = text.lastIndexOf('/');
  const field = text.slice(at + 1);
  if (at < 0 || !fields.includes(field)) return { gone: text };
  const called = text.slice(0, at);
  const of = name(called);
  return of ? { name: of, field } : { gone: called };
}
