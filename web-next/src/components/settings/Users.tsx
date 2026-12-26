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

// The users of the server: who administers it and why, and what hangs on each. A
// question or a form stands in the row it is about.
import { useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { addUser, deleteUser, resetToken, setAdmin, whyNot, type NewUser } from '../../lib/api/people';
import { userContentsQ, usersQ } from '../../lib/api/peopleList';
import { keys } from '../../lib/api/client';
import type { UserList, UserRow } from '../../lib/api/types';
import { count } from '../../lib/format';
import { useMe, useWhoami } from '../../lib/hooks';
import { useLayout } from '../../lib/layout';
import {
  actsWord,
  adminWord,
  backWord,
  heirsOf,
  isLastAdmin,
  leftBehind,
  lostWord,
  userHas,
  usersWord,
} from '../../lib/model/people';
import { reasonOf } from '../../lib/reason';
import { settingsLink } from '../../lib/settingsLinks';
import { Avatar } from '../avatar';
import { Item } from '../crons/CronMenu';
import { lazyPart } from '../lazyPart';
import { Sheet, SheetHead } from '../Sheet';
import type { HandOverProps } from './HandOver';
import { Ask, RowMenu } from './Ask';
import { NotDone } from './HeldParts';
import { ServerList, Unlisted } from './ServerList';
import { Unfinished, untilOver } from './Unfinished';
import type { UserFormProps } from './UserForm';
import { useRows } from './useRows';

const HandOver = lazyPart<HandOverProps>(
  'What they hold could not be shown.',
  () => import('./HandOver'),
  <p className="p-h" aria-busy="true" />,
);
const UserForm = lazyPart<UserFormProps>(
  'The form could not be shown.',
  () => import('./UserForm'),
  <p className="fm" aria-busy="true" />,
);

const ABOUT =
  'Everybody who has signed in or was added, who administers the server, and what acts as them on the forge.';
const FORM = 'Add a user';
const LAST = 'No other admin has signed in here: make somebody who has an admin first.';
/** The id of a question that is about no row. */
const NEW = 0;

export default function Users() {
  const read = useQuery(usersQ());
  return read.data ? (
    <Card list={read.data} old={!!read.error} />
  ) : (
    <Unlisted title="Users" about={ABOUT} read={read} />
  );
}

type Asks = 'admin' | 'token' | 'delete' | 'hand' | 'new';

function Card({ list, old }: { list: UserList; old: boolean }) {
  const qc = useQueryClient();
  const me = useMe();
  const myId = useWhoami()?.user?.id;
  const phone = useLayout() === 'phone';
  const { items: all, forges, open } = list;
  // the form of a new one is asked of no row
  const the = useRows<Asks>('users', [...all, { id: NEW }]);
  const { asked, busy, failed, ask, close, does } = the;
  const [adding, setAdding] = useState('');
  const forgeOf = (id: number) => forges.find((f) => f.id === id)?.name ?? 'a forge that is gone';

  const add = async (to: NewUser) => {
    setAdding(to.login);
    await does(to.login, () => addUser(qc, to), `${to.login} is added, and may sign in now.`);
  };
  const form = asked?.what === 'new' && (
    <UserForm list={list} busy={busy} failed={failed} adding={adding} onAdd={(to) => void add(to)} onClose={close} />
  );

  const question = (u: UserRow): ReactNode => {
    const mine = u.id === myId;
    const last = isLastAdmin(u, all);
    const shared = { busy, onNo: close };
    const not = (what: string) => failed && <NotDone went={failed} what={what} />;
    switch (asked?.what) {
      case 'admin':
        return (
          <Ask
            {...shared}
            title={u.admin ? `Take the rights of an admin from ${u.login}?` : `Make ${u.login} an admin?`}
            yes={u.admin ? 'Take them away' : 'Make an admin'}
            doing="Changing…"
            bad={u.admin}
            failed={not('changed')}
            no="Cancel"
            onYes={
              // the server refuses it
              u.admin && last
                ? undefined
                : () =>
                    void does(
                      u.login,
                      () => setAdmin(qc, u, !u.admin),
                      u.admin ? `${u.login} is no admin any more.` : `${u.login} is an admin now.`,
                    ).then((done) => {
                      if (done && mine) void qc.invalidateQueries({ queryKey: keys.whoami });
                    })
            }
          >
            {!u.admin
              ? 'An admin sees and changes everything on this server: every repository, its settings, and who else is an admin.'
              : last
                ? LAST
                : (mine
                    ? 'It is you: you will not see this page any more. '
                    : 'They keep what the forge lets them do. ') +
                  (u.admin_by_config
                    ? 'The server’s configuration names them (WOODPECKER_ADMIN): they are an admin again after a restart, unless they are removed there.'
                    : '')}
          </Ask>
        );
      case 'token':
        return (
          <Ask
            {...shared}
            title={`Reset the tokens of ${u.login}?`}
            yes="Reset"
            doing="Resetting…"
            bad
            failed={not('reset')}
            no="Cancel"
            onYes={() => void does(u.login, () => resetToken(qc, u), `The tokens of ${u.login} are reset.`)}
          >
            Their own token stops to work{u.tokens > 0 && `, with ${count(u.tokens, 'token')} for bots`}, and{' '}
            {mine ? 'you are signed out' : 'they are signed out'} everywhere. Then {mine ? 'you sign' : 'they sign'} in
            again and make new ones.
          </Ask>
        );
      case 'delete':
        return (
          <Delete
            {...shared}
            of={u}
            mine={mine}
            last={last}
            open={open}
            failed={not('deleted')}
            onHand={() => ask(u.id, 'hand')}
            onYes={() => void does(u.login, () => deleteUser(qc, u), `${u.login} is deleted.`)}
          />
        );
      case 'hand':
        return (
          <HandOver
            title={`Hand over what ${u.login} holds`}
            name={u.login}
            of={u}
            heirs={heirsOf(u.forge_id, u.id, all)}
            the={the}
          />
        );
    }
  };

  const row = (u: UserRow) => {
    const admin = adminWord(u);
    const holds = [u.repos && actsWord(u.repos), u.tokens && `${count(u.tokens, 'token')} for bots`].filter(Boolean);
    const urgent = u.refused > 0;
    return (
      <>
        <div className="nm">
          <Avatar login={u.login} me={me} size={24} src={u.avatar_url} />
          <div>
            <Link {...settingsLink('server', '', 'users', String(u.id))} replace resetScroll={false}>
              {u.login}
            </Link>
            {u.email && <small>{u.email}</small>}
          </div>
        </div>
        <div className="ab">{admin}</div>
        <div className="st">
          {urgent ? <b className="no">The forge refuses their access</b> : forgeOf(u.forge_id)}
          {!u.signed_in && <small>has not signed in yet</small>}
          {holds.map((h) => (
            <small key={h as string}>{h}</small>
          ))}
        </div>
        <div className="dos">
          {urgent && (
            <button
              type="button"
              className="btn sm ask-h"
              aria-label={`Hand over what ${u.login} holds`}
              aria-disabled={busy}
              onClick={() => ask(u.id, 'hand')}
            >
              Hand over…
            </button>
          )}
          <RowMenu name={u.login} busy={busy}>
            {(shut) => (
              <>
                {u.repos > 0 && !urgent && <Item onClick={shut(() => ask(u.id, 'hand'))}>Hand over…</Item>}
                <Item onClick={shut(() => ask(u.id, 'admin'))}>
                  {u.admin ? 'No admin any more…' : 'Make an admin…'}
                </Item>
                <Item onClick={shut(() => ask(u.id, 'token'))}>Reset the tokens…</Item>
                <div className="pop-sep" role="separator" />
                <Item bad onClick={shut(() => ask(u.id, 'delete'))}>
                  Delete…
                </Item>
              </>
            )}
          </RowMenu>
        </div>
        {asked?.id === u.id && question(u)}
      </>
    );
  };

  return (
    <>
      <ServerList
        title="Users"
        one="user"
        about={ABOUT}
        action={
          <button type="button" className="btn pri" aria-disabled={busy} onClick={() => ask(NEW, 'new')}>
            {FORM}
          </button>
        }
        {...{ all, old, the, row }}
        sum={usersWord(all)}
        has={userHas}
        top={!phone && form}
        empty="Nobody has signed in yet."
      />
      {phone && form && (
        <Sheet aria-label={FORM} onClose={close}>
          <SheetHead title={FORM} onClose={close} />
          {form}
        </Sheet>
      )}
    </>
  );
}

function Delete({
  of,
  mine,
  last,
  open,
  onHand,
  onYes,
  ...rest
}: {
  of: UserRow;
  mine: boolean;
  /** the only admin who has signed in, whom the server keeps */
  last: boolean;
  open: boolean;
  busy: boolean;
  failed?: ReactNode;
  onHand: () => void;
  onYes: () => void;
  onNo: () => void;
}) {
  const contents = userContentsQ(of.id);
  const read = useQuery({
    ...contents,
    enabled: !last,
    refetchInterval: ({ state }) => untilOver.refetchInterval({ state: { data: state.data?.org } }),
  });
  const is = read.data;
  const waits = !!is?.org?.unfinished?.length;
  const left = is ? leftBehind(is).length : 0;
  const lost = is?.org && lostWord(is.org);
  return (
    // not till it is known what is lost
    <Ask
      {...rest}
      title={`Delete ${of.login}?`}
      yes="Delete"
      doing="Deleting…"
      bad
      onYes={last || !is || waits ? undefined : onYes}
    >
      {last ? (
        LAST
      ) : is ? (
        <>
          {is.org &&
            (lost
              ? `Their organization ${is.org.name} is deleted with them: ${lost}. `
              : `Their organization ${is.org.name} is deleted with them; nothing is of it. `)}
          {!!is.org?.repos && 'Its repositories stay on the forge, and their webhooks there too. '}
          {left > 0 && (
            <>
              {count(left, 'other repository', 'other repositories')} {left === 1 ? 'acts' : 'act'} as them on the
              forge: no pipelines start there till {left === 1 ? 'it is' : 'they are'} handed over.{' '}
              <button type="button" className="lnk" onClick={() => !rest.busy && onHand()}>
                Hand over first
              </button>{' '}
            </>
          )}
          {is.tokens > 0 &&
            `${count(is.tokens, 'token')} for bots of theirs ${is.tokens === 1 ? 'stops' : 'stop'} to work. `}
          {mine && 'It is you: you are signed out. '}
          {backWord(of, open)}
          <Unfinished
            left={is.org?.unfinished}
            what={`${of.login} can be deleted`}
            contents={contents.queryKey}
            whyNot={whyNot}
          />
        </>
      ) : read.error && !read.isFetching ? (
        <span role="alert">
          What is lost with them could not be read. {reasonOf(read.error)}{' '}
          <button type="button" className="lnk" onClick={() => void read.refetch()}>
            Try again
          </button>
        </span>
      ) : (
        'Reading what is lost with them…'
      )}
    </Ask>
  );
}
