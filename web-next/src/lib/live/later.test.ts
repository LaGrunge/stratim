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

import { expect, it, vi } from 'vitest';
import { QueryClient } from '@tanstack/react-query';
import { createLiveLater } from './later';
import type { LiveState, LiveStream } from './stream';

function deferred<T>() {
  let resolve!: (t: T) => void;
  let reject!: (e: Error) => void;
  const promise = new Promise<T>((yes, no) => ([resolve, reject] = [yes, no]));
  return { promise, resolve, reject };
}

/** The code of the stream, to come or to fail as the test tells, and what is asked of it then. */
function setup() {
  const qc = new QueryClient();
  const asked: string[] = [];
  const timers: [() => void, number][] = [];
  const loads: ReturnType<typeof deferred<LiveStream>>[] = [];
  let state: LiveState = 'connecting';
  let tell = () => {};
  const stream: LiveStream = {
    start: (since) => void asked.push(`start ${since}`),
    focus: (id, since) => void asked.push(`focus ${id} ${since}`),
    state: () => state,
    subscribe: (l) => {
      tell = l;
      return () => {};
    },
    close: () => void asked.push('close'),
  };
  const load = () => {
    loads.push(deferred<LiveStream>());
    return loads.at(-1)!.promise;
  };
  const backs: (() => void)[] = [];
  const live = createLiveLater(qc, {
    load,
    setTimer: (fn, ms) => timers.push([fn, ms]),
    back: (_, again) => {
      backs.push(again);
      return () => void backs.splice(0);
    },
  });
  const come = async () => {
    loads.at(-1)!.resolve(stream);
    await loads.at(-1)!.promise;
  };
  const fail = async (part: string) => {
    loads.at(-1)!.reject(Object.assign(new Error(part), { part }));
    await loads.at(-1)!.promise.catch(() => {});
    await Promise.resolve();
  };
  const is = (s: LiveState) => {
    state = s;
    tell();
  };
  return { qc, live, asked, timers, backs, loads, come, fail, is };
}

it('is loaded once it is asked for, once, and starts from the first event', async () => {
  const { live, asked, loads, come } = setup();
  expect(loads).toHaveLength(0);
  live.start(70);
  live.start(90);
  expect(loads).toHaveLength(1);
  await come();
  expect(asked).toEqual(['start 70']);
  live.start(95);
  live.focus(7, 96);
  expect(asked.slice(1)).toEqual(['start 95', 'focus 7 96']);
});

it('opens one stream, for the pipeline looked at last, from the older of what was read', async () => {
  const { live, asked, come } = setup();
  live.start(70);
  live.focus(7, 60);
  live.focus(8, 80);
  await come();
  expect(asked).toEqual(['focus 8 60']);
});

it('starts from what was read since it was asked for, when no page told an event', async () => {
  vi.useFakeTimers({ now: 5000, toFake: ['Date'] });
  const { qc, live, asked, come } = setup();
  // kept of an earlier visit: it is read again by itself
  qc.setQueryData(['old'], { event_id: 3 }, { updatedAt: 4000 });
  live.start();
  qc.setQueryData(['a'], { event_id: 50 });
  qc.setQueryData(['b'], { event_id: 40 });
  qc.setQueryData(['c'], { items: [] });
  qc.setQueryData(['d'], null);
  await come();
  expect(asked).toEqual(['start 40']);
  vi.useRealTimers();
});

it('starts from now when nothing was read', async () => {
  const { live, asked, come } = setup();
  live.start();
  await come();
  expect(asked).toEqual(['start undefined']);
});

it('is live only when the stream is', async () => {
  const { live, come, is } = setup();
  const told: LiveState[] = [];
  live.subscribe(() => told.push(live.state()));
  live.start(1);
  expect(live.state()).toBe('connecting');
  await come();
  expect(live.state()).toBe('connecting');
  is('live');
  expect(told).toEqual(['connecting', 'live']);
});

it('starts from the oldest answer, also of a list in pages and one read before it was asked for', async () => {
  const { qc, live, asked, come } = setup();
  qc.setQueryData(['approvals'], { event_id: 40 });
  qc.setQueryData(['old'], { event_id: 7 }, { updatedAt: Date.now() - 60_000 });
  live.start();
  qc.setQueryData(['list'], { pages: [{ event_id: 50 }, { event_id: 30 }], pageParams: [] });
  await come();
  expect(asked).toEqual(['start 30']);
});

it('is down while the server is away, asks again once it is back, and loses nothing', async () => {
  const { live, asked, backs, loads, come, fail } = setup();
  const told: LiveState[] = [];
  live.subscribe(() => told.push(live.state()));
  live.start(70);
  await fail('away');
  expect(told).toEqual(['down']);
  expect(live.failed!()).toBeUndefined();
  backs[0]!();
  expect(backs).toHaveLength(0);
  expect(loads).toHaveLength(2);
  await come();
  expect(asked).toEqual(['start 70']);
  expect(live.state()).toBe('connecting');
});

it('a file that the server has is asked for again, and told when that does not help', async () => {
  const { live, asked, timers, loads, come, fail } = setup();
  live.start(70);
  await fail('same');
  expect(live.state()).toBe('connecting');
  expect(live.failed!()).toBeUndefined();
  timers[0]![0]();
  await fail('same');
  expect(live.failed!()).toMatchObject({ part: 'same' });
  const first = live.failed!();
  timers[1]![0]();
  await fail('same');
  // the button waits on this one
  expect(live.failed!()).toBe(first);
  timers[2]![0]();
  expect(loads).toHaveLength(4);
  await come();
  expect(live.failed!()).toBeUndefined();
  expect(asked).toEqual(['start 70']);
});

it('of a new version it is told at once, and nothing is asked for', async () => {
  const { live, timers, backs, fail } = setup();
  live.start(70);
  await fail('new');
  expect(live.failed!()).toMatchObject({ part: 'new' });
  expect([...timers, ...backs]).toHaveLength(0);
});

it('closed before its code came, opens nothing', async () => {
  const { live, asked, come } = setup();
  live.start(1);
  live.close();
  await come();
  expect(asked).toEqual(['close']);
});
