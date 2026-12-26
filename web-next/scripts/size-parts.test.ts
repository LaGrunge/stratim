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
import { narrowSheets, partsOf } from './size-parts';

const BUILD = {
  'index-AAAAAAAA.js':
    'const d=(m.f||(m.f=["assets/flakes-CC-CC_CC.js","assets/Hint-11111111.css","assets/flakes-22222222.css"]));' +
    'import"./react-BBBBBBBB.js";const r=()=>p(()=>import(`./flakes-CC-CC_CC.js`),__vite__mapDeps([0,1,2])),' +
    's=()=>p(()=>import("./stats-DDDDDDDD.js"),__vite__mapDeps([1]))',
  'react-BBBBBBBB.js': 'export{}',
  'flakes-CC-CC_CC.js': 'import{t as e}from"./index-AAAAAAAA.js";import{n}from`./Hint-EEEEEEEE.js`;',
  'stats-DDDDDDDD.js': 'import{n}from"./Hint-EEEEEEEE.js";',
  'Hint-EEEEEEEE.js': 'import{a}from"./react-BBBBBBBB.js";',
};
const CSS = ['index-00000000.css', 'Hint-11111111.css', 'flakes-22222222.css'];
const FIRST = CSS.slice(0, 1);
const b = (name: string) => ({ name, js: 1, css: 1 });
const BUDGETS = { index: b('every page'), flakes: b('Flakes'), stats: b('Stats') };
const files = (build: Record<string, string>, budgets = BUDGETS) =>
  Object.fromEntries(partsOf(build, CSS, FIRST, budgets).map((p) => [p.budget.name, [...p.js, ...p.css]]));

describe('partsOf', () => {
  it('counts what every page loads once, and a chunk of two screens in both', () => {
    expect(files(BUILD)).toEqual({
      'every page': ['index-AAAAAAAA.js', 'react-BBBBBBBB.js', 'index-00000000.css'],
      Flakes: ['flakes-CC-CC_CC.js', 'Hint-EEEEEEEE.js', 'Hint-11111111.css', 'flakes-22222222.css'],
      Stats: ['stats-DDDDDDDD.js', 'Hint-EEEEEEEE.js', 'Hint-11111111.css'],
    });
  });

  it('a part of a screen that imports from it is counted without the screen', () => {
    const [index, stats] = ['index-AAAAAAAA.js', 'stats-DDDDDDDD.js'] as const;
    const build = {
      ...BUILD,
      [index]: BUILD[index].replace(`${stats}")`, `${stats}").then(e=>e.t)`),
      [stats]: BUILD[stats] + 'import("./map-FFFFFFFF.js")',
      'map-FFFFFFFF.js': `import{a}from"./${stats}";import{b}from"./tree-FFFFFFFF.js";`,
      'tree-FFFFFFFF.js': '',
    };
    expect(files(build, { ...BUDGETS, map: { name: 'Map', js: 1, within: 'stats' } } as never)).toMatchObject({
      Stats: [stats, 'Hint-EEEEEEEE.js', 'Hint-11111111.css'],
      Map: ['map-FFFFFFFF.js', 'tree-FFFFFFFF.js'],
    });
  });

  it('a screen without a budget fails, also one that another screen loads', () => {
    const { index, stats } = BUDGETS;
    expect(() => files(BUILD, { index, stats } as never)).toThrow('flakes-CC-CC_CC.js has no budget');
    const more = { ...BUILD, 'stats-DDDDDDDD.js': 'import{n}from"./Hint-EEEEEEEE.js";import("./team-FFFFFFFF.js")' };
    expect(() => files({ ...more, 'team-FFFFFFFF.js': '' })).toThrow('team-FFFFFFFF.js has no budget');
  });

  it('two parts of one name fail, also a screen with the name of the entry', () => {
    const index = 'index-AAAAAAAA.js';
    const two = (file: string) => ({ ...BUILD, [index]: `${BUILD[index]};import("./${file}")`, [file]: '' });
    expect(() => files(two('flakes-FFFFFFFF.js'))).toThrow('flakes-CC-CC_CC.js and flakes-FFFFFFFF.js have one name');
    expect(() => files(two('index-FFFFFFFF.js'))).toThrow('index-AAAAAAAA.js and index-FFFFFFFF.js have one name');
  });

  it('a part within another counts what it adds to that one, and no third may load it', () => {
    const index = 'index-AAAAAAAA.js';
    const build = {
      ...BUILD,
      // vite writes it so when the inner part imports from the outer one
      [index]: BUILD[index].replace('import("./stats-DDDDDDDD.js")', 'import("./stats-DDDDDDDD.js").then(e=>e.t)'),
      'stats-DDDDDDDD.js':
        '(m.f=["assets/map-44444444.css","assets/Hint-11111111.css"]);import{n}from"./Hint-EEEEEEEE.js";' +
        'p(()=>import("./map-FFFFFFFF.js"),__vite__mapDeps([0,1]))',
      'map-FFFFFFFF.js': 'import{n}from"./Hint-EEEEEEEE.js";import{t}from"./stats-DDDDDDDD.js";',
    };
    const budgets = { ...BUDGETS, map: { ...b('the map'), within: 'stats' } };
    const parts = (code: Record<string, string>) => partsOf(code, [...CSS, 'map-44444444.css'], FIRST, budgets);
    const map = parts(build).find((p) => p.chunk === 'map')!;
    expect([...map.js, ...map.css]).toEqual(['map-FFFFFFFF.js', 'map-44444444.css']);
    // and so when the code itself does something short with it
    const then = build['stats-DDDDDDDD.js'].replace('js"),', 'js").then(e=>void(Q=e.default)),');
    expect(then).not.toBe(build['stats-DDDDDDDD.js']);
    expect(parts({ ...build, 'stats-DDDDDDDD.js': then }).find((p) => p.chunk === 'map')!.css).toEqual(map.css);
    const flakes = BUILD['flakes-CC-CC_CC.js'] + 'import("./map-FFFFFFFF.js")';
    expect(() => parts({ ...build, 'flakes-CC-CC_CC.js': flakes })).toThrow('flakes-CC-CC_CC.js loads it too');
  });

  it('a nested route counts what it adds to the one around it, which the router loads with it', () => {
    const index = 'index-AAAAAAAA.js';
    const build = {
      ...BUILD,
      [index]: `${BUILD[index]};import("./stats.day-FFFFFFFF.js")`,
      'stats.day-FFFFFFFF.js': 'import{n}from"./Hint-EEEEEEEE.js";import{t}from"./tree-FFFFFFFF.js";',
      'tree-FFFFFFFF.js': '',
    };
    const day = { name: 'a day', js: 1, within: 'stats', whole: { js: 2, css: 1 } };
    expect(files(build, { ...BUDGETS, 'stats.day': day } as never)).toMatchObject({
      'a day': ['stats.day-FFFFFFFF.js', 'tree-FFFFFFFF.js'],
    });
    const parts = (of: object) => partsOf(build, CSS, FIRST, { ...BUDGETS, 'stats.day': of } as never);
    // and all that its address loads is counted together
    expect(parts(day).find((p) => p.chunk === 'stats.day')!.whole).toEqual({
      js: ['stats-DDDDDDDD.js', 'Hint-EEEEEEEE.js', 'stats.day-FFFFFFFF.js', 'tree-FFFFFFFF.js'],
      css: ['Hint-11111111.css'],
    });
    expect(() => parts({ ...day, whole: undefined })).toThrow('has the budget "whole"');
    const flakes = BUILD['flakes-CC-CC_CC.js'] + 'import("./stats.day-FFFFFFFF.js")';
    expect(() => files({ ...build, 'flakes-CC-CC_CC.js': flakes }, { ...BUDGETS, 'stats.day': day } as never)).toThrow(
      'flakes-CC-CC_CC.js loads it too',
    );
  });

  it('nothing is left out: a chunk nobody loads, or a budget of a screen that is gone', () => {
    expect(() => files({ ...BUILD, 'old-FFFFFFFF.js': '' })).toThrow('in no part, so in no budget: old-FFFFFFFF.js');
    expect(() => files(BUILD, { ...BUDGETS, team: b('Team') } as never)).toThrow('not in the build: team');
    expect(() => files({ 'flakes-CC-CC_CC.js': '' })).toThrow('no chunk index');
  });

  it('CSS has a budget too, and none is left out', () => {
    const { css: _, ...bare } = b('Stats');
    expect(() => files(BUILD, { ...BUDGETS, stats: bare } as never)).toThrow('stats-DDDDDDDD.js has CSS but no budget');
    expect(() => partsOf(BUILD, [...CSS, 'old-33333333.css'], FIRST, BUDGETS)).toThrow(
      'in no budget: old-33333333.css',
    );
  });
});

describe('narrowSheets', () => {
  const budgets = { MainPhone: { name: 'Main', css: 1 } };

  it('counts the sheets of narrow windows, each by its own budget, and no others', () => {
    expect(narrowSheets(['main-AAAAAAAA.css', 'MainPhone-Ab-_1234.css', 'MainPhone.js'], budgets)).toEqual([
      { file: 'MainPhone-Ab-_1234.css', name: 'Main', css: 1 },
    ]);
  });

  it('a sheet without a budget fails, and a budget without a sheet', () => {
    expect(() => narrowSheets(['MainPhone-AAAAAAAA.css', 'TeamPhone-AAAAAAAA.css'], budgets)).toThrow(
      'TeamPhone-AAAAAAAA.css has no budget',
    );
    expect(() => narrowSheets([], budgets)).toThrow('not in the build: MainPhone');
  });
});
