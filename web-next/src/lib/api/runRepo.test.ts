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

import { QueryClient } from '@tanstack/react-query';
import { afterEach, expect, it, vi } from 'vitest';
import { q } from './client';
import { runRepoQ } from './runRepo';

const NAME = 'o/r';
const repo = (push: boolean) => ({ id: 1, full_name: NAME, rights: { state: 'fresh', push } });

afterEach(() => vi.unstubAllGlobals());

async function readWith(age: number, invalid = false) {
  const read = vi.fn(async () => Response.json({ items: [repo(true)] }));
  vi.stubGlobal('fetch', read);
  const qc = new QueryClient();
  const { queryKey } = q.allRepos();
  qc.setQueryData(queryKey, { items: [repo(false)] } as never, { updatedAt: Date.now() - age });
  if (invalid) await qc.invalidateQueries({ queryKey, refetchType: 'none' });
  const got = (await qc.fetchQuery(runRepoQ(qc, NAME))) as ReturnType<typeof repo>;
  return { push: got.rights.push, reads: read.mock.calls.length };
}

it('takes the repository from a list that was read lately', async () => {
  expect(await readWith(60_000)).toEqual({ push: false, reads: 0 });
});

it('reads it by itself when the list is old or known to be: its rights may be others by now', async () => {
  expect(await readWith(3_600_000)).toEqual({ push: true, reads: 1 });
  expect(await readWith(0, true)).toEqual({ push: true, reads: 1 });
});
