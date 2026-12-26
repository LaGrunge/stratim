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

// The badge of a repository: the state of a branch as a picture for a README.
import { useEffect, useId, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { runQ } from '../../lib/api/run';
import type { RepoView } from '../../lib/api/repository';
import { apiPath } from '../../lib/base';
import { useCopy } from '../../lib/clipboard';
import {
  BADGE,
  BADGE_EVENTS,
  BADGE_KINDS,
  badgePath,
  badgeText,
  type Badge as Is,
  type BadgeKind,
} from '../../lib/model/repository';
import { reasonOf } from '../../lib/reason';
import { Segments } from '../Segments';

/** The kind that was copied last is the first one shown. */
const KEPT = 'stratim.badge-kind';
const kept = (): BadgeKind => {
  try {
    return BADGE_KINDS.find(([k]) => k === localStorage.getItem(KEPT))?.[0] ?? 'markdown';
  } catch {
    return 'markdown';
  }
};
const keep = (kind: BadgeKind) => {
  try {
    localStorage.setItem(KEPT, kind);
  } catch {
    // not kept: Markdown is first again
  }
};

/** hidden: not everybody who reads a README sees it. */
export function Badge({ repo, hidden }: { repo: RepoView; hidden: boolean }) {
  const id = useId();
  const { default_branch, full_name = '', rights } = repo;
  const [kind, setKind] = useState(kept);
  const [badge, setBadge] = useState<Is>(BADGE);
  const { copy, state } = useCopy();
  const set = (to: Partial<Is>) => setBadge((b) => ({ ...b, ...to }));
  // the default one needs no name: the badge follows it when it changes
  const of = { ...badge, branch: badge.branch.trim() === default_branch ? '' : badge.branch };
  const text = badgeText(kind, window.location.origin + apiPath(''), full_name, repo.id!, of);
  const copied = state('it');

  // not a picture for each letter that is typed
  const path = badgePath(repo.id!, of);
  const [shown, setShown] = useState(path);
  useEffect(() => {
    const t = setTimeout(() => setShown(path), 400);
    return () => clearTimeout(t);
  }, [path]);
  const [broken, setBroken] = useState<string>();

  const branches = useQuery({ ...runQ.branches(repo.id!), enabled: !!rights?.push, retry: false });
  return (
    <div className="rw bdg" role="group" aria-label="Badge">
      <div>
        <h3>Badge</h3>
        <p>
          The state of a branch, for a README. It leads to the pipelines.
          {hidden && ' Only who is signed in here and may read the repository sees it.'}
        </p>
      </div>
      <div className="pic">
        {broken === shown ? (
          <span role="alert">The picture could not be read.</span>
        ) : (
          <img src={apiPath(shown)} alt="The badge as it is now" onError={() => setBroken(shown)} />
        )}
      </div>
      <div className="all">
        <div className="bf">
          <div>
            <label htmlFor={id + 'b'}>Branch</label>
            <input
              id={id + 'b'}
              className="in"
              list={id + 'l'}
              value={badge.branch}
              placeholder={default_branch ? `${default_branch}, the default` : 'the default one'}
              autoCapitalize="none"
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => set({ branch: e.target.value })}
            />
            <datalist id={id + 'l'}>
              {branches.data?.items.map((b) => (
                <option key={b} value={b} />
              ))}
            </datalist>
          </div>
          <div>
            <span className="lb">As</span>
            <Segments label="As" value={kind} options={BADGE_KINDS} onChange={setKind} />
          </div>
        </div>
        {branches.error && !branches.isFetching && (
          <p className="er" role="alert">
            The branches could not be listed. {reasonOf(branches.error)} A name can still be typed.{' '}
            <button type="button" className="lnk" onClick={() => void branches.refetch()}>
              Try again
            </button>
          </p>
        )}
        <div className="cp">
          <pre tabIndex={0} aria-label="What to copy">
            {text}
          </pre>
          <button
            type="button"
            className="btn"
            aria-label="Copy the badge"
            onClick={() => {
              keep(kind);
              void copy('it', text);
            }}
          >
            <span role="status">{copied === 'copied' ? 'Copied' : copied ? 'Not copied' : 'Copy'}</span>
          </button>
        </div>
        {copied === 'failed' && (
          <p className="er" role="alert">
            It could not be copied: select it above and copy it yourself.
          </p>
        )}
        <details>
          <summary>Other events, a workflow or a step</summary>
          <div className="cks" role="group" aria-label="Events">
            {BADGE_EVENTS.map(([event, title]) => (
              <label key={event} className="ck">
                <input
                  type="checkbox"
                  checked={badge.events.includes(event)}
                  onChange={(e) =>
                    set({
                      events: BADGE_EVENTS.map(([k]) => k).filter((k) =>
                        k === event ? e.target.checked : badge.events.includes(k),
                      ),
                    })
                  }
                />
                {title}
              </label>
            ))}
          </div>
          {!badge.events.length && <p>With none it is of pushes.</p>}
          <div className="bf">
            {(['workflow', 'step'] as const).map((key) => (
              <div key={key}>
                <label htmlFor={id + key}>{key === 'step' ? 'Step of it' : 'Workflow'}</label>
                <input
                  id={id + key}
                  className="in"
                  value={badge[key]}
                  placeholder={key === 'step' ? 'the whole workflow' : 'the whole pipeline'}
                  autoCapitalize="none"
                  autoComplete="off"
                  spellCheck={false}
                  aria-describedby={key === 'step' ? id + 's' : undefined}
                  onChange={(e) => set({ [key]: e.target.value })}
                />
              </div>
            ))}
          </div>
          {!!badge.step.trim() && !badge.workflow.trim() && (
            <p id={id + 's'}>A step is found by its workflow: name that too.</p>
          )}
        </details>
      </div>
    </div>
  );
}
