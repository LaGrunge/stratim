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

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { QueryClient } from '@tanstack/react-query';
import { keys } from './api/client';
import { loadSnapshot, saveSnapshot, snapName } from './snapshot';

vi.mock('./prefs', () => ({ getChosenScope: () => null }));
import { openReport } from './routeData';

const KEY = ['stats', { repo: [], days: 28 }];
const HOUR = 3600_000;
const report = (qc: QueryClient) => qc.getQueryData<string>(KEY);

function storage(): Storage {
  const m = new Map<string, string>();
  return {
    get length() {
      return m.size;
    },
    clear: () => m.clear(),
    getItem: (k) => m.get(k) ?? null,
    key: (i) => [...m.keys()][i] ?? null,
    removeItem: (k) => void m.delete(k),
    setItem: (k, v) => void m.set(k, v),
  };
}

describe('openReport', () => {
  beforeEach(() => vi.stubGlobal('sessionStorage', storage()));
  afterEach(() => vi.unstubAllGlobals());

  /** A report is asked for; the server answers when told to. */
  function open(login: string) {
    const qc = new QueryClient();
    qc.setQueryData(keys.whoami, { user: { login } });
    let answer!: (v: string) => void;
    const queryFn = vi.fn(() => new Promise<string>((done) => (answer = done)));
    const done = openReport(qc, { queryKey: KEY, queryFn, staleTime: HOUR } as never);
    return { qc, queryFn, answer: (v: string) => answer(v), done };
  }
  const keep = (login: string, data: string) => {
    saveSnapshot('me', login);
    saveSnapshot(snapName([...KEY, login]), data, Date.now() - 1000);
  };

  it('a kept report stands in, and is read again on opening', async () => {
    keep('anna', 'kept');
    const { qc, queryFn, answer, done } = open('anna');
    await vi.waitFor(() => expect(report(qc)).toBe('kept'));
    expect(queryFn).toHaveBeenCalledTimes(1);
    answer('new');
    await done;
    expect(report(qc)).toBe('new');
  });

  it('is of the login it was kept for', async () => {
    keep('anna', 'kept');
    const { qc, answer, done } = open('denis');
    await new Promise((r) => setTimeout(r, 20));
    expect(report(qc)).toBeUndefined();
    expect(loadSnapshot('me')).toBeUndefined();
    answer('new');
    await done;
    expect(report(qc)).toBe('new');
  });

  it('does not take the place of an answer that is here first', async () => {
    keep('anna', 'kept');
    const { qc, answer, done } = open('anna');
    answer('new');
    await done;
    expect(report(qc)).toBe('new');
  });
});
