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
import type { Forge } from '../api/types';
import {
  appsUrl,
  bodyOf,
  cleanUrl,
  draftOf,
  faultsOf,
  fieldsOf,
  hostOf,
  KIND_LIST,
  movedBy,
  lacksWord,
  nowWord,
  secretsOf,
  typedOf,
  usesWord,
  withKind,
  type ForgeDraft,
} from './forges';

const forge = (to: Partial<Forge> = {}): Forge => ({
  id: 2,
  type: 'github',
  url: 'https://github.com',
  client_id: 'id',
  has_secret: true,
  skip_verify: false,
  orgs: [],
  options: { 'merge-ref': true, 'public-only': false },
  has_git_password: false,
  from_env: false,
  repos: 0,
  users: 0,
  ...to,
});
const dc = (to: Partial<Forge> = {}) =>
  forge({
    type: 'bitbucket-dc',
    url: 'https://git.example.com',
    options: { 'git-username': 'robot', 'oauth-enable-project-admin-scope': false },
    has_git_password: true,
    ...to,
  });
const draft = (to: Partial<ForgeDraft> = {}): ForgeDraft => ({ ...draftOf(), client: 'id', secret: 's', ...to });

it('tells a forge by its address and what is of it', () => {
  expect(hostOf(forge({ url: 'https://git.example.com/root/' }))).toBe('git.example.com/root');
  expect(hostOf(forge({ type: 'bitbucket', url: '' }))).toBe('bitbucket.org');
  expect(hostOf(forge({ type: 'addon', url: '' }))).toBe('Addon');
  expect(usesWord({ repos: 1, users: 3 })).toBe('1 repository and 3 users');
  expect(usesWord({ repos: 0, users: 1 })).toBe('1 user');
  expect(usesWord({ repos: 0, users: 0 })).toBe('');
});

it('tells what a forge does not work without', () => {
  expect(lacksWord(forge())).toBe('');
  expect(lacksWord(forge({ client_id: '' }))).toContain('no client ID');
  expect(lacksWord(forge({ has_secret: false }))).toContain('no client secret');
  expect(lacksWord(dc())).toBe('');
  expect(lacksWord(dc({ has_git_password: false }))).toContain('no login for git');
  expect(lacksWord(dc({ options: { 'git-username': 'robot' } }))).toContain('saved anew');
  expect(lacksWord(forge({ type: 'addon', client_id: '', options: {} }))).toContain('no program');
});

it('is typed as it is stored, for each kind', () => {
  for (const f of [
    forge(),
    forge({ type: 'gitlab', url: 'https://gitlab.com', options: {}, orgs: ['a/b', 'c'], skip_verify: true }),
    forge({ type: 'bitbucket', url: 'https://bitbucket.org', options: {} }),
    forge({ type: 'addon', client_id: '', options: { executable: '/bin/forge' } }),
    dc({ oauth_host: 'https://public.example.com' }),
  ])
    expect(typedOf(draftOf(f))).toEqual(fieldsOf(f));
});

it('has an address with its scheme and no slash at the end', () => {
  expect(cleanUrl('gitea', ' git.example.com/ ')).toBe('https://git.example.com');
  expect(cleanUrl('gitea', 'http://git.example.com:3000//')).toBe('http://git.example.com:3000');
  // it begins as a scheme does
  expect(cleanUrl('gitea', 'http.example.com')).toBe('https://http.example.com');
  expect(cleanUrl('gitea', ' ')).toBe('');
  expect(typedOf(draft({ url: 'git.example.com', oauth_host: 'https://git.example.com/' })).oauth_host).toBe('');
});

it('leaves an address that says the same as it is stored', () => {
  const was = forge({ type: 'gitea', url: 'https://git.example.com/', oauth_host: undefined, options: {} });
  expect(typedOf(draftOf(was), was).url).toBe('https://git.example.com/');
  expect(movedBy({ ...draftOf(was), url: 'git.example.com', oauth_host: 'https://git.example.com' }, was)).toEqual([]);
  const cloud = forge({ type: 'bitbucket', url: '', options: {} });
  expect(typedOf(draftOf(cloud), cloud).url).toBe('');
  expect(movedBy(draftOf(cloud), cloud)).toEqual([]);
});

it('changes the address with the kind only while nobody typed one', () => {
  expect(withKind(draft(), 'gitlab')).toEqual({ type: 'gitlab', url: 'https://gitlab.com' });
  expect(withKind(draft(), 'gitea')).toEqual({ type: 'gitea', url: '' });
  expect(withKind(draft({ url: 'git.example.com' }), 'gitlab')).toEqual({ type: 'gitlab' });
});

describe('what is sent', () => {
  it('has the options of its kind, and those nobody here knows', () => {
    const stored = fieldsOf(forge({ options: { 'merge-ref': true, 'public-only': false, later: 1 } }));
    expect(bodyOf(stored)).toEqual({
      type: 'github',
      url: 'https://github.com',
      client: 'id',
      oauth_host: '',
      skip_verify: false,
      orgs: [],
      additional_options: { 'merge-ref': true, 'public-only': false, later: 1 },
    });
    expect(bodyOf({ ...stored, type: 'gitea' }).additional_options).toEqual({ later: 1 });
  });
  it('has a secret only when one is typed', () => {
    expect(secretsOf(draft({ secret: '' }))).toEqual({});
    const d = draft({ type: 'bitbucket-dc', secret: ' s ', gitPassword: 'p', 'git-username': 'robot' });
    expect(bodyOf(typedOf(d), secretsOf(d))).toMatchObject({
      oauth_client_secret: 's',
      additional_options: { 'git-username': 'robot', 'git-password': 'p', 'oauth-enable-project-admin-scope': false },
    });
    // typed for a kind that was picked before
    expect(secretsOf({ ...d, type: 'addon' })).toEqual({});
  });
});

describe('what is wrong with it', () => {
  it('needs all that a new one does not work without', () => {
    expect(Object.keys(faultsOf({ ...draftOf(), url: '' }))).toEqual(['url', 'client', 'secret']);
    expect(faultsOf(draft())).toEqual({});
    expect(Object.keys(faultsOf(draft({ type: 'bitbucket-dc' })))).toEqual(['git-username', 'gitPassword']);
    expect(Object.keys(faultsOf(draft({ type: 'addon', client: '', secret: '' })))).toEqual(['executable']);
    expect(faultsOf(draft({ type: 'bitbucket', url: '' }))).toEqual({});
  });
  it('keeps the secrets that are stored only for the same forge', () => {
    const was = dc({ oauth_host: 'https://login.example.com' });
    expect(faultsOf(draftOf(was), was)).toEqual({});
    expect(faultsOf({ ...draftOf(was), client: 'other', orgs: 'a', 'git-username': 'other' }, was)).toEqual({});
    for (const [by, to] of [
      ['type', { type: 'gitea' }],
      ['url', { url: 'https://other.example.com' }],
      ['url', { url: 'http://git.example.com' }],
      ['oauth_host', { oauth_host: 'https://other.example.com' }],
      ['oauth_host', { oauth_host: '' }],
    ] as const) {
      const d = { ...draftOf(was), ...to };
      expect(movedBy(d, was), JSON.stringify(to)).toEqual([by]);
      expect(faultsOf(d, was).secret).toContain('Type it again');
      if (by !== 'type') expect(faultsOf(d, was).gitPassword).toContain('Type it again');
      expect(faultsOf({ ...d, secret: 's', gitPassword: 'p', moved: true }, was)).toEqual({});
    }
    const loose = forge({ skip_verify: true });
    expect(movedBy({ ...draftOf(forge()), skip_verify: true }, forge())).toEqual(['skip_verify']);
    expect(faultsOf({ ...draftOf(forge()), skip_verify: true }, forge()).secret).toContain('Type it again');
    expect(movedBy({ ...draftOf(loose), skip_verify: false }, loose)).toEqual([]);
    expect(faultsOf(draftOf(forge()), forge({ has_secret: false })).secret).toContain('It needs');
    expect(faultsOf(draft({ secret: ' ' }), forge()).secret).toContain('white space');
  });
  it('tells what is no address', () => {
    for (const url of ['a b', 'https://', 'https://u:p@git.example.com', 'git.example.com/?x=1'])
      expect(faultsOf(draft({ url })).url, url).toContain('not an address');
    expect(faultsOf(draft({ oauth_host: 'a b' })).oauth_host).toContain('not an address');
  });
  it('asks nothing of one of the environment', () => {
    expect(faultsOf(draftOf(forge({ client_id: '', from_env: true })), forge({ from_env: true }))).toEqual({});
  });
});

it('leads to where the OAuth application is made, at the address people see', () => {
  expect(appsUrl(draft())).toBe('https://github.com/settings/applications/new');
  expect(appsUrl(draft({ type: 'gitea', url: 'gitea.local', oauth_host: 'https://git.example.com/' }))).toBe(
    'https://git.example.com/user/settings/applications',
  );
  expect(appsUrl(draft({ type: 'gitea', url: '' }))).toBe('');
  expect(appsUrl(draft({ type: 'addon' }))).toBe('');
});

it('has words for each field somebody else may change', () => {
  for (const [type] of KIND_LIST) {
    const f = typedOf(draft({ type }));
    expect(
      Object.keys(f)
        .map((key) => nowWord(key, f))
        .join(),
    ).not.toMatch(/“[\w-]+” is /);
  }
  expect(nowWord('later', { later: 1 })).toBe('“later” is 1 now');
});

it('keeps an address as the server does', () => {
  for (const [type, typed, url] of [
    ['github', 'GitHub.com', 'https://github.com'],
    ['github', 'www.github.com/', 'https://github.com'],
    ['github', 'http://github.com', 'https://github.com'],
    ['github', 'HTTPS://GHE.Example.com/', 'https://ghe.example.com'],
    ['gitlab', 'http://www.gitlab.com', 'https://gitlab.com'],
    ['gitea', 'http://Git.Example.com:3000/Root/', 'http://git.example.com:3000/Root'],
    ['gitea', 'http://github.com', 'http://github.com'],
  ] as const)
    expect(cleanUrl(type, typed), typed).toBe(url);
  for (const url of [
    'ftp://git.example.com',
    'https:/x',
    'https://https://',
    'https://https://x',
    'a.com//b',
    'a.com:',
  ])
    expect(faultsOf(draft({ url })).url, url).toContain('not an address');
  expect(faultsOf(draft({ url: 'https://www.github.com/acme' })).url).toBe(
    'github.com/acme is a page of the forge: its address is https://github.com.',
  );
  expect(faultsOf(draft({ url: 'ghe.example.com/acme' })).url).toBeUndefined();
  expect(faultsOf(draft({ url: '' })).url).toBe('It needs an address.');
});

it('asks whether another kind or address is of the same forge', () => {
  const was = forge({ type: 'gitea', url: 'https://git.example.com', options: {} });
  const typed = { ...draftOf(was), secret: 's' };
  expect(faultsOf(typed, was).moved).toBeUndefined();
  expect(faultsOf({ ...typed, oauth_host: 'login.example.com' }, was).moved).toBeUndefined();
  for (const to of [{ type: 'forgejo' }, { url: 'code.example.com' }] as const) {
    expect(faultsOf({ ...typed, ...to }, was).moved).toContain('the same forge');
    expect(faultsOf({ ...typed, ...to, moved: true }, was)).toEqual({});
  }
  // what is typed so far is told first
  expect(Object.keys(faultsOf({ ...typed, url: 'https:/' }, was))).toEqual(['url']);
  expect(bodyOf(typedOf(typed), {}, true).moved).toBe(true);
  expect(bodyOf(typedOf(typed))).not.toHaveProperty('moved');
});
