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

// The errors of a pipeline itself, as the old UI's "Parse errors" told them:
// why it did not run, and the warnings of its config.
import type { ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { configQuery } from '../../lib/api/menu';
import type { PipelineConfig, PipelineErrorView, PipelineSummary } from '../../lib/api/types';
import { useAfterPaint } from '../../lib/hooks';
import { configLink } from '../../lib/links';
import { spotOf } from '../../lib/model/config';
import {
  errorPlace,
  errorsTitle,
  errorTag,
  hiddenErrors,
  pipelineWarnings,
  splitErrors,
} from '../../lib/model/pipelineErrors';
import { Glyph } from '../glyphs';
import './PipelineErrors.css';

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`;

/**
 * The errors (a red card) with the warnings below; or the warnings alone,
 * when only they are asked. A pipeline with no workflow did not run; one
 * with workflows ran, and its errors stand beside its first cause.
 */
export function PipelineErrors({ p, warningsOnly }: { p: PipelineSummary; warningsOnly?: boolean }) {
  const { errors, warnings } = splitErrors(p);
  const ready = useAfterPaint();
  // the lines are the server's: where it knows none, nothing leads there
  const { data: config } = useQuery({ ...configQuery(p), enabled: ready && !!p.errors?.some((e) => e.file) });
  const item = (e: PipelineErrorView, i: number) => <Item key={i} e={e} p={p} config={config} />;
  const hidden = hiddenErrors(p);
  const ran = p.workflows.length > 0;
  if (warningsOnly) {
    if (!pipelineWarnings(p)) return null;
    return (
      <section className="cause perr warn" data-testid="pipeline-warnings" id="pipeline-warnings">
        <Warnings list={warnings} total={pipelineWarnings(p)} ran={ran} item={item} />
      </section>
    );
  }
  return (
    <section className="cause nostep perr" data-testid="pipeline-errors">
      <div className="lab">
        <Glyph kind="fail" size={14} />
        {ran ? (
          <b>{errorsTitle(errors)}</b>
        ) : (
          <>
            <b>Did not run</b>
            <span>· {errorsTitle(errors)}</span>
          </>
        )}
      </div>
      <ul>{errors.map(item)}</ul>
      {hidden.errors > 0 && <p className="more">{plural(hidden.errors, 'more error')} not shown</p>}
      {pipelineWarnings(p) > 0 && <Warnings list={warnings} total={pipelineWarnings(p)} ran={ran} item={item} />}
    </section>
  );
}

/** The warnings: all of them counted, those the summary tells listed; "it ran all the same" only of a pipeline that ran. */
function Warnings({
  list,
  total,
  ran,
  item,
}: {
  list: PipelineErrorView[];
  total: number;
  ran: boolean;
  item: (e: PipelineErrorView, i: number) => ReactNode;
}) {
  return (
    <div className="wl">
      <div className="lab">
        <b>{plural(total, 'warning')}</b>
        {ran && <span>· it ran all the same</span>}
        {list.length < total && (
          <span className="more" data-testid="warnings-hidden">
            · showing {list.length} of {total}
          </span>
        )}
      </div>
      {list.length > 0 && <ul>{list.map(item)}</ul>}
    </div>
  );
}

function Item({ e, p, config }: { e: PipelineErrorView; p: PipelineSummary; config?: PipelineConfig }) {
  const spot = config && spotOf(config, e);
  const place = errorPlace(e, spot?.line);
  return (
    <li>
      <span className="tg">{errorTag(e.type)}</span>
      <div>
        <p className="mono">{e.message}</p>
        {(place || e.docs) && (
          <p className="pl">
            {spot ? (
              <Link
                className="lnk mono"
                {...configLink(p, spot)}
                state={({ __TSR_index: at }) => ({ over: at })}
                data-testid="error-line"
              >
                {place}
              </Link>
            ) : (
              place && <span className="mono">{place}</span>
            )}
            {e.docs && (
              <a href={e.docs} target="_blank" rel="noreferrer noopener">
                docs
              </a>
            )}
          </p>
        )}
      </div>
    </li>
  );
}
