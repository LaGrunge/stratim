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

// Why a pipeline waits for an approval, what set it, and the buttons. Loaded with the
// first pipeline that does: few do.
import { useEffect, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { keys } from '../../lib/api/client';
import type { Approval, PipelineSummary } from '../../lib/api/types';
import { forgeName } from '../../lib/forge';
import { useLayout } from '../../lib/layout';
import { approvalSetting, mayDecide } from '../../lib/model/approval';
import { repoParams } from '../../lib/model/pipelines';
import { repoSettingsLink } from '../../lib/settingsLinks';
import { Icon } from '../glyphs';
import { DecideButtons, type Deciding } from './Approval';
import './WhyItWaits.css';

/** When the summary is read again for the rights the server asks the forge for, in ms after it was. */
const AGAIN = [2_000, 4_000, 10_000, 30_000];

/** Reads the summary again while the rights are not known: the server asks the forge as it is read. */
function useRights(p: PipelineSummary): boolean {
  const qc = useQueryClient();
  const asking = !p.rights.push && p.rights.state !== 'fresh';
  const [tries, setTries] = useState(0);
  useEffect(() => {
    if (!asking || tries >= AGAIN.length) return;
    const t = setTimeout(() => {
      setTries(tries + 1);
      void qc.invalidateQueries({ queryKey: keys.pipeline(p.id), exact: true });
    }, AGAIN[tries]);
    return () => clearTimeout(t);
  }, [qc, p.id, asking, tries]);
  return asking && tries >= AGAIN.length;
}

/** Who set that it waits: a repository by its name alone, as the page tells the rest. */
const setBy = ({ set_by }: Approval) =>
  set_by ? 'set by ' + set_by.slice(set_by.lastIndexOf('/') + 1) : "the server's default";

const sha = (s = '') => s.slice(0, 7);

export default function WhyItWaits({ p, deciding }: { p: PipelineSummary; deciding: Deciding }) {
  const phone = useLayout() === 'phone';
  const gaveUp = useRights(p);
  const forge = forgeName(p.pull_request_url ?? p.commit_url) ?? 'the forge';
  const { may, why } = mayDecide(p, forge);
  const a = p.approval;
  const changes = a?.changes_url;
  const setting = a && approvalSetting(a.required_for);
  return (
    <section className="why" data-testid="why-it-waits">
      <h2>Why it waits</h2>
      <div className="card">
        <div className="wy">
          <b>Somebody who may push has to let it run.</b>
          {a && (
            <>
              <p>{a.reason}</p>
              <p className="st">
                <Icon name="gear" size={14} />
                <span>
                  {p.rights.admin ? (
                    <Link className="lnk" {...repoSettingsLink(p.repo, 'access', 'approval.required_for')}>
                      {setting}
                    </Link>
                  ) : (
                    setting
                  )}
                  <small>{setBy(a)}</small>
                </span>
              </p>
            </>
          )}
          {deciding.outdated && (
            <p className="no" role="status" data-testid="outdated">
              {a?.newer_pipeline ? (
                <>
                  <Link
                    className="lnk"
                    to="/r/$owner/$repo/p/$number"
                    params={{ ...repoParams(p.repo), number: String(a.newer_pipeline) }}
                  >
                    #{a.newer_pipeline}
                  </Link>{' '}
                  is newer and takes its place.
                </>
              ) : (
                <>
                  Its pull request has a newer commit, <code>{sha(a?.newer_commit)}</code>: only that can be approved.
                </>
              )}
            </p>
          )}
          {!may && (
            <p className="no" role="status" data-testid="who-decides">
              {gaveUp
                ? `${forge} does not tell now whether you may push to ${p.repo}. Load the page again later.`
                : why}
            </p>
          )}
        </div>
        {(changes || (may && !phone)) && (
          <div className="wb">
            <span>
              {changes && (
                <a className="lnk" href={changes} target="_blank" rel="noopener noreferrer">
                  See the {a.last_commit_only ? 'last commit' : 'changes'}
                </a>
              )}
              <code>{sha(p.commit)}</code>
              {a?.last_commit_only && <small>there may be more</small>}
            </span>
            {may && !phone && <DecideButtons deciding={deciding} />}
          </div>
        )}
      </div>
    </section>
  );
}
