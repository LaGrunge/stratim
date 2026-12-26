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

import { fileURLToPath } from 'node:url';
import { builtParts, builtSheets } from './scripts/size-parts.ts';

const ASSETS = 'dist/assets';
const dist = fileURLToPath(new URL('dist', import.meta.url));
const parts = builtParts(dist);
const names = (files) => files.map((f) => f.replace(/-[\w-]{8}\.\w+$/, '')).join(', ');
/** Over it, the name says where the budget is, and what it is of. */
const check = (kind, { chunk, budget }, files, limit) => ({
  name: `${kind}: ${budget.name} (gzip); BUDGETS.${chunk} of scripts/size-parts.ts: ${names(files)}`,
  path: files.map((f) => `${ASSETS}/${f}`),
  gzip: true,
  limit: `${limit} KB`,
});

export default [
  ...parts.map((p) => check('JS', p, p.js, p.budget.js)),
  ...parts.filter((p) => p.css.length).map((p) => check('CSS', p, p.css, p.budget.css)),
  ...parts
    .filter((p) => p.whole)
    .flatMap((p) =>
      ['js', 'css'].map((of) => ({
        ...check(of.toUpperCase(), p, p.whole[of], p.budget.whole[of]),
        name: `${of.toUpperCase()} in all: ${p.budget.name} (gzip); whole of BUDGETS.${p.chunk}`,
      })),
    ),
  ...builtSheets(dist).map(({ file, name, css }) => ({
    name: `CSS in a narrow window: ${name} (gzip); NARROW_BUDGETS of scripts/size-parts.ts`,
    path: `${ASSETS}/${file}`,
    gzip: true,
    limit: `${css} KB`,
  })),
  {
    name: 'Fonts (woff2, latin subsets)',
    path: 'dist/fonts/*.woff2',
    brotli: false,
    gzip: false,
    limit: '64 KB',
  },
];
