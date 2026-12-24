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

// Under the head of a restart from what failed: from which step it went on, and what passed before.
import { useState } from 'react';
import { Link } from '@tanstack/react-router';
import type { PipelineSummary, Step } from '../../lib/api/types';
import { runLink } from '../../lib/links';
import { creditedOf } from '../../lib/model/credited';
import './RestartText.css';

/** Longer than this it is cut to what fits, until it is pressed. */
const LONG = 90;

/** In the words of the server, one line for each workflow that ran again; the numbers in it lead to those runs. */
export function RestartText({ p }: { p: PipelineSummary }) {
  const [open, setOpen] = useState(false);
  const all = p.workflows.filter((w) => w.restart?.text);
  if (!all.length) return null;
  const more = all.length - 1;
  const long = more > 0 || all[0]!.restart!.text!.length > LONG;
  return (
    <div className={'rt' + (open ? ' all' : '')} data-testid="restart-text">
      <span className="t">
        {(open ? all : all.slice(0, 1)).map((w) => (
          <span key={w.id} className="l">
            <b>This run</b> {more > 0 && <span className="mono">{w.name} </span>}
            <Runs text={w.restart!.text!.replace(/^from the start/, 'goes $&')} repo={p.repo} of={creditedOf(w)} />
          </span>
        ))}
      </span>
      {long && (
        <button className="btn sm quiet" aria-expanded={open} onClick={() => setOpen(!open)}>
          {open ? 'Less' : more > 0 ? `${more} more` : 'More'}
        </button>
      )}
    </div>
  );
}

/** The text with a link at each number of a run that the steps ran in, unless it was deleted. */
function Runs({ text, repo, of }: { text: string; repo: string; of: Step[] }) {
  return text.split(/(#\d+)/).map((part, i) => {
    const s = i % 2 ? of.find((s) => '#' + s.ran_in === part && s.there) : undefined;
    return s ? (
      <Link key={i} className="lnk" {...runLink(repo, s.ran_in!)}>
        {part}
      </Link>
    ) : (
      part
    );
  });
}
