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
import type { PipelineSummary, Step, Workflow } from '../../lib/api/types';
import { runLink } from '../../lib/links';
import { nearly } from '../../lib/model/about';
import { nameOf } from '../../lib/model/actions';
import { creditedOf, tookInAll } from '../../lib/model/credited';
import { workflowKind } from '../../lib/model/pipeline';
import { human } from '../../lib/model/words';
import './RestartText.css';

/** Longer than this it is cut to what fits, until it is pressed. */
const LONG = 90;

/** In the words of the server, one line for each workflow that ran again; the numbers in it lead to those runs. */
export function RestartText({ p }: { p: PipelineSummary }) {
  const [open, setOpen] = useState(false);
  // what failed is what one comes for, then what went on from a step
  const rank = (w: Workflow) =>
    2 * Number(workflowKind(w) === 'fail') + Number(!!w.restart!.from_step && !w.restart!.whole_reason);
  const all = p.workflows.filter((w) => w.restart?.text).sort((a, b) => rank(b) - rank(a));
  if (!all.length) return null;
  const more = all.length - 1;
  const all_s = tookInAll(p);
  const time = [
    p.restart?.saved_s && `saved ${nearly(p.restart.saved_s)}`,
    all_s && `${human(all_s)} over ${p.restart!.tries_total} attempts`,
  ];
  const long = more > 0 || all[0]!.restart!.text!.length > LONG;
  return (
    <div className={'rt' + (long && !open ? ' cut' : '')} data-testid="restart-text">
      <span className="t">
        {(open ? all : all.slice(0, 1)).map((w, i) => (
          <span key={w.id} className="l">
            <b>This run</b> {more > 0 && <span className="mono">{nameOf(w)} </span>}
            <Runs text={inTime(w.restart!.text!, !!p.finished_at)} repo={p.repo} of={creditedOf(w)} />
            {i === 0 && time.filter(Boolean).map((t) => ` · ${t}`)}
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

/** The server tells what the run does: of one that ended, what it did. */
function inTime(text: string, ended: boolean) {
  const t = text.replace(/^from the start/, 'goes $&');
  if (!ended) return t;
  return t
    .replace(/^goes/, 'went')
    .replace(/^runs only/, 'ran only')
    .replace(/(not )?\bruns? (too|again)\b/g, (all, not, how) => (not ? all : `ran ${how}`));
}

/** The text with a link at each number of a run that the steps ran in; of one that was deleted it says so. */
function Runs({ text, repo, of }: { text: string; repo: string; of: Step[] }) {
  return text.split(/(#\d+)/).map((part, i) => {
    const s = i % 2 ? of.find((s) => '#' + s.ran_in === part) : undefined;
    if (s && !s.there) return `${part} was deleted`;
    return s ? (
      <Link key={i} className="lnk" {...runLink(repo, s.ran_in!)}>
        {part}
      </Link>
    ) : (
      part
    );
  });
}
