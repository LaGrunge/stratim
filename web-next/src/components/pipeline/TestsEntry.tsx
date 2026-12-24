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

// The pipeline page's entry to its tests: how many its steps ran, and how
// many failed or were flaky; it opens the Tests tab of the first step with
// a failed test, else of the first with tests.
import { useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { keys } from '../../lib/api/client';
import { readPipelineTests } from '../../lib/api/outputs';
import type { PipelineSummary } from '../../lib/api/types';
import { num } from '../../lib/model/words';
import { Glyph, Icon } from '../glyphs';

export function TestsEntry({ p, onOpen }: { p: PipelineSummary; onOpen: (stepId: number) => void }) {
  const ended = !!p.finished_at;
  // asked once the page is painted: never on the way to its first content
  const [painted, setPainted] = useState(false);
  useEffect(() => {
    const id = requestAnimationFrame(() => setPainted(true));
    return () => cancelAnimationFrame(id);
  }, []);
  const tests = useQuery({
    queryKey: keys.pipelineTests(p.id),
    // the first failed test names the step to open
    queryFn: ({ signal }) => readPipelineTests(p.id, { status: 'failed,flaky', limit: 1 }, signal),
    enabled: ended && painted,
    staleTime: 30_000,
  });
  const page = tests.data;
  if (!page || page.steps.length === 0) return null;
  const t = page.total;
  const to = page.results[0]?.step_id ?? page.steps[0]?.step_id;
  return (
    <button
      className="chip tests-entry"
      data-testid="tests-entry"
      onClick={() => to !== undefined && onOpen(to)}
      title="Open the tests of the first step with a failed test"
    >
      <b>Tests</b> {!t.passed_unlisted ? num(t.total) : t.failed + t.flaky === 0 && 'none failed'}
      {/* the answer has the tests of its own steps alone */}
      {!!(p.steps_credited || p.reused?.length) && ' here'}
      {t.failed > 0 && (
        <>
          {' · '}
          <Glyph kind="fail" size={10} />
          <b>{num(t.failed)}</b>
          <span className="w"> failed</span>
        </>
      )}
      {t.flaky > 0 && (
        <>
          {' · '}
          <Glyph kind="flaky" size={10} />
          <b>{num(t.flaky)}</b>
          <span className="w"> flaky</span>
        </>
      )}
      <Icon name="chev-r" size={13} />
    </button>
  );
}
