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

import { describe, expect, it, vi } from 'vitest';
import type { Repo, RepoList } from '../api/types';
import { findRepos } from './findRepos';
import { MAX_REPOS } from './pipelines';
import { AUTO_SCOPE, autoScope, defaultBranches, parseRepos, scopeOf } from './repos';

const repo = (full_name: string, default_branch = 'main'): Repo => {
  const [owner = '', name = ''] = full_name.split('/');
  return { id: full_name.length, full_name, owner, name, default_branch, private: false };
};
const list = (...names: string[]): RepoList => ({ items: names.map((n) => repo(n)) });

describe('the repositories in scope', () => {
  it('takes the first of the user’s repositories in the API’s order, sorted for the query', () => {
    const names = Array.from({ length: AUTO_SCOPE + 5 }, (_, i) => `o/r${String(i).padStart(2, '0')}`).reverse();
    const scope = autoScope(list(...names));
    expect(scope).toHaveLength(AUTO_SCOPE);
    expect(scope).toEqual(names.slice(0, AUTO_SCOPE).sort());
    expect(autoScope(list('z/newest', 'a/older', 'not a repo'))).toEqual(['a/older', 'z/newest']);
    expect(autoScope(undefined)).toEqual([]);
  });

  it('reads the user’s repositories only when none are chosen; a failure leaves it empty', async () => {
    const read = vi.fn(async () => list('o/b', 'o/a'));
    expect(await scopeOf(['x/y'], read)).toEqual(['x/y']);
    expect(read).not.toHaveBeenCalled();
    expect(await scopeOf(null, read)).toEqual(['o/a', 'o/b']);
    expect(read).toHaveBeenCalledOnce();
    expect(
      await scopeOf(null, async () => {
        throw new Error('404');
      }),
    ).toEqual([]);
  });

  it('parses the chosen repositories: nested and non-ASCII names, the invalid dropped, MAX_REPOS at most', () => {
    expect(parseRepos('group/sub/proj, o/b,bad, o/b,/x,x/,a//b,a b/c,ünï/cødé')).toEqual([
      'group/sub/proj',
      'o/b',
      'ünï/cødé',
    ]);
    expect(parseRepos(null)).toEqual([]);
    const names = (n: number) => Array.from({ length: n }, (_, i) => `o/r${String(i).padStart(2, '0')}`);
    expect(parseRepos(names(MAX_REPOS).join(','))).toEqual(names(MAX_REPOS));
    expect(parseRepos(names(MAX_REPOS + 1).join(','))).toEqual(names(MAX_REPOS));
  });

  it('tells the default branches the API told', () => {
    const m = defaultBranches([repo('o/a', 'develop'), repo('o/b', '')]);
    expect(m.get('o/a')).toBe('develop');
    expect(m.has('o/b')).toBe(false);
    expect(defaultBranches(undefined).size).toBe(0);
  });

  it('finds the repositories of the user, those in scope first', () => {
    const mine = [repo('o/new', ''), repo('o/a', ''), repo('acme/mariadb-columnstore', '')];
    expect(findRepos('', ['o/a', 'x/gone'], mine).repos).toEqual([
      'o/a',
      'x/gone',
      'o/new',
      'acme/mariadb-columnstore',
    ]);
    expect(findRepos('COL', [], mine).repos).toEqual(['acme/mariadb-columnstore']);
    // one the list may lack is offered as it is typed
    expect(findRepos('Acme/Other', [], mine).repos).toEqual(['Acme/Other']);
    expect(findRepos('acme/mariadb', [], mine).repos).toEqual(['acme/mariadb-columnstore', 'acme/mariadb']);
    expect(findRepos('Acme/Other', [], mine, true).repos).toEqual([]);
    expect(findRepos('other', [], mine).repos).toEqual([]);
    const many = Array.from({ length: 70 }, (_, i) => repo('o/r' + i, ''));
    expect(findRepos('o/r', [], many)).toMatchObject({ more: 20, repos: { length: 51 } });
  });
});
