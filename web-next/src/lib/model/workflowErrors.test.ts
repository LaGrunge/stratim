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
import type { Step, Workflow } from '../api/types';
import { someOf, workflowErrors } from './workflowErrors';

const wf = (name: string, error?: string, ...steps: Partial<Step>[]) =>
  ({ id: 1, name, status: 'failure', error, steps }) as Workflow;

describe('the errors of workflows', () => {
  it('are all told, the same one once with its workflows', () => {
    const workflows = [
      wf('a', 'the agent was lost 3 times', { status: 'failure', exit_code: 1 }),
      wf('b'),
      wf('c', 'no space left on device'),
      { ...wf('m', 'the agent was lost 3 times'), variant: 'GO=1.26' },
    ];
    expect(workflowErrors({ workflows })).toEqual([
      { text: 'the agent was lost 3 times', of: ['a', 'm GO=1.26'] },
      { text: 'no space left on device', of: ['c'] },
    ]);
  });

  it('are left out where a failed step or the pipeline tells the same', () => {
    const pull = 'pull access denied for img';
    const long = 'x'.repeat(300);
    const setup = "error in workflow setup step 'db': ";
    const workflows = [
      wf('a', pull, { status: 'error', error: pull }),
      wf('b', setup + pull, { status: 'error', error: pull }),
      wf('c', setup + long.slice(0, 260) + '…', { status: 'error', error: long.slice(0, 299) + '…' }),
      wf('d', 'the server stopped'),
      wf('e', pull, { status: 'success', error: pull }),
    ];
    expect(
      workflowErrors({ workflows, errors: [{ type: 'generic', message: 'the server stopped' }] as never }),
    ).toEqual([{ text: pull, of: ['e'] }]);
  });

  it('name a few of the workflows', () => {
    expect(someOf(['a', 'b', 'c'])).toBe('a, b, c');
    expect(someOf(['a', 'b', 'c', 'd', 'e'])).toBe('a, b and 3 more');
  });
});
