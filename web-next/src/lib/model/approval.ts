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

// Why a pipeline waits for an approval, in words, and who may give it.
import type { PipelineSummary } from '../api/types';

/** The setting that holds a pipeline, in the words of the settings. */
const REQUIRED_FOR: Record<string, string> = {
  forks: 'Forks',
  pull_requests: 'Pull requests',
  all_events: 'Everything',
};

export function approvalSetting(requiredFor: string): string {
  return 'Wait for approval: ' + (REQUIRED_FOR[requiredFor] ?? requiredFor);
}

/** What the page of a pipeline that waits offers: the buttons, or in their place why there are none. */
export function mayDecide(p: Pick<PipelineSummary, 'rights' | 'repo'>, forge: string): { may: boolean; why?: string } {
  if (p.rights.push) return { may: true };
  if (p.rights.state === 'fresh')
    return { may: false, why: `You may not push to ${p.repo}: somebody who may approves or declines it.` };
  return { may: false, why: `Asking ${forge} whether you may push to ${p.repo}…` };
}
