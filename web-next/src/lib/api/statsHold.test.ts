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

import { environmentManager, QueryClient, QueryObserver } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { holdOf, wholeDays } from './statsHold';

const at = (iso: string) => Date.parse(`2026-12-22T${iso}Z`);
const S = 1000;
const H = 3600 * S;

describe('statsHold', () => {
  let m: ReturnType<typeof holdOf>;
  beforeEach(() => {
    m = holdOf((read) => wholeDays(read, 20 * S));
  });
  const hold = (data: object | undefined, read: number, failed = 0) =>
    m.hold({ state: { data, dataUpdatedAt: read, errorUpdatedAt: failed } });

  it('an hour, but not past the midnight of UTC by more than the spread', () => {
    expect(hold({ counting: false }, at('09:00:00'))).toBe(H);
    expect(hold({ counting: false }, at('23:50:00'))).toBe(600 * S + 20 * S);
    expect(hold({ counting: false }, at('00:00:30'))).toBe(H);
    expect(hold(undefined, 0, at('09:00:00'))).toBe(H);
  });

  it('while the history is counted, sooner; as long again as the count has stood, up to an hour', () => {
    const t0 = at('09:00:00');
    const read = (since: string, t: number) => hold(m.saw({ counting: true, counted_since: since }, t), t) / S;
    expect(read('2026-12-20', t0)).toBe(15);
    expect(read('2026-12-20', t0 + 15 * S)).toBe(15);
    expect(read('2026-12-20', t0 + 60 * S)).toBe(60);
    expect(read('2026-12-20', t0 + 5 * H)).toBe(3600);
    // it moves again
    expect(read('2026-12-19', t0 + 6 * H)).toBe(15);
  });

  it('a read that fails is not tried again every 15 seconds for ever', () => {
    const t0 = at('09:00:00');
    const data = m.saw({ counting: true, counted_since: '2026-12-20' }, t0);
    expect(hold(data, t0, t0 + 600 * S)).toBe(600 * S);
  });
});

describe('the hold of the flakes', () => {
  it('is a minute, and while counted grows to that, by a count of its own', async () => {
    vi.resetModules();
    const { flakesAre, statsAre } = await import('./statsHold');
    const t0 = at('09:00:00');
    const hold = (counting: boolean, t: number) =>
      flakesAre.hold({ state: { data: { counting }, dataUpdatedAt: t, errorUpdatedAt: 0 } }) / S;
    flakesAre.saw({ counting: true, counted_since: '2026-12-20' }, t0);
    expect(hold(true, t0)).toBe(15);
    // the statistics are counted by another job
    statsAre.saw({ counting: true, counted_since: '2026-12-01' }, t0 + 30 * S);
    expect(hold(true, t0 + 40 * S)).toBe(40);
    expect(hold(true, t0 + 600 * S)).toBe(60);
    expect(hold(false, t0)).toBe(60);
  });
});

describe('statsLeft', () => {
  const MIN = 60 * S;
  beforeEach(() => {
    vi.useFakeTimers({ now: at('23:10:00') });
    environmentManager.setIsServer(() => false);
  });
  afterEach(() => {
    vi.useRealTimers();
    environmentManager.setIsServer(() => typeof window === 'undefined');
  });

  async function setup() {
    const { q, api } = await import('./client');
    const read = vi.spyOn(api, 'stats').mockImplementation(async () => ({ counting: false }) as never);
    const qc = new QueryClient({ defaultOptions: { queries: { gcTime: Infinity } } });
    const mount = () => {
      const o = new QueryObserver(qc, q.stats({ days: 28 } as never));
      return { o, leave: o.subscribe(() => {}) };
    };
    return { q, read, mount };
  }

  it('a page left and opened again before midnight still reads right after it', async () => {
    const { read, mount } = await setup();
    const first = mount();
    await vi.advanceTimersByTimeAsync(20 * MIN);
    first.leave();
    await vi.advanceTimersByTimeAsync(25 * MIN);
    const { leave } = mount();
    await vi.advanceTimersByTimeAsync(5 * MIN - S);
    expect(read).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(2 * MIN + 2 * S);
    expect(read).toHaveBeenCalledTimes(2);
    leave();
  });

  it('renders do not put the read off', async () => {
    const { q, read, mount } = await setup();
    const { o, leave } = mount();
    for (let i = 0; i < (53 * MIN) / 300; i++) {
      await vi.advanceTimersByTimeAsync(300);
      o.setOptions(q.stats({ days: 28 } as never));
    }
    expect(read).toHaveBeenCalledTimes(2);
    leave();
  });
});

describe('the reads of the flakes', () => {
  const MIN = 60 * S;
  beforeEach(() => {
    vi.resetModules();
    vi.useFakeTimers({ now: at('09:00:00') });
    environmentManager.setIsServer(() => false);
  });
  afterEach(() => {
    vi.useRealTimers();
    environmentManager.setIsServer(() => typeof window === 'undefined');
  });

  async function setup(name: 'flakes' | 'flakyStep', counting: boolean) {
    const { q, api } = await import('./client');
    const read = vi
      .spyOn(api, name)
      .mockImplementation(async () => ({ counting, counted_since: '2026-12-20' }) as never);
    const qc = new QueryClient({ defaultOptions: { queries: { gcTime: Infinity } } });
    const days = { days: 28, manual: undefined };
    // either: the type of one stands for both
    const options = (name === 'flakes' ? q.flakes({ ...days, repo: [] }) : q.flakyStep(1, days)) as ReturnType<
      typeof q.flakes
    >;
    return { read, qc, options };
  }

  describe.each(['flakes', 'flakyStep'] as const)('%s', (name) => {
    it('while counted it is read ever less often when the count stands still', async () => {
      const { read, qc, options } = await setup(name, true);
      const leave = new QueryObserver(qc, options).subscribe(() => {});
      await vi.advanceTimersByTimeAsync(31 * S);
      expect(read).toHaveBeenCalledTimes(3);
      await vi.advanceTimersByTimeAsync(10 * MIN);
      // 40 of them, were it each 15 seconds
      expect(read.mock.calls.length).toBeGreaterThan(9);
      expect(read.mock.calls.length).toBeLessThan(16);
      leave();
    });

    it('it holds for a minute: asked for again before, it is not read', async () => {
      const { read, qc, options } = await setup(name, false);
      await qc.prefetchQuery(options);
      await vi.advanceTimersByTimeAsync(40 * S);
      await qc.prefetchQuery(options);
      expect(read).toHaveBeenCalledTimes(1);
      await vi.advanceTimersByTimeAsync(21 * S);
      await qc.prefetchQuery(options);
      expect(read).toHaveBeenCalledTimes(2);
    });
  });
});
