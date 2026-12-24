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

// The branch to run on: a button with its name, that opens the branches of the
// repository with a search. The repository may have more than the server lists:
// any name can be asked for.
import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { runQ } from '../../lib/api/run';
import { menuKeys, useFocusBack } from '../../lib/focus';
import { usePopover } from '../../lib/hooks';
import { findBranches } from '../../lib/model/run';
import { reasonOf } from '../../lib/reason';
import { Icon } from '../glyphs';
import { Pop } from '../Sheet';

/** Branches shown at once: the search finds the others. */
const SHOWN = 50;

export function BranchPick({
  repo,
  branch,
  defaultBranch,
  describedBy,
  fault,
  onPick,
}: {
  repo: number;
  branch: string | undefined;
  defaultBranch: string | undefined;
  describedBy: string;
  fault: boolean;
  onPick: (branch: string) => void;
}) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  const button = useFocusBack(open);
  return (
    <div className="pop-anchor" ref={ref} onKeyDown={menuKeys}>
      <button
        type="button"
        ref={button}
        className={'in' + (fault ? ' bad' : '')}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label={`Branch: ${branch ?? 'the default one'}`}
        aria-describedby={describedBy}
        data-fault={fault || undefined}
        onClick={(e) => {
          e.currentTarget.focus();
          setOpen(!open);
        }}
        data-testid="run-branch"
      >
        <span className="v">{branch ?? '…'}</span>
        {branch !== undefined && branch === defaultBranch && <i>the default</i>}
        <Icon name="chev-d" size={14} />
      </button>
      {open && (
        <Pop className="br" onClose={() => setOpen(false)} role="dialog" name="Branch">
          <Branches
            repo={repo}
            branch={branch}
            defaultBranch={defaultBranch}
            onPick={(b) => {
              onPick(b);
              setOpen(false);
            }}
          />
        </Pop>
      )}
    </div>
  );
}

function Branches({
  repo,
  branch,
  defaultBranch,
  onPick,
}: {
  repo: number;
  branch: string | undefined;
  defaultBranch: string | undefined;
  onPick: (branch: string) => void;
}) {
  const { data, error, isFetching, refetch } = useQuery(runQ.branches(repo));
  const [find, setFind] = useState('');
  const { shown, found } = findBranches(data?.items ?? [], find, SHOWN);
  const typed = find.trim();
  // one the list may lack: the server tells whether it is there
  const other = typed && (!data || data.more) && !data?.items.includes(typed) ? typed : undefined;
  const first = shown[0] ?? other;
  return (
    <>
      <input
        className="in"
        value={find}
        data-first
        autoFocus
        placeholder="Find a branch"
        aria-label="Find a branch"
        autoCapitalize="off"
        autoComplete="off"
        spellCheck={false}
        onChange={(e) => setFind(e.target.value)}
        onKeyDown={(e) => {
          if (e.key !== 'Enter' || !typed || !first) return;
          e.preventDefault();
          onPick(first);
        }}
      />
      <div className="brs">
        {shown.map((b) => (
          <Item
            key={b}
            on={b === branch}
            note={b === defaultBranch ? 'the default' : undefined}
            onPick={() => onPick(b)}
          >
            <Found name={b} find={typed} />
          </Item>
        ))}
        {other && <Item onPick={() => onPick(other)}>Ask for {other}</Item>}
      </div>
      {error ? (
        <div className="none" role="alert">
          <span>The branches could not be read. {reasonOf(error)} A name can still be typed.</span>
          <button type="button" className="btn sm" aria-busy={isFetching} onClick={() => void refetch()}>
            {isFetching ? 'Reading…' : 'Try again'}
          </button>
        </div>
      ) : (
        <p role="status">
          {!data
            ? 'Reading the branches…'
            : !found && !other
              ? 'No branch has this in its name.'
              : `${shown.length} of ${data.items.length}${data.more ? ' and more' : ''} branches`}
        </p>
      )}
    </>
  );
}

function Item({
  on = false,
  note,
  onPick,
  children,
}: {
  on?: boolean;
  note?: string;
  onPick: () => void;
  children: React.ReactNode;
}) {
  return (
    <button type="button" className={'pop-i' + (on ? ' on' : '')} aria-current={on || undefined} onClick={onPick}>
      <span className="pop-t">{children}</span>
      {note && <i>{note}</i>}
      {on && <Icon name="check" size={14} />}
    </button>
  );
}

function Found({ name, find }: { name: string; find: string }) {
  const at = find ? name.toLowerCase().indexOf(find.toLowerCase()) : -1;
  if (at < 0) return name;
  return (
    <>
      {name.slice(0, at)}
      <mark>{name.slice(at, at + find.length)}</mark>
      {name.slice(at + find.length)}
    </>
  );
}
