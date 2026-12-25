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
import type { PipelineConfig } from '../api/types';
import { errorsIn, fileToShow, spotOf, tabNames } from './config';

const file = (name: string) => ({ name, data: 'steps: {}', lines: 1 });
const config = (c: Partial<PipelineConfig>): PipelineConfig => ({
  pipeline_id: 1,
  repo_id: 1,
  number: 2,
  repo: 'o/r',
  files: [file('.ci/build.yaml'), file('.ci/lint.yaml')],
  ...c,
});

it('calls a tab by the last part of its file, unless two have the same', () => {
  expect(tabNames([file('.ci/build.yaml'), file('.woodpecker.yaml')])).toEqual(['build.yaml', '.woodpecker.yaml']);
  expect(tabNames([file('a/x.yaml'), file('b/x.yaml'), file('b/y.yaml')])).toEqual(['a/x.yaml', 'b/x.yaml', 'y.yaml']);
});

describe('the place of an error', () => {
  const places = [{ file: 'lint', field: 'steps.a.image', name: '.ci/lint.yaml', line: 3 }];

  it('is the line of its field', () => {
    expect(spotOf(config({ places }), { file: 'lint', field: 'steps.a.image' })).toEqual({
      file: '.ci/lint.yaml',
      line: 3,
    });
    expect(spotOf(config({ places }), { file: 'lint', field: 'steps.b' })).toBeUndefined();
    expect(spotOf(config({}), {})).toBeUndefined();
  });

  it('opens its file, unless another is asked for', () => {
    expect(fileToShow(config({ places }))?.name).toBe('.ci/lint.yaml');
    expect(fileToShow(config({ places }), '.ci/build.yaml')?.name).toBe('.ci/build.yaml');
    expect(fileToShow(config({}))?.name).toBe('.ci/build.yaml');
    expect(fileToShow(config({ places }), 'gone')).toBeUndefined();
    expect(fileToShow(config({ files: [] }))).toBeUndefined();
  });
});

it('has the errors of a file by its lines, an error before a warning', () => {
  const at = (field: string, line: number, name = '.ci/lint.yaml') => ({ file: 'lint', field, name, line });
  const e = (field: string, is_warning = false) => ({
    type: 'linter',
    message: field,
    file: 'lint',
    field,
    is_warning,
  });
  const c = config({ places: [at('b', 9), at('a', 3), at('c', 3), at('d', 1, '.ci/build.yaml')] });
  const all = [e('b'), e('a', true), e('c'), e('d'), e('nowhere')];
  expect(errorsIn(c, all, '.ci/lint.yaml').map((x) => [x.line, x.error.field])).toEqual([
    [3, 'c'],
    [3, 'a'],
    [9, 'b'],
  ]);
  expect(errorsIn(c, all, '.ci/build.yaml')).toHaveLength(1);
  expect(errorsIn(c, undefined, '.ci/lint.yaml')).toEqual([]);
  expect(errorsIn(config({}), all, '.ci/lint.yaml')).toEqual([]);
});
