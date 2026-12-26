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

// The section Task links: the trackers by the prefix of their tickets. What is
// a press holds at once and can be undone; what is typed waits for its button.
import { useEffect, useId, useRef, useState, type FormEvent, type KeyboardEvent, type RefObject } from 'react';
import { useQuery } from '@tanstack/react-query';
import { q } from '../../lib/api/client';
import type { SetsAt } from '../../lib/api/settings';
import type { LevelSettings, PullView, Tracker } from '../../lib/api/types';
import { useLayout } from '../../lib/layout';
import { SECTIONS } from '../../lib/model/settings';
import { useSecondClick } from '../../lib/secondClick';
import {
  addressFault,
  addressParts,
  isPrefix,
  namedIn,
  readAddress,
  sampleOf,
  trackersOf,
  TRACKERS_KEY,
  type TrackerRow,
} from '../../lib/model/trackers';
import { Icon } from '../glyphs';
import { Sheet, SheetHead } from '../Sheet';
import { SectionHead } from './Frame';
import { From } from './From';
import { Foot, told, useSaving, whyOf, type Saves } from './saving';

const Address = ({ url }: { url: string }) => (
  <>{addressParts(url).map((part, i) => (i % 2 ? <b key={i}>{part}</b> : part))}</>
);

/** What the form is open for: a new one, of a prefix perhaps, or one of the rows. */
interface Open {
  prefix?: string;
  row?: TrackerRow;
}

/** The prefixes offered of those the pull requests name. */
const OFFERED = 4;

export function TaskLinks({ at, s }: { at: SetsAt; s: LevelSettings }) {
  const phone = useLayout() === 'phone';
  const why = useId();
  const rows = trackersOf(s);
  const may = !!s.settings[TRACKERS_KEY]?.can_change;
  const [open, setOpen] = useState<Open>();
  const opened = useRef(open);
  useEffect(() => void (opened.current = open), [open]);
  /** the form the last change is of; none: of a button */
  const [sent, setSent] = useState<Open>();
  /** what is typed in it: it is drawn elsewhere as the window gets narrow or wide */
  const typed = useRef<TypedOf>(undefined);
  const saves = useSaving(at, s.id, ['.foot button'], { section: SECTIONS[at][0]!.key, title: 'Task links' });
  const { pending, failed } = saves.saving;
  // one at a time: each is of another tracker. Also while it is found out what became of one
  const busy = !!pending || (!!failed && !failed.again);
  // nor while a form is open: what became of the one would be told in the other
  const still = busy || !!open;
  // a row that somebody removed meanwhile keeps its form, with what is typed
  const shown =
    phone || !open?.row || rows.some((r) => r.prefix === open.row!.prefix)
      ? rows
      : [...rows, open.row].sort((a, b) => (a.prefix < b.prefix ? -1 : 1));
  // those of the repository: what their titles name, and one to show a link on
  const pullsQ = useQuery({
    ...q.pulls({ repo: [s.name] }),
    enabled: at === 'repo' && may && (!rows.length || !!open),
  });
  const pulls = pullsQ.data?.items ?? [];
  const named = rows.length ? [] : namedIn(pulls, []).slice(0, OFFERED);

  /** said: what holds then */
  const press = (prefix: string, to: Tracker | null, said: string) =>
    saves.press(() => {
      if (still) return;
      setSent(undefined);
      void saves.save({ [TRACKERS_KEY]: { [prefix]: to } }, said);
    });
  const show = (what: Open) => () => {
    if (still) return;
    saves.clear();
    typed.current = undefined;
    setOpen(what);
  };
  /** the buttons of the row it was opened by */
  const back = open?.row && `[data-prefix="${open.row.prefix}"] button`;
  const close = saves.press(() => {
    saves.clear();
    setOpen(undefined);
  }, back);
  const add = async (prefix: string, url: string) => {
    const was = rows.find((r) => r.prefix === prefix);
    const said = was?.value.url
      ? `${prefix} has another address ${was.own ? 'now' : 'here now'}.`
      : `${prefix} tickets are links now.`;
    setSent(open);
    const saved = await saves.save({ [TRACKERS_KEY]: { [prefix]: { url } } }, said);
    // it may be closed by now, and another one open
    if (saved && opened.current === open) saves.press(() => setOpen(undefined), back)();
  };

  const form = open && (
    <Form
      key={open.row?.prefix ?? open.prefix ?? ''}
      at={at}
      open={open}
      kept={typed}
      rows={rows}
      pulls={pulls}
      heading={!phone}
      busy={busy}
      failed={sent === open ? failed : undefined}
      onSave={(prefix, url) => void add(prefix, url)}
      onClose={close}
    />
  );
  const whose = at === 'repo' ? 'repository' : 'organization';
  const row = (t: TrackerRow) => {
    const { prefix, value, own, inherited } = t;
    const reset = inherited ? 'Reset to inherited' : 'Remove';
    const edit = own && !own.off ? 'Edit' : 'Replace';
    const waits = { 'aria-disabled': still, 'aria-describedby': open ? why : undefined };
    return (
      <li className={value.off ? 'tr no' : 'tr'} key={prefix} data-prefix={prefix}>
        <span className="px">{prefix}</span>
        <span className="ad">
          {value.off ? <span className="say">No links for this prefix</span> : <Address url={value.url ?? ''} />}
          {own && inherited?.url && <span className="was">instead of {inherited.url}</span>}
        </span>
        <span className="src">
          {!own ? (
            <>
              From <From name={t.from_name ?? ''} />
            </>
          ) : may ? (
            <b className="here">{own.off ? 'Turned off here' : 'Set here'}</b>
          ) : (
            `${own.off ? 'Turned off' : 'Set'} by the ${whose}`
          )}
        </span>
        {may && (
          <span className="dos">
            <button
              type="button"
              className="btn sm quiet"
              aria-label={`${edit} ${prefix}`}
              {...waits}
              onClick={show({ row: t })}
            >
              {edit}
            </button>
            {own ? (
              <button
                type="button"
                className="btn sm quiet"
                aria-label={`${reset}: ${prefix}`}
                {...waits}
                onClick={press(prefix, null, inherited ? `${prefix} is inherited again.` : `${prefix} is removed.`)}
              >
                {reset}
              </button>
            ) : value.off ? null : (
              <button
                type="button"
                className="btn sm quiet"
                aria-label={`Turn off ${prefix}`}
                {...waits}
                onClick={press(prefix, { off: true }, `${prefix} is turned off here.`)}
              >
                Turn off
              </button>
            )}
          </span>
        )}
      </li>
    );
  };

  return (
    <section className="links">
      <SectionHead title="Task links" sub>
        A ticket named in the title or the branch of a pull request becomes a link.
      </SectionHead>
      <div
        className="card"
        role="group"
        aria-label="Task links"
        ref={saves.card}
        data-setting={TRACKERS_KEY}
        data-testid="task-links"
      >
        {!phone && open && (
          <span id={why} hidden>
            Finish the form that is open first, or cancel it.
          </span>
        )}
        {shown.length ? (
          <ul>
            {shown.map((t) =>
              !phone && form && open.row?.prefix === t.prefix ? <li key={t.prefix}>{form}</li> : row(t),
            )}
          </ul>
        ) : (
          (phone || !form) && (
            <div className="none">
              <p>No trackers yet, so tickets are plain text.</p>
              {!!named.length && (
                <div className="found">
                  <span>Named in open pull requests:</span>
                  {named.map((n) => (
                    <button
                      key={n.prefix}
                      type="button"
                      className="btn sm"
                      aria-label={`Add a tracker for ${n.prefix}, named on ${n.pulls}`}
                      onClick={show({ prefix: n.prefix })}
                    >
                      <b>{n.prefix}</b> on {n.pulls}
                    </button>
                  ))}
                </div>
              )}
            </div>
          )
        )}
        {!phone && form && !open.row ? (
          form
        ) : (
          // how a change of the form goes is told in the form
          <Foot
            of={open && open === sent ? undefined : saves}
            can={may}
            end={
              may && (
                <button
                  type="button"
                  className="btn sm mv"
                  aria-disabled={still}
                  aria-describedby={open ? why : undefined}
                  onClick={show({})}
                >
                  Add a tracker
                </button>
              )
            }
          >
            <span>Links are made on the server; the tracker itself is never asked.</span>
          </Foot>
        )}
      </div>
      {phone && form && (
        <Sheet aria-label={titleOf(open)} onClose={close}>
          <SheetHead title={titleOf(open)} onClose={close} />
          {form}
        </Sheet>
      )}
    </section>
  );
}

const titleOf = ({ row }: Open) =>
  !row
    ? 'Add a tracker'
    : row.own && !row.own.off
      ? `The tracker of ${row.prefix}`
      : `Another tracker for ${row.prefix} here`;

/** The form as it is typed. */
interface TypedOf {
  address: string;
  /** as typed; none: of the address */
  own?: string;
  /** pressed once: what is wrong is told from then on */
  asked: boolean;
}

function Form({
  at,
  open,
  kept,
  rows,
  pulls,
  heading,
  busy,
  failed,
  onSave,
  onClose,
}: {
  at: SetsAt;
  open: Open;
  kept: RefObject<TypedOf | undefined>;
  rows: readonly TrackerRow[];
  pulls: readonly PullView[];
  heading: boolean;
  busy: boolean;
  failed: Saves['saving']['failed'];
  onSave: (prefix: string, url: string) => void;
  onClose: () => void;
}) {
  const id = useId();
  const [is, setIs] = useState<TypedOf>(
    () => kept.current ?? { address: open.row?.value.url ?? '', own: open.row?.prefix ?? open.prefix, asked: false },
  );
  const { address, own, asked } = is;
  const type = (to: Partial<TypedOf>) => setIs((was) => ({ ...was, ...to }));
  useEffect(() => void (kept.current = is), [kept, is]);
  const url = useRef<HTMLInputElement>(null);
  const px = useRef<HTMLInputElement>(null);
  useEffect(() => url.current?.focus(), []);
  const form = useRef<HTMLFormElement>(null);
  useSecondClick();

  const typed = readAddress(address, own);
  const prefix = own ?? typed.prefix ?? '';
  const taken = !open.row && rows.some((r) => r.prefix === prefix && r.own && !r.own.off);
  const wrong = addressFault(typed);
  const ok = isPrefix(prefix);
  /** what holds until this one is saved */
  const above = rows.find((r) => r.prefix === prefix && !r.own && r.value.url);
  const sample = !wrong && ok && !taken ? sampleOf(pulls, prefix, typed.url) : undefined;

  // its buttons are in view, and are still when the example comes above them
  const more = !!sample;
  useEffect(() => {
    // it may answer with a promise, which is no way to end an effect
    void form.current?.scrollIntoView({ block: 'nearest' });
  }, [more]);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    type({ asked: true });
    if (wrong) return url.current?.focus();
    if (!ok || taken) return px.current?.focus();
    onSave(prefix, typed.url);
  };
  // of a sheet Escape is its own
  const leave = (e: KeyboardEvent) => {
    if (e.key !== 'Escape' || !heading) return;
    e.preventDefault();
    onClose();
  };
  const badUrl = asked && wrong;
  const badPrefix = asked && !wrong && (!ok || taken);
  return (
    <form className="fm" ref={form} noValidate onSubmit={submit} onKeyDown={leave} aria-label={titleOf(open)}>
      {heading && <h3>{titleOf(open)}</h3>}
      <div className="fs">
        <div>
          <label htmlFor={id + 'u'}>Address of a ticket</label>
          <input
            id={id + 'u'}
            ref={url}
            className={badUrl ? 'in bad' : 'in'}
            data-first
            type="url"
            autoComplete="off"
            spellCheck={false}
            value={address}
            placeholder="https://"
            aria-invalid={!!badUrl}
            aria-describedby={id + 'uh'}
            onChange={(e) => type({ address: e.target.value })}
          />
          <p id={id + 'uh'} className={badUrl ? 'er' : 'hp'}>
            {badUrl ? (
              wrong === 'empty' ? (
                'Paste the address of a ticket.'
              ) : wrong === 'scheme' ? (
                'It has to begin with https:// or http://, and the name of the host.'
              ) : wrong === 'long' ? (
                'At most 512 characters: leave out what the page of the ticket opens without.'
              ) : (
                <>
                  The address does not say where the key goes. Put <b>{'{key}'}</b> there, or <b>{'{number}'}</b> for
                  the number alone.
                </>
              )
            ) : typed.prefix ? (
              <>
                {ok && typed.prefix !== prefix && `This is a ticket of ${typed.prefix}, not of ${prefix}. `}
                Saved for all of them: <span className="ad">{<Address url={typed.url} />}</span>
              </>
            ) : (
              'Paste the address of any ticket: its key becomes {key}, and gives the prefix.'
            )}
          </p>
        </div>
        {!open.row && (
          <div>
            <label htmlFor={id + 'p'}>Prefix</label>
            <input
              id={id + 'p'}
              ref={px}
              className={badPrefix ? 'in bad' : 'in'}
              autoComplete="off"
              autoCapitalize="characters"
              spellCheck={false}
              value={prefix}
              aria-invalid={badPrefix}
              aria-describedby={id + 'ph'}
              // emptied, it is of the address again
              onChange={(e) => type({ own: e.target.value.toUpperCase().trim() || undefined })}
            />
            <p id={id + 'ph'} className="er">
              {badPrefix && (taken ? `${prefix} is set here already.` : '2 to 10 letters and digits, a letter first.')}
            </p>
          </div>
        )}
      </div>
      {sample && (
        <div className="pv">
          <p>How it will look on {sample.title ? 'an open pull request' : 'a pull request'}</p>
          <p className="t">
            <a className="lnk" href={sample.url} target="_blank" rel="noopener noreferrer">
              {sample.key}
            </a>{' '}
            {sample.title ?? 'The title of a pull request'}
            {sample.number && <span> #{sample.number}</span>}
          </p>
          <p className="ad">opens {sample.url}</p>
        </div>
      )}
      {failed && (
        <p className="er" role="alert">
          <Icon name="x" size={14} />
          <span>
            <b>{told(failed)}</b> {whyOf(failed)}
          </span>
        </p>
      )}
      <div className="bt">
        <span>
          {above && (
            <>
              Instead of the one of <From name={above.from_name ?? ''} />.{' '}
            </>
          )}
          Everybody who sees the {at === 'repo' ? 'repository' : 'organization'} sees this address.
        </span>
        <button type="button" className="btn quiet" onClick={onClose}>
          Cancel
        </button>
        <button type="submit" className="btn pri" aria-disabled={busy}>
          {open.row ? 'Save' : 'Add'}
        </button>
      </div>
    </form>
  );
}
