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

// A cron of the list: when it runs, how it went, what is wrong with it, and
// what may be done.
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useReducer,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import {
  cronError,
  deleteCron,
  dropCron,
  enableCron,
  isGone,
  isStale,
  runCron,
  type CronAction,
} from '../../lib/api/cronActions';
import { menuKeys, useFocusBack } from '../../lib/focus';
import { usePopover } from '../../lib/hooks';
import { runLink } from '../../lib/links';
import {
  inWords,
  lastDone,
  overNow,
  resultOf,
  weekTime,
  zoneName,
  type CronRow,
  type Trouble,
} from '../../lib/model/crons';
import { Icon } from '../glyphs';
import { Strip } from '../heads/Strip';
import { Pop } from '../Sheet';

/** The runs of the strip. */
const RUNS = 14;
/** Where it is mended. */
const MEND: Partial<Record<Trouble['kind'], string>> = { branch: 'Pick a branch', filtered: 'Edit' };
/** A menu is about so high: with less under it, it opens upwards. */
const MENU_PX = 200;

export function CronItem({
  r,
  repo,
  form,
  now,
  phone,
  known,
  waits,
  layout,
  boxed,
  calm,
  led,
  selected,
  onChanged,
  onGone,
}: {
  r: CronRow;
  repo: string;
  /** where it is edited; none for who may not push */
  form?: string;
  now: number;
  phone: boolean;
  /** whether its zone is known, and what the reader may do */
  known: boolean;
  /** what the reader may do is not known, or was not when the list was laid out */
  waits: boolean;
  /** which layout of the list it stands in: its height is held in each */
  layout: object;
  /** it was broken when the list was laid out: the place of why stays */
  boxed: boolean;
  /** nothing was wrong with it then: folded on a phone */
  calm: boolean;
  /** a link led to it */
  led: boolean;
  selected: boolean;
  /** what was done, if anything, and that all is to be read again */
  onChanged: (what?: string) => Promise<void>;
  /** somebody else has deleted it: told to all */
  onGone: (what: string) => void;
}) {
  const { name, h, cron, file, words, expression, trouble } = r;
  const qc = useQueryClient();
  const [unfolded, setUnfolded] = useState(led);
  const [busy, setBusy] = useState<CronAction>();
  const [error, setError] = useState<string>();
  const [asking, setAsking] = useState(false);
  const [started, setStarted] = useState<number>();
  // of a trouble since the list was laid out, why is told when it is asked for
  const [why, setWhy] = useState(false);
  const folds = phone && calm;
  const open = !folds || unfolded;
  const off = !!h.disabled;
  const zone = zoneName(r.zone);
  const result = resultOf(r, now, boxed);
  const newest = h.runs.at(-1);

  const menuRef = useRef<HTMLButtonElement>(null);
  /** What asked for the last action, or a question: the focus goes back to it. */
  const from = useRef<HTMLElement>(null);
  const back = () => (from.current?.isConnected ? from.current : menuRef.current)?.focus();

  const act = async (action: CronAction, id: number, by?: HTMLElement) => {
    if (busy) return;
    if (action !== 'delete') from.current = by ?? menuRef.current;
    setBusy(action);
    setError(undefined);
    try {
      if (action === 'run') {
        const number = await runCron(qc, h.repo_id, id);
        if (number === undefined) return setError('Nothing was started: no workflow runs on this cron.');
        setStarted(number);
        await onChanged(`${name} started as #${number}.`);
      } else if (action === 'delete') {
        await deleteCron(qc, h.repo_id, id);
        dropCron(qc, h.repo_id, name);
        await onChanged(`${name} is deleted.`);
      } else {
        await enableCron(qc, h.repo_id, id, action === 'turn on');
        await onChanged(`${name} is ${action === 'turn on' ? 'on' : 'off'}.`);
      }
    } catch (e) {
      setError(cronError(action, repo, e));
      if (isGone(e)) {
        dropCron(qc, h.repo_id, name);
        onGone(`${name} is gone: somebody has deleted it.`);
      } else if (action === 'delete') {
        setAsking(false);
        back();
      }
      if (isStale(e)) await onChanged();
    } finally {
      setBusy(undefined);
    }
  };

  const keep = () => {
    if (busy) return;
    setAsking(false);
    back();
  };
  const ask = (by?: HTMLElement) => {
    if (busy) return;
    from.current = by ?? menuRef.current;
    setError(undefined);
    setAsking(true);
  };

  // neither its run nor a later one is among the runs yet
  const starts = started !== undefined && !h.runs.some((x) => x.number >= started);
  const next = off ? (
    <>
      <b>Off</b>
      {open && <small>no next run</small>}
    </>
  ) : (
    h.next_at && (
      <>
        {inWords(h.next_at, now)}
        {open && (
          <small className={known ? undefined : 'cr-p'}>
            {weekTime(h.next_at, r.zone)}
            {zone && ' ' + zone}
          </small>
        )}
      </>
    )
  );
  // one that comes late would wrap the line of a folded row: it is told once the row is opened, or laid out again
  const where = zone && !(waits && !open) ? ' ' + zone : '';
  const head = (
    <>
      <span className="nm">{name}</span>
      {expression && (
        <span className="s">
          {words && words + where}
          {(!words || open) && <span className={words ? 'cx' : 'cx only'}>{expression}</span>}
          {!words && where}
        </span>
      )}
      {open && (
        <span className="o">
          {file ? `In the file of ${name.split('/')[0]}` : <b>Made here</b>}
          {r.branch && ` · branch ${r.branch}`}
        </span>
      )}
    </>
  );
  const told = !!trouble && !boxed && !why;
  const box = useRef<HTMLDivElement>(null);
  /** it is mended in its settings */
  const mends = !file && trouble && MEND[trouble.kind];
  const showWhy = () => {
    setWhy(true);
    requestAnimationFrame(() => box.current?.focus());
  };
  const row = useRef<HTMLDivElement>(null);
  useHeld(row, [layout, open, why, asking, error, phone]);
  const red = lastDone(h);
  const sub = starts ? undefined : result.run !== undefined ? (
    <Link className="lnk run" {...runLink(repo, result.run)}>
      {result.sub}
    </Link>
  ) : (
    !told && result.sub
  );
  const compare = h.break?.compare_url;

  return (
    <div
      ref={row}
      role="listitem"
      className={'cr-r' + (off ? ' no' : '') + (selected ? ' sel' : '') + (open ? '' : ' cf')}
      aria-current={selected ? 'true' : undefined}
      data-testid={'cron-' + name}
    >
      {folds ? (
        <button
          type="button"
          className="n tgl"
          aria-expanded={open}
          onClick={() => (setUnfolded(!unfolded), setWhy(!!trouble))}
        >
          <span className="tx">{head}</span>
          {!open && (
            <>
              <span className="x">{trouble ? <span className="red">{result.text}</span> : next}</span>
              <Icon name="chev-d" size={14} />
            </>
          )}
        </button>
      ) : (
        <div className="n">{head}</div>
      )}
      {open && (
        <>
          <div className="st">
            {newest ? <Strip runs={h.runs} repo={repo} last={RUNS} height={phone ? 32 : 28} /> : 'Never ran'}
          </div>
          <div className="l">
            {starts ? (
              <Link className="lnk" {...runLink(repo, started)}>
                Started #{started}
              </Link>
            ) : result.tone === 'run' && newest ? (
              <Link className="lnk run" {...runLink(repo, newest.number)}>
                {result.text}
              </Link>
            ) : (
              <span className={result.tone}>{result.text}</span>
            )}
            {(sub || told) && (
              <small>
                {sub}
                {sub && told && ' · '}
                {told && (
                  <button type="button" className="lnk" onClick={showWhy}>
                    Why
                  </button>
                )}
              </small>
            )}
          </div>
          <div className="x">{next}</div>
          {cron && (
            <div className="a">
              {!phone && (
                <button
                  type="button"
                  className="btn quiet"
                  aria-disabled={!!busy}
                  aria-label={`Run ${name} now`}
                  onClick={(e) => void act('run', cron.id, e.currentTarget)}
                >
                  {busy === 'run' ? 'Starting…' : 'Run now'}
                </button>
              )}
              <Menu name={name} busy={!!busy} button={menuRef}>
                {(close) => (
                  <>
                    {phone && <Item onClick={close(() => void act('run', cron.id))}>Run now</Item>}
                    <Item onClick={close(() => void act(off ? 'turn on' : 'turn off', cron.id))}>
                      {off ? 'Turn on' : 'Turn off'}
                    </Item>
                    {!file && (
                      <>
                        <a role="menuitem" className="pop-i" href={form} onClick={close()}>
                          <span className="pop-t">Edit</span>
                        </a>
                        <div className="pop-sep" role="separator" />
                        <Item bad onClick={close(() => ask())}>
                          Delete…
                        </Item>
                      </>
                    )}
                  </>
                )}
              </Menu>
            </div>
          )}
          {(boxed || (why && trouble)) && (
            <div className={'ex' + (trouble ? '' : ' over')} data-testid="why" ref={box} tabIndex={-1}>
              <span>
                {trouble ? (
                  <>
                    <b>{trouble.what}</b> {trouble.kind === 'filtered' ? <Code text={trouble.why} /> : trouble.why}
                  </>
                ) : (
                  overNow(r)
                )}
              </span>
              <span className="bs">
                {trouble?.kind === 'red' && red && (
                  <Link className="btn sm" {...runLink(repo, red.number)}>
                    Open #{red.number}
                  </Link>
                )}
                {trouble?.kind === 'red' && compare && (
                  <a className="btn sm" href={compare} target="_blank" rel="noopener noreferrer">
                    What changed
                  </a>
                )}
                {waits && !cron && mends && (
                  <>
                    <Place>{mends}</Place>
                    <Place>Delete</Place>
                  </>
                )}
                {cron && mends && (
                  <>
                    <a className="btn sm" href={form}>
                      {mends}
                    </a>
                    <button
                      type="button"
                      className="btn sm"
                      aria-disabled={!!busy}
                      onClick={(e) => ask(e.currentTarget)}
                    >
                      Delete
                    </button>
                  </>
                )}
              </span>
            </div>
          )}
          {asking && cron && (
            <Question name={name} busy={busy === 'delete'} onYes={() => void act('delete', cron.id)} onNo={keep} />
          )}
          {error && (
            <div className="ex" role="alert">
              <span>{error}</span>
              <span className="bs">
                <button type="button" className="btn sm" onClick={() => (setError(undefined), back())}>
                  Close
                </button>
              </span>
            </div>
          )}
        </>
      )}
    </div>
  );
}

/** Holds a row as high as it was, so that nothing under it moves by an update: till one of these changes. */
function useHeld(row: RefObject<HTMLElement | null>, till: readonly unknown[]): void {
  // the width of a row is known to nobody until it is measured again
  const [, measure] = useReducer((n: number) => n + 1, 0);
  useEffect(() => {
    window.addEventListener('resize', measure);
    return () => window.removeEventListener('resize', measure);
  }, []);
  const was = useRef<{ till: readonly unknown[]; h: number }>(undefined);
  useLayoutEffect(() => {
    const e = row.current;
    if (!e) return;
    const now = [...till, e.clientWidth, document.fonts.status];
    const same = was.current?.till.every((x, i) => x === now[i]);
    if (!same) e.style.minHeight = '';
    const h = e.getBoundingClientRect().height;
    if (same && h <= was.current!.h) return;
    was.current = { till: now, h };
    e.style.minHeight = h + 'px';
  });
}

/** Keeps the place of a button that may come. */
export const Place = ({ children, kind = 'sm' }: { children: ReactNode; kind?: string }) => (
  <span className={'btn cr-p ' + kind} aria-hidden="true">
    {children}
  </span>
);

/** `when` of a text, as code. */
const Code = ({ text }: { text: string }) =>
  text.split('`').map((part, i) =>
    i % 2 ? (
      <span key={i} className="mono">
        {part}
      </span>
    ) : (
      part
    ),
  );

function Question({ name, busy, onYes, onNo }: { name: string; busy: boolean; onYes: () => void; onNo: () => void }) {
  const no = useRef<HTMLButtonElement>(null);
  useEffect(() => no.current?.focus(), []);
  return (
    <div
      className="ex"
      role="group"
      aria-label={`Delete ${name}?`}
      data-testid="delete-cron"
      onKeyDown={(e) => {
        if (e.key !== 'Escape') return;
        e.preventDefault();
        e.stopPropagation();
        onNo();
      }}
    >
      <span>
        <b>Delete {name}?</b> It starts no more pipelines. Those it started stay.
      </span>
      <span className="bs">
        <button type="button" className="btn sm" ref={no} aria-disabled={busy} onClick={onNo}>
          Keep
        </button>
        <button type="button" className="btn sm bad" aria-disabled={busy} onClick={onYes}>
          {busy ? 'Deleting…' : 'Delete'}
        </button>
      </span>
    </div>
  );
}

const Item = ({ bad, onClick, children }: { bad?: boolean; onClick: () => void; children: ReactNode }) => (
  <button type="button" role="menuitem" className={'pop-i' + (bad ? ' bad' : '')} onClick={onClick}>
    <span className="pop-t">{children}</span>
  </button>
);

function Menu({
  name,
  busy,
  button,
  children,
}: {
  name: string;
  busy: boolean;
  button: RefObject<HTMLButtonElement | null>;
  children: (close: (then?: () => void) => () => void) => ReactNode;
}) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  const [up, setUp] = useState(false);
  const back = useFocusBack(open);
  // the same at each render: another would be off as the menu closes
  const both = useCallback(
    (e: HTMLButtonElement | null) => {
      back.current = button.current = e;
    },
    [back, button],
  );
  return (
    <div className="pop-anchor" ref={ref} onKeyDown={menuKeys}>
      <button
        type="button"
        className="btn quiet icon"
        ref={both}
        aria-label={`More for ${name}`}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-disabled={busy}
        onClick={(e) => {
          if (busy) return;
          setUp(window.innerHeight - e.currentTarget.getBoundingClientRect().bottom < MENU_PX);
          setOpen(!open);
        }}
      >
        <Icon name="more" />
      </button>
      {open && (
        <Pop className={'end' + (up ? ' up' : '')} role="menu" name={name} onClose={() => setOpen(false)}>
          {children((then) => () => {
            setOpen(false);
            then?.();
          })}
        </Pop>
      )}
    </div>
  );
}
