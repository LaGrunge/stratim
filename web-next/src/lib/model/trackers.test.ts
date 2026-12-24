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
import type { PullView } from '../api/types';
import { addressFault, addressParts, isPrefix, namedIn, readAddress, sampleOf } from './trackers';

const pull = (title: string, number = 1) => ({ title, number }) as PullView;

describe('readAddress', () => {
  it.each([
    ['https://jira.example.com/browse/MCOL-5512', 'https://jira.example.com/browse/{key}', 'MCOL'],
    ['  https://a.example/b/mdev-12?x=1 ', 'https://a.example/b/{key}?x=1', 'MDEV'],
    ['https://a.example/projects/AB-1/issues/CD-2', 'https://a.example/projects/AB-1/issues/{key}', 'CD'],
    ['https://a.example/?id=CD-2', 'https://a.example/?id={key}', 'CD'],
    // a comment of it, the words of its title
    [
      'https://jira.example.com/browse/MCOL-5512?focusedCommentId=123456#comment-123456',
      'https://jira.example.com/browse/{key}?focusedCommentId=123456#comment-123456',
      'MCOL',
    ],
    ['https://linear.app/acme/issue/ENG-123/fix-login-2', 'https://linear.app/acme/issue/{key}/fix-login-2', 'ENG'],
    ['https://a.example/issue/eng-123/fix-login-2', 'https://a.example/issue/{key}/fix-login-2', 'ENG'],
    ['https://a.example/issue/ENG-123-fix-login-2', 'https://a.example/issue/{key}-fix-login-2', 'ENG'],
    ['https://a.example/ENG-123/Fix_UTF-8', 'https://a.example/{key}/Fix_UTF-8', 'ENG'],
    ['https://a.example/eng-123_fix-login-2', 'https://a.example/eng-123_fix-{key}', 'LOGIN'],
    ['https://a.example/browse/MCOL-1?enc=UTF-8', 'https://a.example/browse/{key}?enc=UTF-8', 'MCOL'],
    // twice
    ['https://a.example/browse/MCOL-1?at=MCOL-1&of=mcol-1', 'https://a.example/browse/{key}?at={key}&of={key}', 'MCOL'],
    ['http://a.example?id=MCOL-1', 'http://a.example?id={key}', 'MCOL'],
    ['https://a.example/board#CD-2', 'https://a.example/board#{key}', 'CD'],
    // the host is not of a ticket, nor is a date
    ['https://ci-1.example.com/browse/', 'https://ci-1.example.com/browse/', undefined],
    ['https://a.example/on-2026-12-24', 'https://a.example/on-2026-12-24', undefined],
    // told already
    ['https://a.example/MCOL-1/{number}', 'https://a.example/MCOL-1/{number}', undefined],
  ])('reads %s', (text, url, prefix) => expect(readAddress(text)).toEqual(prefix ? { url, prefix } : { url }));

  it.each([
    ['https://a.example/eng-1/fix-2/AB-3', 'https://a.example/{key}/fix-2/AB-3', 'ENG'],
    ['https://a.example/AB-3#eng-1', 'https://a.example/AB-3#{key}', 'ENG'],
    // none of it: as without
    ['https://a.example/AB-3', 'https://a.example/{key}', 'AB'],
  ])('reads %s for ENG', (text, url, prefix) => expect(readAddress(text, 'ENG')).toEqual({ url, prefix }));
});

it('tells what is wrong with an address', () => {
  const fault = (text: string) => addressFault(readAddress(text));
  expect(fault(' ')).toBe('empty');
  expect(fault('jira.example.com/{key}')).toBe('scheme');
  expect(fault('javascript:{key}')).toBe('scheme');
  expect(fault('https://a.example/projects/MCOL')).toBe('place');
  expect(fault('https://a.example/{number}')).toBeUndefined();
  expect(fault('https://a.example/MCOL-1')).toBeUndefined();
  expect(fault('http://a.example/{key}')).toBeUndefined();
  expect(fault('https://a.example/{key}'.padEnd(512, 'x'))).toBeUndefined();
  expect(fault('https://a.example/{key}'.padEnd(513, 'x'))).toBe('long');
});

it('cuts an address where the ticket goes', () =>
  expect(addressParts('https://a.example/{key}#{number}')).toEqual([
    'https://a.example/',
    '{key}',
    '#',
    '{number}',
    '',
  ]));

it('knows a prefix as the server does', () => {
  expect(['AB', 'A1', 'ABCDEFGHIJ'].every(isPrefix)).toBe(true);
  expect(['A', '1A', 'ab', 'A-B', 'ABCDEFGHIJK', ''].some(isPrefix)).toBe(false);
});

it('finds what the pull requests name', () => {
  const pulls = [
    pull('MCOL-1 and MCOL-2, as in MDEV-3'),
    pull('Fix MCOL-7'),
    pull('XMCOL-1x, fix-2, CVE-2026-1234, DOC-0 and A-1'),
    pull('TEST-9'),
  ];
  expect(namedIn(pulls, ['TEST'])).toEqual([
    { prefix: 'MCOL', pulls: 2 },
    { prefix: 'MDEV', pulls: 1 },
  ]);
  // the most named first, and what the server takes for a key
  expect(namedIn([pull('ZED-1 AB-1'), pull('ZED-2'), pull('ABC-5.1, ABC-12345678, ЖABC-1')], [])).toEqual([
    { prefix: 'ZED', pulls: 2 },
    { prefix: 'AB', pulls: 1 },
  ]);
});

describe('sampleOf', () => {
  it('is of an open pull request that names one', () => {
    const pulls = [pull('MDEV-3 Other', 7), pull('MCOL-5512: Fix join', 3120)];
    expect(sampleOf(pulls, 'MCOL', 'https://a.example/{key}#{number}')).toEqual({
      key: 'MCOL-5512',
      url: 'https://a.example/MCOL-5512#5512',
      title: 'Fix join',
      number: 3120,
    });
  });
  it('is made up when none does', () =>
    expect(sampleOf([], 'DOC', 'https://a.example/{number}/{number}?{key}={key}')).toEqual({
      key: 'DOC-123',
      url: 'https://a.example/123/123?DOC-123=DOC-123',
    }));
});
