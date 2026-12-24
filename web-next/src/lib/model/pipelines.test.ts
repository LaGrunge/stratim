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
import type { Pipeline } from '../api/types';
import { parseSearch, stringifySearch } from '../search';
import {
  listCounts,
  listRows,
  noneText,
  moveSelection,
  scopeFilter,
  toApprove,
  uniqueItems,
  type ListRow,
} from './pipelineList';
import { listQuery, MAX_REPOS, matchesQuery, REPO_RE, repoParams, validateListSearch } from './pipelines';

// local times, so that the days do not depend on the time zone of the run (day 0 is 30 November)
const NOW = new Date(2026, 11, 1, 17, 10).getTime();
const at = (day: number, h: number, m = 0) => new Date(2026, 11, day, h, m).toISOString();

let nextId = 1;
function pipe(extra: Partial<Pipeline> = {}): Pipeline {
  const id = nextId++;
  return {
    id,
    repo_id: 1,
    repo: 'o/r',
    number: id,
    trigger: 'push',
    branch: 'main',
    commit: 'abcdef0123',
    status: 'success',
    created_at: at(1, 16),
    started_at: at(1, 16),
    finished_at: at(1, 16, 30),
    steps_total: 10,
    steps_ok: 10,
    steps_failed: 0,
    url: '',
    ...extra,
  };
}

describe('filters ↔ URL', () => {
  it('reads what it understands from the URL and drops the rest', () => {
    const s = validateListSearch(
      parseSearch('?repo=b/c,a/b,nope,a/b&status=failure,bogus&event=cron&event=push&branch=main&scope=mine&x=1'),
    );
    expect(s).toEqual({
      repo: ['a/b', 'b/c'],
      status: ['failure'],
      event: ['cron', 'push'],
      branch: 'main',
      scope: 'mine',
    });
    expect(validateListSearch(parseSearch('?scope=everything&author=' + 'x'.repeat(201)))).toEqual({});
  });

  it('takes any full name the API takes: two segments or more, none empty, no white space', () => {
    for (const ok of ['o/r', 'group/sub/proj', 'a/b/c/d', 'ünï/cødé', 'o/r.js', 'O_1/r-2', '1/2'])
      expect(REPO_RE.test(ok), ok).toBe(true);
    for (const bad of ['', 'o', '/r', 'o/', 'o//r', 'o /r', 'o/r\t', 'o/r\u0000', 'o/a,b', ' o/r'])
      expect(REPO_RE.test(bad), JSON.stringify(bad)).toBe(false);
  });

  it('keeps the valid repositories of a mixed list, a nested one too', () => {
    expect(validateListSearch(parseSearch('?repo=group/sub/proj,nope,o/r,o//r&repo=x/y/z,/a'))).toEqual({
      repo: ['group/sub/proj', 'o/r', 'x/y/z'],
    });
    expect(validateListSearch(parseSearch('?repo=nope,/a'))).toEqual({});
  });

  it('asks for MAX_REPOS repositories at most', () => {
    const names = (n: number) => Array.from({ length: n }, (_, i) => `o/r${String(i).padStart(2, '0')}`);
    expect(validateListSearch({ repo: names(MAX_REPOS).join(',') }).repo).toEqual(names(MAX_REPOS));
    expect(validateListSearch({ repo: names(MAX_REPOS + 1).join(',') }).repo).toEqual(names(MAX_REPOS));
    expect(validateListSearch({ repo: names(MAX_REPOS + 1) }).repo).toHaveLength(MAX_REPOS);
  });

  it('takes the first of a repeated scalar param', () => {
    expect(validateListSearch(parseSearch('?branch=a&branch=b&author=x&author=y&scope=mine&scope=crons'))).toEqual({
      branch: 'a',
      author: 'x',
      scope: 'mine',
    });
    expect(validateListSearch(parseSearch('?branch=feat,x'))).toEqual({ branch: 'feat,x' });
  });

  it('writes lists comma-separated and round-trips', () => {
    const s = { repo: ['a/b', 'c/d'], status: ['failure', 'error'], author: 'anna', scope: 'failed-today' as const };
    const str = stringifySearch(s);
    expect(str).toBe('?repo=a/b,c/d&status=failure,error&author=anna&scope=failed-today');
    expect(validateListSearch(parseSearch(str))).toEqual({ ...s, status: ['error', 'failure'] });
    expect(stringifySearch({ repo: [], branch: '' })).toBe('');
  });

  it('folds the scope into the API query; Mine waits for the user', () => {
    const scope = ['z/z', 'a/a'];
    expect(listQuery({}, scope)).toEqual({ repo: ['a/a', 'z/z'] });
    expect(listQuery({}, [])).toBeUndefined();
    expect(listQuery({ scope: 'mine' }, scope)).toBeUndefined();
    expect(listQuery({ scope: 'mine', author: 'x' }, scope, 'me')).toEqual({ repo: ['a/a', 'z/z'], author: 'me' });
    expect(listQuery({ scope: 'failed-today', repo: ['o/r'] }, scope)).toEqual({
      repo: ['o/r'],
      status: ['error', 'failure'],
    });
    expect(listQuery({ scope: 'crons', event: ['push'] }, scope)?.event).toEqual(['cron']);
    expect(listQuery({ scope: 'default' }, scope)?.event).toEqual(['cron', 'push']);
  });

  it('keeps what a scope asks beyond the API', () => {
    const today = pipe({ status: 'failure', created_at: at(1, 9) });
    const before = pipe({ status: 'failure', created_at: at(0, 9) });
    expect([today, before].filter(scopeFilter({ scope: 'failed-today' }, NOW)!)).toEqual([today]);
    const feature = pipe({ branch: 'feat/x' });
    const stable = pipe({ branch: 'stable-23.10' });
    expect([feature, stable].filter(scopeFilter({ scope: 'default' }, NOW)!)).toEqual([stable]);
    // the default branch the API tells, else the usual names
    const develop = pipe({ repo: 'o/d', branch: 'develop' });
    const trunk = pipe({ repo: 'o/d', branch: 'trunk' });
    const defaults = new Map([['o/d', 'trunk']]);
    expect([develop, trunk, stable].filter(scopeFilter({ scope: 'default' }, NOW, defaults)!)).toEqual([trunk, stable]);
    expect(scopeFilter({}, NOW)).toBeUndefined();
  });

  it('tells whether a pipeline belongs in a list', () => {
    const p = pipe({ trigger: 'pull_request', branch: 'main', source_branch: 'feat/x', author: 'anna' });
    expect(matchesQuery(p, { repo: ['o/r'] })).toBe(true);
    expect(matchesQuery(p, { repo: ['o/x'] })).toBe(false);
    // the whole name is that of the branch the API tells, as the server has it
    expect(matchesQuery(p, { repo: ['o/r'], branch: 'main' })).toBe(true);
    expect(matchesQuery(p, { repo: ['o/r'], branch: 'feat/x' })).toBe(false);
    // a part of it is of the branch worked on
    expect(matchesQuery(p, { repo: ['o/r'], branch_contains: 'AT/X' })).toBe(true);
    expect(matchesQuery(p, { repo: ['o/r'], branch_contains: 'main' })).toBe(false);
    const push = pipe({ trigger: 'push', branch: 'Feat/x' });
    expect(matchesQuery(push, { repo: ['o/r'], branch_contains: 'feat' })).toBe(true);
    expect(matchesQuery(push, { repo: ['o/r'], branch_contains: 'fix' })).toBe(false);
    // an accent makes another letter, as on the server
    const accent = pipe({ trigger: 'push', branch: 'caf\u00e9' });
    expect(matchesQuery(accent, { repo: ['o/r'], branch_contains: 'CAF\u00c9' })).toBe(true);
    expect(matchesQuery(accent, { repo: ['o/r'], branch_contains: 'cafe' })).toBe(false);
    expect(matchesQuery(p, { repo: ['o/r'], event: ['push'] })).toBe(false);
    expect(matchesQuery(p, { repo: ['o/r'], status: ['failure'] })).toBe(false);
    expect(matchesQuery(p, { repo: ['o/r'], author: 'denis' })).toBe(false);
  });
});

describe('the branch of the list', () => {
  it('is a part of a name, or a whole one of an older link', () => {
    const whole = validateListSearch({ branch: 'main' });
    expect(whole).toEqual({ branch: 'main' });
    expect(listQuery(whole, ['o/r'])).toEqual({ repo: ['o/r'], branch: 'main' });
    const part = validateListSearch({ branch: 'main', branch_contains: ' fix ' });
    expect(part).toEqual({ branch_contains: 'fix' });
    expect(listQuery(part, ['o/r'])).toEqual({ repo: ['o/r'], branch_contains: 'fix' });
  });

  it('is told when nothing is of it', () => {
    expect(noneText({})).toBe('No pipelines match these filters');
    expect(noneText({ branch_contains: 'fix' })).toBe('No pipelines of a branch with “fix” in its name');
    expect(noneText({ branch: 'fix', status: ['failure'] })).toBe(
      'No pipelines of the branch “fix” match the other filters',
    );
  });
});

describe('sections', () => {
  const shape = (rows: ListRow[]) =>
    rows.map((r) =>
      r.t === 'head'
        ? `[${r.label}${r.first ? '' : ' (same card)'}]`
        : r.t === 'pipe'
          ? r.p.number
          : r.t === 'fold'
            ? `+${r.more}`
            : r.state,
    );

  it('puts Running and Queued in the first card, then a card a day, newest first', () => {
    const run = pipe({ status: 'running', number: 50 });
    const q1 = pipe({ status: 'pending', number: 52, created_at: at(1, 17, 5) });
    const q2 = pipe({ status: 'pending', number: 51, created_at: at(1, 17, 1) });
    const today = pipe({ status: 'failure', number: 40 });
    const yesterday = pipe({ number: 30, created_at: at(0, 12) });
    const older = pipe({ number: 20, created_at: at(-3, 12) });
    const rows = listRows([q1, q2, run, today, yesterday, older], NOW, { hasMore: true, loading: false });
    expect(shape(rows)).toEqual([
      '[Running]',
      50,
      '[Queued (same card)]',
      52,
      51,
      '[Today]',
      40,
      '[Yesterday]',
      30,
      '[Friday]',
      20,
      'more',
    ]);
    const queued = rows.filter((r) => r.t === 'pipe' && r.section === 'queued');
    // the oldest in the queue goes first
    expect(queued.map((r) => r.t === 'pipe' && [r.p.number, r.inLine])).toEqual([
      [52, 2],
      [51, 1],
    ]);
    // the last row of a card closes it
    const lasts = rows.filter((r) => r.t === 'pipe' && r.last).map((r) => r.t === 'pipe' && r.p.number);
    expect(lasts).toEqual([51, 40, 30, 20]);
  });

  it('has those that wait for a person in a group of their own, with no place in line', () => {
    const run = pipe({ status: 'running', number: 50 });
    const held = pipe({ status: 'blocked', number: 53, created_at: at(1, 16) });
    const queued = pipe({ status: 'pending', number: 52, created_at: at(1, 17) });
    const all = listRows([held, queued, run], NOW, { hasMore: false, loading: false });
    expect(shape(all)).toEqual([
      '[Running]',
      50,
      '[Waiting for approval (same card)]',
      53,
      '[Queued (same card)]',
      52,
      'end',
    ]);
    expect(all.find((r) => r.key === 'h-held')).toMatchObject({ count: undefined }); // of the rows read only
    expect(all.flatMap((r) => (r.t === 'pipe' ? [[r.p.number, r.section, r.inLine, r.last]] : []))).toEqual([
      [50, 'running', undefined, false],
      [53, 'held', undefined, false],
      [52, 'queued', 1, true],
    ]);
    expect(shape(listRows([held, queued], NOW, { hasMore: false, loading: false }))).toEqual([
      '[Waiting for approval]',
      53,
      '[Queued (same card)]',
      52,
      'end',
    ]);
    expect(listCounts([held, queued, run], NOW)).toMatchObject({ running: 1, queued: 1, finishedToday: 0 });
  });

  it('has those the user is to approve first, however far down the list they are', () => {
    const run = pipe({ status: 'running', number: 50 });
    const held = pipe({ status: 'blocked', number: 53, author: 'anna' });
    const old = pipe({ status: 'blocked', number: 3, author: 'bert', created_at: at(-9, 1) });
    const others = pipe({ status: 'blocked', number: 54 });
    const told = { items: [old, { ...held }], total: 2, asking: [], event_id: 1 };
    const query = { repo: ['o/none'] };
    const mine = toApprove(told, query, undefined, [others, held, run]);
    const rows = listRows([others, held, run], NOW, { hasMore: true, loading: false }, mine);
    expect(shape(rows)).toEqual([
      '[To approve]',
      3,
      53,
      '[Running (same card)]',
      50,
      '[Waiting for approval (same card)]',
      54,
      'more',
    ]);
    expect(rows[0]).toMatchObject({ count: 2 });
    expect(shape(listRows([], NOW, { hasMore: false, loading: false }, mine))).toEqual(['[To approve]', 3, 53, 'end']);

    // of many the first ten, unless asked for all: a few more than ten are all shown
    const many = (n: number) => {
      const items = [...Array(n).keys()].map((i) => pipe({ status: 'blocked', number: 100 + i }));
      return { items, total: n };
    };
    const show = (n: number, unfolded = false) =>
      shape(listRows([run], NOW, { hasMore: false, loading: false, unfolded }, many(n)));
    expect(show(13).slice(9)).toEqual([108, 109, '+3', '[Running (same card)]', 50, 'end']);
    expect(show(13, true)).toHaveLength(17);
    expect(show(12)).toHaveLength(16);

    const of = (q: object, keep?: (p: Pipeline) => boolean, loaded: Pipeline[] = []) => {
      const { items, total } = toApprove({ ...told, total: 120 }, { ...query, ...q }, keep, loaded);
      return [total, ...items.map((p) => p.number)];
    };
    expect(of({})).toEqual([120, 3, 53]); // more than were told
    expect(of({ author: 'bert' })).toEqual([1, 3]);
    expect(of({ status: ['failure'] })).toEqual([0]);
    expect(of({ status: ['blocked'] })).toEqual([120, 3, 53]);
    expect(of({}, (p) => p.number > 50)).toEqual([1, 53]);
    expect(of({}, undefined, [{ ...held, status: 'running' }])).toEqual([1, 3]); // approved meanwhile
    const more = { ...told, total: 120 };
    expect(toApprove(more, query, undefined, []).note).toBe('the 2 that wait longest of 120');
    expect(toApprove(more, { ...query, author: 'bert' }, undefined, []).note).toBe(
      'among the 2 that wait longest of 120',
    );
    expect(toApprove(told, query, undefined, []).note).toBeUndefined();
    expect(toApprove(undefined, query, undefined, [held])).toEqual({ items: [], total: 0 });
  });

  it('says why it is empty, and when it has all', () => {
    expect(shape(listRows([], NOW, { hasMore: false, loading: true }))).toEqual(['loading']);
    expect(shape(listRows([], NOW, { hasMore: false, loading: false }))).toEqual(['empty']);
    expect(shape(listRows([pipe({ number: 9 })], NOW, { hasMore: false, loading: false }))).toEqual([
      '[Today]',
      9,
      'end',
    ]);
  });

  it('keeps each pipeline once across pages that shifted', () => {
    const a = pipe();
    const b = pipe();
    expect(uniqueItems([{ items: [a, b] }, { items: [b] }])).toEqual([a, b]);
  });

  it('counts what the header says', () => {
    const c = listCounts(
      [
        pipe({ status: 'running' }),
        pipe({ status: 'pending' }),
        pipe({ status: 'failure', author: 'me' }),
        pipe({ status: 'success', author: 'me' }),
        pipe({ status: 'failure', created_at: at(0, 9), finished_at: at(0, 10) }),
      ],
      NOW,
      'me',
    );
    expect(c).toEqual({ running: 1, queued: 1, finishedToday: 2, redToday: 1, mine: 2, failedToday: 1 });
  });
});

describe('keyboard selection', () => {
  const rows = listRows(
    [pipe({ status: 'running', number: 3 }), pipe({ number: 2 }), pipe({ number: 1, created_at: at(0, 9) })],
    NOW,
    { hasMore: false, loading: false },
  );
  const ids = rows.flatMap((r) => (r.t === 'pipe' ? [r.p.id] : []));

  it('j starts at the top and moves over the section heads; k moves back; both stop at the ends', () => {
    let sel = moveSelection(rows, undefined, 1);
    expect(sel).toBe(ids[0]);
    sel = moveSelection(rows, sel, 1);
    expect(sel).toBe(ids[1]);
    sel = moveSelection(rows, sel, 1);
    expect(sel).toBe(ids[2]);
    expect(moveSelection(rows, sel, 1)).toBe(ids[2]);
    expect(moveSelection(rows, ids[1], -1)).toBe(ids[0]);
    expect(moveSelection(rows, ids[0], -1)).toBe(ids[0]);
  });

  it('a selection whose pipeline left the list starts again at the top', () => {
    expect(moveSelection(rows, 99999, 1)).toBe(ids[0]);
    expect(moveSelection([], undefined, 1)).toBeUndefined();
  });
});

describe('repoParams', () => {
  it('splits a full name into the owner and the name', () => {
    expect(repoParams('LaGrunge/stratim')).toEqual({ owner: 'LaGrunge', repo: 'stratim' });
  });
  it('keeps the slashes of an owner, as GitLab groups have them', () => {
    expect(repoParams('grp/sub/proj')).toEqual({ owner: 'grp/sub', repo: 'proj' });
  });
});
