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
// What the server and its forge tell of a sign-in that failed (server/api/login.go), in plain words.

export interface Failure {
  title: string;
  text: string;
  /** what the forge said of it may tell more */
  forge?: boolean;
}

const FORGE_AWAY: Failure = {
  title: 'The forge cannot sign you in now',
  text: 'It has a fault, or too much to do. Try again in a few minutes.',
  forge: true,
};

/** What comes in the address is not ours: cut, between quotes that it cannot close. */
export const quoted = (text: string, most = 300) =>
  `“${text
    .replace(/[\p{Cc}\p{Cf}]/gu, '')
    .replace(/[“”]/g, '"')
    .slice(0, most)
    .replace(/\.$/, '')}”`;

/** By the `error` of the address; `login` is the name on the forge, when it is about that. */
export function failureOf(error: string, login = ''): Failure {
  const name = /^[\w.-]{1,100}$/.test(login) ? ` ${login}` : '';
  switch (error) {
    case 'access_denied':
      return {
        title: 'The forge did not let you in',
        text: 'The sign-in was canceled there, or not allowed. Sign in again, and allow Stratim when the forge asks.',
        forge: true,
      };
    case 'oauth_error':
      return {
        title: 'The forge did not confirm who you are',
        text: 'Sign in again: it may have been away for the moment. GitHub also wants the primary e-mail address of your account to be verified. If it goes on, tell an administrator: what the forge answered is in the log of the server.',
      };
    case 'internal_error':
      return {
        title: 'The sign-in failed on the server',
        text: 'It is not about your account. Try again in a minute. If it goes on, tell an administrator: the reason is in the log of the server.',
      };
    case 'invalid_state':
      return {
        title: 'The sign-in could not be checked',
        text: 'Begin it again.',
      };
    case 'registration_closed':
      return {
        title: 'You have no account here',
        text: 'This server does not open accounts by itself. Ask an administrator to add you, by your login on the forge, then sign in again. If you have an account under another login, change to that on the forge first.',
      };
    case 'org_access_denied':
      return {
        title: 'You are not in an organization that may sign in',
        text: 'Only members of certain organizations of the forge may. If you are in one, let Stratim read it on the forge, then sign in again. Else ask an administrator of the server.',
      };
    case 'name_taken':
      return {
        title: `The name${name} is of another here`,
        text: 'Another user or organization had it on the forge before you. To try again does not help: an administrator of the server is to settle whose it is.',
      };
    case 'forge_changed':
      return {
        title: 'The forge was changed while you signed in',
        text: 'An administrator has changed its settings or deleted it. Sign in again.',
      };
    case 'forge_unanswered':
      return {
        title: 'The forge did not answer',
        text: `So it is not known whether the organization${name} here is yours. Nothing was changed. Try again in a few minutes.`,
      };
    case 'temporarily_unavailable':
    case 'server_error':
      return FORGE_AWAY;
    default:
      return {
        title: 'The forge refused the sign-in',
        text: `It answered ${quoted(error, 60)}. The login of the forge may not be set up right: tell an administrator of the server.`,
        forge: true,
      };
  }
}

/** Where the forge explains it: a link only to the site of one of the forges of this server. */
export function helpOf(uri: string | undefined, forges: readonly string[]): string | undefined {
  if (!uri || !URL.canParse(uri)) return undefined;
  const { protocol, host } = new URL(uri);
  const own = forges.some((f) => host === f || host.endsWith('.' + f));
  return protocol === 'https:' && own ? uri : undefined;
}
