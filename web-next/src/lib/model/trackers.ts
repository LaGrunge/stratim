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

// The trackers of a repository or an organization: where the tickets that pull
// requests name are, by the prefix of their keys.
import type { LevelSettings, PullView, TrackerSetting } from '../api/types';

export interface TrackerRow extends TrackerSetting {
  prefix: string;
}

export const TRACKERS_KEY = 'trackers';

/** In the order of their prefixes. */
export const trackersOf = (s: LevelSettings): TrackerRow[] =>
  Object.entries((s.settings[TRACKERS_KEY]?.entries ?? {}) as Record<string, TrackerSetting>)
    .map(([prefix, is]) => ({ prefix, ...is }))
    .sort((a, b) => (a.prefix < b.prefix ? -1 : 1));

/** Whether what the level sets is other than what it would have without that; no tracker is no links. */
export const isOther = (t: TrackerSetting) => !!t.own && (t.own.url ?? '') !== (t.inherited?.url ?? '');

/** The address in its parts: those between are where the ticket goes. */
export const addressParts = (url: string) => url.split(/(\{(?:key|number)\})/);

/** A key as the server finds one: not in a date, a version or a longer word. */
const KEY = String.raw`(?<![\p{L}\d])([A-Z][A-Z\d]{1,9})-([1-9]\d{0,6})(?![\p{L}\d]|[-.]\d)`;

export interface Typed {
  /** with {key} or {number} in it, when the text told where they go */
  url: string;
  /** of the ticket whose address it is */
  prefix?: string;
}

/**
 * What is typed as the address: that of a ticket stands for those of all its
 * tracker. Of what looks like a key it is the one of the prefix, when that is
 * given, else one in capitals, sooner one that is all of a part of the path or
 * of the query; the last, as the path may name a project before it. What
 * follows a # names a place on the page: only when there is nothing else.
 */
export function readAddress(text: string, given?: string): Typed {
  const url = text.trim();
  if (/[{}]/.test(url)) return { url };
  const host = /^https?:\/\/[^/?#]+[/?]/i.exec(url)?.[0].length ?? url.length;
  const place = url.indexOf('#');
  const found = [...url.matchAll(new RegExp(KEY, 'giu'))]
    .filter((m) => m.index >= host)
    .map((m) => ({
      key: m[0],
      prefix: m[1]!.toUpperCase(),
      capitals: m[0] === m[0].toUpperCase(),
      whole: /[/=]$/.test(url.slice(0, m.index)) && /^(?:$|[/?&#])/.test(url.slice(m.index + m[0].length)),
      inPath: !url.slice(0, m.index).includes('?'),
      inPage: place >= 0 && m.index > place,
    }));
  const before = found.filter((k) => !k.inPage);
  const it =
    before.findLast((k) => k.prefix === given) ??
    found.findLast((k) => k.prefix === given) ??
    before.findLast((k) => k.capitals && k.whole && k.inPath) ??
    before.findLast((k) => k.capitals && k.whole) ??
    before.findLast((k) => k.capitals) ??
    before.findLast((k) => k.whole) ??
    before.at(-1) ??
    found.at(-1);
  if (!it) return { url };
  // it may be named twice
  const rest = url
    .slice(host)
    .replace(new RegExp(KEY, 'giu'), (k) => (k.toUpperCase() === it.key.toUpperCase() ? '{key}' : k));
  return { url: url.slice(0, host) + rest, prefix: it.prefix };
}

/** The most an address has, as the server takes it. */
const LONGEST = 512;

export type AddressFault = 'empty' | 'scheme' | 'place' | 'long';

/** What is wrong with an address; the server tells of the rest. */
export function addressFault({ url }: Typed): AddressFault | undefined {
  if (!url) return 'empty';
  if (!/^https?:\/\/[^/]/i.test(url)) return 'scheme';
  if (!/\{(key|number)\}/.test(url)) return 'place';
  if (url.length > LONGEST) return 'long';
}

export const isPrefix = (text: string) => /^[A-Z][A-Z\d]{1,9}$/.test(text);

export const ticketUrl = (url: string, prefix: string, number: string) =>
  url.replaceAll('{key}', `${prefix}-${number}`).replaceAll('{number}', number);

export interface Named {
  prefix: string;
  /** of the open pull requests, how many name one in their title */
  pulls: number;
}

/** What looks like a ticket in the titles, and has no tracker yet: the most named first. */
export function namedIn(pulls: readonly PullView[], known: readonly string[]): Named[] {
  const count = new Map<string, number>();
  for (const p of pulls)
    for (const prefix of new Set([...p.title.matchAll(new RegExp(KEY, 'gu'))].map((m) => m[1]!)))
      if (!known.includes(prefix)) count.set(prefix, (count.get(prefix) ?? 0) + 1);
  return [...count]
    .map(([prefix, pulls]) => ({ prefix, pulls }))
    .sort((a, b) => b.pulls - a.pulls || (a.prefix < b.prefix ? -1 : 1));
}

export interface Sample {
  key: string;
  url: string;
  /** of an open pull request that names it */
  title?: string;
  number?: number;
}

/** How a ticket of the tracker will look: of an open pull request when one names it. */
export function sampleOf(pulls: readonly PullView[], prefix: string, url: string): Sample {
  for (const p of pulls) {
    const m = [...p.title.matchAll(new RegExp(KEY, 'gu'))].find((m) => m[1] === prefix);
    if (!m) continue;
    const rest = p.title.startsWith(m[0]) ? p.title.slice(m[0].length).replace(/^[\s:]+/, '') : p.title;
    return { key: m[0], url: ticketUrl(url, prefix, m[2]!), title: rest, number: p.number };
  }
  return { key: prefix + '-123', url: ticketUrl(url, prefix, '123') };
}
