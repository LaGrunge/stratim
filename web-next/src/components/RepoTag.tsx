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

import { useMemo } from 'react';
import { repoTag, sameTagged } from '../lib/model/kind';

/** The short tag of a repository, its full name in the hint. */
export function RepoTag({ repo }: { repo: string }) {
  const tag = repoTag(repo);
  return (
    <span className={'tag' + (tag === 'col' ? '' : ' n')} title={repo}>
      {tag}
    </span>
  );
}

/** sameTagged of a live list: the same map while the repositories are the same, so that no row is drawn again for it. */
export function useSameTagged(items: readonly { repo: string }[]): ReadonlyMap<string, string> {
  const key = [...new Set(items.map((x) => x.repo))].sort().join();
  return useMemo(() => sameTagged(key.split(',')), [key]);
}

/** The name of a repository whose tag another one of the list has too (sameTagged); nothing for the others. */
export function RepoName({ repo, names }: { repo: string; names: ReadonlyMap<string, string> }) {
  const name = names.get(repo);
  return (
    name && (
      <span className="repo-n" title={repo}>
        {name}
      </span>
    )
  );
}
