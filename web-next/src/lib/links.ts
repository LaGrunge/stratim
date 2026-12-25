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

// Where the rows of the pages lead, as the router's Link and navigate take it.
import { repoParams } from './model/pipelines';

export const pullLink = (repo: string, number: number) => ({
  to: '/r/$owner/$repo/pull/$number' as const,
  params: { ...repoParams(repo), number: String(number) },
});

export const runLink = (repo: string, number: number, step?: number, line?: number) => ({
  to: '/r/$owner/$repo/p/$number' as const,
  params: { ...repoParams(repo), number: String(number) },
  search: { step, L: line ? String(line) : undefined },
});

/** A pipeline at a workflow of it. */
export const workflowLink = (repo: string, number: number, pid: number) => ({
  to: '/r/$owner/$repo/p/$number' as const,
  params: { ...repoParams(repo), number: String(number) },
  search: { workflow: pid },
});

/** The config a pipeline ran with, open at a line of a file of it. */
export const configLink = (p: { repo: string; number: number }, at?: { file: string; line?: number }) => ({
  to: '/r/$owner/$repo/p/$number' as const,
  params: { ...repoParams(p.repo), number: String(p.number) },
  search: { view: 'config' as const, file: at?.file, L: at?.line ? String(at.line) : undefined },
});

/** The form that starts a pipeline by hand; from: the number of one to repeat, deploy: of one to deploy. */
export const startLink = (repo: string, search: { branch?: string; from?: number; deploy?: number } = {}) => ({
  to: '/r/$owner/$repo/run' as const,
  params: repoParams(repo),
  search,
});

/** The form of a new cron; copy: the id of one to begin from. */
export const newCronLink = (repo: string, copy?: number) => ({
  to: '/r/$owner/$repo/settings/crons/new' as const,
  params: repoParams(repo),
  search: { copy },
});
/** The form of a cron that is there. */
export const cronFormLink = (repo: string, cron: number) => ({
  to: '/r/$owner/$repo/settings/crons/$cron' as const,
  params: { ...repoParams(repo), cron: String(cron) },
});

/** A cron in the settings of its repository. */
export const cronLink = (repo: string, cron: string) => ({
  to: '/r/$owner/$repo/settings/crons' as const,
  params: repoParams(repo),
  search: { cron },
});
