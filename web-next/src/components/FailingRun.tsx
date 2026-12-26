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

// What a row says of a pull request whose CI failed something and runs on: the
// first cause, cut on a wide screen to one line as in the other rows, with all
// of it in its title; then how many more and how far the run is, never cut.
// Shared by the rows of Actions and of the pull requests, whose styles it takes.
import type { ReactNode } from 'react';
import type { Pipeline } from '../lib/api/types';
import type { HeadLine } from '../lib/model/pulls';
import { human } from '../lib/model/words';

export function FailingRun({
  line: { step, cause, more },
  head,
  eta = 0,
  also,
  children,
}: {
  line: Extract<HeadLine, { t: 'failing' }>;
  head: Pipeline;
  /** the seconds left; 0: not told */
  eta?: number;
  /** what else stands in the way, after it: undefined when nothing does */
  also?: ReactNode;
  /** what the row tells before it: its repository and author */
  children?: ReactNode;
}) {
  const path = step && `${step.workflow} › ${step.name}`;
  const why = cause?.title ?? 'cause not found yet';
  return (
    <>
      <div className="s on-fail" title={path ? `${path}: ${why}` : why} data-testid="pull-failing">
        {children} <b className="fail">Failing</b>
        {' · '}
        {path && (
          <>
            <span className="mono path">{path}</span>:{' '}
          </>
        )}
        {why}
      </div>
      <div className="s on-run">
        {more && `${more} · `}still running, {head.steps_ok} of {head.steps_total} ok
        {eta > 0 && ` · ETA ${human(eta).replace(/ \d+s$/, '')}`}
        {also && <> · {also}</>}
      </div>
    </>
  );
}
