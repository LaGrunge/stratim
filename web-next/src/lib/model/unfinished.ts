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

// The pipelines that are not over, before what they are of is turned off or deleted.
import type { UnfinishedPipeline } from '../api/generated';
import { count } from '../format';

/** Why it is not to be done now. what: “it can be deleted”. */
export function unfinishedText(left: readonly UnfinishedPipeline[], what: string): string {
  const one = left.length === 1;
  if (left.every((p) => p.canceled))
    return `${count(left.length, 'canceled pipeline')} ${one ? 'is' : 'are'} still to stop on ${one ? 'its agent' : 'the agents'}: this goes by itself, within minutes.`;
  return `${count(left.length, 'pipeline')} ${one ? 'has' : 'have'} not finished: ${what} once ${one ? 'that is' : 'they are'} over.`;
}
