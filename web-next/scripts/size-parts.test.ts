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
import { partsOf } from './size-parts';

const BUILD = {
  'index-AAAAAAAA.js':
    'import"./react-BBBBBBBB.js";const r=()=>import(`./flakes-CC-CC_CC.js`),s=()=>import("./stats-DDDDDDDD.js")',
  'react-BBBBBBBB.js': 'export{}',
  'flakes-CC-CC_CC.js': 'import{t as e}from"./index-AAAAAAAA.js";import{n}from`./Hint-EEEEEEEE.js`;',
  'stats-DDDDDDDD.js': 'import{n}from"./Hint-EEEEEEEE.js";',
  'Hint-EEEEEEEE.js': 'import{a}from"./react-BBBBBBBB.js";',
};
const b = (name: string) => ({ name, limit: 1 });
const BUDGETS = { index: b('every page'), flakes: b('Flakes'), stats: b('Stats') };
const files = (build: Record<string, string>, budgets = BUDGETS) =>
  Object.fromEntries(partsOf(build, budgets).map((p) => [p.name, p.files]));

describe('partsOf', () => {
  it('counts what every page loads once, and a chunk of two screens in both', () => {
    expect(files(BUILD)).toEqual({
      'every page': ['index-AAAAAAAA.js', 'react-BBBBBBBB.js'],
      Flakes: ['flakes-CC-CC_CC.js', 'Hint-EEEEEEEE.js'],
      Stats: ['stats-DDDDDDDD.js', 'Hint-EEEEEEEE.js'],
    });
  });

  it('a screen without a budget fails, also one that another screen loads', () => {
    const { index, stats } = BUDGETS;
    expect(() => partsOf(BUILD, { index, stats })).toThrow('flakes-CC-CC_CC.js has no budget');
    const more = { ...BUILD, 'stats-DDDDDDDD.js': 'import{n}from"./Hint-EEEEEEEE.js";import("./team-FFFFFFFF.js")' };
    expect(() => partsOf({ ...more, 'team-FFFFFFFF.js': '' }, BUDGETS)).toThrow('team-FFFFFFFF.js has no budget');
  });

  it('nothing is left out: a chunk nobody loads, or a budget of a screen that is gone', () => {
    expect(() => files({ ...BUILD, 'old-FFFFFFFF.js': '' })).toThrow('in no part, so in no budget: old-FFFFFFFF.js');
    expect(() => partsOf(BUILD, { ...BUDGETS, team: b('Team') })).toThrow('not in the build: team');
    expect(() => partsOf({ 'flakes-CC-CC_CC.js': '' }, BUDGETS)).toThrow('no chunk index');
  });
});
