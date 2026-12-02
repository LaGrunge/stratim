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
import { errorPlace, errorsTitle, errorTag, splitErrors } from './pipelineErrors';

const err = (type: string, is_warning = false, more = {}) => ({
  type,
  message: type + ' message',
  is_warning,
  ...more,
});

describe('pipeline errors', () => {
  it('splits errors from warnings, in their order', () => {
    const p = { errors: [err('generic'), err('linter', true), err('compiler'), err('deprecation', true)] };
    const { errors, warnings } = splitErrors(p);
    expect(errors.map((e) => e.type)).toEqual(['generic', 'compiler']);
    expect(warnings.map((e) => e.type)).toEqual(['linter', 'deprecation']);
    expect(splitErrors({})).toEqual({ errors: [], warnings: [] });
  });

  it('calls config errors so, and any other a pipeline error', () => {
    expect(errorsTitle([err('linter')])).toBe('Config error');
    expect(errorsTitle([err('linter'), err('compiler')])).toBe('Config errors');
    expect(errorsTitle([err('generic')])).toBe('Pipeline error');
    expect(errorsTitle([err('linter'), err('generic')])).toBe('Pipeline errors');
    expect(errorsTitle([err('a_new_type')])).toBe('Pipeline error');
  });

  it('tells where in the config, and names types in words', () => {
    expect(errorPlace(err('linter', false, { file: '.woodpecker.yaml', field: 'steps.build' }))).toBe(
      '.woodpecker.yaml › steps.build',
    );
    expect(errorPlace(err('linter', false, { field: 'steps.build' }))).toBe('steps.build');
    expect(errorPlace(err('generic'))).toBe('');
    expect(errorTag('bad_habit')).toBe('bad habit');
    expect(errorTag('linter')).toBe('linter');
  });
});
