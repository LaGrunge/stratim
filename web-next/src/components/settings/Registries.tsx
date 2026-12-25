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

// The logins of registries that hold at a level: where each is from and what it
// hides. Steps pull their images with them.
import { registriesQ } from '../../lib/api/held';
import { sameHost, type Registry } from '../../lib/model/held';
import {
  hasImages,
  orgOf,
  placeWord,
  registryDraft,
  registryFaults,
  registryFields,
  type RegistryDraft,
} from '../../lib/model/heldForm';
import type { Level } from '../../lib/model/settings';
import { Icon } from '../glyphs';
import { lazyPart } from '../lazyPart';
import { Unread } from '../Unread';
import { SectionHead } from './Frame';
import { HeldCard, type FormProps, type HeldProps, type Kind } from './HeldCard';
import { useRegistries } from './level';

const RegistryForm = lazyPart<FormProps<Registry, RegistryDraft>>(
  'The form could not be shown.',
  () => import('./RegistryForm'),
  <p className="fm" aria-busy="true" />,
);

/** A host is the same in upper and lower case. */
const hostOf = (d: RegistryDraft) => d.address.trim().toLowerCase();

const KIND: Kind<Registry, RegistryDraft> = {
  one: 'registry',
  title: 'Registries',
  draft: registryDraft,
  name: hostOf,
  named: (d) => ({ address: hostOf(d) }),
  fields: registryFields,
  typed: (d) => registryFields({ username: d.username.trim() }),
  value: (d): Record<string, unknown> => (d.password ? { password: d.password } : {}),
  faults: registryFaults,
  same: sameHost,
  now: (_, { username }) => `the login is “${username}” now`,
};

const unused = { is: (r: Registry) => !hasImages(r.name), word: 'never used' };
/** What the section is about. */
const about = (level: Level, name: string) =>
  ({
    repo: 'Logins that steps pull private images with. One set here takes the place of one for the same address in the organization or on the server.',
    org: `Logins that the steps of every repository of ${name} pull private images with. One set here takes the place of one for the same address on the server; a repository may set its own instead.`,
    you: 'Logins that the steps of your own repositories pull private images with. One set here takes the place of one for the same address on the server; a repository may set its own instead.',
    server:
      'Logins that the steps of every repository on this server pull private images with. An organization or a repository may set its own instead.',
  })[level];

export default function Registries({ level, name }: HeldProps) {
  const { place, read, refused } = useRegistries(level, name);
  const list = read.data;
  const text = about(level, name);
  if (refused || !list || !place)
    return (
      <section>
        <SectionHead title="Registries">{text}</SectionHead>
        {refused ? (
          <p className="ro">
            <Icon name="how" size={14} />
            {level === 'repo'
              ? 'Only who may push to the repository sees its registries.'
              : 'Only admins of the organization see its registries.'}
          </p>
        ) : read.error && !read.isFetching ? (
          <Unread title="The registries could not be read." error={read.error} onRetry={() => void read.refetch()} />
        ) : (
          <div className="card wait" aria-busy="true" />
        )}
      </section>
    );
  const org = orgOf(level, name);
  return (
    <section>
      <HeldCard
        level={level}
        name={name}
        list={list}
        kind={KIND}
        change={{ kind: 'registries', place, query: registriesQ(place) }}
        Form={RegistryForm}
        head={(add) => (
          <SectionHead title="Registries" action={add}>
            {text}
          </SectionHead>
        )}
        notes={
          list.external && (
            <div className="h-n">
              <p>
                <b>A service outside the server gives more.</b> It is asked as a pipeline is made, and what it gives
                takes the place of one for the same address here.
              </p>
            </div>
          )
        }
        text={(r) => r.username}
        odd={unused}
        empty={<p>No registries yet. Public images need none; for a private one, add the login of its registry.</p>}
        cells={(r) => (
          <>
            {r.mine && <>login {r.username}</>}
            {unused.is(r) && <small className="no">never used: no image is of this address</small>}
          </>
        )}
        loses={(r) => (
          <>
            {unused.is(r)
              ? 'It is never used: no image is of this address. '
              : !r.hides.length && `Steps with a private image of ${r.name} fail without it. `}
            {!!r.hides.length && `Steps then get the one of ${placeWord(r.hides[0]!, org)}.`}
          </>
        )}
      />
    </section>
  );
}
