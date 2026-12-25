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

// The secrets of the fixture at all levels, changed through API v1, and what
// of them holds in a repository with who asks (GET /api/v2/repos/{id}/secrets).
import type { SecretUnsure } from '../src/lib/api/types';
import { orgOf, settingsName } from './settings.ts';

/** many: 50 of all kinds; none; down: they cannot be read. */
export type SecretsMode = 'many' | 'none' | 'down';
type Level = 'repo' | 'org' | 'server';

interface Stored {
  level: Level;
  id: number;
  name: string;
  events: string[];
  images: string[];
  note: string;
}

const EVERY = ['push', 'tag', 'release', 'pull_request', 'deployment', 'cron', 'manual'];
const SETS = [
  ['push', 'tag', 'cron'],
  EVERY,
  ['push', 'cron'],
  ['tag', 'release'],
  ['push', 'pull_request'],
  ['manual'],
];
const ASKS = [['packages'], ['mtr'], ['packages', 'docs'], [], ['mtr', 'bench'], ['build']];
const NAMES =
  'ARTIFACTORY_TOKEN AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY BENCH_DB_PASSWORD BENCH_UPLOAD_KEY CCACHE_S3_KEY ' +
  'CCACHE_S3_SECRET CODECOV_TOKEN COVERITY_EMAIL COVERITY_TOKEN DOCKER_PASSWORD DOCKER_USERNAME DOCS_DEPLOY_KEY ' +
  'FUZZ_BUCKET FUZZ_KEY GHCR_TOKEN GPG_KEY_ID GPG_PASSPHRASE GPG_PRIVATE_KEY JIRA_TOKEN JIRA_USER LICENSE_KEY ' +
  'MATRIX_ROOM MATRIX_TOKEN MIRROR_SSH_KEY NIGHTLY_WEBHOOK NPM_TOKEN PACKAGES_KEY PACKAGES_SECRET PERF_DB_URL ' +
  'PERF_TOKEN PYPI_TOKEN QA_PASSWORD QA_USER RELEASE_APP_ID RELEASE_APP_KEY RSYNC_PASSWORD S3_BUCKET S3_REGION ' +
  'SENTRY_DSN SIGN_CERT SIGN_PASSWORD SLACK_WEBHOOK SONAR_TOKEN SSH_DEPLOY_KEY STAGING_URL TELEGRAM_TOKEN ' +
  'UPLOAD_TOKEN VAULT_ROLE ZULIP_TOKEN';

let mode: SecretsMode = 'many';
let all: Stored[] = [];
let external = false;
let unsure: SecretUnsure[] = [];

const at = (level: Level, id: number, name: string) =>
  all.find((s) => s.level === level && s.id === id && s.name.toLowerCase() === name.toLowerCase());

/** What somebody else does meanwhile: gone, made: a name; events: name:push,tag. */
interface Meanwhile {
  gone?: string;
  made?: string;
  events?: string;
}

export function setSecrets(to?: SecretsMode, given: { external?: string; unsure?: string } & Meanwhile = {}) {
  if (to) {
    mode = to;
    external = given.external === '1';
    unsure = (given.unsure?.split(',') ?? []).map((reason) => ({
      reason: reason as SecretUnsure['reason'],
      ...(reason === 'branches' ? {} : { branch: 'stable-23.10', pipeline: 712 }),
    }));
    all = mode === 'none' ? [] : NAMES.split(' ').flatMap((name, i) => made(name, i));
  }
  const repo = { level: 'repo' as const, id: 2 };
  if (given.gone) all = all.filter((s) => s !== at('repo', 2, given.gone!));
  if (given.made) all.push({ ...repo, name: given.made, events: ['tag'], images: [], note: '' });
  const [name, events] = given.events?.split(':') ?? [];
  const one = name && at('repo', 2, name);
  if (one) one.events = events!.split(',');
}

function made(name: string, i: number): Stored[] {
  const of = (level: Level, id: number): Stored => ({
    level,
    id,
    name,
    events: SETS[i % SETS.length]!,
    images: name.startsWith('DOCKER') ? ['plugins/docker-buildx'] : [],
    note: name === 'COVERITY_TOKEN' ? 'For the weekly scan' : '',
  });
  if (name === 'CCACHE_S3_KEY') return [of('repo', 2), of('org', 1), of('server', 0)];
  return [i % 3 === 1 ? of(i % 2 ? 'org' : 'server', i % 2) : of('repo', 2)];
}

/** Those a level has of its own, as API v1 lists them. */
const ownOf = (level: Level, id: number) =>
  all.filter((s) => s.level === level && s.id === id).sort((a, b) => (a.name < b.name ? -1 : 1));

export function secretsV2(repo: number) {
  const name = settingsName('repo', repo)!;
  const levels = [ownOf('repo', repo), ownOf('org', orgOf(name).id), ownOf('server', 0)];
  const names = [...new Set(levels.flat().map((s) => s.name))].sort();
  return {
    repo: name,
    default_branch: 'stable-23.10',
    can_change: true,
    external,
    configs_read: 4,
    unsure,
    items: names.map((n) => {
      const [is, ...hides] = levels.flatMap((l) => l.filter((s) => s.name === n));
      const i = NAMES.split(' ').indexOf(n);
      const by = i < 0 ? [] : n.startsWith('COVERITY') ? ['coverity'] : ASKS[i % ASKS.length]!;
      const { level, events, images, note } = is!;
      return {
        name: n,
        source: level,
        events,
        images,
        ...(level === 'repo' ? { note } : { note_hidden: true }),
        overrides: hides.map((h) => h.level),
        asked: by.length ? 'yes' : unsure.length ? 'unknown' : 'no',
        asked_by: by.map((workflow) => ({
          workflow,
          steps: ['run'],
          branch: n === 'FUZZ_KEY' ? '11.4' : 'stable-23.10',
          pipeline: 712,
          pipeline_at: new Date().toISOString(),
        })),
      };
    }),
  };
}

interface Answer {
  status: number;
  /** a text: an error */
  body?: unknown;
}

/** API v1 of a level; a value is told to nobody. */
export function secretsApi(
  method: string,
  level: Level,
  id: number,
  name: string | undefined,
  page: number,
  asked: Record<string, unknown>,
): Answer {
  if (mode === 'down') return { status: 500, body: 'Error getting secret list. the store does not answer' };
  if (method === 'GET') return { status: 200, body: ownOf(level, id).slice((page - 1) * 50, page * 50) };
  const { value, ...rest } = asked as Partial<Stored> & { value?: string };
  const is = name === undefined ? undefined : at(level, id, name);
  if (method !== 'POST' && !is) return { status: 404, body: '' };
  if (method === 'DELETE') {
    all = all.filter((s) => s !== is);
    return { status: 204 };
  }
  if (method === 'PATCH') {
    Object.assign(is!, rest);
    return { status: 200, body: is };
  }
  if (!value) return { status: 422, body: 'Error inserting secret. invalid secret value: empty value' };
  if (at(level, id, rest.name!))
    return { status: 409, body: `Error inserting secret "${rest.name}". there is a secret "${rest.name}" already` };
  const one = { events: [], images: [], note: '', ...rest, name: rest.name!, level, id };
  all.push(one);
  return { status: 200, body: one };
}

export const secretsDown = () => mode === 'down';

setSecrets('many');
