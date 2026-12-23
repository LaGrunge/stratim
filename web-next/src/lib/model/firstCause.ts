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

// Why a pipeline failed, as a row of a list tells it.
import type { Pipeline } from '../api/types';

/** The first cause of a pipeline's failed steps, and how many other causes there are. */
export function firstCause(p: Pipeline) {
  const failed = p.failed_steps ?? [];
  const first = failed.find((s) => s.cause) ?? failed[0];
  if (!first) return undefined;
  const titles = new Set(failed.map((s) => s.cause?.title ?? `${s.workflow}/${s.name}`));
  return { step: first, cause: first.cause, more: titles.size - 1 };
}
