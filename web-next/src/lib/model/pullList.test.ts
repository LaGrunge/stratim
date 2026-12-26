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
import type { Pipeline, PullView, Step } from '../api/types';
import { parseSearch, stringifySearch } from '../search';
import { forgeOf, isWhole, listNames, listTroubles } from './listTroubles';
import {
  authorsOf,
  unreadBeside,
  etaLeft,
  isFiltered,
  matchPulls,
  optionsOf,
  orderPulls,
  pullItems,
  stateCounts,
  stateOf,
} from './pullList';
import { isOutside, validatePullsSearch, type PullsSearch } from './pullsSearch';

function head(status: string, extra: Partial<Pipeline> = {}): Pipeline {
  return {
    id: 9,
    repo_id: 2,
    repo: 'o/engine',
    number: 4518,
    trigger: 'pull_request',
    commit: 'c0ffee1234',
    url: '',
    status,
    steps_total: 10,
    steps_ok: 8,
    steps_failed: 0,
    ...extra,
  };
}

function pull(number: number, bucket: string, extra: Partial<PullView> = {}): PullView {
  return {
    repo: 'o/engine',
    repo_id: 2,
    number,
    title: 'PR ' + number,
    author: 'anna',
    source_branch: 'feat/' + number,
    target_branch: 'main',
    draft: false,
    head_sha: 'aaaaaaa1',
    bucket,
    attempt: 1,
    head: null,
    workflows: [],
    ...extra,
  };
}

const failed = (workflow: string, name: string, title?: string): Step => ({
  id: 1,
  name,
  workflow,
  workflow_id: 1,
  status: 'failure',
  cause: title ? { kind: 'mtr', title, confidence: 'high' } : undefined,
});

/** As the server orders them: by bucket, then the longest waiting first. */
const PULLS: PullView[] = [
  pull(1, 'fix_ci', {
    title: 'MCOL-5512 Fix join pushdown',
    head: head('failure', { steps_failed: 1, failed_steps: [failed('rocky9', 'bugfixes', 'Result Mismatch')] }),
    updated_at: '2026-12-01T10:00:00Z',
    created_at: '2026-11-01T10:00:00Z',
  }),
  pull(2, 'fix_ci', {
    author: 'denis',
    head: head('error', { error: 'steps[3]: no such step', steps_total: 0, steps_ok: 0 }),
    updated_at: '2026-12-03T10:00:00Z',
    created_at: '2026-11-03T10:00:00Z',
  }),
  pull(3, 'rerun_ci', { head: head('killed'), updated_at: '2026-12-02T10:00:00.5Z' }),
  pull(4, 'rerun_ci', { target_branch: 'stable', updated_at: '2026-12-02T10:00:00Z' }),
  pull(5, 'approve', { head: head('blocked') }),
  pull(6, 'running', { head: head('running') }),
  pull(7, 'running', { head: head('pending'), repo: 'o/other' }),
  pull(8, 'green', { head: head('success') }),
];
const items = pullItems(PULLS);
const numbers = (l: readonly { p: PullView }[]) => l.map((x) => x.p.number);

describe('the states', () => {
  it('cut rerun_ci in two by whether the head has a run', () => {
    expect(PULLS.map(stateOf)).toEqual([
      'failing',
      'failing',
      'stopped',
      'norun',
      'approve',
      'running',
      'running',
      'passed',
    ]);
  });

  it('draw each with its own glyph, a queued run as waiting', () => {
    expect(items.map((x) => x.kind)).toEqual(['fail', 'fail', 'killed', 'skip', 'pend', 'run', 'pend', 'ok']);
  });

  it('leave a bucket this client does not know under All only', () => {
    const l = pullItems([pull(1, 'conflicts')]);
    expect(l[0]).toMatchObject({ state: undefined, kind: 'unknown' });
    expect(stateCounts(l)).toMatchObject({ all: 1, failing: 0, passed: 0 });
    expect(numbers(orderPulls(l, undefined, 'ci'))).toEqual([1]);
  });
});

describe('the search and the menus', () => {
  const find = (q: string) => numbers(matchPulls(items, { q }));

  it('look through the title, the author, the branches, the numbers, the commit and the cause', () => {
    expect(find('mcol-5512')).toEqual([1]);
    expect(find('DENIS')).toEqual([2]);
    expect(find('feat/3')).toEqual([3]);
    expect(find('stable')).toEqual([4]);
    expect(find('#5')).toEqual([5]);
    expect(find('result mismatch')).toEqual([1]);
    expect(find('did not run')).toEqual([2]);
    expect(find('aaaaaaa1')).toHaveLength(8);
    expect(find('#4518')).toEqual([1, 2, 3, 5, 6, 7, 8]);
  });

  it('want every word, in any order', () => {
    expect(find('  pushdown   anna ')).toEqual([1]);
    expect(find('pushdown denis')).toEqual([]);
    expect(find('   ')).toHaveLength(8);
  });

  it('do not join the end of one field with the start of the next', () => {
    expect(find('annafeat')).toEqual([]);
  });

  it('keep a repository, an author and a target branch, all at once', () => {
    expect(numbers(matchPulls(items, { repo: 'o/other' }))).toEqual([7]);
    expect(numbers(matchPulls(items, { author: 'denis' }))).toEqual([2]);
    expect(numbers(matchPulls(items, { into: 'stable' }))).toEqual([4]);
    expect(numbers(matchPulls(items, { into: 'stable', author: 'denis' }))).toEqual([]);
  });

  it('keep what one waits for and a reviewer, together with the others', () => {
    const reviewers = [{ login: 'Carl', team: false, requested: false, state: 'approved' as const }];
    const l = pullItems([
      pull(1, 'green', { group: 'conflicts', mover_role: 'author', movers: ['anna'], reviewers }),
      pull(2, 'green', { group: 'no_reviewer', mover_role: 'author', movers: ['anna'], also: ['conflicts'] }),
      pull(3, 'green', { group: 'no_reviewer', mover_role: 'author', movers: ['anna'], reviewers }),
    ]);
    expect(numbers(matchPulls(l, { waits: 'rebase' }))).toEqual([1, 2]);
    expect(numbers(matchPulls(l, { waits: 'rebase', reviewer: 'carl' }))).toEqual([1]);
    expect(numbers(matchPulls(l, { reviewer: 'carl' }))).toEqual([1, 3]);
    expect(numbers(matchPulls(l, { q: 'carl' }))).toEqual([1, 3]);
    // the search offers a login in the case it found first
    expect(numbers(matchPulls(l, { author: 'ANNA' }))).toEqual([1, 2, 3]);
    expect(authorsOf(l)('ANNA')).toBe('anna');
    // one of a later client
    expect(numbers(matchPulls(l, { waits: 'tomorrow' }))).toEqual([1, 2, 3]);
  });

  it('tell of how many more the reviews are not read, only where that matters', () => {
    const l = pullItems([
      pull(1, 'green', { group: 'conflicts', mover_role: 'author', movers: ['anna'], reviews: 'read' }),
      pull(2, 'green', { group: 'reviews_unread', mover_role: 'none', reviews: 'unread' }),
      pull(3, 'fix_ci', { group: 'ready_red', mover_role: 'author', reviews: 'unread' }),
    ]);
    const more = (s: PullsSearch) => unreadBeside(l, s, matchPulls(l, s));
    expect([more({}), more({ author: 'anna' }), more({ waits: 'tomorrow' })]).toEqual([0, 0, 0]);
    expect(more({ reviewer: 'carl' })).toBe(2);
    expect(more({ waits: 'fix_ci' })).toBe(1);
    expect(more({ reviewer: 'carl', state: 'failing' })).toBe(1);
  });

  it('take from the head what the forge does not tell', () => {
    const [it0] = pullItems([
      pull(1, 'green', {
        author: undefined,
        source_branch: undefined,
        target_branch: undefined,
        head_sha: '',
        head: head('success', { author: 'kchen', source_branch: 'fix', target_branch: 'dev' }),
      }),
    ]);
    expect(it0).toMatchObject({ author: 'kchen', source: 'fix', target: 'dev', sha: 'c0ffee1234' });
    expect(numbers(matchPulls([it0!], { author: 'kchen', into: 'dev', q: 'c0ffee' }))).toEqual([1]);
  });

  it('list the values with their counts, the chosen one also when none has it', () => {
    expect(optionsOf(items, (x) => x.author, undefined)).toEqual([
      { value: 'anna', count: 7 },
      { value: 'denis', count: 1 },
    ]);
    expect(optionsOf(items, (x) => x.author, 'bob')[1]).toEqual({ value: 'bob', count: 0 });
  });
});

describe('the counts of the tabs', () => {
  it('are of what the search and the menus keep', () => {
    expect(stateCounts(items)).toEqual({
      all: 8,
      failing: 2,
      stopped: 1,
      norun: 1,
      approve: 1,
      running: 2,
      passed: 1,
    });
    expect(stateCounts(matchPulls(items, { author: 'denis' }))).toMatchObject({ all: 1, failing: 1, running: 0 });
  });
});

describe('the order', () => {
  it('is the server’s unless another is chosen', () => {
    expect(numbers(orderPulls(items, undefined, 'ci'))).toEqual([1, 2, 3, 4, 5, 6, 7, 8]);
    expect(numbers(orderPulls(items, 'running', 'ci'))).toEqual([6, 7]);
  });

  it('has what is not to be merged at the end of its state, a failed one still before the others', () => {
    const l = pullItems([
      pull(1, 'fix_ci', { also: ['do_not_merge'] }),
      pull(2, 'fix_ci'),
      pull(3, 'green', { group: 'dnm' }),
      pull(4, 'green'),
    ]);
    expect(numbers(orderPulls(l, undefined, 'ci'))).toEqual([2, 1, 4, 3]);
  });

  it('by a time puts the newest first, those without one last in the server’s order', () => {
    expect(numbers(orderPulls(items, undefined, 'updated'))).toEqual([2, 3, 4, 1, 5, 6, 7, 8]);
    expect(numbers(orderPulls(items, 'failing', 'opened'))).toEqual([2, 1]);
  });

  it('leaves the list it was given alone', () => {
    const l = items.slice();
    orderPulls(l, undefined, 'updated');
    expect(l).toEqual(items);
  });
});

it('a pull request that did not change keeps its item', () => {
  expect(pullItems(PULLS)[0]).toBe(items[0]);
  expect(pullItems([{ ...PULLS[0]! }])[0]).not.toBe(items[0]);
});

describe('the URL', () => {
  it('reads what it writes', () => {
    const s = {
      state: 'norun',
      q: 'a b#1',
      repo: 'o/engine',
      author: 'anna',
      into: 'main',
      waits: 'review',
      reviewer: 'carl',
      sort: 'updated',
    } as const;
    expect(validatePullsSearch(parseSearch(stringifySearch(s)))).toEqual(s);
  });

  it('drops what it does not understand, and the defaults', () => {
    expect(validatePullsSearch({ state: 'all', sort: 'ci', repo: 'nope', q: '  ', x: '1' })).toEqual({});
    expect(validatePullsSearch({ state: ['running', 'failing'], q: 'x'.repeat(201) })).toEqual({ state: 'running' });
  });

  it('knows a filter from an order', () => {
    expect(isFiltered({ sort: 'updated' })).toBe(false);
    expect(isFiltered({ state: 'failing' })).toBe(true);
    expect(isFiltered({ waits: 'review' })).toBe(true);
    expect(isFiltered({ reviewer: 'carl' })).toBe(true);
  });
});

describe('a list that is not whole', () => {
  it('tells its repositories by why, an unknown code as not listed', () => {
    const errors = ['warming', 'stale', 'forge_unavailable', 'new_code', 'inactive', 'reviews_stale'].map(
      (code, i) => ({
        repo: 'o/' + i,
        code,
      }),
    );
    expect(listTroubles({ errors })).toEqual({
      warming: ['o/0'],
      stale: ['o/1'],
      reviews_stale: ['o/5'],
      inactive: ['o/4'],
      down: ['o/2', 'o/3'],
    });
    expect(listTroubles(undefined)).toEqual({ warming: [], stale: [], reviews_stale: [], inactive: [], down: [] });
  });

  it('is whole when only read a while ago', () => {
    expect(isWhole({})).toBe(true);
    expect(isWhole({ errors: [{ repo: 'o/r', code: 'stale' }] })).toBe(true);
    expect(isWhole({ errors: [{ repo: 'o/r', code: 'reviews_stale' }] })).toBe(true);
    expect(isWhole({ errors: [{ repo: 'o/r', code: 'warming' }] })).toBe(false);
    expect(isWhole({ errors: [{ repo: 'o/r', code: 'forge_unavailable' }] })).toBe(false);
    expect(isWhole({ errors: [{ repo: 'o/r', code: 'inactive' }] })).toBe(false);
  });
});

it('lists names', () => {
  expect(['', 'a', 'a and b', 'a, b and c']).toEqual([[], ['a'], ['a', 'b'], ['a', 'b', 'c']].map(listNames));
});

it('is not whole for the repository looked at only when that one is not read', () => {
  const errors = [{ repo: 'o/a', code: 'warming' }];
  expect(isWhole({ errors }, 'o/a')).toBe(false);
  expect(isWhole({ errors }, 'o/b')).toBe(true);
  expect(listTroubles({ errors }, 'o/b').warming).toEqual([]);
});

it('names the forge of repositories by their own pull requests only', () => {
  const at = (repo: string, url?: string) => pull(1, 'green', { repo, url });
  const l = [at('o/a', 'https://github.com/o/a/pull/1'), at('o/b', 'https://gitlab.example.net/o/b/1'), at('o/c')];
  expect(forgeOf(l, ['o/a'])).toBe('GitHub');
  expect(forgeOf(l, ['o/b'])).toBe('GitLab');
  expect(forgeOf(l, ['o/a', 'o/b'])).toBeUndefined();
  expect(forgeOf(l, ['o/a', 'o/none'])).toBeUndefined();
  expect(forgeOf(l, ['o/c'])).toBeUndefined();
});

it('asks for a repository by itself when it is not of the scope', () => {
  const list = {
    items: PULLS,
    counts: {} as never,
    moves: 0,
    event_id: 1,
    errors: [{ repo: 'o/slow', code: 'warming' }],
  };
  expect(isOutside(undefined, ['o/a'], undefined)).toBe(false);
  expect(isOutside('o/a', ['o/a'], undefined)).toBe(false);
  expect(isOutside('o/b', ['o/a'], undefined)).toBe(true);
  // the user's own: known from the answer only
  expect(isOutside('o/b', [], undefined)).toBe(false);
  expect(isOutside('o/b', [], list)).toBe(true);
  expect(isOutside('o/engine', [], list)).toBe(false);
  expect(isOutside('o/slow', [], list)).toBe(false);
});

it('counts an ETA down from when it was told', () => {
  expect(etaLeft(540, 1000, 61_000)).toBe(480);
  expect(etaLeft(540, 61_000, 1000)).toBe(540);
  expect(etaLeft(30, 0, 60_000)).toBe(0);
  expect(etaLeft(undefined, 0, 0)).toBe(0);
});
