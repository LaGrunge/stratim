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

// The repositories a link names, on the screens whose repositories are those
// of the switcher in the rail: a tag each beside the filters, as the list is
// then of these alone, and pressing it takes it out of the address.
import { Icon } from '../glyphs';
import { repoName } from '../../lib/model/pullList';
import './filters.css';

/** More than this many are one tag. */
const MAX_TAGS = 3;

export interface OnlyReposProps {
  /** those the address names */
  repos: readonly string[] | undefined;
  /** the ones left; undefined: none, those in scope again */
  onChange: (repos: string[] | undefined) => void;
}

/**
 * Moves the focus off what goes away with a repository of the address: to the
 * tag beside, else to the filter after the tags, or before them.
 */
function focusBeside(tag?: Element) {
  const tags = document.querySelector('.fb-only');
  const beside = tag?.nextElementSibling ?? tag?.previousElementSibling;
  const filters = [...(tags?.parentElement?.querySelectorAll<HTMLElement>('button, input') ?? [])].filter(
    (e) => !tags!.contains(e),
  );
  const after = filters.find((e) => tags!.compareDocumentPosition(e) & Node.DOCUMENT_POSITION_FOLLOWING);
  ((beside as HTMLElement | null | undefined) ?? after ?? filters.at(-1))?.focus();
}

export function OnlyRepos({ repos, onChange }: OnlyReposProps) {
  if (!repos?.length) return null;
  const tags = repos.length > MAX_TAGS ? [repos] : repos.map((r) => [r]);
  return (
    <div className="fb-only" role="group" aria-label="Repositories of the address">
      {tags.map((tag, i) => {
        const name = tag.length > 1 ? `${tag.length} repositories` : repoName(tag[0]!);
        const left = repos.filter((r) => !tag.includes(r));
        return (
          <button
            key={tag.join()}
            type="button"
            className="fl set"
            title={`${tag.join('\n')}\nNamed by the address, in place of the repositories in scope. Press to take out.`}
            aria-label={`Take out ${tag.length > 1 ? name : tag[0]}`}
            onClick={(e) => {
              focusBeside(e.currentTarget);
              onChange(left.length ? left : undefined);
            }}
          >
            {i ? 'and' : 'Only'} <b>{name}</b>
            <Icon name="x" size={12} />
          </button>
        );
      })}
    </div>
  );
}

/** For an empty list of the repositories a link names: back to those in scope. */
export function ShowScope({ repos, onChange }: OnlyReposProps) {
  if (!repos?.length) return null;
  return (
    <button
      type="button"
      className="btn sm"
      onClick={() => {
        focusBeside();
        onChange(undefined);
      }}
    >
      Show the repositories in scope
    </button>
  );
}
