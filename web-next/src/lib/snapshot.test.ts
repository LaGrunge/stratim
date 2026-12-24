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
import { clearSnapshots, loadSnapshot, MAX_AGE_MS, saveSnapshot, seed, snapName } from './snapshot';
import { createRollupLive } from './live/rollups';
import type { PipelineEvent } from './api/types';

function memoryStorage(): Storage {
  const m = new Map<string, string>();
  return {
    get length() {
      return m.size;
    },
    clear: () => m.clear(),
    getItem: (k) => m.get(k) ?? null,
    key: (i) => [...m.keys()][i] ?? null,
    removeItem: (k) => void m.delete(k),
    setItem: (k, v) => void m.set(k, String(v)),
  };
}

describe('snapshots', () => {
  beforeEach(() => vi.stubGlobal('sessionStorage', memoryStorage()));
  afterEach(() => vi.unstubAllGlobals());

  it('keeps a value with its time and gives it back', () => {
    saveSnapshot('me', 'leonid', 1000);
    expect(loadSnapshot('me', 2000)).toEqual({ data: 'leonid', at: 1000 });
  });

  it('forgets one older than a day, or of another version', () => {
    saveSnapshot('me', 'leonid', 1000);
    expect(loadSnapshot('me', 1000 + MAX_AGE_MS + 1)).toBeUndefined();
    sessionStorage.setItem('stratim.snap.x', JSON.stringify({ v: 0, at: 1000, data: 1 }));
    expect(loadSnapshot('x', 2000)).toBeUndefined();
    sessionStorage.setItem('stratim.snap.y', '{not json');
    expect(loadSnapshot('y', 2000)).toBeUndefined();
  });

  it('seeds an empty cache as stale data, and leaves a filled one alone', () => {
    const qc = new QueryClient();
    const key = ['pulls', { repo: [], author: 'leonid' }];
    const at = Date.now() - 120_000;
    saveSnapshot(snapName(key), { items: [1] }, at);
    expect(seed(qc, key, snapName(key))).toBe(true);
    expect(qc.getQueryData(key)).toEqual({ items: [1] });
    expect(qc.getQueryState(key)?.dataUpdatedAt).toBe(at);
    qc.setQueryData(key, { items: [2] });
    expect(seed(qc, key, snapName(key))).toBe(true);
    expect(qc.getQueryData(key)).toEqual({ items: [2] });
    expect(seed(qc, ['other'], snapName(['other']))).toBe(false);
  });

  it('forgets every snapshot at once, and only its own keys', () => {
    saveSnapshot('me', 'leonid');
    saveSnapshot('x', 1);
    sessionStorage.setItem('other', 'kept');
    clearSnapshots();
    expect(loadSnapshot('me')).toBeUndefined();
    expect(loadSnapshot('x')).toBeUndefined();
    expect(sessionStorage.getItem('other')).toBe('kept');
  });

  // actionsData reads the theme off the document when it loads: none here
  const checkOf = async () => {
    vi.stubGlobal('document', { documentElement: { dataset: {} } });
    vi.stubGlobal('localStorage', memoryStorage());
    return (await import('./routeData')).checkKeptLogin;
  };

  it('drops the snapshots and loads again when another user is signed in now', async () => {
    saveSnapshot('me', 'leonid');
    saveSnapshot('x', 1);
    const check = await checkOf();
    const reload = vi.fn();
    expect(check('leonid', 'denis', reload)).toBe(true);
    expect(reload).toHaveBeenCalledOnce();
    expect(loadSnapshot('x')).toBeUndefined();
  });

  it('keeps the snapshots when the same user is signed in, or none was kept', async () => {
    saveSnapshot('me', 'leonid');
    const check = await checkOf();
    const reload = vi.fn();
    expect(check('leonid', 'leonid', reload)).toBe(false);
    expect(check('', 'leonid', reload)).toBe(false);
    expect(reload).not.toHaveBeenCalled();
    expect(loadSnapshot('me')?.data).toBe('leonid');
  });

  it('works without storage', () => {
    vi.stubGlobal('sessionStorage', undefined);
    expect(() => saveSnapshot('me', 'x')).not.toThrow();
    expect(loadSnapshot('me')).toBeUndefined();
  });
});

describe('rollups', () => {
  const ev = (type: string) => ({ type }) as PipelineEvent;

  it('reads the details of pull requests and the heads again once per window, on events that move them', () => {
    const qc = new QueryClient();
    const spy = vi.spyOn(qc, 'invalidateQueries').mockResolvedValue();
    const timers: (() => void)[] = [];
    const r = createRollupLive(qc, 1000, (fn) => timers.push(fn));
    r.apply([ev('step.started')]);
    expect(timers).toHaveLength(0);
    r.apply([ev('step.failed')]);
    r.apply([ev('pipeline.finished')]);
    expect(timers).toHaveLength(1);
    timers[0]!();
    expect(spy.mock.calls.map((c) => c[0]?.queryKey?.[0])).toEqual(['pull', 'heads', 'approvals']);
    r.apply([ev('pipeline.created')]);
    expect(timers).toHaveLength(2);
  });
});
