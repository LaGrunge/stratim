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
import { forgeName } from './forge';

it.each([
  ['https://github.com/o/r/pull/1', 'GitHub'],
  ['https://www.github.com/o/r', 'GitHub'],
  ['https://github.example.net/o/r/pull/1', 'GitHub'],
  ['https://notgithub.com/o/r', 'notgithub.com'],
  ['https://gitlab.com/g/s/p/-/merge_requests/1', 'GitLab'],
  // the host tells, not the path
  ['https://gitlab.example.net/github/r', 'GitLab'],
  ['https://codeberg.org/o/r', 'Codeberg'],
  ['https://gitea.example.net:3000/o/r', 'Gitea'],
  ['https://forgejo.example.net/o/r', 'Forgejo'],
  ['https://bitbucket.org/o/r', 'Bitbucket'],
  ['https://git.example.net:8443/o/r', 'git.example.net'],
  ['not a url', undefined],
  ['', undefined],
  [undefined, undefined],
])('the forge of %s is %s', (url, name) => {
  expect(forgeName(url)).toBe(name);
});
