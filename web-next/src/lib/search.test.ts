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
import { firstOf, parseSearch, stringifySearch } from './search';

describe('search params', () => {
  it('keeps a repeated key as the array of its values, never joined', () => {
    expect(parseSearch('?branch=a&branch=b')).toEqual({ branch: ['a', 'b'] });
    expect(parseSearch('branch=a&branch=b&branch=c')).toEqual({ branch: ['a', 'b', 'c'] });
    expect(firstOf(parseSearch('?branch=a&branch=b').branch)).toBe('a');
    expect(firstOf('a')).toBe('a');
    expect(firstOf(undefined)).toBeUndefined();
  });

  it('keeps a comma in a value', () => {
    expect(parseSearch('?branch=feat,x')).toEqual({ branch: 'feat,x' });
    expect(parseSearch('?branch=feat%2Cx')).toEqual({ branch: 'feat,x' });
    expect(stringifySearch({ branch: 'feat,x' })).toBe('?branch=feat,x');
  });

  it('decodes an encoded slash, and writes it plain', () => {
    expect(parseSearch('?repo=group%2Fsub%2Fproj')).toEqual({ repo: 'group/sub/proj' });
    expect(stringifySearch({ repo: ['group/sub/proj'] })).toBe('?repo=group/sub/proj');
  });

  it('reads an empty value as empty, and does not write one', () => {
    expect(parseSearch('?branch=&author')).toEqual({ branch: '', author: '' });
    expect(parseSearch('')).toEqual({});
    expect(parseSearch('?')).toEqual({});
    expect(stringifySearch({ branch: '', repo: [], author: undefined, x: null })).toBe('');
  });

  it('reads + as a space and %2B as a plus, and writes them back so', () => {
    expect(parseSearch('?author=a+b&branch=c%2Bd')).toEqual({ author: 'a b', branch: 'c+d' });
    expect(stringifySearch({ author: 'a b', branch: 'c+d' })).toBe('?author=a+b&branch=c%2Bd');
  });

  it('round-trips', () => {
    for (const x of [
      { repo: 'a/b,c/d', status: 'failure,error', author: 'anna', scope: 'failed-today' },
      { branch: 'feat/x,y', author: 'a b', step: '12' },
      { branch: 'c+d&e=f?g#h', author: 'ünï' },
      { branch: '100%' },
    ])
      expect(parseSearch(stringifySearch(x))).toEqual(x);
    expect(parseSearch(stringifySearch({ repo: ['a/b', 'c/d'] }))).toEqual({ repo: 'a/b,c/d' });
  });
});
