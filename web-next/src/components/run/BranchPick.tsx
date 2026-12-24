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
import { lazy, Suspense, useEffect, useState, type ComponentProps } from 'react';
import { menuKeys, useFocusBack } from '../../lib/focus';
import { usePopover } from '../../lib/hooks';
import { Icon } from '../glyphs';
import { Pop } from '../Sheet';

type Branches = typeof import('./Branches').default;
let ready: Branches | undefined;
const load = async () => {
  const m = await import('./Branches');
  ready = m.default;
  return m;
};
const Later = lazy(load);

/** Once loaded it is there at once, so that what is typed next goes to its search: a lazy one comes a while later even then. */
function List(props: ComponentProps<Branches>) {
  const [Shown] = useState<Branches | typeof Later>(() => ready ?? Later);
  return (
    <Suspense fallback={<p role="status">Reading the branches…</p>}>
      <Shown {...props} />
    </Suspense>
  );
}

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
  // after the form, before it is asked for
  useEffect(() => void load().catch(() => {}), []);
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
          <List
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
