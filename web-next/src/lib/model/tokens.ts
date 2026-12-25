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

// The tokens of bots and agents, in words: what each may do, till when, and
// what is wrong with a new one.
import type { BotToken } from '../api/types';
import { count, dayName } from '../format';
import { clockTime, shortAgo } from '../time';
import { DAY, HOUR } from './tokensMark';

/** What a token may be allowed. */
export const SCOPES: readonly (readonly [string, string])[] = [
  ['read', 'Pipelines, logs, tests, and settings with who set them'],
  ['restart', 'Restart and cancel pipelines'],
  [
    'settings',
    'Change the settings of Pull requests and Builds, but the configuration file, where you are an admin of the repository, and the crons where you may push. Each change is in the history with the name of the token. It needs read',
  ],
];

/** How long one lives, in days. */
export const DAYS: readonly (readonly [number, string])[] = [
  [7, '7 days'],
  [30, '30 days'],
  [90, '90 days'],
  [365, '1 year'],
];

/** As the server has them. */
const NAME_MAX = 100;
const REPOS_MAX = 100;

export interface TokenDraft {
  name: string;
  scopes: readonly string[];
  /** none: all those of the user */
  repos: readonly { id: number; name: string }[];
  days: number;
}
export const newToken: TokenDraft = { name: '', scopes: ['read'], repos: [], days: 30 };

/** A scope is picked or left; settings goes with read. */
export function withScope(scopes: readonly string[], scope: string): string[] {
  const on = !scopes.includes(scope);
  const to = SCOPES.map(([s]) => s).filter((s) => (s === scope ? on : scopes.includes(s)));
  if (scope === 'settings' && on && !to.includes('read')) return ['read', ...to];
  return scope === 'read' && !on ? to.filter((s) => s !== 'settings') : to;
}

/** admin: of the server, whose token has to name its repositories. */
export function tokenFaults(d: TokenDraft, admin: boolean): Partial<Record<'name' | 'scopes' | 'repos', string>> {
  const name = d.name.trim();
  return {
    ...(!name
      ? { name: 'It needs a name, to tell it by in this list and in the history.' }
      : [...name].length > NAME_MAX && { name: `At most ${NAME_MAX} characters.` }),
    ...(!d.scopes.length && { scopes: 'Pick at least one.' }),
    ...(admin && !d.repos.length
      ? { repos: 'The token of an admin of the server has to name its repositories.' }
      : d.repos.length > REPOS_MAX && { repos: `At most ${REPOS_MAX} repositories.` }),
  };
}

/** 20 Jan of another year with it. */
const dateWord = (at: number, now: number) => {
  const d = new Date(at);
  const iso = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  return dayName(iso) + (d.getFullYear() === new Date(now).getFullYear() ? '' : ` ${d.getFullYear()}`);
};

export function endWord(t: BotToken, now: number): string {
  if (t.revoked_at) return 'revoked ' + dateWord(Date.parse(t.revoked_at), now);
  const end = Date.parse(t.expires_at);
  if (end <= now || t.status === 'expired') return 'ended ' + dateWord(end, now);
  const left = end - now;
  if (left < HOUR) return 'ends within the hour';
  if (left < 2 * DAY) return `ends in ${count(Math.floor(left / HOUR), 'hour')}`;
  return left < 14 * DAY ? `ends in ${Math.floor(left / DAY)} days` : 'ends ' + dateWord(end, now);
}

export function usedWord(t: BotToken, now: number): string {
  if (!t.last_used_at) return 'never used';
  const at = Date.parse(t.last_used_at);
  if (now - at < 7 * DAY) return 'used ' + shortAgo(t.last_used_at, now);
  return 'used ' + dateWord(at, now);
}

/** Of a call: 14:03 of today, else with its day. */
export const calledAt = (iso: string | undefined, now: number) => {
  const at = Date.parse(iso ?? '');
  if (!Number.isFinite(at)) return '';
  const day = dateWord(at, now);
  return (day === dateWord(now, now) ? '' : day + ', ') + clockTime(iso);
};

/** How long one is likely to be wanted again: as long as it was made for. */
export function daysOf(t: BotToken): number {
  const was = (Date.parse(t.expires_at) - Date.parse(t.created_at)) / DAY;
  return DAYS.find(([d]) => d >= Math.round(was))?.[0] ?? 365;
}
