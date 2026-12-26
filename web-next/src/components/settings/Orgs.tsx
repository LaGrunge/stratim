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

// The organizations of the server. One is deleted once its name is typed, with all
// that is of it.
import { useId, useRef, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { deleteOrg, whyNot } from '../../lib/api/people';
import { orgContentsQ, orgsQ } from '../../lib/api/peopleList';
import type { ServerOrg } from '../../lib/api/types';
import { count } from '../../lib/format';
import { lostWord, orgHas, orgWord } from '../../lib/model/people';
import { reasonOf } from '../../lib/reason';
import { orgSettingsLink } from '../../lib/settingsLinks';
import { Item } from '../crons/CronMenu';
import { Ask, RowMenu } from './Ask';
import { NotDone } from './HeldParts';
import { ServerList, Unlisted } from './ServerList';
import { Unfinished, untilOver } from './Unfinished';
import { useRows, useTyped } from './useRows';

const ABOUT = 'The owners of the repositories on this server. What an organization sets holds for each of its own.';

export default function Orgs() {
  const read = useQuery(orgsQ());
  return read.data ? (
    <Card all={read.data.items} old={!!read.error} />
  ) : (
    <Unlisted title="Organizations" about={ABOUT} read={read} />
  );
}

function Card({ all, old }: { all: readonly ServerOrg[]; old: boolean }) {
  const qc = useQueryClient();
  const the = useRows<'delete'>('organizations', all);
  const { asked, busy, failed, ask, close, does } = the;
  const row = (o: ServerOrg) => {
    const settings = orgSettingsLink(o.name, undefined, undefined, o.other_forge ? o.forge_id : undefined);
    const called = o.other_forge ? `${o.name} of ${o.forge}` : o.name;
    return (
      <>
        <div className="nm">
          <Link {...settings}>{o.name}</Link>
        </div>
        <div className="ab">{orgWord(o)}</div>
        <div className="st">{o.forge}</div>
        <div className="dos">
          <Link className="btn sm quiet to-s" {...settings} aria-label={`Settings of ${called}`}>
            Settings
          </Link>
          <RowMenu name={called} busy={busy}>
            {(shut) => (
              <Item bad onClick={shut(() => ask(o.id, 'delete'))}>
                Delete…
              </Item>
            )}
          </RowMenu>
        </div>
        {asked?.id === o.id && (
          <Delete
            of={o}
            busy={busy}
            failed={failed && <NotDone went={failed} what="deleted" />}
            onYes={() => void does(o.name, () => deleteOrg(qc, o.id), `${o.name} is deleted.`)}
            onNo={close}
          />
        )}
      </>
    );
  };
  return (
    <ServerList
      title="Organizations"
      one="organization"
      about={ABOUT}
      {...{ all, old, the, row }}
      sum={count(all.length, 'organization')}
      has={orgHas}
      empty="None yet: an organization comes with its first repository."
    />
  );
}

function Delete({
  of,
  onYes,
  ...rest
}: {
  of: ServerOrg;
  busy: boolean;
  failed?: ReactNode;
  onYes: () => void;
  onNo: () => void;
}) {
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const [typed, setTyped] = useState('');
  const [fault, setFault] = useState(false);
  useTyped(!!typed);
  const contents = orgContentsQ(of.id);
  const read = useQuery({ ...contents, ...untilOver });
  const is = read.data;
  const waits = !!is?.unfinished?.length;
  const lost = is && lostWord(is);
  const yes = () => {
    if (waits) return;
    if (typed.trim() === of.name) return onYes();
    setFault(true);
    input.current?.focus();
  };
  return (
    // not till it is known what is lost
    <Ask
      {...rest}
      title={`Delete ${of.name}${of.other_forge ? ` of ${of.forge}` : ''}?`}
      yes="Delete"
      doing="Deleting…"
      bad
      onYes={is && !waits ? yes : undefined}
    >
      {is ? (
        <>
          {lost ? <>With it go {lost}, for good.</> : 'Nothing is of it but its settings.'}{' '}
          {is.repos > 0 && 'The repositories stay on the forge, and their webhooks there too. '}
          <Unfinished left={is.unfinished} what="it can be deleted" contents={contents.queryKey} whyNot={whyNot} />
          <span className="nm-q">
            <label htmlFor={id}>
              Type <b>{of.name}</b> to delete it
            </label>
            <input
              id={id}
              ref={input}
              className={fault ? 'in bad' : 'in'}
              aria-invalid={fault}
              aria-describedby={id + 'h'}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              readOnly={rest.busy}
              value={typed}
              onChange={(e) => {
                setTyped(e.target.value);
                setFault(false);
              }}
              onKeyDown={(e) => e.key === 'Enter' && !rest.busy && yes()}
            />
            <span id={id + 'h'} className="er" role="alert">
              {fault && 'That is not its name.'}
            </span>
          </span>
        </>
      ) : read.error && !read.isFetching ? (
        <span role="alert">
          What is lost with it could not be read. {reasonOf(read.error)}{' '}
          <button type="button" className="lnk" onClick={() => void read.refetch()}>
            Try again
          </button>
        </span>
      ) : (
        'Reading what is lost with it…'
      )}
    </Ask>
  );
}
