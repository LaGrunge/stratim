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

// The restarts that Actions offers, and what became of each.
import { useCallback, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { keys } from '../../lib/api/client';
import { NotKnown } from '../../lib/api/kept';
import { restartPipeline, useLost, type Lost } from '../../lib/api/restart';
import { actionError } from '../../lib/model/actions';
import type { Again } from '../../lib/model/mine';

/** What a restart of a row did. */
export type RowAction =
  | { t: 'busy' }
  /** id: the pipeline that was restarted, number: the new one */
  | { t: 'done'; id: number; number: number }
  /** id: the pipeline that was not restarted */
  | { t: 'error'; id: number; message: string };

export type OnRestart = (a: Again) => void;

export function useRestarts(): [acts: Record<string, RowAction | undefined>, restart: OnRestart] {
  const qc = useQueryClient();
  const [acts, setActs] = useState<Record<string, RowAction | undefined>>({});
  const restart = useCallback(
    async ({ key, repo, id, failedOnly }: Again) => {
      const last = acts[key];
      // the lists may not tell of the new pipeline yet: one is enough
      if (last?.t === 'busy' || (last?.t === 'done' && last.id === id)) return;
      setActs((a) => ({ ...a, [key]: { t: 'busy' } }));
      try {
        const s = await restartPipeline(qc, id, failedOnly);
        qc.setQueryData(keys.pipeline(s.id), s);
        qc.setQueryData(keys.pipelineId(s.repo, s.number), s.id);
        setActs((a) => ({ ...a, [key]: { t: 'done', id, number: s.number } }));
        void qc.invalidateQueries({ queryKey: keys.allPulls });
      } catch (e) {
        // of one without an answer the row tells by itself
        const told: RowAction | undefined =
          e instanceof NotKnown ? undefined : { t: 'error', message: actionError('restart', repo, e), id };
        setActs((a) => ({ ...a, [key]: told }));
      }
    },
    [qc, acts],
  );
  return [acts, restart];
}

/**
 * How the restart of a row stands, and what to tell of it; id: the pipeline the row tells of now; offered:
 * whether it is what the row offers first.
 */
export function useAgain(
  acted: RowAction | undefined,
  id: number | undefined,
  again: Again | undefined,
  offered: boolean,
): { action: RowAction | undefined; lost: Lost | undefined; told: string | false | undefined } {
  // of a newer pipeline it tells nothing
  const old = (acted?.t === 'error' && acted.id !== again?.id) || (acted?.t === 'done' && acted.id !== id);
  const action = old ? undefined : acted;
  const kept = useLost(again?.id, again?.failedOnly ?? true);
  const lost = offered || kept?.again ? kept : undefined;
  return { action, lost, told: action?.t === 'error' ? action.message : !action && lost?.text };
}
