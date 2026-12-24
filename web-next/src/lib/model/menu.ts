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

// The menu of a pipeline and of a step: what it offers to whom, where that leads, and
// what is said after.
import { HttpError } from '../api/client';
import type { Canceled, PipelineSummary, Whoami } from '../api/types';
import { API_ROOT } from '../base';
import { quoted } from './outputs';

/** Who canceled a pipeline, in words; none for what this client does not know. */
export function canceledWords(c: Canceled | undefined): string | undefined {
  switch (c?.by) {
    case 'user':
      return c.token ? `Canceled by ${c.token}, a token of ${c.user}` : `Canceled by ${c.user}`;
    case 'step':
      return `Canceled by step ${c.step} (failure: cancel)`;
    case 'newer':
      return `Canceled: #${c.pipeline} is newer`;
  }
  return undefined;
}

/** What the menu of a pipeline offers. */
export interface PipelineMenu {
  config: boolean;
  metadata: boolean;
  /** put first in the queue */
  first: boolean;
}

/** An admin of the server, signed in with a web browser, puts first what waits; who may push has the metadata. */
export function pipelineMenu(p: Pick<PipelineSummary, 'rights' | 'workflows' | 'status'>, me?: Whoami): PipelineMenu {
  const waits = (p.status === 'pending' || p.status === 'running') && p.workflows.some((w) => w.status === 'pending');
  return {
    config: true,
    metadata: !!p.rights.push,
    first: waits && !!me?.user?.admin && me.token?.kind === 'session',
  };
}

export const firstNote = (moved: number, number: number): string =>
  `${moved} workflow${moved === 1 ? ' of' : 's of'} #${number} ${moved === 1 ? 'is' : 'are'} first in the queue`;

/** Why a pipeline was not put first. */
export function firstError(e: unknown): string {
  if (!(e instanceof HttpError)) return 'Could not reach the server. Check the connection and try again.';
  switch (e.status) {
    case 401:
      return 'Sign in to put a pipeline first.';
    case 403:
      return 'Only an admin of the server puts a pipeline first.';
    case 404:
      return 'The pipeline is gone.';
    case 409:
      return 'Nothing of it waits in the queue.';
  }
  return `Could not put it first: ${e.message || 'HTTP ' + e.status}.`;
}

/** A name a file may have, as the server makes it. */
const fileName = (s: string) => s.replace(/[<>:"/\\|?*\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/gu, '-');
const repoName = (repo: string) => repo.slice(repo.lastIndexOf('/') + 1);

type Named = { id: number; number: number; repo: string };

export const metadataUrl = (p: Pick<Named, 'id'>) => `${API_ROOT}api/v2/pipelines/${p.id}/metadata`;
/** The command that runs a workflow of the pipeline here, with the file the browser stored. */
export const metadataCommand = (p: Omit<Named, 'id'>) =>
  `woodpecker-cli exec --metadata-file ${quoted(fileName(`${repoName(p.repo)}-${p.number}-metadata.json`))}`;

/** Where the log of a step is as a file; without an attempt that of the current one. */
export const logUrl = (stepId: number, attempt?: number) =>
  `${API_ROOT}api/v2/steps/${stepId}/log/download${attempt ? '?attempt=' + attempt : ''}`;

/** The command that gets the log of a step under its name. */
export function logCurl(
  p: Omit<Named, 'id'>,
  step: { id: number; workflow: string; name: string },
  origin: string,
): string {
  const name = fileName(`${repoName(p.repo)}-${p.number}-${step.workflow}-${step.name}.log`);
  return `curl -fL -H "Authorization: Bearer $STRATIM_TOKEN" -o ${quoted(name)} ${quoted(origin + logUrl(step.id))}`;
}
