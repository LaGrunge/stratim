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

import { expect, it } from 'vitest';
import { HttpError } from './api/client';
import { reasonOf } from './reason';

it.each([
  [new HttpError(503, 'unavailable', 'the store does not answer'), 'The store does not answer.'],
  [new HttpError(502, 'http_502', 'Bad Gateway'), 'Bad Gateway.'],
  // an answer over HTTP/2 has no words of its own
  [new HttpError(502, 'http_502', ''), 'The server answered 502.'],
  [new HttpError(500, 'internal', 'Failed to fetch the pull requests'), 'Failed to fetch the pull requests.'],
  [new Error('  '), 'The reason is not known.'],
  [undefined, 'The reason is not known.'],
  ['stopped!', 'Stopped!'],
  [new TypeError('Failed to fetch'), 'The server cannot be reached.'],
  [new TypeError('NetworkError when attempting to fetch resource.'), 'The server cannot be reached.'],
  [new TypeError('Load failed'), 'The server cannot be reached.'],
])('%s', (error, said) => {
  expect(reasonOf(error)).toBe(said);
});

it('a file of the page that did not come is told without its address', () => {
  for (const message of [
    'Unable to preload CSS for http://ci.example.com/assets/OnlyRepos-DJXLO1r0.css',
    'Failed to fetch dynamically imported module: http://ci.example.com/assets/stats-DJXLO1r0.js',
    'error loading dynamically imported module: http://ci.example.com/assets/stats-DJXLO1r0.js',
    'Importing a module script failed.',
  ])
    expect(reasonOf(new TypeError(message))).toBe('The server cannot be reached.');
});
