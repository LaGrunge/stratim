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
import type { PipelineErrorView, PipelineSummary } from '../../lib/api/types';
import { kindOf } from '../../lib/model/pipeline';
import { errorPlace, errorsTitle, errorTag, splitErrors } from '../../lib/model/pipelineErrors';
import { Glyph } from '../glyphs';
import './PipelineErrors.css';

/** The errors (a red card) with its warnings below; or the warnings alone, when only they are asked. */
export function PipelineErrors({ p, warningsOnly }: { p: PipelineSummary; warningsOnly?: boolean }) {
  const { errors, warnings } = splitErrors(p);
  if (warningsOnly) {
    if (!warnings.length) return null;
    return (
      <section className="cause perr warn" data-testid="pipeline-warnings" id="pipeline-warnings">
        <Warnings list={warnings} ran />
      </section>
    );
  }
  const killed = kindOf(p.status) === 'killed';
  return (
    <section className="cause nostep perr" data-testid="pipeline-errors">
      <div className="lab">
        <Glyph kind={killed ? 'killed' : 'fail'} size={14} />
        <b>{killed ? 'Killed before any step failed' : 'Did not run'}</b>
        <span>· {errorsTitle(errors)}</span>
      </div>
      <ul>
        {errors.map((e, i) => (
          <Item key={i} e={e} />
        ))}
      </ul>
      {warnings.length > 0 && <Warnings list={warnings} />}
    </section>
  );
}

/** The warnings; "it ran all the same" only of a pipeline that did run. */
function Warnings({ list, ran = false }: { list: PipelineErrorView[]; ran?: boolean }) {
  return (
    <div className="wl">
      <div className="lab">
        <b>
          {list.length} warning{list.length === 1 ? '' : 's'}
        </b>
        {ran && <span>· it ran all the same</span>}
      </div>
      <ul>
        {list.map((e, i) => (
          <Item key={i} e={e} />
        ))}
      </ul>
    </div>
  );
}

function Item({ e }: { e: PipelineErrorView }) {
  const place = errorPlace(e);
  return (
    <li>
      <span className="tg">{errorTag(e.type)}</span>
      <div>
        <p className="mono">{e.message}</p>
        {(place || e.docs) && (
          <p className="pl">
            {place && <span className="mono">{place}</span>}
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
