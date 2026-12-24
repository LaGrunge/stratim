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

// The next runs of a cron, by its clocks and by the reader's, the nights the
// clocks change, and what else starts then.
import { Fragment } from 'react';
import { Link } from '@tanstack/react-router';
import type { CronPreview, CronView } from '../../lib/api/types';
import { zoneName } from '../../lib/model/crons';
import { byNight, near, nextRuns, sameClock } from '../../lib/model/cronForm';
import { repoSettingsLink } from '../../lib/settingsLinks';

/** Crons that start at the same time, by their names: more are counted. */
const NAMED = 3;

export function NextRuns({
  repo,
  p,
  zone,
  own,
  crons,
  id,
  why,
  off,
  starts,
  old,
}: {
  /** its full name */
  repo: string;
  p: CronPreview | undefined;
  zone: string;
  own: string;
  crons: readonly CronView[];
  /** of the cron itself */
  id: number | undefined;
  /** why there are none */
  why: string | undefined;
  /** it is turned off: these are the runs it would have */
  off: boolean;
  /** something would run: else its last run is met by none */
  starts: boolean;
  /** what is told is of the form as it was before */
  old: boolean;
}) {
  const five = ['', 'Next run', 'Next two runs', 'Next three runs', 'Next four runs'][p?.next.length ?? 5];
  const mine = p && sameClock(p.next, zone, own);
  const beside = near(crons, p?.next[0], id);
  return (
    <section className="ans o3" aria-label="Next runs" data-testid="cron-next">
      <h2>
        {five || 'Next five runs'}
        {off && !why && ', if turned on'}
      </h2>
      {why ? (
        <p>{why}</p>
      ) : !p ? (
        <div className="sk" aria-hidden="true">
          <i style={{ width: '70%' }} />
          <i style={{ width: '70%' }} />
          <i style={{ width: '70%' }} />
        </div>
      ) : (
        <div className={old ? 'old' : undefined}>
          <div className="next">
            <span className="h">{mine ? 'By your clock' : zoneName(zone) || 'UTC'}</span>
            <span className="h y">{!mine && 'for you'}</span>
            {nextRuns(p.next, zone, own).map((r, i) => (
              <Fragment key={i}>
                <span>{r.day}</span>
                <span>{r.time}</span>
                <span className="y">{!mine && r.own}</span>
              </Fragment>
            ))}
          </div>
          {byNight(p.skipped).map((n) => (
            <p key={n.night} className="nt">
              <b>No run on {n.night}</b> at {n.times}: the clocks go forward over it that night.
            </p>
          ))}
          {byNight(p.repeated).map((n) => (
            <p key={n.night} className="nt">
              <b>Runs twice on {n.night}</b> at {n.times}: the clocks go back over it that night.
            </p>
          ))}
          {beside.length > 0 && (
            <p className="nt">
              {beside.length > NAMED ? (
                `${beside.length} other crons start`
              ) : (
                <>
                  <span className="mono">{beside.join(', ')}</span> {beside.length > 1 ? 'start' : 'starts'}
                </>
              )}{' '}
              within half an hour of it.
            </p>
          )}
          {starts && !off && (
            <p className="nt" data-testid="cron-last">
              If its last run still goes on, {p.cancels_last ? 'that one is canceled' : 'this one starts beside it'}.{' '}
              <Link className="lnk" {...repoSettingsLink(repo, 'builds', 'cancel_previous.events')}>
                Change that
              </Link>
            </p>
          )}
        </div>
      )}
    </section>
  );
}
