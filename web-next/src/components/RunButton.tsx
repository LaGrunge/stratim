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

// In the head of a list: to the form that starts a pipeline, of the repository
// the list is of, or of one to choose.
import { Link } from '@tanstack/react-router';
import { menuKeys, useFocusBack } from '../lib/focus';
import { usePopover } from '../lib/hooks';
import { startLink } from '../lib/links';
import { Icon } from './glyphs';
import { RepoTag } from './RepoTag';
import { Pop } from './Sheet';

export function RunButton({ repos }: { repos: readonly string[] }) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  const button = useFocusBack(open);
  if (!repos.length) return null;
  if (repos.length === 1)
    return (
      <Link className="btn newrun" {...startLink(repos[0]!)} data-testid="run-new">
        Run…
      </Link>
    );
  return (
    <div className="pop-anchor newrun" ref={ref} onKeyDown={menuKeys}>
      <button
        type="button"
        ref={button}
        className="btn"
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={(e) => {
          e.currentTarget.focus();
          setOpen(!open);
        }}
        data-testid="run-new"
      >
        Run…
        <Icon name="chev-d" size={14} />
      </button>
      {open && (
        <Pop className="end" onClose={() => setOpen(false)} role="dialog" name="Run a pipeline of">
          {repos.map((r) => (
            <Link key={r} className="pop-i" {...startLink(r)} onClick={() => setOpen(false)}>
              <RepoTag repo={r} />
              <span className="pop-t">{r}</span>
            </Link>
          ))}
        </Pop>
      )}
    </div>
  );
}
