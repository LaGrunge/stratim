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

// Jump to (Ctrl K or /): the screens, the repositories in scope and, for a
// number, that pipeline of each. A minimal command list; U3 grows it into
// search over pull requests, pipelines and steps.
import { useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate } from '@tanstack/react-router';
import { Icon, type IconName } from '../glyphs';
import { isBuilt, NAV } from './nav';
import { Close } from '../Sheet';
import { useLayout } from '../../lib/layout';
import { useScope } from '../../lib/scope';
import { useBackCloses } from '../../lib/sheets';
import { repoTag } from '../../lib/model/kind';
import { repoParams } from '../../lib/model/pipelines';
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
  const [text, setText] = useState('');
  const [at, setAt] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  /** what had the focus, to give it back when nothing is chosen */
  const from = useRef<Element>(null);
  useEffect(() => {
    from.current ??= document.activeElement;
    input.current?.focus();
  }, []);
  const layout = useLayout();
  const phone = layout === 'phone';
  const close = () => {
    onClose();
    if (from.current instanceof HTMLElement) from.current.focus();
  };
  useBackCloses(close, phone);

  const entries = useMemo(() => {
    const places = layout === 'wide' ? NAV : NAV.filter((n) => isBuilt(n.to));
    const all: Entry[] = places.map(({ to, label, icon }) => ({
      key: to,
      label,
      hint: isBuilt(to) ? 'screen' : 'screen · later step',
      icon,
      go: () =>
        isBuilt(to) ? void navigate({ to }) : void navigate({ to: '/$section', params: { section: to.slice(1) } }),
    }));
    for (const r of scope)
      all.push({
        key: 'repo:' + r,
        label: r,
        hint: 'pipelines of ' + repoTag(r),
        icon: 'repo',
        go: () => void navigate({ to: '/pipelines', search: { repo: [r] } }),
      });
    const t = text.trim().toLowerCase();
    const n = /^#?(\d{1,9})$/.exec(t)?.[1];
    if (n)
      return scope.map(
        (r): Entry => ({
          key: 'p:' + r + n,
          label: `Pipeline #${n}`,
          hint: r,
          icon: 'pipes',
          go: () => void navigate({ to: '/r/$owner/$repo/p/$number', params: { ...repoParams(r), number: n } }),
        }),
      );
    return t ? all.filter((e) => e.label.toLowerCase().includes(t) || e.hint.includes(t)) : all;
  }, [navigate, scope, text, layout]);

  const pick = (e: Entry | undefined) => {
    if (!e) return;
    onClose();
    e.go();
  };
  const cur = Math.min(at, Math.max(0, entries.length - 1));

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
            }}
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.preventDefault();
                e.stopPropagation();
                close();
              } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
                e.preventDefault();
                const d = e.key === 'ArrowDown' ? 1 : -1;
                setAt(Math.min(entries.length - 1, Math.max(0, cur + d)));
              } else if (e.key === 'Enter') {
                e.preventDefault();
                pick(entries[cur]);
              }
            }}
          />
          {phone ? <Close onClick={close} /> : <kbd>Esc</kbd>}
        </div>
        <ul className="jump-l" role="listbox" aria-label="Places">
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
          {!entries.length && <li className="none">Nothing here by that name.</li>}
        </ul>
      </div>
    </div>
  );
}
