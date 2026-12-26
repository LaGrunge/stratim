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
import { readFileSync } from 'node:fs';
import { cssFaults } from './page-css';

const phone = (rule: string, media = '(width < 700px)') => `@layer phone { @media ${media} { ${rule} } }`;

describe('cssFaults', () => {
  it('the rules of a screen begin with its root, in its own file', () => {
    expect(cssFaults('main/MainPhone.css', phone('.mn .hr {}'))).toEqual([]);
    expect(cssFaults('main/MainPhone.css', phone('.hr {}'))[0]).toContain('must begin with .mn');
    expect(cssFaults('main/MainPhone.css', phone('.mn .x, .pls .x {}'))).toHaveLength(2);
  });

  it('the frame has no rule of a screen, wherever its root is', () => {
    expect(cssFaults('shell/ShellPhone.css', phone('.tabbar .n, .sheet:has(> b), body {}'))).toEqual([]);
    for (const s of ['.ppl .cols', ':is(.lnk, .mn .st a)::after', '.segs, .pulls .tabs'])
      expect(cssFaults('shell/ShellPhone.css', phone(`${s} {}`))[0]).toContain('is the root of another screen');
  });

  it('a narrow window changes at the known widths only, written one way', () => {
    const at = (media: string) => cssFaults('main/MainPhone.css', phone('.mn {}', media)).length;
    for (const ok of ['(width < 700px)', '(width >= 700px)', '(700px <= width < 960px)', '(max-height: 500px)'])
      expect(at(ok)).toBe(0);
    for (const no of ['(max-width: 699px)', '(width < 701px)', '(width <= 700px)', '(600px <= width < 1000px)'])
      expect(at(no)).toBe(1);
    expect(cssFaults('main/MainPage.css', phone('.mn {}', '(max-width: 1500px)'))).toEqual([]);
  });

  it('the widths the settings count their room with are those of the stylesheets', () => {
    for (const [file, from, to] of [
      ['places/Places.css', '(width >= 960px)', '(width >= 980px)'],
      ['places/Places.css', '--side: 32px', '--side: 40px'],
      ['shell/Shell.css', '56px minmax', '60px minmax'],
      ['settings/Settings.css', '(width < 830px)', '(width < 800px)'],
      ['crons/CronsPage.css', '(width < 830px)', '(width < 800px)'],
    ] as const) {
      const css = readFileSync('src/components/' + file, 'utf8');
      expect(cssFaults(file, css)).toEqual([]);
      expect(cssFaults(file, css.replaceAll(from, to)).join()).toContain('which src/lib/roomSizes.ts counts with');
    }
  });
});
