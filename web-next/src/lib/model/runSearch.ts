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

// The address of the form that starts a pipeline: read by every page, as the
// routes are, so apart from the form.
import { firstOf } from '../search';
import { listParam, textParam } from './pipelines';

/**
 * The address: a pipeline to repeat, and what differs from it or from the defaults; a variable
 * is v.NAME. Or a pipeline to deploy, where to, and the task.
 */
export type RunSearch = {
  from?: number;
  deploy?: number;
  to?: string;
  task?: string;
  branch?: string;
  workflow?: string;
  /** the variables set to nothing */
  empty?: string[];
  /** the variables of `from` taken out */
  without?: string[];
} & { [name: `v.${string}`]: string | undefined };

/** The longest target or task the server takes. */
export const MAX_DEPLOY_TEXT = 250;

const numberParam = (raw: unknown): number | undefined => {
  const n = Number(textParam(raw));
  return Number.isSafeInteger(n) && n > 0 ? n : undefined;
};

/** The router's validateSearch of the form. */
export function validateRunSearch(raw: Record<string, unknown>): RunSearch {
  const deploy = numberParam(raw.deploy);
  const of = <T>(does: unknown, v: T) => (does ? v : undefined);
  // each is told, as undefined where it is not taken: one left out would stay in the address as it was
  const s: RunSearch = {
    deploy,
    to: of(deploy, textParam(raw.to, MAX_DEPLOY_TEXT)),
    task: of(deploy, textParam(raw.task, MAX_DEPLOY_TEXT)),
    from: of(!deploy, numberParam(raw.from)),
    branch: of(!deploy, textParam(raw.branch)),
    workflow: of(!deploy, textParam(raw.workflow)),
    empty: listParam(raw.empty, () => true),
    without: listParam(raw.without, () => true),
  };
  // a value is taken as it is
  for (const k of Object.keys(raw))
    if (/^v\../.test(k)) s[k as `v.${string}`] = String(firstOf(raw[k]) ?? '') || undefined;
  return s;
}
