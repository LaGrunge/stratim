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

// What is done with a cron from its own page: run, turned on or off, deleted.
import { useRef, useState, type RefObject } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { keys } from '../../lib/api/client';
import {
  cronError,
  deleteCron,
  dropCron,
  enableCron,
  forgetRun,
  isStale,
  runCron,
  useRunLost,
  type CronAction,
} from '../../lib/api/cronActions';
import { NotKnown } from '../../lib/api/kept';
import { cronsKey } from '../../lib/api/crons';
import type { RunRepo } from '../../lib/api/runRepo';
import type { CronView } from '../../lib/api/types';
import { runLink } from '../../lib/links';
import { repoParams } from '../../lib/model/pipelines';

export const NOTHING_RUNS = 'Nothing was started: no workflow runs on this cron.';

export function useCronDo(
  repo: RunRepo,
  cron: CronView | undefined,
  /** the page has something unsaved: a run does not leave it; the ref: it is left without a question */
  unsaved = false,
  free?: RefObject<boolean>,
  /** the page tells by itself how a run went */
  tells = false,
) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [busy, setBusy] = useState<CronAction>();
  const [error, setError] = useState<string>();
  /** it may have started, though no answer told */
  const untold = useRunLost(cron?.id);
  const lost = busy || tells || error ? undefined : untold;
  /** the run made from a page that is not left for it */
  const [started, setStarted] = useState<number>();
  const doing = useRef(false);
  const reread = () =>
    Promise.all([
      qc.invalidateQueries({ queryKey: keys.allHeads }),
      qc.invalidateQueries({ queryKey: cronsKey(repo.id) }),
    ]);
  const act = async (action: CronAction) => {
    if (!cron || doing.current) return;
    doing.current = true;
    setBusy(action);
    setError(undefined);
    setStarted(undefined);
    try {
      if (action === 'run') {
        const number = await runCron(qc, repo.id, cron.id);
        void reread();
        if (number === undefined) setError(NOTHING_RUNS);
        else if (unsaved) setStarted(number);
        else await navigate(runLink(repo.full_name, number));
      } else if (action === 'delete') {
        await deleteCron(qc, repo.id, cron.id);
        dropCron(qc, repo.id, cron.name);
        if (free) free.current = true;
        await navigate({ to: '/r/$owner/$repo/settings/crons', params: repoParams(repo.full_name) });
        void reread();
      } else {
        await enableCron(qc, repo.id, cron.id, action === 'turn on');
        await reread();
      }
    } catch (e) {
      const unsure = e instanceof NotKnown;
      if (!unsure) setError(cronError(action, repo.full_name, e));
      if (unsure || isStale(e)) void reread();
    } finally {
      doing.current = false;
      setBusy(undefined);
    }
  };
  return {
    act,
    busy,
    error: error ?? lost,
    lost: !!lost,
    started,
    reread,
    unsay: () => {
      if (lost && cron) forgetRun(cron.id);
      setError(undefined);
      setStarted(undefined);
    },
  };
}
