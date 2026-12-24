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
import { parseSearch } from '../search';
import { formatLines, parseLines, spanLines, validatePipelineSearch } from './pipelineSearch';

const parse = (qs: string) => validatePipelineSearch(parseSearch(qs));

describe('pipeline search params', () => {
  it('keeps a single line as it was', () => {
    expect(parse('?step=12&L=18402')).toEqual({ step: 12, L: '18402', workflow: undefined });
    expect(parseLines('18402')).toEqual({ from: 18402, to: 18402 });
  });

  it('reads a range either way round and writes it low-high', () => {
    expect(parseLines('12-40')).toEqual({ from: 12, to: 40 });
    expect(parseLines('40-12')).toEqual({ from: 12, to: 40 });
    expect(parse('?step=1&L=40-12').L).toBe('12-40');
    expect(parse('?step=1&L=7-7').L).toBe('7');
  });

  it('drops what is not a line or a range', () => {
    for (const bad of ['0', '-3', '1-', '-', 'a', '1.5', '1-2-3', '1e3', '0-4', ''])
      expect(parseLines(bad), bad).toBeUndefined();
    expect(parse('?L=abc')).toEqual({ step: undefined, L: undefined, workflow: undefined });
  });

  it('takes the first of a param given twice', () => {
    expect(parse('?L=5&L=9-10').L).toBe('5');
    expect(parse('?workflow=3&workflow=4').workflow).toBe(3);
  });

  it('reads the workflow pid of a commit status link', () => {
    expect(parse('?workflow=2')).toEqual({ step: undefined, L: undefined, workflow: 2 });
    for (const bad of ['0', '-1', 'x', '2.5', '99999999999999999999'])
      expect(parse('?workflow=' + bad).workflow).toBeUndefined();
  });

  it('spans and formats ranges', () => {
    expect(spanLines(40, 12)).toEqual({ from: 12, to: 40 });
    expect(formatLines({ from: 3, to: 3 })).toBe('3');
    expect(formatLines({ from: 3, to: 9 })).toBe('3-9');
  });
});

describe('the file that is read', () => {
  it('has a line as it is written, also from its end, which a log has not', () => {
    expect(parse('?step=1&tab=files&file=2:logs/a.log&L=7')).toMatchObject({ file: '2:logs/a.log', L: '7' });
    expect(parse('?view=config&file=.ci/a.yaml&L=7')).toMatchObject({ view: 'config', file: '.ci/a.yaml', L: '7' });
    expect(parse('?view=configs').view).toBeUndefined();
    expect(parse('?file=1:logs/a.log&L=-120').L).toBe('-120');
    expect(parse('?L=-120').L).toBeUndefined();
  });
});
