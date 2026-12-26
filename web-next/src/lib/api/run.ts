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

// A pipeline started by hand: what it would run, and its start. Apart from
// client.ts, which every page loads.
import { queryOptions, type QueryClient } from '@tanstack/react-query';
import type { RunBase } from '../model/run';
import type { RunSearch } from '../model/runSearch';
import { get, idempotencyKey, post, postHeaders, q, withCsrf } from './client';
import { sendOnce, settle } from './kept';
import { askAgain } from '../reason';
import { pipelineIdOf } from './resolve';
import type { BranchList, PipelineSummary, RunPreview, RunRequest } from './types';

/** A branch gets commits meanwhile: what it would run is asked again. */
const MOVED_MS = 60_000;

/** What a request starts: the pipeline it deploys, or a branch. */
const of = (req: RunRequest): string | number => req.deploy?.pipeline ?? req.branch ?? '';

export const runQ = {
  branches: (repo: number) =>
    queryOptions({
      queryKey: ['branches', repo],
      queryFn: ({ signal }) => get<BranchList>(`api/v2/repos/${repo}/branches`, signal),
      staleTime: 60_000,
      retry: false,
    }),
  /** What a start now would run. Another value of a variable leaves the answer there until the next is in. */
  preview: (qc: QueryClient, repo: number, req: RunRequest) =>
    queryOptions({
      queryKey: ['run-preview', repo, of(req), req],
      // aborted once the form asks for another: the server builds one at a time
      queryFn: ({ signal }) =>
        withCsrf(
          qc,
          (csrf) => post<RunPreview>(`api/v2/repos/${repo}/pipelines/preview`, req, postHeaders(csrf), signal),
          false,
        ),
      staleTime: 10_000,
      gcTime: 60_000,
      refetchInterval: MOVED_MS,
      refetchOnWindowFocus: true,
      ...askAgain,
      placeholderData: (prev, was) => (was?.queryKey[2] === of(req) ? prev : undefined),
    }),
};

/** Who may push gets the values of the variables; the server may first have to ask the forge whether they may. */
const VALUES_AFTER_MS = [500, 1500];
export const valuesMissing = (p: PipelineSummary) => !!p.variable_names?.length && !p.variables;

/** The pipeline to repeat, null for none. */
export async function repeated(qc: QueryClient, repo: string, number: number): Promise<PipelineSummary | null> {
  const id = await pipelineIdOf(qc, repo, number);
  if (id === undefined) return null;
  let p = await qc.fetchQuery(q.pipeline(id));
  for (const ms of VALUES_AFTER_MS) {
    if (!valuesMissing(p)) break;
    await new Promise((done) => setTimeout(done, ms));
    p = await qc.fetchQuery({ ...q.pipeline(id), staleTime: 0 });
  }
  return p;
}

/** The starts in a repository that are kept, see useKept. */
export const startsOf = (repo: number) => `run/${repo}/`;
/** The places of the starts with a value the address does not tell. */
const untold = new Map<string, string>();
/**
 * The place of a start, which is kept with it: by a hash of the address of its form,
 * undefined when that leaves out a value, of its message, and of what the address is
 * over: the pipeline to repeat may not be read again. Of a value the address does not
 * tell nothing is kept, as a hash can be guessed back: after a reload the start is
 * another one.
 */
export function startSlot(repo: number, req: RunRequest, address: RunSearch | undefined, base: RunBase): string {
  if (address) {
    const parts = Object.entries(address)
      .filter(([, v]) => v !== undefined)
      .map(([k, v]) => [k, Array.isArray(v) ? [...v].sort() : v])
      .sort(([a], [b]) => (a! < b! ? -1 : 1));
    const over = [base.branch, base.workflow, Object.keys(base.vars).sort()];
    return startsOf(repo) + hash(JSON.stringify([parts, req.message, over])) + '/';
  }
  const all = JSON.stringify([repo, req]);
  const slot = untold.get(all) ?? startsOf(repo) + idempotencyKey() + '/';
  untold.set(all, slot);
  return slot;
}

/** Starts it, once for the same slot until its answer comes. branch: the one it runs on, to tell. */
export async function startRun(
  qc: QueryClient,
  repo: number,
  req: RunRequest,
  slot: string,
  branch = '',
): Promise<PipelineSummary> {
  const { deploy } = req;
  const s = await sendOnce(
    qc,
    slot,
    (csrf, key) => post<PipelineSummary>(`api/v2/repos/${repo}/pipelines`, req, postHeaders(csrf, key)),
    { note: deploy ? { deploy: `#${deploy.pipeline} to ${deploy.to}` } : { branch, message: req.message ?? '' } },
  );
  // whoever starts another one knew of those without an answer
  settle(startsOf(repo));
  return s;
}

/** cyrb53: enough to tell a few requests apart, and the server refuses a key of another one. */
function hash(text: string): string {
  let a = 0xdeadbeef;
  let b = 0x41c6ce57;
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i);
    a = Math.imul(a ^ c, 2654435761);
    b = Math.imul(b ^ c, 1597334677);
  }
  a = Math.imul(a ^ (a >>> 16), 2246822507) ^ Math.imul(b ^ (b >>> 13), 3266489909);
  b = Math.imul(b ^ (b >>> 16), 2246822507) ^ Math.imul(a ^ (a >>> 13), 3266489909);
  return (4294967296 * (2097151 & b) + (a >>> 0)).toString(36);
}
