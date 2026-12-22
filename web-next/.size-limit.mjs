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
import { builtParts } from './scripts/size-parts.ts';

const JS = 'dist/assets';

export default [
  ...builtParts(fileURLToPath(new URL(JS, import.meta.url))).map(({ name, files, limit }) => ({
    name: `JS: ${name} (gzip)`,
    path: files.map((f) => `${JS}/${f}`),
    gzip: true,
    limit: `${limit} KB`,
  })),
  {
    name: 'CSS (gzip)',
    path: 'dist/assets/*.css',
    gzip: true,
    limit: '25 KB',
  },
  {
    name: 'Fonts (woff2, latin subsets)',
    path: 'dist/fonts/*.woff2',
    brotli: false,
    gzip: false,
    limit: '64 KB',
  },
];
