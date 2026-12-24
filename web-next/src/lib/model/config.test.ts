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
import { changed, comparedWords, configHash, fileToShow, gone, parseConfigHash, spotOf, tabNames } from './config';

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

it('tells of a restart whether it ran with the same config', () => {
  expect(comparedWords(config({}))).toBeUndefined();
  expect(comparedWords(config({ restart_of: { number: 4668, same: true } }))).toBe('The same as in #4668');
  const c = config({ restart_of: { number: 4668, same: false, changed: ['.ci/build.yaml', '.ci/old.yaml'] } });
  expect(comparedWords(c)).toBe('Differs from #4668');
  expect(changed(c, '.ci/build.yaml')).toBe(true);
  expect(changed(c, '.ci/lint.yaml')).toBe(false);
  expect(gone(c)).toEqual(['.ci/old.yaml']);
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
    expect(fileToShow(config({ places }), { file: '.ci/build.yaml' })?.name).toBe('.ci/build.yaml');
    expect(fileToShow(config({}), { file: 'gone' })?.name).toBe('.ci/build.yaml');
    expect(fileToShow(config({ files: [] }))).toBeUndefined();
  });
});

it('has an address for each line', () => {
  for (const at of [undefined, { file: '.ci/build.yaml' }, { file: 'a:b #%.yaml', line: 12 }])
    expect(parseConfigHash(configHash(at))).toEqual(at ? { at } : {});
  for (const other of ['', '#', '#configs', '#L12', '#config=a:0', '#config=a:b'])
    expect(parseConfigHash(other)).toBeUndefined();
  expect(parseConfigHash('#config=%E0%A4')).toEqual({});
});
