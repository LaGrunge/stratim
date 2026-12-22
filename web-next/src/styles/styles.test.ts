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
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

const SRC = fileURLToPath(new URL('..', import.meta.url));
const sheets = readdirSync(SRC, { recursive: true, encoding: 'utf8' }).filter((f) => f.endsWith('.css'));

/** The selectors of a sheet, one each. */
const selectors = (css: string) =>
  [...css.replace(/\/\*.*?\*\//gs, '').matchAll(/([^{};]+)\{/g)].flatMap((m) =>
    m[1]!.trim().startsWith('@') ? [] : m[1]!.split(/,(?![^(]*\))/).map((s) => s.trim()),
  );

describe('the styles of a screen', () => {
  // a sheet stays once its screen was visited: a bare rule for what others have too changes them
  it('leave what is shared as it is on the other screens', () => {
    const leaks = sheets
      .filter((f) => !f.endsWith('global.css'))
      .flatMap((f) => selectors(readFileSync(SRC + f, 'utf8')).map((s) => `${f}: ${s}`))
      .filter((s) => /: [a-z0-9]*\.(lnk|side-h|card)\b[^ ]*( |$)/.test(s));
    expect(leaks).toEqual([]);
  });
  it('Flakes: every rule is under its root', () => {
    const own = sheets.filter((f) => f.startsWith('components/flakes/'));
    expect(own.length).toBeGreaterThan(10);
    const bare = own
      .flatMap((f) => selectors(readFileSync(SRC + f, 'utf8')).map((s) => `${f}: ${s}`))
      .filter((s) => !/: (:root\S*( \S+\]\))? )?\.fk( |$)/.test(s));
    expect(bare).toEqual([]);
  });
});
