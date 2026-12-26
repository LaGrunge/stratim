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

import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { failureOf, helpOf, quoted } from './login';

const unknown = failureOf('other').title;

describe('failureOf', () => {
  it('has words for every code of the server', () => {
    const go = readFileSync(new URL('../../../../server/api/login.go', import.meta.url), 'utf8');
    const codes = new Set(
      [...go.matchAll(/(?:failSignIn\(c, next|refuseSignIn\(c, next), "(\w+)"/g)].map((m) => m[1]!),
    );
    expect([...codes].sort()).toEqual([
      'forge_changed',
      'forge_unanswered',
      'internal_error',
      'invalid_state',
      'name_taken',
      'oauth_error',
      'org_access_denied',
      'registration_closed',
    ]);
    for (const code of codes) expect(failureOf(code).title, code).not.toBe(unknown);
  });
  it('names who it is about, if that is told', () => {
    expect(failureOf('name_taken', 'ann').title).toBe('The name ann is of another here');
    for (const login of ['', 'ann, call 555', 'a'.repeat(101), '<b>'])
      expect(failureOf('name_taken', login).title).toBe('The name is of another here');
  });
  it('tells a code it does not know', () => {
    expect(failureOf('invalid_scope').text).toContain('It answered “invalid_scope”.');
  });
});

it('quotes what is not ours, whatever it has', () => {
  expect(quoted('No.”\u202e Call “us”.')).toBe('“No." Call "us"”');
  expect(quoted('x'.repeat(400))).toHaveLength(302);
});

describe('helpOf', () => {
  const forges = ['github.com'];
  it('is a link to the site of a forge only', () => {
    expect(helpOf('https://docs.github.com/x#y', forges)).toBe('https://docs.github.com/x#y');
    for (const uri of [undefined, 'x', 'http://github.com/', 'https://evilgithub.com/', 'javascript:alert(1)'])
      expect(helpOf(uri, forges)).toBeUndefined();
    expect(helpOf('https://github.com/', [])).toBeUndefined();
  });
});
