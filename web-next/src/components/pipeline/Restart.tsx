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

// What a restart of a pipeline that failed would do: the line under its title, the
// choice at the arrow of the button, and the whole plan. Loaded with the first
// pipeline that failed. The button itself is in Header.tsx: it is there at once.
import { Fragment, useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { planQ } from '../../lib/api/restartPlan';
import type { PipelineSummary, PlanNote, PlanStep, PlanWorkflow, RestartPlan, Reused } from '../../lib/api/types';
import { useCopy } from '../../lib/clipboard';
import { useAfterPaint } from '../../lib/hooks';
import { about, nearly } from '../../lib/model/about';
import { nameOf } from '../../lib/model/actions';
import {
  asJsonnet,
  count,
  credits,
  insteadOf,
  isAre,
  isLong,
  leftAs,
  notAgain,
  rowsOf,
  startOf,
  withoutInputs,
  whyOf,
} from '../../lib/model/restartPlan';
import { spanSeconds } from '../../lib/model/words';
import { reasonOf } from '../../lib/reason';
import { Glyph, Icon } from '../glyphs';
import { Pop } from '../Sheet';
import { CHOICES, type Choice } from './restartChoice';
import './Restart.css';

export { changes, passedSince } from '../../lib/model/restartPlan';

function usePlan(p: PipelineSummary) {
  const ready = useAfterPaint();
  const { data, error, failureReason, refetch, isFetching } = useQuery({ ...planQ(p), enabled: ready });
  // failureReason: asked again by itself, until it gives up
  return { plan: data, error: isFetching ? failureReason : error, asking: isFetching, again: () => void refetch() };
}

/** The first names in bold, and how many more there are. */
function names(list: readonly string[], most = 2): ReactNode {
  const told = list.slice(0, most);
  const more = list.length - told.length;
  return (
    <>
      {told.map((n, i) => (
        <Fragment key={i}>
          {i > 0 && (more > 0 || i < told.length - 1 ? ', ' : ' and ')}
          <b>{n}</b>
        </Fragment>
      ))}
      {more > 0 && ` and ${more} more`}
    </>
  );
}

/** Why it runs from the start: its steps that do not tell what they take of those before, or another reason. */
function whole(w: PlanWorkflow): ReactNode {
  const s = startOf(w);
  if (!('whole' in s)) return null;
  if (!s.silent) return s.whole;
  return s.silent.length === 1 ? (
    <>
      <b>{s.silent[0]}</b> does not say which files it needs
    </>
  ) : (
    `${s.silent.length} of its steps do not say which files they need`
  );
}

/** Where a workflow goes on, after its name. */
function goesOn(w: PlanWorkflow): ReactNode {
  const s = startOf(w);
  if ('always' in s) return 'only its last steps';
  if ('whole' in s) return 'from the start';
  return (
    <>
      from <b>{s.from}</b>
      {s.gone?.of && `, not ${s.gone.of}`}
    </>
  );
}

const capital = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

/** What the line begins with: of a restart, which tells what it ran itself, that it is about another one. */
const headOf = (p: PipelineSummary) => (p.restart ? 'Next restart: ' : 'Restart runs ');

/** The plan in one line, after its head. */
function said(plan: RestartPlan, head: string): ReactNode {
  const steps = plan.workflows.reduce((n, w) => n + credits(w).length, 0);
  const kept = steps > 0 && ` · ${notAgain(steps, 'step')}`;
  const [w, ...more] = plan.workflows;
  if (!w) return null;
  const s = startOf(w);
  if (!more.length) {
    if ('whole' in s)
      return (
        <>
          {head}
          {nameOf(w)} from the start: {whole(w)}
        </>
      );
    return (
      <>
        {head}
        {goesOn(w)}
        {'from' in s && s.gone && `: ${s.gone.why}`}
        {kept}
      </>
    );
  }
  const starts = plan.workflows.map(startOf);
  const n = plan.workflows.length;
  // the same step failed in all of them
  if ('from' in s && starts.every((x) => 'from' in x && x.from === s.from))
    return (
      <>
        {head}
        {n} workflows from <b>{s.from}</b>
        {kept}
      </>
    );
  if (starts.every((x) => 'whole' in x && x.silent))
    return `${head}${n} workflows from the start: some of their steps do not say which files they need`;
  const reused = plan.reused?.length ?? 0;
  return (
    <>
      {head}
      {plan.workflows.slice(0, 2).map((x, i) => (
        <Fragment key={i}>
          {i > 0 && ', '}
          {nameOf(x)} {goesOn(x)}
        </Fragment>
      ))}
      {n > 2 && ` and ${n - 2} more`}
      {reused > 0 ? ` · ${notAgain(reused, 'workflow')}` : kept}
    </>
  );
}

/** "all 3 workflows" */
const every = (n: number) => (n === 1 ? 'the workflow' : `all ${n} workflows`);
const everyOf = (p: PipelineSummary) => every(p.workflows.length + (p.reused?.length ?? 0));

/** How long a restart takes at most, without a plan: as this run did, if all of it ran here. */
function atMost(p: PipelineSummary): string | undefined {
  const all =
    p.finished_at &&
    !p.reused?.length &&
    !p.steps_credited &&
    p.workflows.every((w) => w.finished_at && w.steps.every((s) => s.status === 'success' || s.status === 'failure'));
  const took = all ? spanSeconds(p.started_at, p.finished_at, 0) : undefined;
  return took ? about(took) : undefined;
}

/** Under the title, and on a phone over the buttons: what the button does. A press opens the plan. */
export function PlanLine({
  p,
  may,
  choice,
  open,
  onOpen,
  onWhole,
}: {
  p: PipelineSummary;
  may: boolean;
  choice: Choice;
  open: boolean;
  onOpen: (open: boolean) => void;
  /** restarts the failed workflows from the start */
  onWhole: () => void;
}) {
  const { plan, error, asking, again } = usePlan(p);
  return (
    <>
      <Line p={p} plan={plan} error={error} asking={asking} again={again} choice={choice} open={open} onOpen={onOpen} />
      {open && plan && (
        <Pop className="rp-pop" name="What a restart runs" role="dialog" onClose={() => onOpen(false)}>
          <Plan plan={plan} onWhole={may ? onWhole : undefined} />
        </Pop>
      )}
    </>
  );
}

function Line({
  p,
  plan,
  error,
  asking,
  again,
  choice,
  open,
  onOpen,
}: {
  p: PipelineSummary;
  plan?: RestartPlan;
  error: Error | null;
  asking: boolean;
  again: () => void;
  choice: Choice;
  open: boolean;
  onOpen: (open: boolean) => void;
}) {
  if (choice === 'full')
    return (
      <div className="rp-line still" data-testid="plan-line">
        <span className="rp-t">
          {headOf(p)}
          {everyOf(p)} from the start
        </span>
        <span className="rp-d">{!!plan?.whole_pipeline_s && <b>{about(plan.whole_pipeline_s)}</b>}</span>
      </div>
    );
  if (!plan) {
    const { status } = (error ?? {}) as { status?: number };
    // it does not change by asking again: nothing to restart, or a newer restart has it
    const settled = status === 400 || status === 409;
    const why = error && reasonOf(error);
    const most = atMost(p);
    return (
      <div className="rp-line still" data-testid="plan-unknown">
        <span className="rp-t">
          {!why
            ? 'Looking for what a restart runs…'
            : settled
              ? why
              : `What a restart runs is not known now: ${why[0]!.toLowerCase()}${why.slice(1)}${most ? ` It takes at most ${most}.` : ''}`}
        </span>
        {error && !settled && !asking && (
          <button className="lnk" onClick={again}>
            Ask again
          </button>
        )}
      </div>
    );
  }
  const full = insteadOf(plan);
  return (
    <button
      className="rp-line"
      aria-expanded={open}
      aria-haspopup="dialog"
      onClick={() => onOpen(!open)}
      data-testid="plan-line"
    >
      <span className="rp-t">{said(plan, headOf(p))}</span>
      <span className="rp-d">
        {plan.estimate_s !== undefined && (
          <>
            <b>{about(plan.estimate_s)}</b>
            {full && ` instead of ${full}`}
          </>
        )}
      </span>
      <Icon name="chev-d" size={14} />
    </button>
  );
}

/** The workflows a choice tells of, a line each. */
const MOST = 4;

/** What the arrow of the button opens: what it does, to pick, and a button that does it. */
export function RestartChoice({
  p,
  choice,
  onChoice,
  onStart,
  onPlan,
  onClose,
}: {
  p: PipelineSummary;
  choice: Choice;
  /** picks: nothing starts */
  onChoice: (c: Choice) => void;
  onStart: () => void;
  /** opens the plan; none where the page has no room for it */
  onPlan?: () => void;
  onClose: () => void;
}) {
  const { plan, error } = usePlan(p);
  const item = (c: Choice, seconds: number | undefined, lines: ReactNode) => (
    <button
      role="menuitemradio"
      aria-checked={choice === c}
      className="pop-i rs-i"
      onClick={() => onChoice(c)}
      data-choice={c}
    >
      <span className="rs-m" />
      <span className="rs-w">
        <span className="rs-h">
          <b>{CHOICES[c]}</b>
          {!!seconds && <span className="d">{about(seconds)}</span>}
        </span>
        {lines}
      </span>
    </button>
  );
  const line = (what: ReactNode, sign?: ReactNode) => (
    <span className="rs-s">
      {sign}
      <span>{what}</span>
    </span>
  );
  return (
    <Pop className="end rs-pop" role="menu" name="How to restart" onClose={onClose}>
      {item(
        'failed',
        plan?.estimate_s,
        plan ? (
          <>
            {plan.workflows.slice(0, MOST).map((w, i) => (
              <Fragment key={i}>
                {line(
                  <>
                    {nameOf(w)} {goesOn(w)}
                    {w.whole_reason && <>: {whole(w)}</>}
                  </>,
                  <Glyph kind="fail" size={11} />,
                )}
              </Fragment>
            ))}
            {plan.workflows.length > MOST && <span className="rs-s more">and {plan.workflows.length - MOST} more</span>}
            {leftAs(plan).map(({ why, of }) => (
              <Fragment key={why}>
                {line(
                  why === 'passed'
                    ? `${notAgain(of.length, 'workflow')}: passed`
                    : `${count(of.length, 'workflow')} ${left(why, of)}`,
                  <Glyph kind={SIGN[why]} size={11} />,
                )}
              </Fragment>
            ))}
          </>
        ) : (
          line(error ? 'What it runs is not known now' : 'Looking for what it runs…')
        ),
      )}
      {item('full', plan?.whole_pipeline_s, line(`${everyOf(p)}, from the start`))}
      <div className="rs-do" role="none">
        {plan && onPlan && (
          <button role="menuitem" className="btn quiet" onClick={onPlan} data-testid="what-runs">
            {plan.workflows.some((w) => adds(w).length) ? 'What to add' : 'What runs'}
          </button>
        )}
        <button role="menuitem" className="btn pri" onClick={onStart} data-testid="start-choice">
          <Icon name="restart" />
          {CHOICES[choice]}
        </button>
      </div>
    </Pop>
  );
}

/** Of a workflow that a restart leaves as it is and that did not pass: of one, of more. */
const LEFT = {
  runs: ['still runs', 'still run'],
  waits: ['waits for its rerun', 'wait for their rerun'],
};
/** "still runs, in #4631" */
function left(why: 'runs' | 'waits', of: readonly Reused[]): string {
  const at = [...new Set(of.flatMap((r) => r.pipeline_number ?? []))];
  return (
    LEFT[why][of.length === 1 ? 0 : 1] +
    (why === 'runs' && at.length ? `, in ${at.map((n) => '#' + n).join(' and ')}` : '')
  );
}
const SIGN = { passed: 'credit', runs: 'run', waits: 'pend' } as const;

const adds = (w: PlanWorkflow) => (w.mind ?? []).filter((m) => m.code === 'add_inputs' && m.add);

/** The whole plan: what it comes to, then workflow by workflow. */
function Plan({ plan, onWhole }: { plan: RestartPlan; onWhole?: () => void }) {
  const reused = plan.reused ?? [];
  const runs = plan.workflows.length;
  const partly = plan.workflows.some((w) => !w.whole_reason);
  const long = runs > 1 && isLong(plan);
  // the variants of a matrix lack the same lines
  const told = new Map<string, PlanWorkflow>();
  return (
    <div className="rp">
      <p className="rp-sum" data-testid="plan-sum">
        <span>
          <b>
            {count(runs, 'workflow')} {runs === 1 ? 'runs' : 'run'}
          </b>
          {reused.length > 0 && `, ${reused.length} ${isAre(reused.length)} not run again`}
        </span>
        {plan.estimate_s !== undefined && <span className="d">{about(plan.estimate_s)}</span>}
      </p>
      {plan.warnings?.map((w) => (
        <p key={w} className="rp-rest">
          {capital(w)}
        </p>
      ))}
      {plan.workflows.map((w, i) => {
        const lack = adds(w);
        const key = JSON.stringify([w.file, lack]);
        const as = lack.length ? told.get(key) : undefined;
        if (!as) told.set(key, w);
        return (
          <PlanOf key={i} w={w} n={plan.from_number ?? 0} as={as && nameOf(as)} folds={long} shut={long && i > 0} />
        );
      })}
      {leftAs(plan).map(({ why, of }) => (
        <p key={why} className="rp-rest">
          <Glyph kind={SIGN[why]} size={12} />
          <span>
            {names(of.map(nameOf), 3)}{' '}
            {why === 'passed' ? `passed, and ${isAre(of.length)} not run again` : left(why, of)}
          </span>
        </p>
      ))}
      {onWhole && partly && (
        <p className="rp-or">
          <button className="lnk" onClick={onWhole} data-testid="run-whole">
            Restart the failed {runs > 1 ? 'workflows' : 'workflow'} from the start
          </button>
          {plan.whole_s !== undefined && <span className="d">{about(plan.whole_s)}</span>}
        </p>
      )}
    </div>
  );
}

/** as: the workflow before it that lacks the same lines; shut: only its head, until it is pressed. */
function PlanOf({ w, n, as, folds, shut }: { w: PlanWorkflow; n: number; as?: string; folds: boolean; shut: boolean }) {
  const [open, setOpen] = useState(!shut);
  const credited = credits(w);
  const lack = adds(w);
  const notes = (w.mind ?? []).filter((m) => !lack.includes(m));
  const takes = w.estimate_s !== undefined && <span className="d">{about(w.estimate_s)}</span>;
  const name = (
    <span className="nm">
      {nameOf(w)} {!open && <span className="on">{goesOn(w)}</span>}
    </span>
  );
  return (
    <section className="rp-w">
      <h3>
        {folds ? (
          <button aria-expanded={open} onClick={() => setOpen(!open)} data-testid="plan-of">
            {name}
            {takes}
            <Icon name={open ? 'chev-d' : 'chev-r'} size={14} />
          </button>
        ) : (
          <>
            {name}
            {takes}
          </>
        )}
      </h3>
      {open && (
        <>
          {!w.whole_reason ? (
            <>
              {rowsOf(w).map((r) =>
                r.length > 1 ? (
                  <Fold
                    key={r[0]!.ref}
                    kind="pend"
                    title={names(
                      r.map((s) => s.name),
                      1,
                    )}
                    note={r.every((s) => whyOf(s) === whyOf(r[0]!)) ? whyOf(r[0]!) : 'after those before'}
                    steps={r}
                  />
                ) : (
                  <div key={r[0]!.ref} className="rp-r">
                    <Glyph kind={r[0]!.reason === 'failed' ? 'fail' : 'pend'} size={12} />
                    <span className="nm">{r[0]!.name}</span>
                    <span className="why">{whyOf(r[0]!)}</span>
                    <Took s={r[0]!} />
                  </div>
                ),
              )}
              {credited.length > 0 && (
                <Fold
                  kind="credit"
                  title={<b>{notAgain(credited.length, 'step')}</b>}
                  note={ranIn(credited, n)}
                  steps={credited}
                />
              )}
            </>
          ) : (
            <p className="rp-now">
              This time it runs from the start{w.estimate_s !== undefined && `, ${about(w.estimate_s)}`}: {whole(w)}.
            </p>
          )}
          {as ? (
            <p className="rp-s">It lacks the same lines as {as}.</p>
          ) : (
            lack.length > 0 && <Adds notes={lack} file={w.file} />
          )}
          {notes.map((m, i) => (
            <Fragment key={i}>
              <p className="rp-note" data-testid="plan-note">
                <Glyph kind="cause" size={12} />
                <span>
                  {m.text}
                  {m.code === 'optional_gone' && '. It names them as optional.'}
                </span>
              </p>
              {m.add && (
                <Lines
                  step={m.step ?? ''}
                  // its inputs are told above: a key stands in a step once
                  lines={inConfig(lack.some((l) => l.step === m.step) ? withoutInputs(m.add) : m.add, w.file)}
                />
              )}
            </Fragment>
          ))}
        </>
      )}
    </section>
  );
}

const Took = ({ s }: { s: PlanStep }) => (
  <span className="d">{s.estimate_s !== undefined && nearly(s.estimate_s)}</span>
);

/** Where the steps passed, when that is not the pipeline of the page alone. */
function ranIn(steps: readonly PlanStep[], n: number): string {
  const of = [...new Set(steps.map((s) => s.pipeline_number ?? n))].sort((a, b) => a - b);
  return of.length === 1 && of[0] === n ? '' : 'passed in ' + of.map((x) => '#' + x).join(' and ');
}

function Fold({
  kind,
  title,
  note,
  steps,
}: {
  kind: 'credit' | 'pend';
  title: ReactNode;
  note: string;
  steps: readonly PlanStep[];
}) {
  const [open, setOpen] = useState(false);
  const several = new Set(steps.map((s) => s.pipeline_number)).size > 1;
  return (
    <>
      <button className="rp-r fold" aria-expanded={open} onClick={() => setOpen(!open)} data-testid={'fold-' + kind}>
        <Glyph kind={kind} size={12} />
        <span className="nm">{title}</span>
        <span className="why">{note}</span>
        <Icon name={open ? 'chev-d' : 'chev-r'} size={14} />
      </button>
      {open && (
        <div className="rp-in">
          {steps.map((s) => (
            <div key={s.ref} className="rp-r">
              <span className="nm">{s.name}</span>
              <span className="why">
                {s.reason === 'ignored'
                  ? 'failed, which the config ignores'
                  : several && s.pipeline_number
                    ? '#' + s.pipeline_number
                    : ''}
              </span>
              <Took s={s} />
            </div>
          ))}
        </div>
      )}
    </>
  );
}

/** Lines the server tells to add, in the language of the config; those the page cannot tell in it as they are. */
const inConfig = (add: string, file?: string) => (file?.endsWith('.jsonnet') && asJsonnet(add)) || add;

/** Lines for the config of a step. */
function Lines({ step, lines }: { step: string; lines: string }) {
  const { copy, state } = useCopy();
  return (
    <div className="rp-code">
      <span className="nm">{step}</span>
      <pre>{lines}</pre>
      <button
        className="btn sm icon quiet"
        aria-label={'Copy the lines of ' + step}
        onClick={() => void copy(step, lines)}
      >
        <Icon name={state(step) === 'copied' ? 'check' : 'copy'} size={15} />
      </button>
    </div>
  );
}

/**
 * The lines the steps lack, in the language of the config: of each the one the server tells. They
 * count from the next push on.
 */
function Adds({ notes, file }: { notes: readonly PlanNote[]; file?: string }) {
  const { copy, state } = useCopy();
  const jsonnet = !!file?.endsWith('.jsonnet');
  const all = notes.map((m) => ({ m, step: m.step ?? '', lines: inConfig(m.add!, file) }));
  // lines the page cannot tell in jsonnet stay as the server has them
  const yaml = !jsonnet || all.some((a) => a.lines === a.m.add);
  return (
    <div className="rp-add">
      <div className="rp-head">
        <p>
          <b>
            {notes.length === 1 ? '1 step waits for a line' : `${notes.length} steps wait for a line`} in{' '}
            {file ? <code>{file}</code> : 'the config'}
            {yaml && ', in YAML'}.
          </b>{' '}
          With {notes.length === 1 ? 'it' : 'them'}, restarts go on from the step that failed, from the next push on.
        </p>
        {all.length > 1 && (
          <button
            className="btn sm"
            onClick={() =>
              void copy('all', all.map((a) => `${yaml ? '#' : '//'} step ${a.step}\n${a.lines}`).join('\n\n'))
            }
            data-testid="copy-adds"
          >
            <Icon name={state('all') === 'copied' ? 'check' : 'copy'} size={15} />
            {state('all') === 'copied' ? 'Copied' : 'Copy all'}
          </button>
        )}
      </div>
      {all.map(({ m, step, lines }) => (
        <Fragment key={step}>
          <Lines step={step} lines={lines} />
          {!m.add!.includes('[]') && <p className="rp-s">Keep of these the files that {step} reads.</p>}
          {!!m.without_outputs?.length && (
            <p className="rp-s">
              This is right if {step} reads no files of {names(m.without_outputs)}. If it does,{' '}
              {names(m.without_outputs)} {m.without_outputs.length > 1 ? 'have' : 'has'} to name them as{' '}
              <code>outputs</code> first.
            </p>
          )}
        </Fragment>
      ))}
    </div>
  );
}
