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

import { afterEach, expect, it } from 'vitest';
import { forChange, onSignedOut, signedIn, signedOut, stays } from './signedOut';

afterEach(signedIn);

it('a read leads away, unless a change met the end of the session', async () => {
  expect(stays()).toBe(false);
  let told = 0;
  const off = onSignedOut(() => told++);
  await expect(
    forChange(() => {
      expect(stays()).toBe(true);
      return Promise.reject(new Error('401'));
    }),
  ).rejects.toThrow('401');
  expect([signedOut(), stays(), told]).toEqual([true, true, 1]);
  signedIn();
  expect([signedOut(), stays(), told]).toEqual([false, false, 2]);
  off();
});

it('a change that went well leaves no trace', async () => {
  await forChange(() => Promise.resolve());
  expect(stays()).toBe(false);
});
