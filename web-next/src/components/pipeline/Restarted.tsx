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

// What the page of a restart has besides: the runs it goes on from, and of which of them the log
// and the files are that are read. Loaded with the first of them.
import { useLayoutEffect, useRef } from 'react';
import { Link } from '@tanstack/react-router';
import type { PipelineSummary, Step } from '../../lib/api/types';
import { triesOf } from '../../lib/model/credited';
import { ago } from '../../lib/model/days';
import { kindOf } from '../../lib/model/kind';
import { repoParams } from '../../lib/model/pipelines';
import { Glyph } from '../glyphs';
import './Restarted.css';

const page = (p: PipelineSummary, number: number) =>
  ({ to: '/r/$owner/$repo/p/$number', params: { ...repoParams(p.repo), number: String(number) } }) as const;

/** Under the title: which attempt it is, the runs before, each a way to its page. */
export function RestartOf({ p }: { p: PipelineSummary }) {
  const { tries_total, earlier_deleted } = p.restart!;
  const tries = triesOf(p);
  const earlier = tries_total - tries.length;
  // the newest is in sight
  const row = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    if (row.current) row.current.scrollLeft = row.current.scrollWidth;
  }, [p.id]);
  return (
    <div className="ro" data-testid="restart-of">
      <b>{earlier_deleted ? 'Attempts' : `Attempt ${tries_total}${p.superseded_by ? '' : ` of ${tries_total}`}`}</b>
      <span className="tries" role="group" aria-label="Attempts" ref={row}>
        {earlier_deleted ? (
          <span className="i3">earlier deleted</span>
        ) : (
          earlier > 0 && <span className="i3">{earlier} earlier</span>
        )}
        {tries.map((t) => (
          <Link
            key={t.number}
            {...page(p, t.number)}
            aria-current={t.number === p.number ? 'page' : undefined}
            title={t.failed_steps?.length ? `${t.failed_steps.map((s) => s.name).join(', ')} failed` : undefined}
          >
            <Glyph kind={kindOf(t.status)} size={12} label={t.status} />#{t.number}
          </Link>
        ))}
      </span>
    </div>
  );
}

/** Over the log and the files of a step that is not run again: which run they are of, and the way there. */
export function RanIn({ p, step, now }: { p: PipelineSummary; step: Step; now: number }) {
  return (
    <p className="ri" data-testid="ran-in">
      <Glyph kind="credit" size={12} />
      <span>
        From <b>#{step.ran_in}</b>
        {!step.there ? ', which was deleted' : step.finished_at && `, ${ago(step.finished_at, now)}`}. This step was not
        run again.
      </span>
      {step.there && (
        <Link
          className="lnk"
          from="/r/$owner/$repo/p/$number"
          {...page(p, step.ran_in!)}
          search={(s) => ({ ...s, step: step.id })}
        >
          Open #{step.ran_in}
        </Link>
      )}
    </p>
  );
}
