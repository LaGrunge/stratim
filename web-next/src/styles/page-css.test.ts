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

import { readdirSync, readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { cssFaults } from '../../scripts/page-css.ts';

const DIR = new URL('../components/', import.meta.url).pathname;

describe('cssFaults', () => {
  it('finds nothing in the stylesheets as they are', () => {
    const files = readdirSync(DIR, { recursive: true, encoding: 'utf8' }).filter((f) => f.endsWith('.css'));
    expect(files.length).toBeGreaterThan(20);
    expect(files.flatMap((f) => cssFaults(f, readFileSync(DIR + f, 'utf8')))).toEqual([]);
  });

  it.each([
    ['a bare class', '.tt { color: red }', '1: .tt: must begin with .ppl'],
    ['one of a list', '.ppl .a,\n.tt { color: red }', '1: .ppl .a, .tt: must begin with .ppl'],
    ['a rule in a query', '@layer components {\n  @media (width > 1px) {\n    .row { top: 0 }\n  }\n}', '3: .row'],
    ['a rule after a comment and a nested one', '/* .ppl\n{ */\n.ppl { &.x { top: 0 } }\n.tn { top: 0 }', '4: .tn'],
    ['a root further in', '.a .ppl { top: 0 }', '1: .a .ppl'],
    ['a root only as a condition', ':not(.ppl) .a { top: 0 }', '1: :not(.ppl) .a'],
    ['a class that begins alike', '.ppl-x { top: 0 }', '1: .ppl-x'],
    ['a theme without a root', ":root[data-theme='linen'] .a { top: 0 }", '1: :root'],
    ['the root of another screen', '.ppl .stats { top: 0 }', 'the root of another screen'],
    ['an animation', '@keyframes x { from { top: 0 } }', '1: @keyframes x: its name is global'],
  ])('finds %s', (_, css, fault) => {
    const faults = cssFaults('pipeline/A.css', css);
    expect(faults).toHaveLength(1);
    expect(faults[0]).toContain(fault);
  });

  it('takes what is under the root', () => {
    const css = `@layer components {
      .ppl, .ppl.x > .a, .ppl:is(.b, .c) .d { top: 0; .e { top: 0 } }
      :root[data-theme='linen'] .ppl .a { top: 0 }
      :root:is([data-theme='linen'], [data-theme='porcelain']) .ppl .a { top: 0 }
    }`;
    expect(cssFaults('pipeline/A.css', css)).toEqual([]);
  });

  it('wants a new screen and a new part named', () => {
    expect(cssFaults('other/Other.css', '.other { top: 0 }')[0]).toContain('scripts/page-css.ts');
    expect(cssFaults('Segments.css', '.row { top: 0 }')[0]).toContain('a class of its part');
  });
});
