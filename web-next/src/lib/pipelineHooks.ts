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

// Hooks of the pipeline page. Apart from hooks.ts so that they stay in the
// page's route chunk, not in the first screen's.
import { useEffect, useMemo, useState } from 'react';
import { useInfiniteQuery } from '@tanstack/react-query';
import { q } from './api/client';
import type { Pipeline, PipelineSummary } from './api/types';
import { useAfterPaint } from './hooks';

/** Runs of the pull request (or branch) the right column lists. */
const RUNS = 8;

/** A clock that ticks only while something runs. */
export function useNow(running: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!running) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [running]);
  return running ? now : Date.now();
}

/** The runs of the pull request, else of the branch: read after the content, kept current by the event stream. */
export function useRuns(p: PipelineSummary): { runs: Pipeline[]; loaded: boolean; scope: 'pr' | 'branch' | undefined } {
  const ready = useAfterPaint();
  const scope = p.pull_request ? 'pr' : p.branch ? 'branch' : undefined;
  const query =
    scope === 'pr'
      ? { repo: [p.repo], pull_request: p.pull_request, limit: RUNS }
      : { repo: [p.repo], branch: p.branch, limit: RUNS };
  const { data, isSuccess } = useInfiniteQuery({ ...q.pipelines(query), enabled: ready && scope !== undefined });
  const runs = useMemo(() => data?.pages.flatMap((pg) => pg.items) ?? [], [data]);
  return { runs, loaded: isSuccess, scope };
}
