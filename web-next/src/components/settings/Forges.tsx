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

// The forges of the server: where the repositories are, and the logins come
// from. The first is set by the environment of the server, and mostly read here;
// others are added, changed and deleted.
import { useId, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { forgesQ } from '../../lib/api/forgeList';
import { addForge, changeForge, deleteForge } from '../../lib/api/forges';
import type { Forge, ForgeList } from '../../lib/api/types';
import { useLayout } from '../../lib/layout';
import {
  draftOf,
  faultsOf,
  fieldsOf,
  hostOf,
  isElsewhere,
  lacksWord,
  movedBy,
  nowWord,
  secretsOf,
  titleOf,
  typedOf,
  usesWord,
  type ForgeDraft,
} from '../../lib/model/forges';
import { useRoomy } from '../../lib/room';
import { ownSettingsLink } from '../../lib/settingsLinks';
import { Item } from '../crons/CronMenu';
import { lazyPart } from '../lazyPart';
import { Sheet, SheetHead } from '../Sheet';
import { Unread } from '../Unread';
import type { ForgeFormProps } from './ForgeForm';
import { SectionHead } from './Frame';
import type { HeldProps } from './HeldCard';
import { Ask, RowMenu } from './Ask';
import { CardEnd, How, NotDone } from './HeldParts';
import { useAddress, useCard } from './useCard';
import './Held.css';
import './Forges.css';

const ForgeForm = lazyPart<ForgeFormProps>(
  'The form could not be shown.',
  () => import('./ForgeForm'),
  <p className="fm" aria-busy="true" />,
);

const ABOUT = 'Where the repositories are. People log in with their accounts there.';

export default function Forges({ name }: HeldProps) {
  const { data, error, isFetching, refetch } = useQuery(forgesQ());
  if (data) return <Card name={name} list={data} />;
  return (
    <section>
      <SectionHead title="Forges">{ABOUT}</SectionHead>
      {error && !isFetching ? (
        <Unread title="The forges could not be read." error={error} onRetry={() => void refetch()} />
      ) : (
        <div className="card wait" aria-busy="true" />
      )}
    </section>
  );
}

/** What is typed is compared with one as it would be typed. */
const ofForge = (f: Forge) => typedOf(draftOf(f));
const ofDraft = (d: ForgeDraft) => typedOf(d);

function Card({ name, list }: { name: string; list: ForgeList }) {
  const qc = useQueryClient();
  const roomy = useRoomy();
  const phone = useLayout() === 'phone';
  const all = list.items;
  const by = (key: string | number | undefined) => all.find((f) => f.id === Number(key));

  const the = useCard<Forge, ForgeDraft>({
    ...{ level: 'server', name, section: 'forges', attr: 'forge', find: by },
    ...{ draft: draftOf, fields: ofForge, typed: ofDraft },
    keyOf: (f) => String(f.id),
    lost: () => 'Somebody else has deleted it.',
  });
  const { open, of, draft, still, busy, aside, went, asking, aimed, close, setSaid } = the;
  const faults = faultsOf(draft, open?.of);
  const show = (was?: Forge) => the.show({ of: was });

  const called = open?.of?.from_env ? hostOf(open.of) : hostOf({ type: draft.type, url: draft.url.trim() });
  const save = async () => {
    if (the.sending.current || !open) return;
    if (Object.keys(faults).length) return the.setTried((n) => n + 1);
    const was = open.of;
    const secrets = secretsOf(draft);
    // of one of the environment only this is set here, and the rest is sent as it was told
    const to = was?.from_env ? { ...fieldsOf(was), orgs: typedOf(draft).orgs } : typedOf(draft, was);
    const moved = draft.moved && isElsewhere(movedBy(draft, was));
    const r = await the.does(called, () =>
      was ? changeForge(qc, was, to, secrets, moved) : addForge(qc, to, secrets),
    );
    if (!r) return;
    if (r.is === 'met') the.meet(was!, r.now);
    if (r.is !== 'done') return the.setWent(r);
    close();
    const key = String(was?.id ?? r.id ?? '');
    the.next.current = key;
    the.setAimed(key || undefined);
    setSaid(was ? `${called} is saved, and holds from now on.` : `${called} is added.`);
  };
  const remove = async (f: Forge) => {
    const r = await the.does(hostOf(f), () => deleteForge(qc, f.id));
    if (!r) return;
    if (r.is === 'failed') return the.setWent(r);
    the.answered();
    setSaid(`${hostOf(f)} is deleted.`);
  };

  useAddress(still, (to, fresh) => {
    if (fresh && !to) return show();
    if (!to) return;
    if (by(to)) the.setAimed(to);
    else setSaid('The forge this address is of is not here.');
  });

  const formTitle = open?.of ? hostOf(open.of) : 'Add a forge';
  const form = open && !aside && (
    <ForgeForm
      // the one for another forge has what was typed, and is a new form
      key={open.of?.id ?? 0}
      title={formTitle}
      of={open.of}
      gone={the.gone}
      redirect={list.redirect_url}
      draft={draft}
      set={the.set}
      onAnother={() => the.show({}, { ...draft, moved: false })}
      faults={the.tried ? faults : {}}
      busy={busy}
      told={went && <How went={went} now={(key, f) => nowWord(key, fieldsOf(f))} fresh={!open.of} />}
      onSave={() => void save()}
      onCancel={close}
      onAside={the.putAside}
    />
  );

  const line = (f: Forge) => {
    if (!phone && !aside && open?.of?.id === f.id) return <li key={f.id}>{form}</li>;
    const host = hostOf(f);
    const lacks = lacksWord(f);
    return (
      <li key={f.id} className={'h-r f-r' + (String(f.id) === aimed ? ' aim' : '')} data-forge={f.id}>
        <div className="nm">
          <Link
            {...ownSettingsLink('server', 'forges', String(f.id))}
            replace
            resetScroll={false}
            hashScrollIntoView={false}
            title="The address of this one"
          >
            {host}
          </Link>
          <small>{titleOf(f.type)}</small>
        </div>
        <div className="ab">
          {usesWord(f) || 'nothing is of it yet'}
          {lacks && <small className="no">{lacks}</small>}
        </div>
        <div className="src">
          {f.from_env ? (
            <>
              By the environment<small>of the server</small>
            </>
          ) : (
            <b className="here">Set here</b>
          )}
        </div>
        <div className="dos">
          {roomy || f.from_env ? (
            <>
              <button
                type="button"
                className="btn sm quiet"
                aria-label={`${f.from_env ? 'Open' : 'Edit'} ${host}`}
                aria-disabled={still}
                title={still ? 'Save what is typed first, or cancel it.' : undefined}
                onClick={() => !still && show(f)}
              >
                {f.from_env ? 'Open' : 'Edit'}
              </button>
              {!f.from_env && (
                <button
                  type="button"
                  className="btn sm quiet"
                  aria-label={`Delete ${host}`}
                  aria-disabled={still}
                  title={still ? 'Save what is typed first, or cancel it.' : undefined}
                  onClick={() => the.ask(String(f.id))}
                >
                  Delete
                </button>
              )}
            </>
          ) : (
            <RowMenu name={host} busy={still}>
              {(shut) => (
                <>
                  <Item onClick={shut(() => show(f))}>Edit</Item>
                  <div className="pop-sep" role="separator" />
                  <Item bad onClick={shut(() => the.ask(String(f.id)))}>
                    Delete…
                  </Item>
                </>
              )}
            </RowMenu>
          )}
        </div>
        {asking === String(f.id) && (
          <Delete
            of={f}
            busy={busy}
            failed={went?.is === 'failed' ? went : undefined}
            onYes={() => void remove(f)}
            onNo={the.keep}
          />
        )}
      </li>
    );
  };

  return (
    <section>
      <SectionHead
        title="Forges"
        action={
          <button type="button" className="btn pri" aria-disabled={still} onClick={() => !still && show()}>
            Add a forge
          </button>
        }
      >
        {ABOUT}
      </SectionHead>
      <div className="card held" ref={the.card} onFocus={the.onFocus} data-testid="forges">
        {/* of a new one, or of one whose row is gone */}
        {!phone && !of && form}
        <ul
          className="h-l"
          tabIndex={-1}
          aria-label="Forges"
          onKeyDown={(e) => e.key === 'Escape' && !e.defaultPrevented && asking && the.keep()}
        >
          {all.map(line)}
        </ul>
        <CardEnd the={the} called={open?.of ? called : ''} one="forge" />
      </div>
      {phone && form && (
        <Sheet aria-label={formTitle} onClose={the.putAside}>
          <SheetHead title={formTitle} onClose={the.putAside} />
          {form}
        </Sheet>
      )}
    </section>
  );
}

/** What is of a forge is lost with it for good: then its address is typed first. */
function Delete({
  of,
  busy,
  failed,
  onYes,
  onNo,
}: {
  of: Forge;
  busy: boolean;
  failed?: { known: boolean; why: string };
  onYes: () => void;
  onNo: () => void;
}) {
  const id = useId();
  const [typed, setTyped] = useState('');
  const host = hostOf(of);
  const uses = usesWord(of);
  const sure = !uses || typed.trim().toLowerCase() === host.toLowerCase();
  return (
    <Ask
      title={`Delete ${host}?`}
      yes="Delete"
      doing="Deleting…"
      bad
      busy={busy}
      failed={failed && <NotDone went={failed} what="deleted" />}
      onYes={sure ? onYes : undefined}
      onNo={onNo}
    >
      {uses ? (
        <>
          {!!of.users &&
            (of.users === 1
              ? 'Its user logged in with it, and loses access. '
              : `Its ${of.users} users logged in with it, and lose access. `)}
          {!!of.repos &&
            (of.repos === 1 ? 'Its repository stops working. ' : `Its ${of.repos} repositories stop working. `)}
          The same forge added again does not bring them back.
          <label htmlFor={id}>To delete it, type {host}</label>
          <input
            id={id}
            className="in"
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            readOnly={busy}
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
          />
        </>
      ) : (
        'No repository and no user is of it. Its OAuth application stays on the forge.'
      )}
    </Ask>
  );
}
