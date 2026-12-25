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

// Whether an agent will take what waits: of a pipeline, and of the queue, which reads no more of one.
import type { Workflow } from '../api/types';

const NO_AGENT = ['no_matching_agent', 'org_agents_only', 'agents_offline', 'no_capable_agent'];
/** An agent that is brought up when one is needed may not be known yet so long after it is. */
const COMING = ['no_matching_agent', 'agents_offline'];
const COMES_WITHIN_MS = 3 * 60_000;

/** No agent there is now will take the workflow, and none seems to be coming: it does not only wait for its turn. */
export function noAgent(w: Pick<Workflow, 'waiting' | 'status'>, now: number): boolean {
  const { reason = '', since } = w.waiting ?? {};
  if (w.status !== 'pending' || !NO_AGENT.includes(reason)) return false;
  return !COMING.includes(reason) || !since || now - Date.parse(since) >= COMES_WITHIN_MS;
}
