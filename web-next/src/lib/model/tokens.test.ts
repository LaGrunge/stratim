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

import { describe, expect, it } from 'vitest';
import type { BotToken } from '../api/types';
import { daysOf, endWord, newToken, tokenFaults, usedWord, withScope } from './tokens';
import { endsSoon, isLive, tokensMark } from './tokensMark';

const NOW = new Date(2026, 11, 25, 12).getTime();
const HOUR = 3600_000;
const DAY = 24 * HOUR;
const iso = (ms: number) => new Date(NOW + ms).toISOString();
const token = (t: Partial<BotToken> = {}): BotToken => ({
  id: 1,
  name: 'a',
  prefix: 'stb_a',
  scopes: ['read'],
  repo_ids: [2],
  status: 'active',
  created_at: iso(-20 * DAY),
  expires_at: iso(10 * DAY),
  ...t,
});

describe('withScope', () => {
  it('keeps the order, and settings with read', () => {
    expect(withScope(['restart'], 'read')).toEqual(['read', 'restart']);
    expect(withScope([], 'settings')).toEqual(['read', 'settings']);
    expect(withScope(['read', 'restart', 'settings'], 'read')).toEqual(['restart']);
    expect(withScope(['read', 'settings'], 'settings')).toEqual(['read']);
  });
});

describe('tokenFaults', () => {
  it('wants a name, a right, and the repositories of an admin', () => {
    expect(tokenFaults({ ...newToken, name: ' ' }, false)).toHaveProperty('name');
    expect(tokenFaults({ ...newToken, name: 'a' }, false)).toEqual({});
    expect(tokenFaults({ ...newToken, name: '😀'.repeat(100) }, false)).toEqual({});
    expect(tokenFaults({ ...newToken, name: 'a'.repeat(101) }, false)).toHaveProperty('name');
    expect(tokenFaults({ ...newToken, name: 'a', scopes: [] }, false)).toHaveProperty('scopes');
    expect(tokenFaults({ ...newToken, name: 'a' }, true)).toHaveProperty('repos');
    const repos = Array.from({ length: 101 }, (_, id) => ({ id, name: String(id) }));
    expect(tokenFaults({ ...newToken, name: 'a', repos: repos.slice(1) }, true)).toEqual({});
    expect(tokenFaults({ ...newToken, name: 'a', repos }, true)).toHaveProperty('repos');
  });
});

describe('the end of a token', () => {
  it.each([
    [{ expires_at: iso(HOUR / 2) }, 'ends within the hour'],
    [{ expires_at: iso(HOUR) }, 'ends in 1 hour'],
    [{ expires_at: iso(2 * DAY - 1) }, 'ends in 47 hours'],
    [{ expires_at: iso(2 * DAY) }, 'ends in 2 days'],
    [{ expires_at: iso(14 * DAY - 1) }, 'ends in 13 days'],
    [{ expires_at: iso(26 * DAY) }, /^ends .*20.* 2027$/],
    [{ expires_at: iso(-DAY) }, /^ended .*24/],
    [{ expires_at: iso(DAY), revoked_at: iso(-DAY) }, /^revoked .*24/],
  ])('%j is told', (t, word) => {
    expect(endWord(token(t), NOW)).toMatch(word);
  });

  it('is soon within a week, or in the last quarter of a short life', () => {
    const long = { created_at: iso(-60 * DAY) };
    expect(endsSoon(token({ ...long, expires_at: iso(7 * DAY - 1) }), NOW)).toBe(true);
    expect(endsSoon(token({ ...long, expires_at: iso(7 * DAY) }), NOW)).toBe(false);
    // of 7 days, just made
    expect(endsSoon(token({ created_at: iso(0), expires_at: iso(7 * DAY) }), NOW)).toBe(false);
    expect(endsSoon(token({ created_at: iso(-6 * DAY), expires_at: iso(DAY) }), NOW)).toBe(true);
    // another has its place already
    expect(endsSoon(token({ expires_at: iso(DAY), renewed_by: 7 }), NOW)).toBe(false);
    expect(endsSoon(token({ expires_at: iso(-DAY) }), NOW)).toBe(false);
  });

  it('is there though the list was read before it', () => {
    expect(isLive(token({ expires_at: iso(-1) }), NOW)).toBe(false);
    expect(isLive(token({ status: 'revoked' }), NOW)).toBe(false);
    expect(isLive(token(), NOW)).toBe(true);
  });
});

it('a use is told', () => {
  expect(usedWord(token(), NOW)).toBe('never used');
  expect(usedWord(token({ last_used_at: iso(-4 * 60_000) }), NOW)).toBe('used 4m ago');
  expect(usedWord(token({ last_used_at: iso(-10 * DAY) }), NOW)).toMatch(/^used .*15/);
});

it('a token is renewed for as long as it was made for', () => {
  const of = (days: number) => daysOf(token({ created_at: iso(0), expires_at: iso(days * DAY) }));
  expect([1, 7, 30, 31, 90, 365].map(of)).toEqual([7, 7, 30, 90, 90, 365]);
});

it('the section tells how many work, or how many end soon', () => {
  const soon = token({ expires_at: iso(DAY) });
  expect(tokensMark(undefined, NOW)).toBeUndefined();
  expect(tokensMark([token({ status: 'revoked' })], NOW)).toBeUndefined();
  expect(tokensMark([token(), token()], NOW)).toEqual({ text: '2', plain: true });
  expect(tokensMark([token(), soon], NOW)).toEqual({ text: '1 ends soon', warn: true });
  expect(tokensMark([soon, soon], NOW)).toEqual({ text: '2 end soon', warn: true });
});
