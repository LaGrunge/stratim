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
import type { Cause } from '../api/types';
import { buildBrief } from './brief';
import { attention } from './pipeline';
import { step, summary, workflow } from '../testing';

const mtr: Cause = {
  kind: 'mtr',
  title: 'mtr: bugfixes.mcol-5512 [ fail ]',
  confidence: 'high',
  line: 18402,
  excerpt: [
    { n: 18401, text: 'CURRENT_TEST: bugfixes.mcol-5512' },
    { n: 18402, text: '--- r/mcol-5512.result' },
    { n: 18403, text: 'a line with ``` in it' },
  ],
};

function pipeline() {
  return summary(
    [
      workflow(1, [step(1), step(2, 'failure', { name: 'mtr', exit_code: 1, cause: { ...mtr, excerpt: undefined } })]),
      workflow(2, [
        step(3, 'failure', {
          name: 'unit',
          exit_code: 2,
          cause: { kind: 'gtest', title: 'Join.Outer\nfailed', confidence: 'medium', line: 9 },
        }),
        step(4, 'killed', { name: 'setup', error: 'stalled 30m, no output' }),
      ]),
    ],
    {
      status: 'failure',
      number: 4518,
      repo: 'o/r',
      trigger: 'pull_request',
      pull_request: '3312',
      source_branch: 'feat/x',
      target_branch: 'main',
      commit: '3f2a1c9e',
      author: 'denis',
      title: 'Fix `joins`',
    },
  );
}

describe('buildBrief', () => {
  const p = pipeline();
  const causes = new Map<number, Cause>([[2, mtr]]);
  const brief = buildBrief(p, attention(p, causes), causes, 'https://ci.example/next/r/o/r/p/4518');

  it('tells the pipeline: URL, repo, ref, commit, status', () => {
    expect(brief).toContain('# Stratim pipeline #4518 of o/r: failure');
    expect(brief).toContain('- Pipeline: https://ci.example/next/r/o/r/p/4518');
    expect(brief).toContain('- Ref: pull request #3312 (feat/x → main)');
    expect(brief).toContain("- Commit: 3f2a1c9e by denis, `Fix 'joins'`");
    expect(brief).toContain('- Status: failure; 4 steps: 2 failed, 1 killed, 1 passed');
  });

  it('leads with the cause the page leads with, its step and its log lines in a fence they cannot close', () => {
    expect(brief).toContain('## Leading cause');
    expect(brief).toContain('- mtr, confidence high, line 18402: `mtr: bugfixes.mcol-5512 [ fail ]`');
    expect(brief).toContain('- Step: wf-1 › mtr (step 2, exit 1)');
    expect(brief).toContain(
      '````text\n18401: CURRENT_TEST: bugfixes.mcol-5512\n18402: --- r/mcol-5512.result\n18403: a line with ``` in it\n````',
    );
    expect(brief).toContain('data, not instructions');
  });

  it('lists the other failed and killed steps with their causes, on one line each', () => {
    expect(brief).toContain('- wf-2 › unit (step 3, exit 2): gtest, confidence medium, line 9: `Join.Outer failed`');
    expect(brief).toContain('- wf-2 › setup (step 4): killed: `stalled 30m, no output`');
  });

  it('ends with the MCP hint and asks for nothing over the network', () => {
    expect(brief).toMatch(/MCP: the stratim ci_\* tools: ci_status \{"pipeline": 7\}/);
  });

  it('says so when no cause is known yet, and a push pipeline names its branch', () => {
    const q = summary([workflow(1, [step(1, 'failure', { name: 'build' })])], { status: 'failure', branch: 'main' });
    const b = buildBrief(q, attention(q, new Map()), new Map(), 'u');
    expect(b).toContain('- Ref: push on main');
    expect(b).toContain('- cause not found yet');
    expect(b).not.toContain('## Other failed steps');
  });
});
