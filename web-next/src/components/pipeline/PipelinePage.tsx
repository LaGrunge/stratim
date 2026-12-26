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

// The pipeline page, three levels of disclosure: the header and step bar,
// then the overview (first cause, attention, workflows, run details, the runs
// of its pull request or branch) or, with ?step=, the navigator and the step
// panel, whose tabs are the third level; ?view=files lists all files the steps
// left instead of the overview, ?view=config the config it ran with. ?workflow=PID (the forge's commit
// status links) opens that workflow's leading failed step.
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useState } from 'react';
import { useQueries, useQueryClient } from '@tanstack/react-query';
import { getRouteApi, useNavigate, useRouter } from '@tanstack/react-router';
import { q } from '../../lib/api/client';
import { logQ } from '../../lib/api/logs';
import type { Cause, ExplainResult, PipelineSummary, Step } from '../../lib/api/types';
import { removedLog } from '../../lib/model/removedLog';
import { creditedOf } from '../../lib/model/credited';
import {
  attention,
  countSteps,
  deepLink,
  findStep,
  inRunOrderPipeline,
  stepKind,
  stepToOpen,
} from '../../lib/model/pipeline';
import { fileParam, type OutputRef } from '../../lib/model/outputs';
import { posInt, type PipelineSearch } from '../../lib/model/pipelineSearch';
import { useNow, useOutputs, usePipeline } from '../../lib/pipelineHooks';
import { markOnce, markPainted, mark } from '../../lib/perf';
import { useLive } from '../../lib/live/useLive';
import { useDecide } from './Approval';
import { Header } from './Header';
import { Navigator } from './Navigator';
import { StepPanel } from './StepPanel';
import { StepBar } from './StepBar';
import { TestsEntry } from './TestsEntry';
import { FilesEntry } from './CrashFiles';
import { Config } from './configLazy';
import { AllFiles } from './filesLazy';
import { Overview } from './Overview';
import { Sheet, SheetHead } from '../Sheet';
import { useLayout, useStyled } from '../../lib/layout';
import { Unstyled } from '../Unread';
import narrow from './PipelinePhone.css?url';

declare module '@tanstack/react-router' {
  interface HistoryState {
    /** of a step: where in the history the pipeline's page was that it was opened from */
    over?: number;
    /** of a step opened from one that has no such page before it: where the first of them is */
    first?: number;
  }
}

const route = getRouteApi('/r/$owner/$repo/p/$number');

/**
 * The causes the summary does not carry: explain is asked for the step the
 * page leads with (its card shows the excerpt) and the open one only.
 */
function useCauses(lead: Step | undefined, open: Step | undefined): Map<number, Cause> {
  const want: number[] = [];
  if (lead && !lead.cause?.excerpt) want.push(lead.id);
  if (open && open.there !== false && stepKind(open) === 'fail' && !open.cause && open.id !== lead?.id)
    want.push(open.id);
  // combine is re-run only when a result changes: the map keeps its identity
  // across renders, and so do the attention groups made from it
  return useQueries({
    queries: want.map((id) => q.explain(id)),
    combine: causesOf,
  });
}

const NO_CAUSES = new Map<number, Cause>();

/** A stable function: TanStack Query re-runs combine when its identity changes. */
function causesOf(results: { data?: ExplainResult }[]): Map<number, Cause> {
  const map = new Map<number, Cause>();
  for (const r of results) {
    const c = r.data?.causes[0];
    if (r.data && c) map.set(r.data.step_id, { ...c, gone: removedLog(r.data)?.full });
  }
  return map;
}

export function PipelinePage() {
  // the router makes them anew as it goes on; the page is drawn again only for what is new in them
  const { id } = route.useLoaderData({ structuralSharing: true });
  const { owner, repo } = route.useParams({ structuralSharing: true });
  const search = route.useSearch({ structuralSharing: true });
  const live = useLive();
  const raw = usePipeline(id);
  const styled = useStyled(narrow);
  // steps in run order; the same summary object when the server's order is it
  const p = useMemo(() => raw && inRunOrderPipeline(raw), [raw]);

  useLayoutEffect(() => {
    mark('pipeline:commit');
    markPainted('pipeline:content');
  }, [id]);
  useEffect(() => {
    // the tab's one stream brings this pipeline's events at debug, from the first summary's cursor
    const ev = p?.event_id;
    if (ev !== undefined) live.focus(id, ev);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [live, id, p !== undefined]);

  if (!p) return null;
  if (!styled) return <Unstyled title={p.title ?? '#' + p.number} />;
  return <PipelineView p={p} owner={owner} repo={repo} search={search} />;
}

const PipelineView = memo(function PipelineView({
  p,
  owner,
  repo,
  search,
}: {
  p: PipelineSummary;
  owner: string;
  repo: string;
  search: PipelineSearch;
}) {
  const running = !p.finished_at && (p.status === 'running' || p.status === 'pending');
  const now = useNow(running);
  const navigate = useNavigate({ from: '/r/$owner/$repo/p/$number' });
  // ?workflow= of a forge's status link: its leading failed step, by the
  // summary's causes (the same rule the page leads with)
  const link = useMemo(
    () =>
      search.workflow !== undefined && search.step === undefined ? deepLink(p, search.workflow, NO_CAUSES) : undefined,
    [p, search.workflow, search.step],
  );
  const stepId = search.step ?? link?.step?.id;
  const lineParam = search.L ?? (link?.step && link.line ? String(link.line) : undefined);
  const linkedStep = link?.step?.id;
  useEffect(() => {
    // the URL then names the step: shareable, and Back does not come here again
    if (linkedStep !== undefined) void navigate({ search: { step: linkedStep, L: lineParam }, replace: true });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [linkedStep]);

  const open = findStep(p, stepId);
  const lead = useMemo(() => attention(p, NO_CAUSES)[0]?.steps[0], [p]);
  const causes = useCauses(lead, open);
  const counts = useMemo(() => countSteps(p), [p]);
  const groups = useMemo(() => attention(p, causes), [p, causes]);
  const [wide, setWide] = useState(false);
  const layout = useLayout();
  const phone = layout === 'phone';
  /** a narrow window: the tree is open, in a sheet */
  const [tree, setTree] = useState(false);
  /** the tree was opened for the steps that ended in a run before */
  const [unfold, setUnfold] = useState(false);
  useEffect(() => {
    if (layout === 'wide') setTree(false);
  }, [layout]);
  const [warnings, setWarnings] = useState(false);
  const toggleWarnings = useCallback(() => setWarnings((w) => !w), []);

  useEffect(() => {
    for (const g of groups) if (g.cause) for (const s of g.steps) markOnce('cause:shown:' + s.id);
  }, [groups]);

  const { history } = useRouter();
  const inStep = !!open;
  const toStep = useCallback(
    (search: PipelineSearch) =>
      // it keeps where in the history the page without a step is
      void navigate({
        search,
        state: ({ over, first, __TSR_index: at }) =>
          !inStep ? { over: at } : over === undefined ? { first: first ?? at } : { over },
      }),
    [navigate, inStep],
  );
  const openStep = useCallback(
    (s: Step, at?: number) => {
      mark('open:click');
      setTree(false);
      toStep({ step: s.id, L: at === undefined ? undefined : String(at) });
    },
    [toStep],
  );
  // later the tree goes to the step that is open again
  const unfolded = useCallback(() => setUnfold(false), []);
  const openBefore = useCallback(() => {
    const w = p.workflows.find((w) => creditedOf(w).length > 0 && w.steps.length > 0);
    const s = w && stepToOpen(w);
    if (!s) return;
    openStep(s);
    setUnfold(true);
    setTree(layout !== 'wide');
  }, [p, openStep, layout]);
  const openTests = useCallback((stepId: number) => toStep({ step: stepId, tab: 'tests' }), [toStep]);
  const close = useCallback(() => {
    const { over, first, __TSR_index: at } = history.location.state;
    const toPage = () => void navigate({ search: {}, replace: phone });
    // a phone has Back on the page too: there it leads on, not into the step again
    if (phone && over !== undefined && at !== undefined) history.go(over - at);
    else if (phone && first !== undefined && at !== undefined && first < at) {
      // the page takes the place of the first of the steps
      const off = history.subscribe(() => {
        off();
        toPage();
      });
      history.go(first - at);
    } else toPage();
  }, [navigate, history, phone]);
  const files = useOutputs(p);
  const openFiles = useCallback((stepId: number) => toStep({ step: stepId, tab: 'files' }), [toStep]);
  const openFile = (o: OutputRef, path: string) => toStep({ step: o.step_id, tab: 'files', file: fileParam(o, path) });
  const openAll = useCallback(() => void navigate({ search: { view: 'files' } }), [navigate]);
  const all = search.view === 'files' && !open;
  const config = search.view === 'config' && !open;
  const openConfig = useCallback(
    () => void (config || navigate({ search: { view: 'config' }, state: ({ __TSR_index: at }) => ({ over: at }) })),
    [navigate, config],
  );
  // back to what it was opened from: the overview, or a step
  const closeConfig = useCallback(() => {
    const { over, __TSR_index: at } = history.location.state;
    if (over !== undefined && at !== undefined) history.go(over - at);
    else void navigate({ search: {}, replace: true });
  }, [navigate, history]);
  // and the focus to the error or the button that opened it
  useEffect(() => {
    if (!config) return;
    const link = document.location.pathname + document.location.search;
    return () => {
      if (document.activeElement && document.activeElement !== document.body) return;
      const error = [...document.querySelectorAll<HTMLElement>('.perr a')].find((a) => a.getAttribute('href') === link);
      (error ?? document.querySelector<HTMLElement>('.phead [data-testid="more"]'))?.focus();
    };
  }, [config]);
  const deciding = useDecide(p);
  const qc = useQueryClient();
  // the last lines of a log tell what became of the outputs
  const openEnd = (s: Step) =>
    void qc.fetchQuery(logQ.meta(s.id)).then(
      (m) => openStep(s, m.line_count || undefined),
      () => openStep(s),
    );

  const navigator = open && (
    <Navigator
      p={p}
      groups={groups}
      outputs={files.outputs}
      selected={open.id}
      onOpen={openStep}
      onClose={close}
      now={now}
      unfold={unfold}
      onUnfolded={unfolded}
    />
  );
  const { outputs } = files;
  const entries = useMemo(
    () => (
      <>
        <TestsEntry p={p} onOpen={openTests} />
        <FilesEntry outputs={outputs} number={p.number} on={all} now={now} onToggle={all ? close : openAll} />
      </>
    ),
    [p, openTests, outputs, all, now, close, openAll],
  );
  // on a phone the first cause comes before them
  const under = phone && !all && groups.some((g) => g.first);
  return (
    <div className="ppl">
      <Header
        p={p}
        owner={owner}
        repo={repo}
        now={now}
        counts={counts}
        compact={!!open || config}
        deciding={deciding}
        warningsOpen={warnings}
        onWarnings={open || config ? undefined : toggleWarnings}
        onConfig={openConfig}
      />
      {/* one that did not run has no steps: its errors come right under the header */}
      {p.workflows.length > 0 && !(phone && open) && !config && (
        <StepBar p={p} counts={counts} compact={!!open} onBefore={openBefore}>
          {!under && entries}
        </StepBar>
      )}
      {open ? (
        <div className={'open whole' + (wide ? ' wide' : '')}>
          {layout === 'wide'
            ? !wide && navigator
            : tree && (
                <Sheet className="steps" aria-label="Steps" onClose={() => setTree(false)}>
                  <SheetHead title="Steps" onClose={() => setTree(false)} />
                  {navigator}
                </Sheet>
              )}
          <StepPanel
            key={open.id}
            p={p}
            step={open}
            cause={open.cause ?? causes.get(open.id)}
            causes={causes}
            groups={groups}
            sameIn={groups.find((g) => g.steps.some((s) => s.id === open.id))?.steps ?? []}
            lines={lineParam}
            file={search.file}
            initialTab={search.tab === 'tests' ? 'Tests' : search.tab === 'files' ? 'Files' : undefined}
            files={files}
            onClose={close}
            wide={wide}
            onWide={() => setWide((w) => !w)}
            onTree={layout === 'wide' ? undefined : () => setTree(true)}
            now={now}
          />
        </div>
      ) : config ? (
        <Config key={p.id} p={p} file={search.file} line={posInt(search.L)} onClose={closeConfig} />
      ) : all ? (
        files.outputs ? (
          <AllFiles p={p} outputs={files.outputs} now={now} onStep={openEnd} onFile={openFile} onClose={close} />
        ) : (
          files.error && (
            <p className="of-page" role="alert">
              The files could not be read. Load the page again.
            </p>
          )
        )
      ) : (
        <Overview
          p={p}
          groups={groups}
          causes={causes}
          onOpen={openStep}
          outputs={files.outputs}
          onFiles={openFiles}
          onAllFiles={openAll}
          now={now}
          highlight={link && !link.step ? link.workflow.id : undefined}
          showWarnings={warnings}
          deciding={deciding}
          entries={under && entries}
        />
      )}
    </div>
  );
});
