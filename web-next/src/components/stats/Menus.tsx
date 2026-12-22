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

// The two menus of the statistics: the period and the repositories.
import { useEffect, useRef, useState } from 'react';
import { Icon } from '../glyphs';
import { Trigger } from '../filters/Trigger';
import { menuKeys, useFocusBack } from '../../lib/focus';
import { usePopover } from '../../lib/hooks';
import { MAX_REPOS } from '../../lib/model/pipelines';
import { reposShown } from '../../lib/model/stats';
import { DEFAULT_DAYS, PERIODS } from '../../lib/model/statsQuery';
import { useScope } from '../../lib/scope';

export function Period({ days, onChange }: { days: number; onChange: (days: number | undefined) => void }) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  const button = useFocusBack(open);
  return (
    <div className="pop-anchor" ref={ref} onKeyDown={menuKeys}>
      <Trigger
        label="Last"
        icon="cal"
        shown={`${days} days`}
        isSet={days !== DEFAULT_DAYS}
        open={open}
        onClick={() => setOpen(!open)}
        btnRef={button}
      />
      {open && (
        <div className="pop" role="dialog" aria-label="Period">
          {PERIODS.map((d) => (
            <button
              key={d}
              type="button"
              role="menuitemradio"
              aria-checked={d === days}
              className={'pop-i' + (d === days ? ' on' : '')}
              onClick={() => {
                onChange(d === DEFAULT_DAYS ? undefined : d);
                setOpen(false);
              }}
            >
              <span className="pop-t">
                {d} days <span className="i3">{d / 7} weeks</span>
              </span>
              {d === days && <Icon name="check" size={14} />}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

/** The repositories chosen are asked for once no other was for this long, or the menu closed. */
const SETTLED_MS = 400;

type Names = readonly string[] | undefined;
const same = (a: Names, b: Names) => a?.join() === b?.join();

/** A choice made click by click: what is chosen so far, and one onChange for all of it. */
function useSettled(value: Names, open: boolean, onChange: (v: string[] | undefined) => void) {
  const [draft, setDraft] = useState<{ v: string[] | undefined }>();
  const pending = useRef<{ v: string[] | undefined; timer: ReturnType<typeof setTimeout> }>(undefined);
  const latest = useRef({ value, onChange });
  latest.current = { value, onChange };
  const send = useRef(() => {
    const p = pending.current;
    if (!p) return;
    clearTimeout(p.timer);
    pending.current = undefined;
    if (same(p.v, latest.current.value)) setDraft(undefined);
    else latest.current.onChange(p.v);
  }).current;
  // the page is gone, and the choice with it
  useEffect(
    () => () => {
      clearTimeout(pending.current?.timer);
      pending.current = undefined;
    },
    [],
  );
  // closed
  useEffect(() => (open ? send : undefined), [open, send]);
  const key = value?.join();
  useEffect(() => {
    if (!pending.current) setDraft(undefined);
  }, [key]);
  return {
    chosen: draft ? draft.v : value,
    choose: (v: string[] | undefined) => {
      clearTimeout(pending.current?.timer);
      pending.current = { v, timer: setTimeout(send, SETTLED_MS) };
      setDraft({ v });
    },
  };
}

export function Repos({
  value,
  shown,
  onChange,
}: {
  /** those the URL names; none: those in scope */
  value: readonly string[] | undefined;
  /** the repositories the answer is of */
  shown: readonly string[];
  onChange: (repo: string[] | undefined) => void;
}) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  const button = useFocusBack(open);
  // the user's are read once the menu is open: the answer needs no list of them
  const { repos: scope, auto, mine } = useScope({ auto: open });
  const { chosen, choose } = useSettled(value, open, onChange);
  const names = new Set(chosen);
  const options = [...new Set([...scope, ...shown, ...names])].sort();
  const cut = auto && (mine?.length ?? 0) > MAX_REPOS;
  const toggle = (repo: string) => {
    const next = new Set(names);
    if (!next.delete(repo)) next.add(repo);
    choose(next.size ? [...next].sort() : undefined);
  };
  return (
    <div className="pop-anchor" ref={ref} onKeyDown={menuKeys}>
      <Trigger
        label="Repo"
        icon="repo"
        shown={reposShown(chosen ?? shown)}
        isSet={!!chosen}
        open={open}
        onClick={() => setOpen(!open)}
        btnRef={button}
      />
      {open && (
        <div className="pop" role="dialog" aria-label="Repositories">
          <button
            type="button"
            role="menuitemradio"
            aria-checked={!chosen}
            className={'pop-i' + (chosen ? '' : ' on')}
            onClick={() => choose(undefined)}
          >
            <span className="pop-t">
              All in scope
              {cut && <span className="i3">the first {MAX_REPOS} of your repositories</span>}
            </span>
            {!chosen && <Icon name="check" size={14} />}
          </button>
          {options.map((repo) => (
            <button
              key={repo}
              type="button"
              role="menuitemcheckbox"
              aria-checked={names.has(repo)}
              className={'pop-i' + (names.has(repo) ? ' on' : '')}
              disabled={!names.has(repo) && names.size >= MAX_REPOS}
              onClick={() => toggle(repo)}
            >
              <span className="pop-t">{repo}</span>
              {names.has(repo) && <Icon name="check" size={14} />}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
