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

// The filters of the pipelines list, as URL search params and API queries:
// what the router and the live layer need of it on every page (its rows are
// in pipelineList.ts). Pure, so it is tested without a browser.
import type { Pipeline, PipelinesQuery } from '../api/types';
import { firstOf } from '../search';

export const EVENTS = [
  'push',
  'pull_request',
  'pull_request_closed',
  'pull_request_metadata',
  'tag',
  'release',
  'deployment',
  'cron',
  'manual',
] as const;
export const STATUSES = [
  'running',
  'pending',
  'blocked',
  'success',
  'failure',
  'error',
  'killed',
  'canceled',
  'declined',
  'skipped',
] as const;
/** The quick scopes beside the filters; All is no scope. */
export const SCOPES = ['mine', 'failed-today', 'default', 'crons'] as const;
export type Scope = (typeof SCOPES)[number];

export const EVENT_LABEL: Record<string, string> = {
  push: 'Push',
  pull_request: 'Pull request',
  pull_request_closed: 'Pull request closed',
  pull_request_metadata: 'Pull request edited',
  release: 'Release',
  tag: 'Tag',
  deployment: 'Deployment',
  cron: 'Cron',
  manual: 'Manual',
};
export const STATUS_LABEL: Record<string, string> = {
  running: 'Running',
  pending: 'Queued',
  blocked: 'Blocked',
  success: 'Passed',
  failure: 'Failed',
  error: 'Error',
  killed: 'Killed',
  canceled: 'Canceled',
  declined: 'Declined',
  skipped: 'Skipped',
};

/** The search params of /pipelines; every filter lives in the URL. */
export interface ListSearch {
  repo?: string[];
  /** the branch by its whole name, as the API tells it; branch_contains has the place of it */
  branch?: string;
  /** a part of the name of the branch a pipeline is of, or its pull request is from */
  branch_contains?: string;
  event?: string[];
  author?: string;
  status?: string[];
  scope?: Scope;
}

/**
 * A repository's full name as the API takes it: two segments or more (a
 * group's nesting, e.g. group/sub/proj), none empty, of any letters but no
 * white space, control characters or commas (which separate a list).
 */
export const REPO_RE = /^[^\s\p{Cc},/]+(?:\/[^\s\p{Cc},/]+)+$/u;
/** How many repositories one list asks the API for at most (the server's MaxRepos). */
export const MAX_REPOS = 20;
export const MAX_TEXT = 200;

/**
 * A list param: an array (a repeated key) of strings of comma-separated
 * values; only the allowed ones, sorted, once each, max of them at most.
 */
export function listParam(v: unknown, ok: (s: string) => boolean, max = Infinity): string[] | undefined {
  const raw = (Array.isArray(v) ? v : [v]).flatMap((x) => (typeof x === 'string' ? x.split(',') : []));
  const out = [...new Set(raw.map((x) => x.trim()))]
    .filter((x) => x && ok(x))
    .sort()
    .slice(0, max);
  return out.length ? out : undefined;
}

/** A scalar param: of a repeated key, the first (lib/search.ts). */
export function textParam(v: unknown, most = MAX_TEXT): string | undefined {
  const first = firstOf(v);
  const s = typeof first === 'string' || typeof first === 'number' ? String(first).trim() : '';
  return s && s.length <= most ? s : undefined;
}

/** The router's validateSearch of /pipelines: what is not understood is dropped. */
export function validateListSearch(raw: Record<string, unknown>): ListSearch {
  const s: ListSearch = {};
  const repo = listParam(raw.repo, (x) => REPO_RE.test(x), MAX_REPOS);
  if (repo) s.repo = repo;
  const branch = textParam(raw.branch);
  const contains = textParam(raw.branch_contains);
  if (contains) s.branch_contains = contains;
  else if (branch) s.branch = branch;
  const event = listParam(raw.event, (x) => (EVENTS as readonly string[]).includes(x));
  if (event) s.event = event;
  const author = textParam(raw.author);
  if (author) s.author = author;
  const status = listParam(raw.status, (x) => (STATUSES as readonly string[]).includes(x));
  if (status) s.status = status;
  const scope = firstOf(raw.scope);
  if ((SCOPES as readonly unknown[]).includes(scope)) s.scope = scope as Scope;
  return s;
}

const FAILED = ['error', 'failure'];

/**
 * The API query of a list: the filters with the scope folded in. undefined
 * when it cannot be asked yet: no repository, or Mine before the user is known.
 */
export function listQuery(s: ListSearch, scopeRepos: readonly string[], me?: string) {
  const repo = s.repo ?? [...scopeRepos].sort();
  if (!repo.length) return undefined;
  const out: Omit<PipelinesQuery, 'cursor'> = { repo };
  if (s.branch) out.branch = s.branch;
  if (s.branch_contains) out.branch_contains = s.branch_contains;
  let author = s.author;
  let status = s.status;
  let event = s.event;
  switch (s.scope) {
    case 'mine':
      if (!me) return undefined;
      author = me;
      break;
    case 'failed-today':
      status = status ? status.filter((x) => FAILED.includes(x)) : FAILED;
      if (!status.length) status = FAILED;
      break;
    case 'crons':
      event = ['cron'];
      break;
    case 'default':
      event = event ? event.filter((x) => x === 'push' || x === 'cron') : ['cron', 'push'];
      if (!event.length) event = ['cron', 'push'];
      break;
  }
  if (author) out.author = author;
  if (status) out.status = status;
  if (event) out.event = event;
  return out;
}

/** The branch a pipeline is of: of a pull request, the one it is from. */
const workBranch = (p: Pipeline) => (p.trigger.startsWith('pull_request') ? p.source_branch : p.branch) ?? '';

/** Whether a pipeline belongs in a list of the query, as the server tells it (the live layer places new ones by it). */
export function matchesQuery(p: Pipeline, q: Omit<PipelinesQuery, 'cursor'>): boolean {
  if (!q.repo.includes(p.repo)) return false;
  if (q.branch && p.branch !== q.branch) return false;
  if (q.branch_contains && !workBranch(p).toLowerCase().includes(q.branch_contains.toLowerCase())) return false;
  if (q.author && p.author !== q.author) return false;
  if (q.pull_request && p.pull_request !== q.pull_request) return false;
  if (q.status?.length && !q.status.includes(p.status)) return false;
  if (q.event?.length && !q.event.includes(p.trigger)) return false;
  return true;
}

/** "owner/name" → its route params. */
export function repoParams(full: string): { owner: string; repo: string } {
  // the owner may hold slashes, as GitLab's groups do: the name is the last part
  const i = full.lastIndexOf('/');
  return { owner: full.slice(0, i), repo: full.slice(i + 1) };
}
