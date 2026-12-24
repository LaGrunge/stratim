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
import { useEffect, useRef, useState, type ReactNode, type RefObject } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import {
  cronError,
  deleteCron,
  enableCron,
  isGone,
  isStale,
  runCron,
  type CronAction,
} from '../../lib/api/cronActions';
import { menuKeys, useFocusBack } from '../../lib/focus';
import { usePopover } from '../../lib/hooks';
import { runLink } from '../../lib/links';
import { inWords, lastDone, overNow, resultOf, weekTime, zoneName, type CronRow } from '../../lib/model/crons';
import { Icon } from '../glyphs';
import { Strip } from '../heads/Strip';
import { Pop } from '../Sheet';

/** The runs of the strip. */
const RUNS = 14;
/** A menu is about so high: with less under it, it opens upwards. */
const MENU_PX = 200;

export function CronItem({
  r,
  repo,
  form,
  now,
  phone,
  known,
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
  /** it was broken when the list was laid out: the place of why stays */
  boxed: boolean;
  /** nothing was wrong with it then: folded on a phone */
  calm: boolean;
  /** a link led to it */
  led: boolean;
  selected: boolean;
  /** what was done, if anything, and that all is to be read again */
  onChanged: (what?: string) => Promise<void>;
  /** it is deleted: here, or by somebody else, which is then told to all */
  onGone: (elsewhere?: string) => void;
}) {
  const { name, h, cron, file, words, expression, trouble } = r;
  const qc = useQueryClient();
  const [unfolded, setUnfolded] = useState(led);
  const [busy, setBusy] = useState<CronAction>();
  const [error, setError] = useState<string>();
  const [asking, setAsking] = useState(false);
  const [started, setStarted] = useState<number>();
  const folds = phone && calm;
  const open = !folds || unfolded;
  const off = !!h.disabled;
  const zone = zoneName(r.zone);
  const result = resultOf(r, now);
  const newest = h.runs.at(-1);

  const act = async (action: CronAction, id: number) => {
    if (busy) return;
    setBusy(action);
    setError(undefined);
    setAsking(false);
    try {
      if (action === 'run') {
        const number = await runCron(qc, h.repo_id, id);
        if (number === undefined) return setError('Nothing was started: no workflow runs on this cron.');
        setStarted(number);
        await onChanged(`${name} started as #${number}.`);
      } else if (action === 'delete') {
        await deleteCron(qc, h.repo_id, id);
        onGone();
        await onChanged(`${name} is deleted.`);
      } else {
        await enableCron(qc, h.repo_id, id, action === 'turn on');
        await onChanged(`${name} is ${action === 'turn on' ? 'on' : 'off'}.`);
      }
    } catch (e) {
      setError(cronError(action, repo, e));
      if (isGone(e)) onGone(`${name} is gone: somebody has deleted it.`);
      if (isStale(e)) await onChanged();
    } finally {
      setBusy(undefined);
    }
  };

  const menuRef = useRef<HTMLButtonElement>(null);
  const keep = () => {
    setAsking(false);
    menuRef.current?.focus();
  };
  const ask = () => {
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
        {open && <small>{known ? `${weekTime(h.next_at, r.zone)}${zone && ' ' + zone}` : '\u00a0'}</small>}
      </>
    )
  );
  const head = (
    <>
      <span className="nm">{name}</span>
      {expression && (
        <span className="s">
          {words && words + (zone && ' ' + zone)}
          {(!words || open) && <span className={words ? 'cx' : 'cx only'}>{expression}</span>}
          {!words && zone && ' ' + zone}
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
  const red = lastDone(h);
  const compare = h.break?.compare_url;

  return (
    <div
      role="listitem"
      className={'cr-r' + (off ? ' no' : '') + (selected ? ' sel' : '') + (open ? '' : ' cf')}
      aria-current={selected ? 'true' : undefined}
      data-testid={'cron-' + name}
    >
      {folds ? (
        <button type="button" className="n tgl" aria-expanded={open} onClick={() => setUnfolded(!unfolded)}>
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
            {!starts && result.sub && <small>{result.sub}</small>}
          </div>
          <div className="x">{next}</div>
          {cron && (
            <div className="a">
              {!phone && (
                <button
                  type="button"
                  className="btn quiet"
                  disabled={!!busy}
                  aria-label={`Run ${name} now`}
                  onClick={() => void act('run', cron.id)}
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
                        <Item bad onClick={close(ask)}>
                          Delete…
                        </Item>
                      </>
                    )}
                  </>
                )}
              </Menu>
            </div>
          )}
          {(trouble || boxed) && (
            <div className={'ex' + (trouble ? '' : ' over')} data-testid="why">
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
                {cron && !file && (trouble?.kind === 'branch' || trouble?.kind === 'filtered') && (
                  <>
                    <a className="btn sm" href={form}>
                      {trouble.kind === 'branch' ? 'Pick a branch' : 'Edit'}
                    </a>
                    <button type="button" className="btn sm" disabled={!!busy} onClick={ask}>
                      Delete
                    </button>
                  </>
                )}
              </span>
            </div>
          )}
          {asking && cron && <Question name={name} onYes={() => void act('delete', cron.id)} onNo={keep} />}
          {error && (
            <div className="ex" role="alert">
              <span>{error}</span>
              <span className="bs">
                <button type="button" className="btn sm" onClick={() => setError(undefined)}>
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

function Question({ name, onYes, onNo }: { name: string; onYes: () => void; onNo: () => void }) {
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
        <button type="button" className="btn sm" ref={no} onClick={onNo}>
          Keep
        </button>
        <button type="button" className="btn sm bad" onClick={onYes}>
          Delete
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
  return (
    <div className="pop-anchor" ref={ref} onKeyDown={menuKeys}>
      <button
        type="button"
        className="btn quiet icon"
        ref={(e) => {
          back.current = button.current = e;
        }}
        aria-label={`More for ${name}`}
        aria-haspopup="menu"
        aria-expanded={open}
        disabled={busy}
        onClick={(e) => {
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
