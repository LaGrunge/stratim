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

// The section Repository in words: how it stands with its forge, its badge, and
// what is lost with it; and the list of those to turn on.
import type { ForgeRepo } from '../api/changeRepo';
import type { RepoContents, RepoForge, UnfinishedPipeline } from '../api/generated';
import { shortAgo } from '../time';
import { joined } from './held';
import { isBroken } from './repositoryMark';

/** How it stands, in a few words; the server tells the reason itself. */
export function forgeTitle({ state, restored_at, last_event_at }: RepoForge, forge: string, now: number): string {
  switch (state) {
    case 'ok':
      return (
        `${forge} connected, ` + (last_event_at ? `last event ${shortAgo(last_event_at, now)}` : 'no event in a week')
      );
    case 'restored':
      return `Restored by the server ${shortAgo(restored_at, now)}`.trimEnd();
    case 'not_found':
      return `Not connected to ${forge}`;
    case 'no_access':
      return `${forge} does not let the server in`;
    case 'unsettled':
      return 'Somebody has to decide';
    default:
      return `Not known whether ${forge} is connected`;
  }
}

/** What it means, after the reason. */
export function forgeSays(is: RepoForge, forge: string): string {
  if (is.state === 'ok') return `Pushes and pull requests on ${forge} start pipelines.`;
  if (is.state === 'restored') return 'It works again, and there is nothing to do.';
  return isBroken(is) ? 'Until then its pushes may start no pipelines.' : '';
}

/** Whether a person is to connect it: the server did not manage it, or does not look at all. */
export const canConnect = (is: RepoForge | undefined) => isBroken(is) || is?.state === 'unchecked';

export const BADGE_KINDS = [
  ['markdown', 'Markdown'],
  ['url', 'Address'],
  ['html', 'HTML'],
] as const;
export type BadgeKind = (typeof BADGE_KINDS)[number][0];

export const BADGE_EVENTS: readonly (readonly [string, string])[] = [
  ['push', 'Push'],
  ['tag', 'Tag'],
  ['release', 'Release'],
  ['pull_request', 'Pull request'],
  ['pull_request_closed', 'Pull request closed'],
  ['pull_request_metadata', 'Pull request edited'],
  ['deployment', 'Deployment'],
  ['cron', 'Cron'],
  ['manual', 'Started by hand'],
];

export interface Badge {
  /** none: the default one */
  branch: string;
  events: readonly string[];
  workflow: string;
  step: string;
}
export const BADGE: Badge = { branch: '', events: ['push'], workflow: '', step: '' };

/** A bracket would end the link of Markdown. */
const enc = (s: string) => encodeURIComponent(s).replace(/[()']/g, (c) => '%' + c.charCodeAt(0).toString(16));

/** The address of the picture, under the root of the server. What is so by itself is not in it. */
export function badgePath(id: number, { branch, events, workflow, step }: Badge): string {
  const asked = [
    branch.trim() && `branch=${enc(branch.trim())}`,
    events.length && events.join() !== 'push' && `events=${enc(events.join())}`,
    workflow.trim() && `workflow=${enc(workflow.trim())}`,
    workflow.trim() && step.trim() && `step=${enc(step.trim())}`,
  ].filter(Boolean);
  return `api/badges/${id}/status.svg` + (asked.length ? '?' + asked.join('&') : '');
}

/** root: of the server, with its host. It leads to the pipelines, of the branch if one is named. */
export function badgeText(kind: BadgeKind, root: string, repo: string, id: number, badge: Badge): string {
  const image = root + badgePath(id, badge);
  const name = repo.split('/').map(enc).join('/');
  const branch = badge.branch.trim();
  const page = root + (branch ? `pipelines?repo=${enc(repo)}&branch=${enc(branch)}` : `r/${name}`);
  const html = (s: string) => s.replace(/&/g, '&amp;');
  if (kind === 'url') return image;
  if (kind === 'html') return `<a href="${html(page)}"><img src="${html(image)}" alt="Pipelines"></a>`;
  return `[![Pipelines](${image})](${page})`;
}

const many = (n: number | undefined, one: string, more = one + 's') =>
  n ? `${n.toLocaleString('en-US')} ${n === 1 ? one : more}` : '';

/** What a deletion takes with it, by kinds; settings: how many are set in the repository. */
export function lossOf({ pipelines, secrets, registries, crons }: RepoContents, settings: number): string[] {
  const held = [many(secrets, 'secret'), many(registries, 'registry', 'registries'), many(crons, 'cron')].filter(
    Boolean,
  );
  return [
    pipelines
      ? `${many(pipelines, 'pipeline')} with ${pipelines === 1 ? 'its' : 'their'} logs and files`
      : 'no pipelines yet',
    held.length ? `${joined(held)} made here` : '',
    settings ? `${many(settings, 'setting')} set here` : '',
  ].filter(Boolean);
}

/** Why it is not to be done now. what: “turned off”, “deleted”. */
export function unfinishedText(left: readonly UnfinishedPipeline[], what: string): string {
  const one = left.length === 1;
  if (left.every((p) => p.canceled))
    return `${many(left.length, 'canceled pipeline')} ${one ? 'is' : 'are'} still to stop on ${one ? 'its agent' : 'the agents'}: this goes by itself, within minutes.`;
  return `${many(left.length, 'pipeline')} ${one ? 'has' : 'have'} not finished: it can be ${what} once ${one ? 'that is' : 'they are'} over.`;
}

/** owner/name, or the address of its page; none when it is neither. */
export function repoNameIn(text: string): string | undefined {
  const parts = text
    .trim()
    .replace(/^https?:\/\/[^/]+\//, '')
    .replace(/(\.git)?\/*$/, '')
    .split('/');
  return parts.length >= 2 && parts.every((p) => /^[\w.~-]+$/.test(p)) ? parts.join('/') : undefined;
}

export type TurnState = 'on' | 'off' | 'new' | 'conflict' | 'gone';
export const turnState = (r: ForgeRepo): TurnState =>
  r.has_forge_name_conflict ? 'conflict' : r.has_no_forge_repo ? 'gone' : r.active ? 'on' : r.id ? 'off' : 'new';

/** By name; what is typed is of any part of it, in any order. */
export function findRepos(all: readonly ForgeRepo[], find: string): ForgeRepo[] {
  const words = find.toLowerCase().split(/\s+/).filter(Boolean);
  return all
    .filter((r) => words.every((w) => r.full_name.toLowerCase().includes(w)))
    .sort((a, b) => a.full_name.localeCompare(b.full_name));
}
