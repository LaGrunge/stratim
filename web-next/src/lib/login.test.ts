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
import { loginUrl, ownAddress } from './login';

const HERE = 'https://ci.example.com';

describe('ownAddress', () => {
  // the cases of TestReturnTo of the server, and those only a browser reads so
  const cases: Record<string, Record<string, boolean>> = {
    '/': {
      '/': true,
      '/r/a/b/p/1?step=2#x': true,
      '/a%2F%2Fb': true,
      '/legacy/repos/5': true,
      '/logins': true,
      '': false,
      a: false,
      '//evil.example.com': false,
      '///evil.example.com': false,
      '/\\evil.example.com': false,
      '/\\/evil.example.com': false,
      '/\t/evil.example.com': false,
      '/\n/evil.example.com': false,
      '%20//evil.example.com': false,
      '/.//evil.example.com': false,
      '/x/..//evil.example.com': false,
      'https://evil.example.com/': false,
      'https:/evil.example.com': false,
      'https://ci.example.com/r': false,
      'javascript:alert(1)': false,
      '@evil.example.com': false,
      '/%zz': false,
      '/login?return_to=/': false,
      '/logout': false,
      '/log%6Fut': false,
      '/x/../logout/': false,
      '/authorize?forge_id=1': false,
      ['/' + 'a'.repeat(4096)]: false,
    },
    '/ci/': {
      '/ci': true,
      '/ci/': true,
      '/ci/r': true,
      '/': false,
      '/other': false,
      '/cix': false,
      '/ci/../other': false,
      '/ci/%2e%2e/other': false,
      '/ci/%2e%2e%2fother': false,
      '//ci/r': false,
      '/ci/logout': false,
    },
  };
  for (const [base, addresses] of Object.entries(cases))
    for (const [address, own] of Object.entries(addresses))
      it(`${own ? 'takes' : 'refuses'} ${JSON.stringify(address.slice(0, 40))} under ${base}`, () =>
        expect(ownAddress(address, base, HERE)).toBe(own ? address : undefined));
  it('refuses what is no text', () => expect(ownAddress(['/'], '/', HERE)).toBeUndefined());
});

describe('loginUrl', () => {
  it('leads back to the page, its query and its place', () => {
    const url = loginUrl({ pathname: '/r/a/b/p/1', search: '?step=2&q=a%26b', hash: '#L7' });
    expect(url).toBe('/login?return_to=%2Fr%2Fa%2Fb%2Fp%2F1%3Fstep%3D2%26q%3Da%2526b%23L7');
    expect(ownAddress(new URL(url, HERE).searchParams.get('return_to'), '/', HERE)).toBe(
      '/r/a/b/p/1?step=2&q=a%26b#L7',
    );
  });
  it('tells nothing of the first page', () => {
    expect(loginUrl({ pathname: '/', search: '', hash: '' })).toBe('/login');
  });
});
