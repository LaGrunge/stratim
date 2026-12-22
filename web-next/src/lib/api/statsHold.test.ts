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

import { beforeEach, describe, expect, it, vi } from 'vitest';

const at = (iso: string) => Date.parse(`2026-12-22T${iso}Z`);
const S = 1000;
const H = 3600 * S;

describe('statsHold', () => {
  let m: typeof import('./statsHold');
  beforeEach(async () => {
    vi.resetModules();
    m = await import('./statsHold');
  });
  const hold = (data: object | undefined, read: number, failed = 0) =>
    m.statsHold({ state: { data, dataUpdatedAt: read, errorUpdatedAt: failed } }, 20 * S);

  it('an hour, but not past the midnight of UTC by more than the spread', () => {
    expect(hold({ counting: false }, at('09:00:00'))).toBe(H);
    expect(hold({ counting: false }, at('23:50:00'))).toBe(600 * S + 20 * S);
    expect(hold({ counting: false }, at('00:00:30'))).toBe(H);
    expect(hold(undefined, 0, at('09:00:00'))).toBe(H);
  });

  it('while the history is counted, sooner; as long again as the count has stood, up to an hour', () => {
    const t0 = at('09:00:00');
    const read = (since: string, t: number) => hold(m.sawCount({ counting: true, counted_since: since }, t), t) / S;
    expect(read('2026-12-20', t0)).toBe(15);
    expect(read('2026-12-20', t0 + 15 * S)).toBe(15);
    expect(read('2026-12-20', t0 + 60 * S)).toBe(60);
    expect(read('2026-12-20', t0 + 5 * H)).toBe(3600);
    // it moves again
    expect(read('2026-12-19', t0 + 6 * H)).toBe(15);
  });

  it('a read that fails is not tried again every 15 seconds for ever', () => {
    const t0 = at('09:00:00');
    const data = m.sawCount({ counting: true, counted_since: '2026-12-20' }, t0);
    expect(hold(data, t0, t0 + 600 * S)).toBe(600 * S);
  });
});
