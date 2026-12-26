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

import { Link } from '@tanstack/react-router';
import type { PullList } from '../lib/api/types';
import { repoName } from '../lib/model/kind';
import { MAX_REPOS } from '../lib/model/pipelines';
import { forgeOf, listNames, listTroubles } from '../lib/model/listTroubles';
import { Glyph } from './glyphs';
import './ListNotes.css';

/** What a list of open pull requests does not hold, and why; auto: no repositories are chosen, the server took the user's. */
export function ListNotes({ list, auto }: { list: PullList; auto: boolean }) {
  const { warming, stale, reviews_stale: old, inactive, down } = listTroubles(list);
  const names = (repos: string[]) => listNames(repos.map(repoName));
  // the answer does not tell which it read: only those with pull requests, or in trouble
  const read = new Set([...list.items, ...(list.errors ?? [])].map((x) => x.repo)).size;
  return (
    <>
      {auto && read >= MAX_REPOS && (
        <div className="note" role="status" data-testid="pulls-most-repos">
          <Glyph kind="unknown" size={14} />
          <span>
            <b>No more than {MAX_REPOS} of your repositories are listed,</b> those with the newest pipelines. Choose
            others in the rail.
          </span>
        </div>
      )}
      {inactive.length > 0 && (
        <div className="note" role="status" data-testid="pulls-inactive">
          <Glyph kind="unknown" size={14} />
          <span>
            <b>
              {names(inactive)} {inactive.length > 1 ? 'are' : 'is'} not active,
            </b>{' '}
            so {inactive.length > 1 ? 'their' : 'its'} pull requests are not read.
          </span>
        </div>
      )}
      {down.length > 0 && (
        <div className="note" role="status" data-testid="pulls-down">
          <Glyph kind="unknown" size={14} />
          <span>
            <b>
              {names(down)} {down.length > 1 ? 'are' : 'is'} not listed.
            </b>{' '}
            The forge does not answer, and there is no earlier list to show.
          </span>
          <Link className="lnk" to="/pipelines" search={{ repo: [...down].sort(), event: ['pull_request'] }}>
            {down.length > 1 ? 'Their' : 'Its'} pull request runs
          </Link>
        </div>
      )}
      {stale.length > 0 && (
        <div className="note" role="status" data-testid="pulls-stale">
          <Glyph kind="unknown" size={14} />
          <span>
            <b>
              {names(stale)} {stale.length > 1 ? 'are' : 'is'} as last read.
            </b>{' '}
            {forgeOf(list.items, stale) ?? 'The forge'} has not answered for over 15 minutes: pull requests opened,
            closed or pushed to since then are not seen.
          </span>
        </div>
      )}
      {old.length > 0 && (
        <div className="note" role="status" data-testid="pulls-reviews-stale">
          <Glyph kind="unknown" size={14} />
          <span>
            <b>The reviews of {names(old)} are as last read.</b> {forgeOf(list.items, old) ?? 'The forge'} has not told
            them for over 15 minutes: verdicts, threads and conflicts may be others by now.
          </span>
        </div>
      )}
      {warming.length > 0 && (
        <div className="note" role="status" data-testid="pulls-warming">
          <Glyph kind="pend" size={14} />
          <span>Reading the pull requests of {names(warming)}…</span>
        </div>
      )}
    </>
  );
}
