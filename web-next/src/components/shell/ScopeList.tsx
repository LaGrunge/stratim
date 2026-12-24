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

// What the switcher of repositories opens (ScopeSwitch.tsx): the user's own, each with
// how it stands, and any other by its name.
import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useNavigate, useRouter } from '@tanstack/react-router';
import { q } from '../../lib/api/client';
import type { RepoState } from '../../lib/api/types';
import type { ScopeState } from '../../lib/scope';
import { setScope as chooseScope } from '../../lib/prefs';
import { MAX_REPOS, REPO_RE } from '../../lib/model/pipelines';
import { repoTag } from '../../lib/model/kind';
import { Icon } from '../glyphs';
import { Pop } from '../Sheet';
import './ScopeList.css';

export default function ScopeList({ repos: scope, auto, mine, onClose }: ScopeState & { onClose: () => void }) {
  const router = useRouter();
  const navigate = useNavigate();
  // a choice here is of what every screen shows: a repository the address
  // names would hide it
  const setScope = (repos: readonly string[] | null) => {
    chooseScope(repos);
    if ('repo' in router.state.location.search)
      void navigate({ to: '.', search: ({ repo: _, ...rest }: { repo?: unknown }) => rest, replace: true });
  };
  const [text, setText] = useState('');
  const inScope = new Set(scope);
  // a list asks for MAX_REPOS at most: one more is refused, and the switcher says why
  const full = !auto && scope.length >= MAX_REPOS;
  const [refused, setRefused] = useState(false);
  const toggle = (r: string) => {
    if (inScope.has(r)) {
      setRefused(false);
      setScope(scope.filter((x) => x !== r));
    } else if (full) setRefused(true);
    else setScope([...scope, r]);
  };
  const add = () => {
    const v = text.trim();
    if (!REPO_RE.test(v)) return;
    if (full && !inScope.has(v)) {
      setRefused(true);
      return;
    }
    setScope([...scope, v]);
    setText('');
  };
  // the user's repositories in the API's order, after the chosen ones it does not list
  const known = new Set(mine?.map((r) => r.full_name));
  const options = [...scope.filter((r) => !known.has(r)), ...(mine ?? []).map((r) => r.full_name)];
  const asked = options.slice(0, MAX_REPOS).sort();
  const states = useQuery({
    ...q.repoStates(asked),
    enabled: (mine !== undefined || !auto) && asked.length > 0,
  });
  const stateOf = new Map(states.data?.items.map((s) => [s.repo, s]));
  const cut = (mine?.length ?? 0) > MAX_REPOS;
  return (
    <Pop className="up" onClose={onClose} role="dialog" name="Repositories in scope">
      <div className="pop-h">Repositories in scope</div>
      <button
        type="button"
        role="menuitemradio"
        aria-checked={auto}
        className={'pop-i' + (auto ? ' on' : '')}
        onClick={() => {
          setRefused(false);
          setScope(null);
        }}
      >
        <span className="pop-t">My repositories, {cut ? `the ${MAX_REPOS} newest` : 'the newest first'}</span>
        {auto && <Icon name="check" size={14} />}
      </button>
      {options.map((r) => {
        const on = !auto && inScope.has(r);
        return (
          <button
            key={r}
            type="button"
            role="menuitemcheckbox"
            aria-checked={on}
            className={'pop-i' + (on ? ' on' : '')}
            title={r}
            onClick={() => (auto ? setScope([r]) : toggle(r))}
          >
            <Dot s={stateOf.get(r)} />
            <span className="tag">{repoTag(r)}</span>
            <span className="vh">{r}</span>
            <span className="pop-t repos-own" aria-hidden="true">
              <span>{r.slice(0, r.indexOf('/'))}</span>
              <span>{r.slice(r.indexOf('/'))}</span>
            </span>
            <Pulls s={stateOf.get(r)} />
            {on && <Icon name="check" size={14} />}
          </button>
        );
      })}
      {mine === undefined && auto && <div className="pop-h">Reading your repositories…</div>}
      {full && refused && (
        <div className="pop-h" role="status">
          {MAX_REPOS} repositories at most: take one out to add another.
        </div>
      )}
      <form
        className="pop-add"
        onSubmit={(e) => {
          e.preventDefault();
          add();
        }}
      >
        <input
          value={text}
          onChange={(e) => setText(e.target.value)}
          placeholder="owner/name"
          aria-label="Add a repository"
          spellCheck={false}
        />
        <button type="submit" className="btn sm mv" disabled={!REPO_RE.test(text.trim())}>
          Add
        </button>
      </form>
    </Pop>
  );
}

/** What the dot of a repository tells, in words too: its default branch, and the crons when they are what is red. */
function standing(s: RepoState | undefined): string {
  if (!s) return 'its state is not known';
  const crons = s.crons_red + s.crons_missed;
  if (s.main === 'red') return 'its default branch is red';
  if (s.state === 'red') return `${crons} of its crons ${crons === 1 ? 'is' : 'are'} red or did not start`;
  return s.state === 'green' ? 'green' : 'no runs yet';
}

const Dot = ({ s }: { s: RepoState | undefined }) => (
  <i
    className={'repos-dot' + (s?.state === 'red' ? ' bad' : s?.state === 'green' ? '' : ' none')}
    role="img"
    aria-label={standing(s)}
    title={standing(s)}
  />
);

/** Its open pull requests, once they are known. */
const Pulls = ({ s }: { s: RepoState | undefined }) =>
  s?.pulls_open === undefined ? null : (
    <span className="repos-cnt">
      {s.pulls_open} PR{s.pulls_open === 1 ? '' : 's'}
      {!!s.pulls_red && (
        <>
          {' · '}
          <b>{s.pulls_red} red</b>
        </>
      )}
    </span>
  );
