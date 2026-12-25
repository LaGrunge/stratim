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

/** Who canceled a pipeline: words, code of the config, and the number of another pipeline. */
export type CanceledPart = string | { code: string } | { run: number };

/** None for what this client does not know. */
export function canceledParts(c: Canceled | undefined): CanceledPart[] | undefined {
  switch (c?.by) {
    case 'user':
      return [c.token ? `Canceled by ${c.token}, a token of ${c.user}` : `Canceled by ${c.user}`];
    case 'step':
      return [`Canceled by step ${c.step} (`, { code: 'failure: cancel' }, ')'];
    case 'newer':
      return ['Canceled: ', { run: c.pipeline ?? 0 }, ' is newer'];
  }
  return undefined;
}

/** What the menu of a pipeline offers not to everyone. */
export interface PipelineMenu {
  metadata: boolean;
  /** put first in the queue */
  first: boolean;
  deploy: boolean;
}

/** Whether a workflow of it waits in the queue. */
export const waits = (p: Pick<PipelineSummary, 'workflows' | 'status'>) =>
  (p.status === 'pending' || p.status === 'running') && p.workflows.some((w) => w.status === 'pending');

/** An admin of the server, signed in with a web browser, puts first what waits; who may push has the metadata, and deploys one that passed where the repository allows it. */
export function pipelineMenu(
  p: Pick<PipelineSummary, 'rights' | 'workflows' | 'status' | 'may_deploy'>,
  me?: Whoami,
): PipelineMenu {
  return {
    metadata: !!p.rights.push,
    first: waits(p) && !!me?.user?.admin && me.token?.kind === 'session',
    deploy: p.status === 'success' && !!p.may_deploy,
  };
}

const NOTHING_WAITS = 'Nothing of it waits in the queue';

export const firstNote = (moved: number, number: number): string =>
  !moved
    ? NOTHING_WAITS
    : `${moved} workflow${moved === 1 ? ' of' : 's of'} #${number} ${moved === 1 ? 'is' : 'are'} first in the queue`;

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
  }
  return `Could not put it first: ${e.message || 'HTTP ' + e.status}.`;
}

/** Why there is no metadata. */
export function metadataError(repo: string, e: unknown): string {
  if (!(e instanceof HttpError)) return 'Could not reach the server. Check the connection and try again.';
  if (e.status === 403) return `To download the metadata you need push access to ${repo}.`;
  return `Could not download the metadata: ${e.message || 'HTTP ' + e.status}.`;
}

/** A name a file may have, as the server makes it. */
const fileName = (s: string) => s.replace(/[<>:"/\\|?*\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/gu, '-');
const repoName = (repo: string) => repo.slice(repo.lastIndexOf('/') + 1);

type Named = { id: number; number: number; repo: string };

export const metadataFile = (p: Omit<Named, 'id'>) => fileName(`${repoName(p.repo)}-${p.number}-metadata.json`);
/** The command that runs a workflow of the pipeline here, with the file the browser stored. */
export const metadataCommand = (p: Omit<Named, 'id'>) =>
  `woodpecker-cli exec --metadata-file ${quoted(metadataFile(p))}`;

/** Where the log of a step is as a file. */
export const logUrl = (stepId: number) => `${API_ROOT}api/v2/steps/${stepId}/log/download`;

/** The command that gets the log of a step under its name. */
export function logCurl(
  p: Omit<Named, 'id'>,
  step: { id: number; workflow: string; name: string },
  origin: string,
): string {
  const name = fileName(`${repoName(p.repo)}-${p.number}-${step.workflow}-${step.name}.log`);
  return `curl -fL -H "Authorization: Bearer $STRATIM_TOKEN" -o ${quoted(name)} ${quoted(origin + logUrl(step.id))}`;
}
