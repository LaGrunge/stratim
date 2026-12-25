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

// The secrets that hold at a level: which, where each is from, what it hides
// and who asks for it.
import { Link } from '@tanstack/react-router';
import { secretsQ } from '../../lib/api/held';
import type { SecretUnsure } from '../../lib/api/types';
import { joined, type Secret } from '../../lib/model/held';
import {
  askedOn,
  askedWord,
  draftFields,
  eventsWord,
  orgOf,
  placeWord,
  secretDraft,
  secretFaults,
  secretFields,
  unsureWord,
  type SecretDraft,
} from '../../lib/model/heldForm';
import type { Level } from '../../lib/model/settings';
import { runLink } from '../../lib/links';
import { Icon } from '../glyphs';
import { lazyPart } from '../lazyPart';
import { Unread } from '../Unread';
import { SectionHead } from './Frame';
import { HeldCard, type FormProps, type Kind } from './HeldCard';
import { useSecrets } from './level';

export interface SecretsProps {
  level: Level;
  /** of the repository or the organization */
  name: string;
}

const SecretForm = lazyPart<FormProps<Secret, SecretDraft>>(
  'The form could not be shown.',
  () => import('./SecretForm'),
  <p className="fm" aria-busy="true" />,
);

const KIND: Kind<Secret, SecretDraft> = {
  one: 'secret',
  title: 'Secrets',
  draft: secretDraft,
  name: (d) => d.name.trim(),
  named: (d) => ({ name: d.name.trim() }),
  fields: secretFields,
  typed: draftFields,
  value: (d): Record<string, unknown> => (d.value ? { value: d.value } : {}),
  faults: secretFaults,
  now: (key, { events, images, note }) =>
    key === 'events'
      ? `it is for ${eventsWord(events)} now`
      : key === 'images'
        ? images.length
          ? `it is only for ${images.join(', ')} now`
          : 'it is for any image now'
        : note
          ? `the note is “${note}” now`
          : 'the note is empty now',
};

const nobody = { is: (s: Secret) => s.asked === 'no', word: 'nobody asks for' };
/** What the section is about. */
const about = (level: Level, name: string) =>
  ({
    repo: 'Values that steps get by name. One set here takes the place of one with its name in the organization or on the server.',
    org: `Values that the steps of every repository of ${name} get by name. One set here takes the place of one with its name on the server; a repository may set its own instead.`,
    you: 'Values that the steps of your own repositories get by name. One set here takes the place of one with its name on the server; a repository may set its own instead.',
    server:
      'Values that the steps of every repository on this server get by name. An organization or a repository may set its own instead.',
  })[level];

export default function Secrets({ level, name }: SecretsProps) {
  const { place, read, refused } = useSecrets(level, name);
  const list = read.data;
  const main = list?.main;
  const text =
    about(level, name) +
    (level === 'repo' && list ? ` Who asks is read from the files on ${main ?? 'its branches'}.` : '');
  if (refused)
    return (
      <section>
        <SectionHead title="Secrets">{about(level, name)}</SectionHead>
        <p className="ro">
          <Icon name="how" size={14} />
          {level === 'repo'
            ? 'Only who may push to the repository sees its secrets.'
            : 'Only admins of the organization see its secrets.'}
        </p>
      </section>
    );
  if (!list || !place)
    return (
      <section>
        <SectionHead title="Secrets">{text}</SectionHead>
        {read.error && !read.isFetching ? (
          <Unread title="The secrets could not be read." error={read.error} onRetry={() => void read.refetch()} />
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
        change={{ kind: 'secrets', place, query: secretsQ(place) }}
        Form={SecretForm}
        head={(add) => (
          <SectionHead title="Secrets" action={add}>
            {text}
          </SectionHead>
        )}
        notes={<Notes repo={name} external={list.external} unsure={list.unsure} />}
        text={(s) => `${s.note} ${s.by.map((b) => b.workflow).join(' ')}`}
        note={(s) => s.note}
        odd={nobody}
        empty={<p>No secrets yet. A step asks for one by its name, and gets the value as a variable.</p>}
        cells={(s) => (
          <>
            {eventsWord(s.events)}
            <small className={s.asked === 'no' ? 'no' : undefined}>
              {!!s.images.length && `only ${s.images.join(', ')}`}
              {!!s.images.length && !!s.asked && ' · '}
              {s.asked === 'yes' && <span className="vh">asked for by </span>}
              {askedWord(s, main)}
            </small>
          </>
        )}
        loses={(s) => (
          <>
            {s.asked === 'yes' ? (
              <>
                {askedOn(s)
                  .map(({ branch, workflows }) => `${joined(workflows, 5)} on ${branch}`)
                  .join(', ')}{' '}
                {s.by.length === 1 ? 'asks' : 'ask'} for it
                {s.hides.length ? '. ' : s.by.length === 1 ? ', and fails without it. ' : ', and fail without it. '}
              </>
            ) : s.asked === 'no' ? (
              'Nobody asks for it. '
            ) : level === 'repo' ? (
              'It is not known who asks for it. '
            ) : (
              `The steps of ${level === 'server' ? 'every repository' : `the repositories of ${org}`} lose it: who asks is told in the settings of each. `
            )}
            {!!s.hides.length && `Steps then get the one of ${placeWord(s.hides[0]!, org)}.`}
          </>
        )}
      />
    </section>
  );
}

/** Why the list may not tell all. */
function Notes({ repo, external, unsure }: { repo: string; external?: boolean; unsure?: readonly SecretUnsure[] }) {
  if (!external && !unsure?.length) return null;
  return (
    <div className="h-n">
      {external && (
        <p>
          <b>A service outside the server gives more.</b> It is asked as a pipeline is made, and what it gives takes the
          place of one of the same name here.
        </p>
      )}
      {!!unsure?.length && (
        <p>
          <b>More steps may ask than are told:</b>{' '}
          {unsure.map((u, i) => (
            <span key={u.reason}>
              {i > 0 && '; '}
              {unsureWord(u)}
              {!!u.pipeline && (
                <>
                  {' '}
                  (
                  <Link className="lnk" {...runLink(repo, u.pipeline)}>
                    #{u.pipeline}
                  </Link>
                  )
                </>
              )}
            </span>
          ))}
          .
        </p>
      )}
    </div>
  );
}
