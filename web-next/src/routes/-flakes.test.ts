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

import { describe, expect, it, vi } from 'vitest';

vi.stubGlobal('document', { documentElement: { dataset: {} } });
const { Route } = await import('./flakes');

describe('the route of the flakes', () => {
  const { loaderDeps, shouldReload } = Route.options as never as {
    loaderDeps: (o: { search: object }) => object;
    shouldReload: (o: { cause: string }) => boolean;
  };
  it('does not read the report again for a step opened, or a view', () => {
    const at = { days: 28, repo: ['o/a'], workflow: 'web', manual: true };
    expect(loaderDeps({ search: { ...at, step: 1, tab: 'brief', view: 'map', q: 'x' } })).toEqual(
      loaderDeps({ search: at }),
    );
    expect(shouldReload({ cause: 'stay' })).toBe(false);
    expect(shouldReload({ cause: 'enter' })).toBe(true);
  });
});
