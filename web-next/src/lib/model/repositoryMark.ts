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

// Whether a repository needs somebody, told beside its section.
import type { RepoForge, RepoView } from '../api/generated';
import type { Mark } from './settings';

/** The server could not put it right by itself: no pipelines are made of its pushes. */
export const isBroken = (forge: RepoForge | undefined) =>
  !!forge && ['not_found', 'no_access', 'unsettled'].includes(forge.state ?? '');

export function repositoryMark(repo: RepoView | undefined): Mark | undefined {
  if (repo?.active === false) return { text: 'turned off', plain: true };
  return isBroken(repo?.forge) ? { text: 'needs you', bad: true } : undefined;
}
