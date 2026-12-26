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

// Jump to (Ctrl K or /): the screens, the repositories of the user, those in scope
// first, and, for a number, that pipeline of each in scope. A minimal command list; U3
// grows it into search over pull requests, pipelines and steps.
import { useEffect, useMemo, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { Icon, type IconName } from '../glyphs';
import { NAV } from './nav';
import { Close } from '../Sheet';
import { useLayout } from '../../lib/layout';
import { MOST_REPOS, q } from '../../lib/api/client';
import { useScope } from '../../lib/scope';
import { useBackCloses } from '../../lib/sheets';
import { repoTag } from '../../lib/model/kind';
import { findRepos } from '../../lib/model/findRepos';
import { repoParams } from '../../lib/model/pipelines';
import { isBeside } from '../../lib/settingsLinks';
import './JumpTo.css';

interface Entry {
  key: string;
  label: string;
  hint: string;
  icon: IconName;
  go: () => void;
}

export default function JumpTo({ onClose }: { onClose: () => void }) {
  const navigate = useNavigate();
  const scope = useScope().repos;
  // read as it opens the first time, not with the page: those in scope are there meanwhile
  const all = useQuery({ ...q.allRepos(), retry: false });
  const [text, setText] = useState('');
  const [at, setAt] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  /** what had the focus, to give it back when nothing is chosen */
  const from = useRef<Element>(null);
  useEffect(() => {
    from.current ??= document.activeElement;
    input.current?.focus();
  }, []);
  const phone = useLayout() === 'phone';
  const close = () => {
    onClose();
    if (from.current instanceof HTMLElement) from.current.focus();
  };
  useBackCloses(close, phone);

  const mine = all.data?.items;
  /** the server lists no more than the newest */
  const whole = !!mine && mine.length < MOST_REPOS;
  /** the number of a pipeline is typed, which no other repository is asked for */
  const n = /^#?(\d{1,9})$/.exec(text.trim())?.[1];
  const { entries, more } = useMemo(() => {
    const t = text.trim().toLowerCase();
    if (n)
      return {
        entries: scope.map(
          (r): Entry => ({
            key: 'p:' + r + n,
            label: `Pipeline #${n}`,
            hint: r,
            icon: 'pipes',
            go: () => void navigate({ to: '/r/$owner/$repo/p/$number', params: { ...repoParams(r), number: n } }),
          }),
        ),
        more: 0,
      };
    const screens = NAV.filter(({ label }) => label.toLowerCase().includes(t) || (t && 'screen'.includes(t)));
    const found = findRepos(text.trim(), scope, mine, whole);
    return {
      entries: [
        ...screens.map(
          ({ to, label, icon }): Entry => ({
            key: to,
            label,
            hint: 'screen',
            icon,
            go: () => void ((to === '/settings' && isBeside()) || navigate({ to })),
          }),
        ),
        ...found.repos.map(
          (r): Entry => ({
            key: 'repo:' + r,
            label: r,
            hint: 'pipelines of ' + repoTag(r),
            icon: 'repo',
            go: () => void navigate({ to: '/pipelines', search: { repo: [r] } }),
          }),
        ),
      ],
      more: found.more,
    };
  }, [navigate, scope, mine, whole, text, n]);
  /** said under what is found: that it may not be all */
  const note = n
    ? undefined
    : more
      ? `${more} more ${more === 1 ? 'repository' : 'repositories'}: type more of the name.`
      : all.isPending
        ? 'Reading your other repositories…'
        : !mine
          ? 'Your other repositories could not be read.'
          : !whole && text.trim()
            ? `Only your ${MOST_REPOS} newest repositories are searched: type owner/name for another.`
            : undefined;

  const pick = (e: Entry | undefined) => {
    if (!e) return;
    onClose();
    e.go();
  };
  const cur = Math.min(at, Math.max(0, entries.length - 1));
  const list = useRef<HTMLUListElement>(null);

  return (
    <div className="jump-veil" onPointerDown={(e) => e.target === e.currentTarget && close()}>
      <div className="jump" role="dialog" aria-label="Jump to" aria-modal="true">
        <div className="jump-in">
          <Icon name="search" size={16} />
          <input
            ref={input}
            value={text}
            placeholder={
              phone ? 'Screen, repository or number' : 'Jump to a screen, a repository, or a pipeline number…'
            }
            aria-label="Jump to"
            spellCheck={false}
            onChange={(e) => {
              setText(e.target.value);
              setAt(0);
              list.current?.scrollTo(0, 0);
            }}
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.preventDefault();
                e.stopPropagation();
                close();
              } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
                e.preventDefault();
                const d = e.key === 'ArrowDown' ? 1 : -1;
                const to = Math.min(entries.length - 1, Math.max(0, cur + d));
                setAt(to);
                list.current?.children[to]?.scrollIntoView({ block: 'nearest' });
              } else if (e.key === 'Enter') {
                e.preventDefault();
                pick(entries[cur]);
              }
            }}
          />
          {phone ? <Close onClick={close} /> : <kbd>Esc</kbd>}
        </div>
        <ul className="jump-l" role="listbox" aria-label="Places" ref={list}>
          {entries.map((e, i) => (
            <li
              key={e.key}
              role="option"
              aria-selected={i === cur}
              className={i === cur ? 'on' : undefined}
              onPointerMove={() => setAt(i)}
              onClick={() => pick(e)}
            >
              <Icon name={e.icon} />
              <span className="jl">{e.label}</span>
              <span className="jh">{e.hint}</span>
            </li>
          ))}
          {!entries.length && (n || !all.isPending) && <li className="none">Nothing here by that name.</li>}
          {note && <li className="none">{note}</li>}
        </ul>
      </div>
    </div>
  );
}
