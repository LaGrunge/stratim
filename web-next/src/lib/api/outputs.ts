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

// What the steps of a pipeline left: their tests, and their outputs with the
// files. The keys are in client.ts, as those of all that is kept.
import { queryOptions } from '@tanstack/react-query';
import { outputPath, type OutputRef } from '../model/outputs';
import { get, keys, qs } from './client';
import type { OutputFile, OutputPage, OutputsPage, TestHistory, TestsPage } from './types';

/** The tests of a step, as its log told them; status "all" lists every test that did not pass. */
export const readTests = (stepId: number, query: { status?: string; limit?: number }, signal?: AbortSignal) =>
  get<TestsPage>(`api/v2/steps/${stepId}/tests` + qs({ ...query }), signal);
/** The tests of a pipeline's steps, summed, and those of a status. */
export const readPipelineTests = (
  pipelineId: number,
  query: { status?: string; limit?: number },
  signal?: AbortSignal,
) => get<TestsPage>(`api/v2/pipelines/${pipelineId}/tests` + qs({ ...query }), signal);
/** The outputs of a pipeline's steps, of each attempt. */
const readOutputs = (pipelineId: number, signal?: AbortSignal) =>
  get<OutputsPage>(`api/v2/pipelines/${pipelineId}/outputs`, signal);
/** An output with a page of its files. */
const readOutput = (o: OutputRef, query: { limit?: number; cursor?: string }, signal?: AbortSignal) =>
  get<OutputPage>(outputPath(o) + qs({ attempt: o.attempt, ...query }), signal);
/** The runs of a test in the steps of the same name, up to the step, the newest first. */
export const readTestHistory = (
  stepId: number,
  name: string,
  framework: string | undefined,
  limit: number,
  signal?: AbortSignal,
) => get<TestHistory>(`api/v2/steps/${stepId}/tests/history` + qs({ name, framework, limit }), signal);

/** The files of a page, the most the API gives. */
const FILES_PAGE = 1000;

/** All files of an output, by path. */
async function fetchOutputFiles(o: OutputRef, signal?: AbortSignal): Promise<OutputFile[]> {
  const files: OutputFile[] = [];
  let cursor: string | undefined;
  do {
    const page = await readOutput(o, { limit: FILES_PAGE, cursor }, signal);
    files.push(...page.files);
    cursor = page.next;
  } while (cursor);
  return files;
}

export const outputsQ = {
  /** The outputs of all steps of a pipeline. */
  all: (pipelineId: number) =>
    queryOptions({
      queryKey: keys.outputs(pipelineId),
      queryFn: ({ signal }) => readOutputs(pipelineId, signal),
      staleTime: 30_000,
    }),
  /** The files of an output that is kept: they do not change. */
  files: (o: OutputRef) =>
    queryOptions({
      queryKey: keys.outputFiles(o),
      queryFn: ({ signal }) => fetchOutputFiles(o, signal),
      staleTime: Infinity,
    }),
};
