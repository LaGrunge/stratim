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

// What people type, and what of the settings has to be found by it: the words are those
// of the server (server/model/settings_registry.go).
import { expect, it } from 'vitest';
import schema from '../../../fixtures/settings-schema.json';

const wordsOf = (text: string) => text.toLowerCase().match(/[a-z]+/g) ?? [];
const all = [
  ...schema.sections.map((s) => ({ ...s, options: [] })),
  ...schema.settings.map((s) => ({ ...s, options: s.options ?? [] })),
].map(({ key, title, words, options }) => ({
  key,
  has: wordsOf([key, title, ...words, ...options.map((o) => o.title)].join(' ')),
}));
/** Each word typed is the beginning of a word of what is found. */
const found = (typed: string) =>
  all.filter(({ has }) => wordsOf(typed).every((t) => has.some((w) => w.startsWith(t)))).map(({ key }) => key);

it.each([
  ['webhooks', 'repository', 'extensions', 'accept.pull_requests'],
  ['variables', 'secrets'],
  ['env', 'secrets'],
  ['triggers', 'builds', 'crons'],
  ['schedule', 'crons'],
  ['scheduled', 'crons'],
  ['bot', 'tokens', 'approval.never_for'],
  ['bots', 'tokens'],
  ['api token', 'tokens'],
  ['admins', 'users'],
  ['required reviewers', 'review_before_merge'],
  ['prs', 'pull-requests', 'accept.pull_requests'],
  ['pr', 'pull-requests'],
  ['jira', 'trackers'],
  ['build queue', 'queue'],
  ['maintenance', 'queue'],
  ['pause', 'queue'],
  ['agent token', 'agents'],
  ['runner', 'agents'],
  ['parallel', 'agents'],
  ['only', 'agents'],
  ['only on these agents', 'agents'],
  ['own', 'agents'],
  ['restrict', 'agents'],
  ['status badge', 'repository'],
  ['rename', 'repository'],
  ['repos', 'repositories'],
  ['orgs', 'organizations'],
  ['sso', 'forges'],
  ['sign in', 'forges'],
  ['github', 'forges'],
  ['collaborators', 'access'],
  ['private', 'visibility'],
  ['approvals', 'access', 'approval.required_for'],
  ['privileged', 'trusted.security'],
  ['docker login', 'registries'],
  ['concurrency', 'cancel_previous.events'],
  ['yml', 'config_file'],
  ['version', 'about'],
])('“%s” finds %s', (typed, ...keys) => {
  expect(found(typed)).toEqual(expect.arrayContaining(keys));
});
