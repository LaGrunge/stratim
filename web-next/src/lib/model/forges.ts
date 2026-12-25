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

// The forges of the server: what each kind has to be set, one as it is typed,
// what is wrong with that, and what is of it in words.
import type { Forge } from '../api/types';
import { count } from '../format';
import { listed, type Fields } from './heldForm';

export type ForgeKind = Forge['type'];

/** An option that only some kinds have, by its key in the API. */
type OptionKey = 'merge-ref' | 'public-only' | 'git-username' | 'oauth-enable-project-admin-scope' | 'executable';

interface KindOf {
  title: string;
  /** where it is, if it is one of all */
  url?: string;
  /** nobody has another one: the address is not asked for */
  fixed?: boolean;
  /** what the variables of the server that set it begin with */
  env: string;
  /** where the OAuth application is made, from its address; and what to press there */
  apps?: { path: string; where: string };
  /** it may have another address for logins */
  host?: boolean;
  /** its certificate may be left unchecked */
  verify?: boolean;
  options: readonly OptionKey[];
}

export const KINDS: Record<ForgeKind, KindOf> = {
  github: {
    title: 'GitHub',
    url: 'https://github.com',
    env: 'WOODPECKER_GITHUB_',
    apps: { path: '/settings/applications/new', where: 'Make an OAuth app, not a GitHub App' },
    host: true,
    verify: true,
    options: ['merge-ref', 'public-only'],
  },
  gitlab: {
    title: 'GitLab',
    url: 'https://gitlab.com',
    env: 'WOODPECKER_GITLAB_',
    apps: { path: '/-/user_settings/applications', where: 'Add an application' },
    host: true,
    verify: true,
    options: [],
  },
  gitea: {
    title: 'Gitea',
    env: 'WOODPECKER_GITEA_',
    apps: { path: '/user/settings/applications', where: 'Create an OAuth2 application' },
    host: true,
    verify: true,
    options: [],
  },
  forgejo: {
    title: 'Forgejo',
    env: 'WOODPECKER_FORGEJO_',
    apps: { path: '/user/settings/applications', where: 'Create an OAuth2 application' },
    host: true,
    verify: true,
    options: [],
  },
  bitbucket: {
    title: 'Bitbucket',
    url: 'https://bitbucket.org',
    fixed: true,
    env: 'WOODPECKER_BITBUCKET_',
    apps: { path: '/account/workspaces/', where: 'In the settings of the workspace, under OAuth consumers, add one' },
    options: [],
  },
  'bitbucket-dc': {
    title: 'Bitbucket Data Center',
    env: 'WOODPECKER_BITBUCKET_DC_',
    apps: {
      path: '/plugins/servlet/applinks/listApplicationLinks',
      where: 'Create a link to an external application, incoming',
    },
    host: true,
    options: ['git-username', 'oauth-enable-project-admin-scope'],
  },
  addon: { title: 'Addon', env: 'WOODPECKER_ADDON_FORGE', options: ['executable'] },
};
export const KIND_LIST = Object.entries(KINDS) as [ForgeKind, KindOf][];
const ALL_OPTIONS = new Set<string>(KIND_LIST.flatMap(([, k]) => k.options));

/** Its address, as people say it. */
export const hostOf = (f: Pick<Forge, 'type' | 'url'>) =>
  (f.url || KINDS[f.type]?.url || '').replace(/^https?:\/\//, '').replace(/\/+$/, '') || titleOf(f.type);
/** Of one this page does not know, as the server has it. */
export const titleOf = (type: ForgeKind) => KINDS[type]?.title ?? type;

/** What is of it: 12 repositories and 3 users. */
export const usesWord = ({ repos, users }: Pick<Forge, 'repos' | 'users'>) =>
  [repos && count(repos, 'repository', 'repositories'), users && count(users, 'user')].filter(Boolean).join(' and ');

/** Why it cannot work as it is set; none if nothing is known to be amiss. */
export function lacksWord(f: Forge): string {
  const has = f.options;
  if (f.type === 'addon') return has.executable ? '' : 'does not work: no program is set';
  if (!f.client_id || !f.has_secret) return `nobody can log in: no client ${f.client_id ? 'secret' : 'ID'}`;
  if (f.type === 'bitbucket-dc') {
    if (!has['git-username'] || !f.has_git_password) return 'does not work: no login for git';
    if (typeof has['oauth-enable-project-admin-scope'] !== 'boolean') return 'does not work till it is saved anew';
  }
  return '';
}

/** One as it is typed; what the server tells of it has the name it is told by. */
export interface ForgeDraft {
  type: ForgeKind;
  url: string;
  /** of another kind or address: the same forge has moved there */
  moved: boolean;
  client: string;
  secret: string;
  'git-username': string;
  gitPassword: string;
  'oauth-enable-project-admin-scope': boolean;
  executable: string;
  /** as typed, one after another */
  orgs: string;
  'merge-ref': boolean;
  'public-only': boolean;
  oauth_host: string;
  skip_verify: boolean;
}

const text = (v: unknown) => (typeof v === 'string' ? v : '');

export const draftOf = (f?: Forge): ForgeDraft => ({
  type: f?.type ?? 'github',
  url: f ? f.url : KINDS.github.url!,
  moved: false,
  client: f?.client_id ?? '',
  secret: '',
  'git-username': text(f?.options['git-username']),
  gitPassword: '',
  'oauth-enable-project-admin-scope': f?.options['oauth-enable-project-admin-scope'] === true,
  executable: text(f?.options.executable),
  orgs: f?.orgs.join(', ') ?? '',
  // of a new one as the server has it for one of its environment
  'merge-ref': f?.type === 'github' ? f.options['merge-ref'] === true : true,
  'public-only': f?.options['public-only'] === true,
  oauth_host: f?.oauth_host ?? '',
  skip_verify: f?.skip_verify ?? false,
});

/** Another kind: an address nobody has typed goes with the kind. */
export const withKind = (d: ForgeDraft, type: ForgeKind): Partial<ForgeDraft> => ({
  type,
  ...((!d.url.trim() || cleanUrl(d.type, d.url) === KINDS[d.type]?.url) && { url: KINDS[type].url ?? '' }),
});

const NO_ADDRESS = 'It is not an address, as https://git.example.com is.';
/** The host of a kind that has one for all of the world. */
const ownHost = (type: ForgeKind) => KINDS[type]?.url?.replace('https://', '');

/** An address as the server keeps it, by the same rules, or what is wrong with it. */
function addressOf(type: ForgeKind, typed: string): { url: string; fault?: string } {
  const [, given = 'https', rest = ''] = /^(?:(.*?):\/\/)?(.*)$/s.exec(typed.trim()) ?? [];
  const scheme = given.toLowerCase();
  const [named = '', ...parts] = rest.replace(/\/+$/, '').split('/');
  const host = named.toLowerCase();
  const path = parts.map((part) => '/' + part).join('');
  const bad = { url: '', fault: NO_ADDRESS };
  if (!/^https?$/.test(scheme) || !host || /:$|@|\\/.test(host) || /[\s?#]/.test(rest) || path.includes('//'))
    return bad;
  const url = `${scheme}://${host}`;
  if (!URL.canParse(url)) return bad;
  const only = ownHost(type);
  if (!only || host.replace(/^www\./, '').replace(/:\d+$/, '') !== only) return { url: url + path };
  return path
    ? { url: '', fault: `${only}${path} is a page of the forge: its address is https://${only}.` }
    : { url: `https://${only}` };
}
/** As it is sent; nothing of what is no address. */
export const cleanUrl = (type: ForgeKind, typed: string) => addressOf(type, typed).url;

const BASE = ['type', 'url', 'client', 'oauth_host', 'skip_verify', 'orgs'];

/** What is told of it, each option as a field of its own. */
export const fieldsOf = (f: Forge): Fields => ({
  ...f.options,
  type: f.type,
  url: f.url,
  client: f.client_id,
  oauth_host: f.oauth_host ?? '',
  skip_verify: f.skip_verify,
  orgs: [...f.orgs],
});

/** The same of what is typed: only what its kind has. was: the one that is changed; an address that says the same stays as it is stored. */
export function typedOf(d: ForgeDraft, was?: Forge): Fields {
  const kind = KINDS[d.type];
  const typed = kind?.fixed ? kind.url! : cleanUrl(d.type, d.url);
  const same = was?.type === d.type && (kind?.fixed || typed === cleanUrl(was.type, was.url));
  const url = same ? was.url : typed;
  const host = kind?.host ? cleanUrl(d.type, d.oauth_host) : '';
  const options: Record<OptionKey, unknown> = {
    'merge-ref': d['merge-ref'],
    'public-only': d['public-only'],
    'git-username': d['git-username'].trim(),
    'oauth-enable-project-admin-scope': d['oauth-enable-project-admin-scope'],
    executable: d.executable.trim(),
  };
  return {
    type: d.type,
    url,
    client: d.type === 'addon' ? '' : d.client.trim(),
    oauth_host: host === typed ? '' : host,
    skip_verify: !!kind?.verify && d.skip_verify,
    orgs: listed(d.orgs),
    ...Object.fromEntries((kind?.options ?? []).map((key) => [key, options[key]])),
  };
}

/** What of it makes the stored secrets those of another forge, or of a looser connection to it: the server
 * asks for them again then. */
export type Moved = 'type' | 'url' | 'oauth_host' | 'skip_verify';
export function movedBy(d: ForgeDraft, was?: Forge): Moved[] {
  if (!was || was.from_env) return [];
  const to = typedOf(d, was);
  // what is typed so far is no address: that is told
  if (!to.url && d.type !== 'addon') return d.type === was.type ? [] : ['type'];
  const old = cleanUrl(was.type, was.url) || (KINDS[was.type]?.url ?? '');
  const url = cleanUrl(d.type, text(to.url));
  const login = (type: ForgeKind, host: unknown, of: string) => cleanUrl(type, text(host)) || of;
  const by: Moved[] = [];
  if (d.type !== was.type) by.push('type');
  if ((url || (KINDS[d.type]?.url ?? '')) !== old) by.push('url');
  // one that only goes along with the address is not told besides
  if ((to.oauth_host || was.oauth_host) && login(d.type, to.oauth_host, url) !== login(was.type, was.oauth_host, old))
    by.push('oauth_host');
  if (to.skip_verify && !was.skip_verify) by.push('skip_verify');
  return by;
}
/** Of these the server is to be told that it is the same forge. */
export const isElsewhere = (by: readonly Moved[]) => by.includes('type') || by.includes('url');

/** What nobody is told, when it is typed. */
export const secretsOf = (d: ForgeDraft): Fields => ({
  ...(d.type !== 'addon' && d.secret && { oauth_client_secret: d.secret.trim() }),
  ...(d.type === 'bitbucket-dc' && d.gitPassword && { 'git-password': d.gitPassword }),
});

/** The fields as the server takes them: an option of another kind stays behind, one nobody here knows goes along. */
export function bodyOf(fields: Fields, { oauth_client_secret, ...password }: Fields = {}, moved = false): Fields {
  const own: readonly string[] = KINDS[fields.type as ForgeKind]?.options ?? [];
  const all = Object.entries(fields);
  return {
    ...Object.fromEntries(all.filter(([key]) => BASE.includes(key))),
    ...(oauth_client_secret !== undefined && { oauth_client_secret }),
    ...(moved && { moved }),
    additional_options: {
      ...Object.fromEntries(all.filter(([key]) => !BASE.includes(key) && (own.includes(key) || !ALL_OPTIONS.has(key)))),
      ...password,
    },
  };
}

export type ForgeFaults = Partial<Record<keyof ForgeDraft, string>>;

/** What is wrong with a field of it, by the field. was: the one that is changed. */
export function faultsOf(d: ForgeDraft, was?: Forge): ForgeFaults {
  // of one of the environment only the organizations are set here
  if (was?.from_env) return {};
  const kind = KINDS[d.type];
  const same = !!was && !movedBy(d, was).length;
  const faults: ForgeFaults = {};
  const url = kind?.fixed ? undefined : addressOf(d.type, d.url);
  if (url?.fault && (d.type !== 'addon' || d.url.trim()))
    faults.url = d.url.trim() ? url.fault : 'It needs an address.';
  if (!d.moved && isElsewhere(movedBy(d, was)))
    faults.moved = 'Tick this if it is the same forge. If it is another one:';
  if (d.type === 'addon') {
    if (!d.executable.trim()) faults.executable = 'It needs the path of its program.';
    return faults;
  }
  if (!d.client.trim()) faults.client = 'It needs the client ID of its OAuth application.';
  if (d.secret ? !d.secret.trim() : !same || !was.has_secret)
    faults.secret = d.secret
      ? 'It is nothing but white space.'
      : was?.has_secret
        ? 'Type it again: the stored one is not kept with this change.'
        : 'It needs the client secret of its OAuth application.';
  if (d.type === 'bitbucket-dc') {
    if (!d['git-username'].trim()) faults['git-username'] = 'It needs a login: repositories are cloned with it.';
    if (d.gitPassword ? !d.gitPassword.trim() : !same || !was.has_git_password)
      faults.gitPassword = d.gitPassword
        ? 'It is nothing but white space.'
        : was?.has_git_password
          ? 'Type it again: the stored one is not kept with this change.'
          : 'It needs the password of this login.';
  }
  const host = kind?.host && d.oauth_host.trim() && addressOf(d.type, d.oauth_host).fault;
  if (host) faults.oauth_host = host;
  return faults;
}

/** Where its OAuth application is made: at the address people see. */
export function appsUrl(d: Pick<ForgeDraft, 'type' | 'url' | 'oauth_host'>): string {
  const kind = KINDS[d.type];
  if (!kind?.apps) return '';
  const at = kind.fixed ? kind.url! : (kind.host && cleanUrl(d.type, d.oauth_host)) || cleanUrl(d.type, d.url);
  return at && at + kind.apps.path;
}

const onOff = (v: unknown) => (v ? 'on' : 'off');
const NOW: Record<string, (v: unknown) => string> = {
  type: (v) => `it is of the kind ${titleOf(v as ForgeKind)} now`,
  url: (v) => `its address is “${v}” now`,
  client: (v) => `the client ID is “${v}” now`,
  oauth_host: (v) => (v ? `the address for logins is “${v}” now` : 'there is no other address for logins now'),
  skip_verify: (v) => `its certificate is ${v ? 'not ' : ''}checked now`,
  orgs: (v) => `the organizations are ${(v as string[]).join(', ') || 'none'} now`,
  'merge-ref': (v) => `building as merged is ${onOff(v)} now`,
  'public-only': (v) => `only public repositories is ${onOff(v)} now`,
  'git-username': (v) => `the login for git is “${v}” now`,
  'oauth-enable-project-admin-scope': (v) => `asking for the rights of project admins is ${onOff(v)} now`,
  executable: (v) => `the program is “${v}” now`,
};
/** What somebody else made of a field, in words. */
export const nowWord = (key: string, f: Fields) => NOW[key]?.(f[key]) ?? `“${key}” is ${JSON.stringify(f[key])} now`;
