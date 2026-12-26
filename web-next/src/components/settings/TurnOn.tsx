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

// The repositories of the user on the forge: those that are not here yet, or
// are turned off, are turned on.
import { Fragment, useEffect, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { forgeReposQ, turnOn, type ForgeRepo } from '../../lib/api/changeRepo';
import { forgeName } from '../../lib/forge';
import { useStyled } from '../../lib/layout';
import { findRepos, turnState } from '../../lib/model/repository';
import { useAct } from '../../lib/useAct';
import { repoSettingsLink } from '../../lib/settingsLinks';
import { Find } from '../filters/Find';
import { RepoTag } from '../RepoTag';
import { Sign } from '../Sign';
import { Unread, Unstyled } from '../Unread';
import { NotDone } from './NotDone';
import { ReadAgain } from './ReadAgain';
import narrow from './SettingsPhone.css?url';
import './Settings.css';
import './Held.css';
import './Repository.css';

/** Shown at once: the search finds the others. */
const SHOWN = 100;
const TITLE = 'Turn on a repository';

/** It goes on in the next line after a / - or _ of it, within a word only where that is too long. */
const broken = (name: string) =>
  name.split(/(?<=[/_-])/).map((part, i) => (
    <Fragment key={i}>
      {i > 0 && <wbr />}
      {part}
    </Fragment>
  ));

export function TurnOn() {
  const qc = useQueryClient();
  const { data, error, isFetching, refetch } = useQuery(forgeReposQ());
  const { busy, failed, run } = useAct();
  const [text, setText] = useState('');
  const [said, setSaid] = useState('');
  /** turned on just now, by the name */
  const [made, setMade] = useState<readonly string[]>([]);
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLUListElement>(null);
  const last = made.at(-1);
  useEffect(() => {
    // the button that had the focus is gone
    if (last) list.current?.querySelector<HTMLElement>(`[data-name="${last}"] a`)?.focus();
  }, [last]);
  if (!useStyled(narrow)) return <Unstyled title={TITLE} />;
  const forge = forgeName(data?.find((r) => r.forge_url)?.forge_url);
  const found = findRepos(data ?? [], text);

  const start = async ({ forge_remote_id, full_name }: ForgeRepo) => {
    if (busy) return;
    setSaid('');
    const r = await run(full_name, { repo: full_name, lost: 'turned on' }, () =>
      turnOn(qc, forge_remote_id, full_name),
    );
    // also when it was not: somebody else may have changed it
    void qc.invalidateQueries({ queryKey: forgeReposQ().queryKey });
    if (!r) return;
    qc.removeQueries({ queryKey: ['run-repo', full_name] });
    if (!r.here) return;
    setMade((m) => [...m, full_name]);
    setSaid(`${full_name} is turned on: the next push starts a pipeline.`);
  };

  const row = (r: ForgeRepo) => {
    const { full_name: name } = r;
    // turned on, it has the name of the forge here too
    const here = made.includes(name) ? name : (r.known_as ?? name);
    const is = made.includes(name) ? 'on' : turnState(r);
    return (
      <li key={`${r.forge_remote_id} ${name}`} data-name={name} className="to">
        <RepoTag repo={name} />
        <b>{broken(name)}</b>
        {is === 'on' ? (
          <span className="st">
            On.{' '}
            <Link className="lnk" {...repoSettingsLink(here)} aria-label={`Settings of ${name}`}>
              Its settings
            </Link>
          </span>
        ) : is === 'conflict' || is === 'gone' ? (
          <span>
            {is === 'gone'
              ? `It is here, but ${forge ?? 'the forge'} has it archived, does not have it any more, or does not show it to you.`
              : 'An older one of this name is here, and has its place. Go on with that one, or delete it.'}{' '}
            <Link className="lnk" {...repoSettingsLink(here, 'repository')} aria-label={`The one here: ${name}`}>
              See the one here
            </Link>
          </span>
        ) : (
          <>
            {is === 'off' && (
              <span className="st">
                Off.{' '}
                <Link className="lnk" {...repoSettingsLink(here, 'repository')} aria-label={`Settings of ${name}`}>
                  Its settings
                </Link>
              </span>
            )}
            <button
              type="button"
              className="btn"
              aria-label={`Turn on ${name}`}
              aria-disabled={!!busy}
              onClick={() => void start(r)}
            >
              {busy === name ? 'Turning on…' : 'Turn on'}
            </button>
          </>
        )}
        {/* the list may know better by now */}
        {failed?.of === name && is !== 'on' && (
          <p className="er" role="alert">
            <NotDone went={failed} what="turned on" />
          </p>
        )}
      </li>
    );
  };

  return (
    <div className="stg ph-full" data-testid="turn-on">
      <div className="crumbs">
        <Sign icon="gear" small />
        <Link to="/settings">Settings</Link>
        <span>/</span>
        <span>{TITLE}</span>
      </div>
      <div className="head">
        <h1>{TITLE}</h1>
      </div>
      <p className="sum">
        These are the repositories you administer on {forge ?? 'the forge'}, and those that are here already. From when
        one is turned on, its pushes and pull requests start pipelines.
      </p>
      <div className="tof">
        <Find
          text={text}
          label="Find a repository"
          inputRef={input}
          onText={setText}
          onEscape={(e) => (text ? setText('') : e.blur())}
        />
        <ReadAgain forge={forge} />
      </div>
      {!data ? (
        error && !isFetching ? (
          <Unread title="The repositories could not be read." error={error} onRetry={() => void refetch()} />
        ) : (
          <div className="card held">
            <p className="none" aria-busy="true">
              Reading them from the forge. With many this takes a while…
            </p>
          </div>
        )
      ) : (
        <div className="card held rep">
          <ul ref={list} aria-label="Repositories">
            {found.slice(0, SHOWN).map(row)}
          </ul>
          {!found.length && (
            <p className="none">
              {text.trim() ? `None has “${text.trim()}” in its name.` : 'The forge tells of none that you administer.'}{' '}
              If one is missing, read them again: it may be new, or your rights to it are.
            </p>
          )}
          {found.length > SHOWN && (
            <p className="none">
              {SHOWN} of {found.length} are shown: the search finds the others.
            </p>
          )}
          <p role="status" className={said ? 'foot h-s' : 'vh'}>
            {said}
          </p>
        </div>
      )}
    </div>
  );
}
