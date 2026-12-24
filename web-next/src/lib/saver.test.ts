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
import { HttpError } from './api/client';
import type { LevelSettings, SettingsPatch } from './api/types';
import { Saver, type SaverOf } from './saver';

type Rule = 'required' | 'not_required';
/** What the server has, and what the page read of it last. */
let own: Rule | undefined;
let page: LevelSettings;
/** the requests that wait for their answer */
let asked: { patch: SettingsPatch; answer: (how?: 'lost' | 'cut' | HttpError) => Promise<void> }[];
let unread: boolean;
const tick = () => new Promise((ok) => setTimeout(ok));

const settings = (): LevelSettings => ({
  id: 2,
  name: 'acme/engine',
  can_change: true,
  rights_state: 'fresh',
  settings: {
    review_before_merge: {
      value: own ?? 'required',
      from: own ? 'repo' : 'default',
      own,
      inherited: 'required',
      can_change: true,
    },
  },
});

const read = vi.fn(() => {
  if (unread) return Promise.reject(new TypeError('Failed to fetch'));
  return Promise.resolve((page = settings()));
});

const saver = (more: Partial<SaverOf> = {}) =>
  new Saver({
    ...more,
    send: (patch) =>
      new Promise<void>((ok, no) => {
        // lost: it did not get there; cut: it did, and the answer was lost
        const answer = async (how?: 'lost' | 'cut' | HttpError) => {
          if (!how || how === 'cut') own = (patch.review_before_merge as Rule | null) ?? undefined;
          if (!how) page = settings();
          if (how) no(how instanceof HttpError ? how : new TypeError('Failed to fetch'));
          else ok();
          await tick();
        };
        asked.push({ patch, answer });
      }),
    read,
    now: () => page,
  });

const to = (v: Rule | null): SettingsPatch => ({ review_before_merge: v });
const REFUSED = new HttpError(403, 'forbidden', 'only an admin');
const DOWN = new HttpError(503, 'unavailable', 'the store does not answer');

beforeEach(() => {
  own = undefined;
  page = settings();
  asked = [];
  unread = false;
  read.mockClear();
});

describe('one change', () => {
  it('is shown until it is answered, then told with the way back', async () => {
    const s = saver();
    const done = s.save(to('not_required'), 'Holds now.');
    expect(s.get()).toEqual({ pending: to('not_required') });
    await asked[0]!.answer();
    expect(await done).toBe(true);
    expect(s.get().said).toBe('Holds now.');
    s.get().undo!();
    expect(asked[1]!.patch).toEqual(to(null));
    await asked[1]!.answer();
    expect(s.get()).toEqual({});
    expect(own).toBeUndefined();
  });

  it('refused: told so, read again, and sent again when asked', async () => {
    const s = saver();
    const done = s.save(to('not_required'), 'Holds now.');
    await asked[0]!.answer(REFUSED);
    expect(await done).toBe(false);
    expect(s.get().failed).toMatchObject({ error: REFUSED, known: true, last: false });
    expect(s.get().undo).toBeUndefined();
    expect(read).toHaveBeenCalledOnce();
    s.get().failed!.again!();
    await asked[1]!.answer();
    expect(s.get().said).toBe('Holds now.');
    s.get().undo!();
    expect(asked[2]!.patch).toEqual(to(null));
  });

  it('made, and its answer lost: it holds', async () => {
    const s = saver();
    const done = s.save(to('not_required'), 'Holds now.');
    await asked[0]!.answer('cut');
    expect(await done).toBe(true);
    expect(s.get().said).toBe('Holds now.');
    s.get().undo!();
    expect(asked[1]!.patch).toEqual(to(null));
  });

  it.each(['lost', DOWN] as const)('that did not get there (%s): the settings tell so', async (how) => {
    const s = saver();
    void s.save(to('not_required'), 'Holds now.');
    await asked[0]!.answer(how);
    expect(s.get().failed).toMatchObject({ known: true, last: false });
  });

  it('is not known to hold while nothing can be read', async () => {
    const s = saver();
    unread = true;
    void s.save(to('not_required'), 'Holds now.');
    await asked[0]!.answer('cut');
    expect(s.get().failed).toMatchObject({ known: false });
    unread = false;
    s.get().failed!.again!();
    await asked[1]!.answer();
    // to what was before the one that may have held
    s.get().undo!();
    expect(asked[2]!.patch).toEqual(to(null));
  });

  it('cannot be sent again while it is found out', async () => {
    const s = saver();
    let tell = () => {};
    read.mockImplementationOnce(() => new Promise((ok) => (tell = () => ok(settings()))));
    void s.save(to('not_required'), 'Holds now.');
    await asked[0]!.answer('cut');
    expect(s.get().failed).toMatchObject({ known: false });
    expect(s.get().failed!.again).toBeUndefined();
    tell();
    await tick();
    expect(s.get().said).toBe('Holds now.');
  });

  it('an undo that is refused can be tried again', async () => {
    const s = saver();
    void s.save(to('not_required'), 'Holds now.');
    await asked[0]!.answer();
    s.get().undo!();
    await asked[1]!.answer(REFUSED);
    s.get().failed!.again!();
    expect(asked[2]!.patch).toEqual(to(null));
    await asked[2]!.answer();
    expect(s.get()).toEqual({});
  });
});

describe('changes made before the answer', () => {
  it('the last is sent, one at a time, and the way back is to before the first', async () => {
    const s = saver();
    void s.save(to('not_required'), '1');
    void s.save(to('required'), '2');
    void s.save(to('not_required'), '3');
    void s.save(to('required'), '4');
    expect(asked).toHaveLength(1);
    expect(s.get()).toEqual({ pending: to('required') });
    await asked[0]!.answer();
    expect(asked.map((a) => a.patch)).toEqual([to('not_required'), to('required')]);
    expect(s.get()).toEqual({ pending: to('required') });
    await asked[1]!.answer();
    expect(s.get().said).toBe('4');
    s.get().undo!();
    expect(asked[2]!.patch).toEqual(to(null));
  });

  it('the last one refused: the one before it holds, and both can be undone', async () => {
    const s = saver();
    void s.save(to('not_required'), '1');
    void s.save(to('required'), '2');
    await asked[0]!.answer();
    await asked[1]!.answer(REFUSED);
    expect(s.get().failed).toMatchObject({ known: true, last: true });
    expect(s.get().undo).toBeDefined();
    s.get().failed!.again!();
    await asked[2]!.answer();
    expect(s.get().said).toBe('2');
    s.get().undo!();
    expect(asked[3]!.patch).toEqual(to(null));
  });

  it.each(['lost', REFUSED] as const)(
    'no answer to the first, and the last fails (%s): the first holds',
    async (how) => {
      const s = saver();
      void s.save(to('not_required'), '1');
      void s.save(to('required'), '2');
      await asked[0]!.answer('cut');
      await asked[1]!.answer(how);
      expect(s.get().failed).toMatchObject({ known: true, last: true });
      s.get().undo!();
      expect(asked[2]!.patch).toEqual(to(null));
    },
  );

  it('neither got there: nothing was changed', async () => {
    const s = saver();
    void s.save(to('not_required'), '1');
    void s.save(to('required'), '2');
    await asked[0]!.answer('lost');
    await asked[1]!.answer('lost');
    expect(s.get().failed).toMatchObject({ known: true, last: false });
    expect(s.get().undo).toBeUndefined();
  });

  it('what is not known stays so when it is refused the next time, until it is read', async () => {
    const s = saver();
    unread = true;
    void s.save(to('not_required'), '1');
    await asked[0]!.answer('cut');
    s.get().failed!.again!();
    await asked[1]!.answer(REFUSED);
    expect(s.get().failed).toMatchObject({ known: false });
    unread = false;
    s.get().failed!.again!();
    await asked[2]!.answer(REFUSED);
    // as asked for, whoever did it
    expect(s.get().said).toBe('1');
  });

  it('the first one refused: the next is sent all the same', async () => {
    const s = saver();
    void s.save(to('not_required'), '1');
    void s.save(to('required'), '2');
    await asked[0]!.answer(REFUSED);
    await asked[1]!.answer();
    expect(s.get().said).toBe('2');
    expect(own).toBe('required');
  });

  it('a pick while an undo is on its way is undone to what the undo brought', async () => {
    const s = saver();
    void s.save(to('not_required'), '1');
    await asked[0]!.answer();
    s.get().undo!();
    void s.save(to('required'), '2');
    await asked[1]!.answer();
    await asked[2]!.answer();
    s.get().undo!();
    expect(asked[3]!.patch).toEqual(to(null));
  });
});

it('tells who listens, until they do not', async () => {
  const s = saver();
  const heard = vi.fn();
  const off = s.listen(heard);
  void s.save(to('required'), 'x');
  expect(heard).toHaveBeenCalledOnce();
  s.clear();
  expect(s.get().pending).toBeDefined();
  off();
  await asked[0]!.answer();
  expect(heard).toHaveBeenCalledOnce();
  s.clear();
  expect(s.get()).toEqual({});
});

describe('when somebody else changes the same', () => {
  const THEIRS = new HttpError(409, 'conflict', 'It was set to Required by bob meanwhile');
  const theirs = async (n: number) => {
    own = 'required';
    page = settings();
    await asked[n]!.answer(THEIRS);
  };

  it('and the change itself fails: theirs is not taken for an earlier one of the page', async () => {
    const s = saver();
    void s.save(to('not_required'), '1');
    own = 'required';
    await asked[0]!.answer(DOWN);
    expect(s.get().failed).toMatchObject({ known: true, last: false });
    expect(s.get().undo).toBeUndefined();
    // tried again, the way back is to theirs
    s.get().failed!.again!();
    await asked[1]!.answer();
    s.get().undo!();
    expect(asked[2]!.patch).toEqual(to('required'));
  });

  it('the change that waits is not sent over theirs', async () => {
    const s = saver();
    void s.save(to('not_required'), '1');
    void s.save(to(null), '2');
    await theirs(0);
    expect(asked).toHaveLength(1);
    expect(s.get().failed).toMatchObject({ error: THEIRS, keys: ['review_before_merge'] });
    expect(s.get().undo).toBeUndefined();
    // the last one, when it is asked for
    s.get().failed!.again!();
    expect(asked[1]!.patch).toEqual(to(null));
  });

  it('after it was made: it is told no more, and not undone', async () => {
    const s = saver();
    void s.save(to('not_required'), '1');
    await asked[0]!.answer();
    s.check();
    const { undo } = s.get();
    expect(undo).toBeDefined();
    own = 'required';
    page = settings();
    undo!();
    expect(asked).toHaveLength(1);
    expect(s.get()).toEqual({});
  });

  it('it is told no more once the page has theirs', async () => {
    const s = saver();
    void s.save(to('not_required'), '1');
    await asked[0]!.answer();
    own = undefined;
    page = settings();
    s.check();
    expect(s.get()).toEqual({});
  });
});

describe('what is asked about first', () => {
  const asks = (patch: SettingsPatch) => (patch.review_before_merge === null ? 'review_before_merge' : undefined);

  it('is sent only with a yes, an undo too', async () => {
    const s = saver({ asks });
    void s.save(to('not_required'), '1');
    await asked[0]!.answer();
    s.get().undo!();
    expect(asked).toHaveLength(1);
    s.get().asks!.no();
    expect(s.get()).toMatchObject({ said: '1' });
    expect(s.get().asks).toBeUndefined();
    s.get().undo!();
    s.get().asks!.yes();
    expect(asked[1]!.patch).toEqual(to(null));
    await asked[1]!.answer();
    expect(s.get()).toEqual({});
  });

  it('is asked no more once another is picked', () => {
    const s = saver({ asks });
    void s.save(to(null), '1');
    expect(s.get().asks).toBeDefined();
    void s.save(to('required'), '2');
    expect(s.get().asks).toBeUndefined();
    expect(asked.map((a) => a.patch)).toEqual([to('required')]);
  });
});
