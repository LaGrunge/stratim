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
import { useEffect, useMemo, useRef, useState } from 'react';
import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { q } from './api/client';
import { outputsQ } from './api/outputs';
import type { OutputsPage, Pipeline, PipelineSummary } from './api/types';
import { useAfterPaint } from './hooks';
import { mayStart } from './model/pipeline';
import { outputsOf, outputsPoll, type PipelineOutputs } from './model/outputs';

/** Runs of the pull request (or branch) the right column lists. */
const RUNS = 8;

/** How often a restart is read again while a workflow it took over runs. */
const TAKEN_OVER_MS = 10_000;

/** How often a pipeline is read again while a workflow could start: why it does not changes without an event. */
const WAITS_MS = 15_000;

/** The pipeline of the page, read again by itself for what no event of it tells. */
export function usePipeline(id: number): PipelineSummary | undefined {
  return useQuery({
    ...q.pipeline(id),
    refetchInterval: ({ state: { data: p } }) => {
      // the events of a workflow it took over are of the pipeline that runs it
      if (p?.reused?.some((r) => r.status === 'running' || r.status === 'pending')) return TAKEN_OVER_MS;
      return p && mayStart(p) && WAITS_MS;
    },
  }).data;
}

/** A clock that ticks only while something runs; else the time of the render, the same one within a second. */
export function useNow(running: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  const still = useRef(now);
  useEffect(() => {
    if (!running) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [running]);
  if (running) return now;
  // renders in a row tell the same time, so that what has nothing new is not drawn again
  const t = Date.now();
  if (Math.abs(t - still.current) >= 1000) still.current = t;
  return still.current;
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

/** Agents that take the workflows of a pipeline at about the same time are one reason to read its outputs again. */
const DECLARED_MS = [1000];
/** The files of a workflow that ran in another pipeline are sent for a while after its end; nothing tells of them here. */
const SENT_MS = [1000, 15_000, 60_000, 180_000];

/** Reads again so long after the key has changed, each time counted from the last change. */
function useAgain(key: string, after: readonly number[], read: () => unknown) {
  const last = useRef(key);
  useEffect(() => {
    if (last.current === key) return;
    last.current = key;
    const all = after.map((ms) => setTimeout(() => void read(), ms));
    return () => all.forEach(clearTimeout);
  }, [key, after, read]);
}

/** The last outputs by step made of an answer: each render asks for them, to show and to tell when to read again. */
const made = new WeakMap<OutputsPage, { p: PipelineSummary; outputs: PipelineOutputs }>();
function byStep(page: OutputsPage, p: PipelineSummary): PipelineOutputs {
  const last = made.get(page);
  if (last?.p === p) return last.outputs;
  const outputs = outputsOf(page, p);
  made.set(page, { p, outputs });
  return outputs;
}

/**
 * What the steps of the pipeline left: read after the content, again once an
 * agent takes a workflow, as the outputs of its steps are declared then, every
 * few seconds while files of a step that ended are sent, and after the end of
 * a workflow it took over.
 */
export function useOutputs(p: PipelineSummary): { outputs?: PipelineOutputs; error: boolean } {
  const ready = useAfterPaint();
  const { data, isError, refetch } = useQuery({
    ...outputsQ.all(p.id),
    enabled: ready,
    refetchInterval: ({ state }) => outputsPoll(state.data && byStep(state.data, p), p, Date.now()),
  });
  useAgain(p.workflows.map((w) => w.started_at ?? '').join(), DECLARED_MS, refetch);
  useAgain((p.reused ?? []).map((r) => `${r.workflow_id} ${r.status}`).join(), SENT_MS, refetch);
  return { outputs: data && byStep(data, p), error: isError && !data };
}
