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

// The four levels that have settings, and the sections of each, in the order of their pages. Apart from
// settings.ts: Jump to loads it for whoever opens that.
import type { HeldKind } from '../api/held';
import type { RepoRights } from '../api/generated';

export type Level = 'repo' | 'org' | 'you' | 'server';

export interface Section {
  /** in its address */
  key: string;
  title: string;
  /** a setting of it: who is not told of that does not see the section */
  needs?: string;
  /** it is a list of what is set by name, not of settings */
  held?: HeldKind;
}

const PULLS: Section = { key: 'pull-requests', title: 'Pull requests' };
const BUILDS: Section = { key: 'builds', title: 'Builds' };
const ACCESS: Section = { key: 'access', title: 'Access', needs: 'approval.required_for' };
const EXTENSIONS: Section = { key: 'extensions', title: 'Extensions', needs: 'extensions.config.url' };
const SECRETS: Section = { key: 'secrets', title: 'Secrets', held: 'secrets' };
const REGISTRIES: Section = { key: 'registries', title: 'Registries', held: 'registries' };
export const TOKENS: Section = { key: 'tokens', title: 'Tokens' };
export const AGENTS: Section = { key: 'agents', title: 'Agents' };
export const QUEUE: Section = { key: 'queue', title: 'Queue' };
const ABOUT: Section = { key: 'about', title: 'About' };
export const FORGES: Section = { key: 'forges', title: 'Forges' };
export const REPOSITORY: Section = { key: 'repository', title: 'Repository' };
export const USERS: Section = { key: 'users', title: 'Users' };
export const ORGS: Section = { key: 'organizations', title: 'Organizations' };
export const REPOS: Section = { key: 'repositories', title: 'Repositories' };
export const CRONS: Section = { key: 'crons', title: 'Crons' };

/** The sections that are here; the first is what a wide page opens with. */
export const SECTIONS: Record<Level, readonly Section[]> = {
  repo: [PULLS, BUILDS, ACCESS, SECRETS, REGISTRIES, CRONS, EXTENSIONS, REPOSITORY],
  org: [PULLS, BUILDS, ACCESS, SECRETS, REGISTRIES, AGENTS],
  you: [TOKENS, AGENTS, SECRETS, REGISTRIES],
  server: [QUEUE, SECRETS, REGISTRIES, AGENTS, USERS, ORGS, REPOS, FORGES, ABOUT],
};

/** Whether it is not there for who may not see what is in it; the others stay, and tell what one may do. */
export const isWithheld = ({ needs, held, key }: Section) => !!needs || !!held || key === AGENTS.key;

/** Whether the rights are known to be less than the schema asks of who is to see it. */
export const isRefused = (see: string | undefined, rights: Pick<RepoRights, 'push' | 'admin' | 'state'> | undefined) =>
  rights?.state === 'fresh' && !rights.admin && (see === 'admin' || (see === 'push' && !rights.push));
