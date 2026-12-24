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

import { describe, expect, it } from 'vitest';
import { InfiniteQueryObserver, QueryClient, type InfiniteData } from '@tanstack/react-query';
import { keys } from '../api/client';
import type { Pipeline, PipelinePage, PipelinesQuery } from '../api/types';
import { event } from '../testing';
import { createListLive } from './lists';

const p = (id: number, extra: Partial<Pipeline> = {}): Pipeline => ({
  id,
  repo_id: 1,
  repo: 'o/r',
  number: id + 100,
  trigger: 'push',
  branch: 'main',
  commit: 'abc',
  status: 'running',
  created_at: new Date(Date.UTC(2026, 11, 1, 10, id)).toISOString(),
  steps_total: 10,
  steps_ok: 1,
  steps_failed: 0,
  url: '',
  ...extra,
});

type Data = InfiniteData<PipelinePage, string>;

function setup(server: Map<number, Pipeline>) {
  const qc = new QueryClient();
  const timers: (() => void)[] = [];
  const waits: number[] = [];
  let clock = 0;
  const asked: number[] = [];
  const down = { on: false };
  const lists = createListLive({
    qc,
    fetchOne: async (_repo, number) => {
      asked.push(number);
      if (down.on) throw new TypeError('Failed to fetch');
      return [...server.values()].find((x) => x.number === number);
    },
    setTimer: (fn, ms) => {
      waits.push(ms);
      return timers.push(fn);
    },
    now: () => clock,
  });
  const run = async () => {
    timers.shift()?.();
    await new Promise((r) => setTimeout(r, 0));
  };
  const put = (q: Omit<PipelinesQuery, 'cursor'>, items: Pipeline[]) =>
    qc.setQueryData<Data>(keys.pipelines(q), { pages: [{ items, event_id: 1 }], pageParams: [''] });
  const items = (q: Omit<PipelinesQuery, 'cursor'>) =>
    qc.getQueryData<Data>(keys.pipelines(q))!.pages.flatMap((pg) => pg.items.map((x) => x.id));
  return { qc, lists, run, put, items, asked, down, waits, tick: (ms: number) => (clock += ms), timers };
}

const ALL = { repo: ['o/r'] };
const RUNNING = { repo: ['o/r'], status: ['running'] };

describe('createListLive', () => {
  it('a new pipeline appears in the lists it belongs to, newest first', async () => {
    const server = new Map([3, 2].map((id) => [id, p(id)]));
    const t = setup(server);
    t.put(ALL, [server.get(3)!, server.get(2)!]);
    t.put({ repo: ['o/other'] }, []);
    server.set(4, p(4, { status: 'pending' }));
    t.lists.apply([
      event(10, 'pipeline.created', { pipeline_id: 4, pipeline_number: 104, repo: 'o/r', severity: 'notice' }),
    ]);
    await t.run();
    expect(t.asked).toEqual([104]);
    expect(t.items(ALL)).toEqual([4, 3, 2]);
    expect(t.items({ repo: ['o/other'] })).toEqual([]);
  });

  it('patches the status at once, then reads the pipeline for its counts; it leaves a list it no longer matches', async () => {
    const server = new Map([[3, p(3)]]);
    const t = setup(server);
    t.put(ALL, [server.get(3)!]);
    t.put(RUNNING, [server.get(3)!]);
    server.set(3, p(3, { status: 'failure', steps_ok: 9, steps_failed: 1 }));
    t.lists.apply([
      event(11, 'pipeline.finished', {
        pipeline_id: 3,
        pipeline_number: 103,
        repo: 'o/r',
        status: 'failure',
        severity: 'error',
      }),
    ]);
    // patched before any request
    const now = t.qc.getQueryData<Data>(keys.pipelines(ALL))!.pages[0]!.items[0]!;
    expect(now.status).toBe('failure');
    expect(now.finished_at).toBe('2026-12-01T10:00:00Z');
    await t.run();
    expect(t.qc.getQueryData<Data>(keys.pipelines(ALL))!.pages[0]!.items[0]!.steps_failed).toBe(1);
    expect(t.items(RUNNING)).toEqual([]);
  });

  it('of many pipelines at once it reads the lists again, not each', async () => {
    const t = setup(new Map());
    t.put(ALL, []);
    t.lists.apply(
      Array.from({ length: 400 }, (_, i) =>
        event(10 + i, 'pipeline.created', {
          pipeline_id: i + 1,
          pipeline_number: i + 1,
          repo: 'o/r',
          severity: 'notice',
        }),
      ),
    );
    await t.run();
    expect(t.asked).toEqual([]);
    expect(t.qc.getQueryState(keys.pipelines(ALL))!.isInvalidated).toBe(true);
  });

  it('under a long burst it reads the lists one read after the other, a second apart, and once more after it', async () => {
    const t = setup(new Map());
    const answers: (() => void)[] = [];
    let canceled = 0;
    const list = new InfiniteQueryObserver(t.qc, {
      queryKey: keys.pipelines(ALL),
      initialPageParam: '',
      initialData: { pages: [{ items: [], event_id: 1 }], pageParams: [''] } as Data,
      staleTime: Infinity,
      queryFn: ({ signal }) => {
        signal.addEventListener('abort', () => canceled++);
        return new Promise<PipelinePage>((r) => answers.push(() => r({ items: [], event_id: 1000 })));
      },
      getNextPageParam: () => undefined,
    });
    const stop = list.subscribe(() => {});
    const burst = async () => {
      t.lists.apply(
        Array.from({ length: 60 }, (_, i) =>
          event(10 + i, 'pipeline.created', {
            pipeline_id: i + 1,
            pipeline_number: i + 1,
            repo: 'o/r',
            severity: 'notice',
          }),
        ),
      );
      t.tick(1000);
      await t.run();
    };
    await burst();
    await burst();
    await burst();
    expect(answers).toHaveLength(1);
    expect(canceled).toBe(0);
    answers[0]!();
    await expect.poll(() => t.timers.length).toBe(1);
    expect(answers).toHaveLength(1); // not at once
    await t.run();
    expect(answers).toHaveLength(2);
    answers[1]!();
    await expect.poll(() => t.timers.length).toBe(1);
    await t.run();
    expect(answers).toHaveLength(2); // nothing came since
    stop();
  });

  describe('an event that comes while a list is being read', () => {
    /** A list whose reads are answered by hand, and the events of pipelines. */
    function watched(q: Omit<PipelinesQuery, 'cursor'>, server: Map<number, Pipeline>) {
      const t = setup(server);
      let answer = (_: PipelinePage) => {};
      const list = new InfiniteQueryObserver(t.qc, {
        queryKey: keys.pipelines(q),
        initialPageParam: '',
        staleTime: Infinity,
        queryFn: () => new Promise<PipelinePage>((r) => (answer = r)),
        getNextPageParam: (last: PipelinePage) => last.next_cursor,
      });
      const stop = list.subscribe(() => {});
      const comes = async (page: PipelinePage) => {
        answer(page);
        await expect.poll(() => list.getCurrentResult().isFetching).toBe(false);
      };
      const tell = (id: number, pipeline: number, type: 'pipeline.created' | 'pipeline.canceled', repo = 'o/r') =>
        t.lists.apply([
          event(id, type, {
            pipeline_id: pipeline,
            pipeline_number: pipeline + 100,
            repo,
            severity: 'notice',
            status: type === 'pipeline.canceled' ? 'killed' : 'pending',
          }),
        ]);
      return { ...t, list, stop, comes, tell };
    }

    it('is not lost for the first answer of the list', async () => {
      const t = watched(RUNNING, new Map([3, 4, 5].map((id) => [id, p(id, id === 3 ? { status: 'killed' } : {})])));
      t.tell(10, 3, 'pipeline.canceled');
      t.tell(11, 5, 'pipeline.created');
      t.tell(12, 6, 'pipeline.created', 'o/other');
      await t.comes({ items: [p(4), p(3)], event_id: 9 });
      await t.run();
      expect(t.asked).toEqual([103, 105]);
      expect(t.items(RUNNING)).toEqual([5, 4]);
      t.stop();
    });

    it('is not lost for a later one, and an answer that knows it asks for nothing', async () => {
      const server = new Map([[3, p(3)]]);
      const t = watched(RUNNING, server);
      await t.comes({ items: [p(3)], event_id: 9 });
      void t.list.refetch();
      server.set(3, p(3, { status: 'killed' }));
      t.tell(10, 3, 'pipeline.canceled');
      await t.run(); // read alone while the list is still being read
      await t.comes({ items: [p(3)], event_id: 9 });
      t.tick(2000);
      await t.run();
      expect(t.items(RUNNING)).toEqual([]);

      void t.list.refetch();
      await t.comes({ items: [], event_id: 10 });
      expect(t.timers).toHaveLength(0);
      t.stop();
    });

    it('is not lost for the pages before a further one, nor for that one', async () => {
      const server = new Map([1, 2, 4, 5].map((id) => [id, p(id, id < 4 ? { status: 'killed' } : {})]));
      const t = watched(ALL, server);
      await t.comes({ items: [p(4), p(2)], event_id: 9, next_cursor: 'x' });
      t.tell(10, 5, 'pipeline.created');
      void t.list.fetchNextPage();
      await t.run(); // 5 is put in while the page is being read
      expect(t.items(ALL)).toEqual([5, 4, 2]);
      t.tell(11, 2, 'pipeline.canceled');
      t.tell(12, 1, 'pipeline.canceled');
      await t.comes({ items: [p(1)], event_id: 9 });
      t.tick(2000);
      await t.run();
      await t.run();
      const now = t.qc.getQueryData<Data>(keys.pipelines(ALL))!.pages.map((pg) => pg.items.map((x) => x.id + x.status));
      expect(now).toEqual([['5running', '4running', '2killed'], ['1killed']]);

      const asked = t.asked.length;
      void t.list.refetch(); // nothing is asked for what a further page alone would lack
      await t.comes({ items: [p(5), p(4)], event_id: 12 });
      expect(t.timers).toHaveLength(0);
      expect(t.asked).toHaveLength(asked);
      t.stop();
    });
  });

  it('waits longer for each reading of the lists that brings them no further', async () => {
    const t = setup(new Map());
    let as = 5;
    const list = new InfiniteQueryObserver(t.qc, {
      queryKey: keys.pipelines(ALL),
      initialPageParam: '',
      staleTime: Infinity,
      queryFn: async () => ({ items: [], event_id: as }) as PipelinePage,
      getNextPageParam: () => undefined,
    });
    const stop = list.subscribe(() => {});
    await expect.poll(() => list.getCurrentResult().isSuccess).toBe(true);
    t.lists.apply(
      Array.from({ length: 60 }, (_, i) =>
        event(10 + i, 'pipeline.created', {
          pipeline_id: i + 1,
          pipeline_number: i + 1,
          repo: 'o/r',
          severity: 'notice',
        }),
      ),
    );
    const settles = async () => {
      for (let n = 0; n < 12; n++) {
        t.tick(20_000);
        await t.run();
      }
    };
    await settles();
    const waits = t.waits.filter((ms) => ms !== 250);
    expect(waits.slice(0, 5)).toEqual([1000, 2000, 4000, 8000, 10_000]);
    as = 100; // the answers have caught up
    await settles();
    expect(t.timers).toHaveLength(0);
    expect(t.waits.at(-1)).toBe(1000);
    stop();
  });

  it('a pipeline that could not be read is read once more, without an event', async () => {
    const server = new Map([[3, p(3, { status: 'killed' })]]);
    const t = setup(server);
    t.put(RUNNING, [p(3)]);
    t.down.on = true;
    const ev = event(10, 'pipeline.canceled', {
      pipeline_id: 3,
      pipeline_number: 103,
      repo: 'o/r',
      severity: 'notice',
      status: 'killed',
    });
    t.lists.apply([ev]);
    await t.run();
    t.tick(1000);
    await t.run();
    expect(t.asked).toEqual([103, 103]);
    expect(t.timers).toHaveLength(0); // not for ever
    t.lists.apply([{ ...ev, id: 11 }]);
    t.tick(1000);
    await t.run();
    t.down.on = false;
    t.tick(1000);
    await t.run();
    expect(t.items(RUNNING)).toEqual([]);
  });

  it('gathers events, reads each pipeline once per batch and at most once a second', async () => {
    const server = new Map([[3, p(3)]]);
    const t = setup(server);
    t.put(ALL, [server.get(3)!]);
    const ev = (id: number) =>
      event(id, 'workflow.finished', { pipeline_id: 3, pipeline_number: 103, repo: 'o/r', severity: 'notice' });
    t.lists.apply([ev(1), ev(2)]);
    t.lists.apply([ev(3)]);
    expect(t.timers).toHaveLength(1);
    await t.run();
    expect(t.asked).toEqual([103]);
    t.tick(300);
    t.lists.apply([ev(4)]);
    await t.run(); // too soon: waits for the rest of the second
    expect(t.asked).toEqual([103]);
    t.tick(800);
    await t.run();
    expect(t.asked).toEqual([103, 103]);
  });

  it('forgets the reads older than the spacing, and still spaces the recent ones', async () => {
    const server = new Map([3, 4, 5, 6].map((id) => [id, p(id)]));
    const t = setup(server);
    t.put(
      ALL,
      [3, 4, 5].map((id) => server.get(id)!),
    );
    const ev = (id: number) =>
      event(id, 'workflow.finished', { pipeline_id: id, pipeline_number: id + 100, repo: 'o/r', severity: 'notice' });
    t.lists.apply([ev(3), ev(4), ev(5)]);
    await t.run();
    expect(t.lists.remembered()).toBe(3);
    t.tick(1500);
    t.lists.apply([ev(6)]);
    await t.run();
    expect(t.asked).toEqual([103, 104, 105, 106]);
    expect(t.lists.remembered()).toBe(1); // 3, 4 and 5 forgotten
    t.tick(300);
    t.lists.apply([ev(6)]);
    await t.run(); // 6 is still within the spacing: kept, and waited for
    expect(t.asked).toEqual([103, 104, 105, 106]);
    expect(t.lists.remembered()).toBe(1);
    t.tick(800);
    await t.run();
    expect(t.asked).toEqual([103, 104, 105, 106, 106]);
  });

  it('leaves the debug events of a focused pipeline to its page, and does nothing without lists', async () => {
    const server = new Map([[3, p(3)]]);
    const t = setup(server);
    t.lists.apply([event(1, 'pipeline.created', { repo: 'o/r', severity: 'notice' })]);
    expect(t.timers).toHaveLength(0);
    t.put(ALL, [server.get(3)!]);
    t.lists.apply([event(2, 'step.started', { pipeline_id: 3, repo: 'o/r', severity: 'debug' })]);
    expect(t.timers).toHaveLength(0);
  });
});
