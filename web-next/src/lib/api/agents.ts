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

// The agents of a level: read from API v2, which tells no token, and changed with
// v1. A token is read alone, when somebody asks to see it, and is kept in no cache.
import { queryOptions, type FetchQueryOptions, type QueryClient } from '@tanstack/react-query';
import { apiPath } from '../base';
import { fieldsOf, type AgentFields } from '../model/agents';
import { changedIn } from '../model/heldForm';
import { isLost, whyOf, type Went } from './changeHeld';
import { HttpError } from './client';
import { agentsAt, agentsQ, allAgents, type Place } from './held';
import type { Agent } from './types';
import { askV1, sendV1 } from './v1';

const path = (place: Place, agent?: number) =>
  apiPath(`api/${agentsAt(place)}${agent === undefined ? '' : `/${agent}`}`);

export async function tokenOf(place: Place, agent: number): Promise<string> {
  const is = await askV1<{ token?: string }>(path(place, agent), {
    headers: { Accept: 'application/json' },
    cache: 'no-store',
  });
  if (!is?.token) throw new Error('The server told none.');
  return is.token;
}

type AgentWent = Went<Agent>;

/** As it is from now on: a read that was on its way before may tell what was. */
async function fresh<T>(qc: QueryClient, query: FetchQueryOptions<T, Error, T, (string | number)[]>): Promise<T> {
  await qc.cancelQueries({ queryKey: query.queryKey });
  return qc.fetchQuery({ ...query, staleTime: 0 });
}
const read = async (qc: QueryClient, place: Place) => (await fresh(qc, agentsQ(place))).items;

const failedBy = (e: unknown, place: Place, known = !isLost(e)): AgentWent => ({
  is: 'failed',
  known,
  why: e instanceof HttpError && e.status === 409 && /running tasks/.test(e.message) ? BUSY : whyOf(e, place),
});
const BUSY = 'It runs a workflow. Turn it off, and delete it once that has ended.';

/** The other levels, and why a pipeline waits, are read again as they are looked at. */
const done = async (qc: QueryClient, id?: number): Promise<AgentWent> => {
  await qc.invalidateQueries({ queryKey: allAgents });
  return { is: 'done', id };
};

export async function addAgent(qc: QueryClient, place: Place, to: AgentFields): Promise<AgentWent> {
  try {
    // the answer has its token: only the id is taken
    const made = await sendV1<{ id: number }>(qc, 'POST', path(place), to);
    return await done(qc, made?.id);
  } catch (e) {
    if (isLost(e)) void qc.invalidateQueries({ queryKey: allAgents });
    return failedBy(e, place);
  }
}

/** was: as it was opened. The server takes all fields at once: what others changed besides is sent as it is. */
export async function changeAgent(
  qc: QueryClient,
  place: Place,
  was: Agent,
  to: Partial<AgentFields>,
): Promise<AgentWent> {
  let now: Agent | undefined;
  try {
    now = (await read(qc, place)).find((a) => a.id === was.id);
  } catch (e) {
    return failedBy(e, place, true);
  }
  if (!now) return { is: 'gone' };
  const before = { ...fieldsOf(was) };
  const is = { ...fieldsOf(now) };
  const mine = changedIn(before, { ...before, ...to });
  const want = { ...before, ...to };
  const keys = changedIn(before, is).filter((key) => mine.includes(key) && changedIn(is, want).includes(key));
  if (keys.length) return { is: 'met', now, keys };
  const body = { ...is, ...Object.fromEntries(Object.entries(want).filter(([key]) => mine.includes(key))) };
  if (!changedIn(is, body).length) return done(qc);
  try {
    await sendV1(qc, 'PATCH', path(place, was.id), body);
  } catch (e) {
    if (e instanceof HttpError && e.status === 404) return { is: 'gone' };
    if (!isLost(e)) return failedBy(e, place);
    const after = await read(qc, place).then(
      (all) => all.find((a) => a.id === was.id),
      () => undefined,
    );
    return after && !changedIn({ ...fieldsOf(after) }, body).length ? done(qc) : failedBy(e, place);
  }
  return done(qc);
}

/** One that is gone already is gone. */
export async function deleteAgent(qc: QueryClient, place: Place, id: number): Promise<AgentWent> {
  try {
    await sendV1(qc, 'DELETE', path(place, id));
  } catch (e) {
    if (!isLost(e) && !(e instanceof HttpError && e.status === 404)) {
      // what it runs by now is told with it
      void qc.invalidateQueries({ queryKey: allAgents });
      return failedBy(e, place);
    }
    try {
      if ((await read(qc, place)).some((a) => a.id === id)) return failedBy(e, place, true);
    } catch {
      return failedBy(e, place);
    }
  }
  return done(qc);
}

interface OrgV1 {
  require_org_agents: boolean;
}
const orgPath = (org: number) => apiPath(`api/orgs/${org}`);

/** Whether the pipelines of an organization run on its own agents only. */
export const onlyOwnQ = (org: number) =>
  queryOptions({
    queryKey: [...allAgents, 'only', org] as (string | number)[],
    queryFn: async ({ signal }) => !!(await askV1<OrgV1>(orgPath(org), { signal }))?.require_org_agents,
    refetchOnWindowFocus: 'always',
    retry: false,
  });

export async function setOnlyOwn(qc: QueryClient, place: Place, to: boolean): Promise<AgentWent> {
  const query = onlyOwnQ(place.id);
  try {
    await sendV1(qc, 'PATCH', orgPath(place.id), { require_org_agents: to });
  } catch (e) {
    if (!isLost(e)) return failedBy(e, place);
    try {
      if ((await fresh(qc, query)) !== to) return failedBy(e, place, true);
    } catch {
      return failedBy(e, place);
    }
  }
  await qc.cancelQueries({ queryKey: query.queryKey });
  qc.setQueryData(query.queryKey, to);
  return { is: 'done' };
}
