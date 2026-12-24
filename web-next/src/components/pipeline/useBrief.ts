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

// The brief for a coding agent. Its code is read when the page is idle, or as the button is
// pointed at, so that a press has the text at once: Safari lets a page copy within the press only.
import { useEffect } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { planKey } from '../../lib/api/restartPlan';
import type { Cause, PipelineSummary, RestartPlan } from '../../lib/api/types';
import type { AttentionGroup } from '../../lib/model/pipeline';

type Part = typeof import('../../lib/model/brief');
let part: Part | undefined;
const read = () => import('../../lib/model/brief').then((m) => (part = m));
// one that does not come is told at the press, which asks for it again
const ahead = () => void (part ?? read().catch(() => {}));

export function useBrief(p: PipelineSummary, groups: AttentionGroup[], causes: Map<number, Cause>, wanted: boolean) {
  const qc = useQueryClient();
  useEffect(() => {
    if (!wanted || part) return;
    const id = window.requestIdleCallback?.(ahead, { timeout: 2000 });
    const t = id === undefined ? setTimeout(ahead, 500) : undefined;
    return () => {
      if (id !== undefined) cancelIdleCallback(id);
      clearTimeout(t);
    };
  }, [wanted]);
  const make = (m: Part) =>
    m.buildBrief(p, groups, causes, location.href.replace(/\?.*$/, ''), qc.getQueryData<RestartPlan>(planKey(p)));
  return {
    brief: () => (part ? make(part) : read().then(make)),
    /** for its button */
    soon: { onPointerEnter: ahead, onPointerDown: ahead, onFocus: ahead },
  };
}
