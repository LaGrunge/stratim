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
import { loginUrl, ownAddress } from './login';

const HERE = 'https://ci.example.com';
const cases = JSON.parse(
  readFileSync(new URL('../../../server/api/testdata/return-to.json', import.meta.url), 'utf8'),
) as Record<string, { own: string[]; refused: string[] }>;

describe('ownAddress', () => {
  for (const [root, { own, refused }] of Object.entries(cases)) {
    const base = root + '/';
    it.each(own)(`takes %j under ${base}`, (address) => {
      expect(ownAddress(address, base)).toBe(address);
      expect(new URL(address, HERE).origin).toBe(HERE);
    });
    it.each([...refused, base + 'a'.repeat(4096)])(`refuses %j under ${base}`, (address) =>
      expect(ownAddress(address, base)).toBeUndefined(),
    );
  }
  it('refuses what is no text', () => expect(ownAddress(['/'], '/')).toBeUndefined());
});

describe('loginUrl', () => {
  it('leads back to the page, its query and its place', () => {
    const url = loginUrl({ pathname: '/r/a/b/p/1', search: '?step=2&q=a%26b', hash: '#L7' });
    expect(url).toBe('/login?return_to=%2Fr%2Fa%2Fb%2Fp%2F1%3Fstep%3D2%26q%3Da%2526b%23L7');
    expect(ownAddress(new URL(url, HERE).searchParams.get('return_to'), '/')).toBe('/r/a/b/p/1?step=2&q=a%26b#L7');
  });
  it('tells nothing of the first page', () => {
    expect(loginUrl({ pathname: '/', search: '', hash: '' })).toBe('/login');
  });
});
