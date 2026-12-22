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

// The small parts the cards of Flakes share.
import { Link } from '@tanstack/react-router';
import { pullLink, runLink } from '../../lib/links';
import type { Failure } from '../../lib/model/flakes';
import { Glyph } from '../glyphs';
import './parts.css';

/** A run of a failure: its number leads to the log of the step, at the line of its cause. */
export function RunRef({ f, passed = false, children }: { f: Failure; passed?: boolean; children?: string }) {
  const { step, number, deleted } = (passed && f.passed) || f.failed;
  if (deleted)
    return children ? null : (
      <span className="lg mono i3" title="The pipeline was deleted, and its log with it">
        <Glyph kind={passed ? 'ok' : 'fail'} size={10} />#{number}
      </span>
    );
  const line = passed ? undefined : f.line;
  return (
    <Link
      {...runLink(f.repo, number, step, line)}
      className={children ? 'lnk' : 'lg mono'}
      title={
        passed
          ? 'Passed on the same code: its log'
          : line
            ? `Failed: its log at line ${line}, the first cause`
            : 'Failed: its log'
      }
      aria-label={children ? undefined : `#${number}, ${passed ? 'passed' : 'failed'}`}
    >
      {children ?? (
        <>
          <Glyph kind={passed ? 'ok' : 'fail'} size={10} />#{number}
        </>
      )}
    </Link>
  );
}

/** The runs of a failure in the order they came. */
export function Runs({ f }: { f: Failure }) {
  return f.runs.map(({ kind }, i) => (
    <span key={kind} className="rn">
      {i > 0 && (
        <span className="i3" aria-hidden="true">
          →
        </span>
      )}
      <RunRef f={f} passed={kind === 'ok'} />
    </span>
  ));
}

/** The pull request it was of, else the branch or what started it. */
export function Origin({ f }: { f: Failure }) {
  if (f.pull === undefined) return <span className="or">{f.origin}</span>;
  return (
    <Link {...pullLink(f.repo, f.pull)} className="or">
      PR #{f.pull}
    </Link>
  );
}

/** A part of the most of its kind, as a bar. */
export function Meter({ part }: { part: number }) {
  return (
    <span className="mt" aria-hidden="true">
      <i style={{ width: `${part * 100}%` }} />
    </span>
  );
}
