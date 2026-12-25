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

// The form of a forge: only what its kind has. Of one of the environment of the
// server it tells what is set there, and takes the organizations alone.
import { useId, useState, type ReactNode } from 'react';
import type { Forge } from '../../lib/api/types';
import { useCopy } from '../../lib/clipboard';
import {
  appsUrl,
  isElsewhere,
  KIND_LIST,
  KINDS,
  movedBy,
  titleOf,
  usesWord,
  withKind,
  type ForgeDraft,
  type ForgeFaults,
  type Moved,
} from '../../lib/model/forges';
import { Icon } from '../glyphs';
import { Field, FormFrame } from './HeldForm';

export interface ForgeFormProps {
  title: string;
  /** the one that is changed, as it was opened */
  of?: Forge;
  /** somebody else deleted it */
  gone: boolean;
  /** where a forge sends back who logs in */
  redirect: string;
  draft: ForgeDraft;
  set: (to: Partial<ForgeDraft>) => void;
  /** what is typed is of another forge: it is added */
  onAnother: () => void;
  faults: ForgeFaults;
  busy: boolean;
  told?: ReactNode;
  onSave: () => void;
  onCancel: () => void;
  onAside: () => void;
}

type TextKey = { [K in keyof ForgeDraft]: ForgeDraft[K] extends string ? K : never }[Exclude<keyof ForgeDraft, 'type'>];
type CheckKey = 'merge-ref' | 'public-only' | 'skip_verify' | 'oauth-enable-project-admin-scope';

export default function ForgeForm({
  title,
  of,
  gone,
  redirect,
  draft,
  set,
  onAnother,
  faults,
  onSave,
  ...form
}: ForgeFormProps) {
  const id = useId();
  const { busy } = form;
  const kind = KINDS[draft.type];
  const env = of?.from_env;
  const [more, setMore] = useState(draft['public-only'] || draft.skip_verify || !!draft.oauth_host);
  const text = (field: TextKey, label: string, hint?: ReactNode, secret = false) => (
    <Field id={id + field} label={label} fault={faults[field]} hint={hint}>
      <input
        id={id + field}
        className={faults[field] ? 'in bad' : 'in'}
        data-field={field}
        type={secret ? 'password' : 'text'}
        autoComplete={secret ? 'new-password' : 'off'}
        autoCapitalize="none"
        spellCheck={false}
        aria-invalid={!!faults[field]}
        aria-describedby={id + field + 'h'}
        readOnly={busy}
        value={draft[field]}
        onChange={(e) => set({ [field]: e.target.value })}
      />
    </Field>
  );
  const check = (field: CheckKey, label: string, hint: string) => (
    <div className="fd">
      <label className="ck">
        <input
          type="checkbox"
          checked={draft[field]}
          disabled={busy}
          aria-describedby={id + field}
          onChange={(e) => set({ [field]: e.target.checked })}
        />
        {label}
      </label>
      <p id={id + field} className="hp">
        {hint}
      </p>
    </div>
  );
  const orgs = text(
    'orgs',
    'Organizations whose members may log in',
    <>
      {draft.type === 'gitlab' ? 'Full paths of groups' : 'Names'}, with commas between them. They are let in besides
      those of WOODPECKER_ORGS, which holds for every forge: with several, set them here only. With neither,
      organizations are not looked at.
    </>,
  );
  const apps = appsUrl(draft);
  const callback = (
    <div className="fd">
      <span className="lb">Callback address</span>
      <Redirect url={redirect} />
      {kind?.apps && (
        <p className="hp">
          Give it to the OAuth application of this server at the forge. {kind.apps.where}
          {apps ? ': ' : '.'}
          {apps && (
            <a className="lnk" href={apps} target="_blank" rel="noopener noreferrer">
              open {titleOf(draft.type)}
              <Icon name="ext" size={13} />
            </a>
          )}
        </p>
      )}
    </div>
  );
  const by = movedBy(draft, of);
  const kept = (has: boolean | undefined, what: string) =>
    !has
      ? 'Once saved it is never shown, to nobody.'
      : by.length
        ? `Type it again: the ${what} that is stored is not kept with this change.`
        : `The ${what} that is stored is never shown, to nobody. Leave this empty to keep it.`;
  // told at the field that is changed: those of the secrets may be out of sight
  const stored = [
    of?.has_secret && 'client secret',
    draft.type === 'bitbucket-dc' && of?.has_git_password && 'password for git',
  ].filter(Boolean);
  const asked = draft.type !== 'addon' && stored.length > 0;
  const again = (fields: readonly Moved[]) =>
    (asked || !!of?.users) &&
    by.some((field) => fields.includes(field)) && (
      <p className="hp warn" role="status">
        {asked && (
          <>
            <b>Type the {stored.join(' and the ')} again.</b> With this change{' '}
            {stored.length > 1 ? 'they are' : 'it is'} not kept.{' '}
          </>
        )}
        {!!of?.users && (
          <>
            <b>{of.users === 1 ? 'Its user has' : `All ${of.users} users of it have`} to log in again.</b> Until then
            the repositories that work in their name do not.
          </>
        )}
      </p>
    );
  const uses = of && usesWord(of);

  return (
    <FormFrame
      {...form}
      title={title}
      onSave={gone ? undefined : onSave}
      note={
        of
          ? by.length
            ? 'It holds from now on.'
            : 'Who has logged in stays so. The rest holds from now on.'
          : 'Several forges on one server are still an experiment.'
      }
    >
      {gone && (
        <p className="er" role="alert">
          <b>Somebody else deleted it meanwhile.</b> There is nothing to save any more.
        </p>
      )}
      {env ? (
        <>
          <Environment of={of} />
          {callback}
          {orgs}
        </>
      ) : (
        <>
          <div className="fd" role="radiogroup" aria-labelledby={id + 'kind'}>
            <span className="lb" id={id + 'kind'}>
              Kind
            </span>
            <div className="cks">
              {KIND_LIST.map(([type, { title: name }]) => (
                <label key={type} className="ck">
                  <input
                    type="radio"
                    name={id + 'kind'}
                    checked={draft.type === type}
                    disabled={busy}
                    onChange={() => set(withKind(draft, type))}
                  />
                  {name}
                </label>
              ))}
            </div>
          </div>
          {!kind?.fixed && text('url', 'Address', 'As the server reaches it.')}
          {of && isElsewhere(by) && (
            <div className="fd">
              <label className="ck">
                <input
                  type="checkbox"
                  checked={draft.moved}
                  disabled={busy}
                  aria-invalid={!!faults.moved}
                  aria-describedby={id + 'moved'}
                  onChange={(e) => set({ moved: e.target.checked })}
                />
                The same forge has moved
              </label>
              <p id={id + 'moved'} className={faults.moved ? 'er' : 'hp'} role={faults.moved && 'alert'}>
                {faults.moved ??
                  (uses
                    ? `The ${uses} of it stay with it, by the ids they have there.`
                    : 'It has the same repositories and users there.')}{' '}
                <button type="button" className="lnk" aria-disabled={busy} onClick={() => !busy && onAnother()}>
                  Add it as another forge
                </button>
              </p>
            </div>
          )}
          {again(['type', 'url'])}
          {draft.type === 'addon' ? (
            text('executable', 'Program', 'The path of the addon on the machine of the server.')
          ) : (
            <>
              {callback}
              {text('client', 'Client ID', draft.type === 'bitbucket' ? 'Bitbucket calls it Key.' : undefined)}
              {text('secret', of ? 'New client secret' : 'Client secret', kept(of?.has_secret, 'secret'), true)}
            </>
          )}
          {draft.type === 'bitbucket-dc' && (
            <>
              {text('git-username', 'Login for git', 'Of a service account: repositories are cloned with it.')}
              {text(
                'gitPassword',
                of ? 'New password for git' : 'Password for git',
                `Or a personal access token. ${kept(of?.has_git_password, 'password')}`,
                true,
              )}
              {check(
                'oauth-enable-project-admin-scope',
                'Ask for the rights of project admins',
                'Then the secrets of an organization can be used, and all of its repositories are listed. The link in Bitbucket has to allow PROJECT_ADMIN.',
              )}
            </>
          )}
          {draft.type === 'github' &&
            check(
              'merge-ref',
              'Build a pull request as merged',
              'With its target, as GitHub merges them. Else its own last commit is built.',
            )}
          {orgs}
          {kind?.host && (
            <button type="button" className="lnk more" aria-expanded={more} onClick={() => setMore(!more)}>
              <Icon name={more ? 'chev-d' : 'chev-r'} size={14} />
              Rarely needed
            </button>
          )}
          {/* what is wrong is not hidden */}
          {kind?.host && (more || faults.oauth_host) && (
            <>
              {text(
                'oauth_host',
                'Another address for logins',
                'Where the browser of who logs in is sent, if it cannot reach the address above.',
              )}
              {again(['oauth_host'])}
              {draft.type === 'github' &&
                check(
                  'public-only',
                  'Only public repositories',
                  'Who logs in is not asked for access to private ones.',
                )}
              {kind.verify &&
                check(
                  'skip_verify',
                  'Do not check the certificate',
                  'Of the connection from the server to the forge. Not for a server in use.',
                )}
              {again(['skip_verify'])}
            </>
          )}
        </>
      )}
    </FormFrame>
  );
}

/** What is set where the server starts. */
function Environment({ of }: { of: Forge }) {
  const kind = KINDS[of.type];
  const { options } = of;
  const has = (v: unknown) => (v ? 'on' : 'off');
  const all: [string, ReactNode][] = [
    ['Kind', titleOf(of.type)],
    ['Address', of.url || kind?.url || 'none'],
    ...(of.type === 'addon'
      ? ([['Program', String(options.executable ?? 'none')]] as [string, ReactNode][])
      : ([
          ['Client ID', of.client_id || 'none'],
          ['Client secret', of.has_secret ? 'set, never shown' : 'none'],
        ] as [string, ReactNode][])),
    ...(of.oauth_host ? ([['Another address for logins', of.oauth_host]] as [string, ReactNode][]) : []),
    ...(kind?.verify ? ([['Certificate', of.skip_verify ? 'not checked' : 'checked']] as [string, ReactNode][]) : []),
    ...(of.type === 'github'
      ? ([
          ['Build a pull request as merged', has(options['merge-ref'])],
          ['Only public repositories', has(options['public-only'])],
        ] as [string, ReactNode][])
      : []),
    ...(of.type === 'bitbucket-dc'
      ? ([
          ['Login for git', String(options['git-username'] || 'none')],
          ['Password for git', of.has_git_password ? 'set, never shown' : 'none'],
          ['Rights of project admins', has(options['oauth-enable-project-admin-scope'])],
        ] as [string, ReactNode][])
      : []),
  ];
  return (
    <>
      <p className="hp">
        <b>It is set by the environment of the server, not here.</b> Change its variables{' '}
        {kind && <span className="mono">{kind.env + (kind.env.endsWith('_') ? '…' : '')}</span>} and start the server
        anew. Only the organizations below are set here.
      </p>
      <dl className="bx fv">
        {all.map(([what, is]) => (
          <div key={what}>
            <dt>{what}</dt>
            <dd>{is}</dd>
          </div>
        ))}
      </dl>
    </>
  );
}

function Redirect({ url }: { url: string }) {
  const { copy, state } = useCopy();
  const is = state('url');
  return (
    <div className="cb">
      <code className="in">{url}</code>
      <button type="button" className="btn" onClick={() => void copy('url', url)}>
        {is === 'copied' ? 'Copied' : is === 'failed' ? 'Not copied' : 'Copy'}
      </button>
    </div>
  );
}
