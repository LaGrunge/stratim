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

// What is done to a repository as a whole. When no answer comes the server is
// asked how the repository is now: that tells what became of it.
import { queryOptions, type QueryClient } from '@tanstack/react-query';
import { apiPath } from '../base';
import { isBroken } from '../model/repositoryMark';
import { reasonOf } from '../reason';
import { cancelPipeline, get, HttpError, keys } from './client';
import type { RepoContents, UnfinishedPipeline } from './generated';
import { readRepo, type RepoView } from './repository';
import { allSettings } from './settings';
import { askV1, sendV1 } from './v1';

/** How it went. */
export type Went =
  /** but: what of it did not go, or is left for a person to do */
  | { is: 'done'; now?: RepoView; but?: string }
  /** known: it was surely not done; what: in place of saying so, where a part of it was */
  | { is: 'failed'; known: boolean; why: string; status?: number; what?: string };

/** What there is of it that a deletion takes with it. */
export const contentsQ = (id: number) =>
  queryOptions({
    queryKey: ['repo-contents', id],
    queryFn: ({ signal }) => get<RepoContents>(`api/v2/repos/${id}/contents`, signal),
    staleTime: 0,
    retry: false,
  });

/**
 * Those that no cancel reached yet; what an agent still runs goes on to its end. The answer is why
 * some were not, by the id: one that finished meanwhile is among them, and not in the contents.
 */
export async function cancelUnfinished(
  qc: QueryClient,
  repo: number,
  left: readonly UnfinishedPipeline[],
): Promise<ReadonlyMap<number, string>> {
  const not = new Map<number, string>();
  for (const { id, canceled } of left) {
    if (canceled) continue;
    try {
      await cancelPipeline(qc, id!);
    } catch (e) {
      not.set(id!, whyNot(e));
    }
  }
  await qc.invalidateQueries({ queryKey: contentsQ(repo).queryKey });
  return not;
}

/** A repository of the forge, as API v1 lists it. */
export interface ForgeRepo {
  /** 0 or none: it was never turned on */
  id?: number;
  forge_remote_id: string;
  full_name: string;
  /** its name here, where the forge has another one */
  known_as?: string;
  active?: boolean;
  private?: boolean;
  forge_url?: string;
  /** another one has its name here */
  has_forge_name_conflict?: boolean;
  /** it is here, but not among those the forge tells of */
  has_no_forge_repo?: boolean;
}

/** All the user may turn on, and those that are on: the forge is asked, so it takes a while. */
export const forgeReposQ = () =>
  queryOptions({
    queryKey: ['forge-repos'],
    queryFn: async ({ signal }) =>
      (await askV1<ForgeRepo[] | null>(apiPath('api/user/repos?all=true'), { signal })) ?? [],
    staleTime: 60_000,
    retry: false,
  });

/** Whether it may have been done though no good answer came. */
const isLost = (e: unknown) => !(e instanceof HttpError) || [408, 502, 503, 504].includes(e.status);
const is404 = (e: unknown) => e instanceof HttpError && e.status === 404;

export function whyNot(e: unknown): string {
  const { status, message } = e instanceof HttpError ? e : { status: 0, message: '' };
  if (status === 401) return 'You are signed out: sign in again in another tab, then try again here.';
  // what API v1 says to who is not an admin
  if (status === 403 && (!message || message === 'User not authorized'))
    return 'Only an admin of the repository may do that.';
  if (status === 404) return 'The repository is not here any more, or you may not see it.';
  return reasonOf(e);
}

const failed = (e: unknown, known = !isLost(e)): Went => ({
  is: 'failed',
  known,
  why: whyNot(e),
  status: e instanceof HttpError ? e.status : undefined,
});

/** What is told of the repositories may be otherwise now. */
const changed = (qc: QueryClient) =>
  Promise.all(
    [keys.repos, ['repo-contents'], ['repository'], ['orgs'], ['repoStates'], allSettings].map((queryKey) =>
      qc.invalidateQueries({ queryKey }),
    ),
  );

/** ref: what it is found by afterwards; held: whether it is as asked for, undefined when that does not tell. */
async function does(
  qc: QueryClient,
  ref: string,
  ask: () => Promise<unknown>,
  held: (now: RepoView) => boolean | undefined,
): Promise<Went> {
  let went: Went;
  try {
    await ask();
    went = { is: 'done', now: await readRepo(ref).catch(() => undefined) };
  } catch (e) {
    went = failed(e);
    if (isLost(e)) {
      const now = await readRepo(ref).catch(() => undefined);
      const is = now && held(now);
      if (is) went = { is: 'done', now };
      else if (is === false) went = { is: 'failed', known: true, why: 'No answer came, and nothing has changed.' };
    }
  }
  void changed(qc);
  return went;
}

const at = (id: number, what = '') => apiPath(`api/repos/${id}${what}`);

/** Its webhook is made anew. */
export const connect = (qc: QueryClient, { id, forge }: RepoView) =>
  does(
    qc,
    String(id),
    () => sendV1(qc, 'POST', at(id!, '/repair')),
    // of a forge that is not checked nothing tells
    ({ forge: now }) => (now?.state === 'ok' && now.checked_at !== forge?.checked_at ? true : undefined),
  );

/** The server uses the access of the user from now on; where that of the other did not work, it connects with it. */
export async function takeOver(qc: QueryClient, repo: RepoView, me: string): Promise<Went & { connected?: Went }> {
  const went = await does(
    qc,
    String(repo.id),
    () => sendV1(qc, 'POST', at(repo.id!, '/chown')),
    (now) => now.forge && now.forge.acts_as === me,
  );
  return went.is === 'done' && isBroken(repo.forge) ? { ...went, connected: await connect(qc, repo) } : went;
}

/** It may have its new name and yet no webhook. */
export async function move(qc: QueryClient, { id, full_name }: RepoView, to: string): Promise<Went> {
  const went = await does(
    qc,
    String(id),
    () => sendV1(qc, 'POST', at(id!, `/move?to=${encodeURIComponent(to)}`)),
    (now) => now.full_name !== full_name,
  );
  if (went.is !== 'failed' || !went.status) return went;
  const now = await readRepo(String(id)).catch(() => undefined);
  return now && now.full_name !== full_name ? { is: 'done', now, but: went.why } : went;
}

export const turnOff = (qc: QueryClient, { id }: RepoView) =>
  does(
    qc,
    String(id),
    () => sendV1(qc, 'DELETE', at(id!, '?remove=false')),
    (now) => !now.active,
  );

/** By what the forge calls it. name: as it is found afterwards. One that somebody else turned on is on. */
export async function turnOn(qc: QueryClient, forgeId: string, name: string): Promise<Went> {
  const went = await does(
    qc,
    name,
    () => sendV1(qc, 'POST', apiPath(`api/repos?forge_remote_id=${encodeURIComponent(forgeId)}`)),
    (now) => now.active,
  );
  if (went.is !== 'failed' || went.status !== 409) return went;
  const now = await readRepo(name).catch(() => undefined);
  return now?.active ? { is: 'done', now } : went;
}

/** One that is turned off. again: it was made anew on the forge, and is connected to that one first. */
export async function turnOnAgain(qc: QueryClient, repo: RepoView, again: boolean): Promise<Went> {
  if (again) {
    const went = await connect(qc, repo);
    if (went.is !== 'done') return went;
  }
  try {
    const is = await askV1<ForgeRepo>(at(repo.id!));
    return await turnOn(qc, is!.forge_remote_id, String(repo.id));
  } catch (e) {
    return failed(e, true);
  }
}

/** One that is gone already is deleted. */
export async function remove(qc: QueryClient, { id, active }: RepoView): Promise<Went> {
  try {
    const is = await sendV1<{ webhook_left?: boolean }>(qc, 'DELETE', at(id!, '?remove=true'));
    if (is?.webhook_left)
      return { is: 'done', but: 'Its webhook could not be taken off the forge: delete it there, in its settings.' };
  } catch (e) {
    if (is404(e)) return { is: 'done' };
    if (!isLost(e)) {
      void changed(qc);
      return failed(e);
    }
    try {
      const now = await readRepo(String(id));
      // it is turned off first: with many pipelines the rest takes a while
      if (now.active && active) return { is: 'failed', known: true, why: 'No answer came, and it is still here.' };
      return { is: 'failed', known: false, why: 'No answer came. It may be on its way still: look again in a minute.' };
    } catch (gone) {
      if (!is404(gone)) return failed(e);
    }
  }
  return { is: 'done' };
}

/** Its pages are not its any more: it has another name, or is gone. */
export function forgetRepo(qc: QueryClient, name: string): void {
  qc.removeQueries({ queryKey: ['run-repo', name] });
  qc.removeQueries({ queryKey: ['repository', name] });
  void changed(qc);
  void qc.invalidateQueries({ queryKey: ['forge-repos'] });
}

/** The server reads anew from the forge which repositories the user may see. */
export async function readAgain(qc: QueryClient): Promise<void> {
  try {
    await sendV1(qc, 'POST', apiPath('api/user/repos/refresh'));
  } catch (e) {
    if (e instanceof HttpError && e.status === 500 && !e.message)
      throw new Error('The forge did not answer as it should. Try again in a while.');
    throw e;
  }
  await Promise.all([keys.repos, ['orgs'], ['forge-repos']].map((queryKey) => qc.invalidateQueries({ queryKey })));
}
