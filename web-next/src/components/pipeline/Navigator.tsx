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

// The navigator of an open step: "Needs attention" pinned on top, a filter,
// and the tree pipeline → workflow → step in run order, virtualized.
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useVirtualizer } from '@tanstack/react-virtual';
import type { PipelineSummary, Step } from '../../lib/api/types';
import {
  agentNote,
  countSteps,
  findStep,
  foldOf,
  stepKind,
  stepSeconds,
  treeRows,
  workflowCounts,
  workflowKind,
  type AttentionGroup,
  type TreeFilter,
  type TreeRow,
  moveCursor,
} from '../../lib/model/pipeline';
import { noAgent } from '../../lib/model/noAgent';
import { filesText, isKept, totals, type PipelineOutputs } from '../../lib/model/outputs';
import { clock, spanSeconds } from '../../lib/model/words';
import { useLayout } from '../../lib/layout';
import { beforeText, creditedOf } from '../../lib/model/credited';
import { afterOf, BESIDE } from '../../lib/model/after';
import { Glyph, Icon } from '../glyphs';
import './Navigator.css';

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`;

const ROW_H = { wf: 38, step: 30, credit: 30 };
/** For a finger; PipelinePhone.css has them too. */
const ROW_H_NARROW = { wf: 46, step: 44, credit: 44 };

/** Typing in a field must not move the tree. */
export function typing(e: KeyboardEvent): boolean {
  const t = e.target as HTMLElement | null;
  return !!t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.isContentEditable);
}

export function Navigator({
  p,
  groups,
  outputs,
  selected,
  onOpen,
  onClose,
  now,
  unfold,
  onUnfolded,
}: {
  p: PipelineSummary;
  groups: AttentionGroup[];
  outputs?: PipelineOutputs;
  selected: number;
  onOpen: (s: Step) => void;
  onClose: () => void;
  now: number;
  /** the steps that ended in a run before are shown at first; told once they are */
  unfold: boolean;
  onUnfolded: () => void;
}) {
  const [collapsed, setCollapsed] = useState<ReadonlySet<number>>(() => {
    // their fold is open too when one of them is
    const s = findStep(p, selected);
    return new Set(unfold ? p.workflows.map((w) => foldOf(w.id)) : s?.ran_in ? [foldOf(s.workflow_id)] : []);
  });
  const [filter, setFilter] = useState<TreeFilter>('all');
  const [name, setName] = useState('');
  // in a low window it would leave no room for the tree
  const [naOpen, setNaOpen] = useState(() => window.innerHeight >= 500);
  const rows = useMemo(() => treeRows(p, collapsed, filter, name), [p, collapsed, filter, name]);
  const counts = useMemo(() => countSteps(p), [p]);
  const scrollRef = useRef<HTMLDivElement>(null);
  const filterRef = useRef<HTMLInputElement>(null);
  // the keyboard's row, by key: it stays on its row as rows above it change
  const [cursorKey, setCursorKey] = useState<string | undefined>('s' + selected);
  const cursor = rows.findIndex((r) => r.key === cursorKey);

  const narrow = useLayout() !== 'wide';
  const rowH = narrow ? ROW_H_NARROW : ROW_H;
  const v = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: (i) => rowH[rows[i]!.t],
    getItemKey: (i) => rows[i]!.key,
    overscan: 10,
    paddingStart: 6,
    paddingEnd: 6,
  });

  // the selected step is brought into view when it changes; in a sheet, which
  // is opened to choose another, with those around it
  useEffect(() => {
    const i = rows.findIndex((r) => (unfold ? r.t === 'credit' : r.key === 's' + selected));
    setCursorKey('s' + selected);
    if (i >= 0) v.scrollToIndex(i, { align: unfold ? 'start' : narrow ? 'center' : 'auto' });
    if (unfold) onUnfolded();
    // rows change with every event; follow the selection only
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selected]);

  const toggle = useCallback((id: number) => {
    setCollapsed((c) => {
      const n = new Set(c);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });
  }, []);

  const activate = useCallback(
    (r: TreeRow | undefined) => {
      if (!r) return;
      if (r.t === 'step') onOpen(r.step);
      else toggle(r.t === 'wf' ? r.wf.id : foldOf(r.wf.id));
    },
    [onOpen, toggle],
  );

  useEffect(() => {
    // a sheet keeps its keys to itself, and closes by Esc
    const sheet = scrollRef.current?.closest('dialog');
    const onKey = (e: KeyboardEvent) => {
      if (e.ctrlKey || e.metaKey || e.altKey) return;
      if (e.key === 'Escape') {
        if (sheet) return;
        if (typing(e)) (e.target as HTMLElement).blur();
        else onClose();
        return;
      }
      if (typing(e)) return;
      const arrow = e.target === scrollRef.current && (e.key === 'ArrowDown' || e.key === 'ArrowUp');
      if (e.key === 'j' || e.key === 'k' || arrow) {
        e.preventDefault();
        const next = moveCursor(rows, cursorKey, e.key === 'j' || e.key === 'ArrowDown' ? 1 : -1);
        setCursorKey(next);
        const i = rows.findIndex((r) => r.key === next);
        if (i >= 0) v.scrollToIndex(i, { align: 'auto' });
      } else if (e.key === 'Enter') {
        // Enter on a focused button is the button's own
        if ((e.target as HTMLElement).tagName === 'BUTTON') return;
        e.preventDefault();
        activate(rows.find((r) => r.key === cursorKey));
      } else if (e.key === 'f') {
        e.preventDefault();
        filterRef.current?.focus();
      }
    };
    const from: Pick<Window, 'addEventListener' | 'removeEventListener'> = sheet ?? window;
    from.addEventListener('keydown', onKey as EventListener);
    return () => from.removeEventListener('keydown', onKey as EventListener);
  }, [rows, v, activate, onClose, cursorKey]);

  const items = v.getVirtualItems();
  const lastIndex = items.length ? items[items.length - 1]!.index : 0;
  const below = new Set<number>();
  for (let i = lastIndex + 1; i < rows.length; i++) {
    const r = rows[i]!;
    if (r.t === 'wf') below.add(r.wf.id);
  }
  const anyOpen = p.workflows.some((w) => !collapsed.has(w.id));

  // nothing needs attention: no block at all, not one that says 0
  const attentionSteps = groups.reduce((n, g) => n + g.steps.length, 0);

  return (
    <section className="tree" aria-label="Steps">
      {attentionSteps > 0 && (
        <div className="na" data-testid="needs-attention">
          <button className="nah" onClick={() => setNaOpen((o) => !o)} aria-expanded={naOpen}>
            <Icon name={naOpen ? 'chev-d' : 'chev-r'} size={14} />
            <span className="h">Needs attention</span>
            <span className="c">
              {plural(attentionSteps, 'step')} · {plural(groups.length, 'group')}
            </span>
            <span className="pin">pinned</span>
          </button>
          {naOpen &&
            groups.map((g) => <AttentionGroupRows key={g.key} g={g} selected={selected} onOpen={onOpen} now={now} />)}
        </div>
      )}
      <div className="tf">
        <label className="grep">
          <Icon name="search" size={14} />
          <input
            ref={filterRef}
            placeholder="Filter steps by name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            aria-label="Filter steps by name"
          />
          <kbd>f</kbd>
        </label>
        <div className="seg" role="group" aria-label="Show">
          {(
            [
              ['all', 'All', counts.total],
              ['failed', 'Failed', counts.fail + counts.killed],
              ['running', 'Running', counts.run],
            ] as const
          ).map(([k, label, n]) => (
            <button key={k} className={filter === k ? 'on' : undefined} onClick={() => setFilter(k)}>
              {label}
              <span className="i3">{n}</span>
            </button>
          ))}
        </div>
      </div>
      <div
        className="tsc"
        ref={scrollRef}
        role="tree"
        // in a sheet its keys are ready at once
        data-first={narrow || undefined}
        aria-label="Workflows and their steps"
        tabIndex={0}
        aria-activedescendant={items.some((it) => it.index === cursor) ? 'tree-' + cursorKey : undefined}
        data-testid="tree-scroll"
      >
        <div role="none" style={{ height: v.getTotalSize(), position: 'relative' }}>
          {items.map((it) => {
            const r = rows[it.index]!;
            const cur = it.index === cursor;
            if (r.t === 'wf')
              return (
                <WorkflowNode
                  key={it.key}
                  r={r}
                  cur={cur}
                  y={it.start}
                  onToggle={toggle}
                  now={r.wf.status === 'running' ? now : 0}
                  none={noAgent(r.wf, now)}
                />
              );
            if (r.t === 'credit')
              return (
                <div
                  key={it.key}
                  className={'ts' + (cur ? ' cur' : '')}
                  style={{ transform: `translateY(${it.start}px)` }}
                  onClick={() => toggle(foldOf(r.wf.id))}
                  role="treeitem"
                  aria-level={2}
                  aria-expanded={r.open}
                  id={'tree-' + r.key}
                  data-testid="credit-fold"
                >
                  <Glyph kind="credit" size={12} />
                  <span className="nm">{beforeText(creditedOf(r.wf))}</span>
                  <Icon name={r.open ? 'chev-d' : 'chev-r'} size={14} />
                </div>
              );
            return (
              <StepNode
                key={it.key}
                step={r.step}
                cur={cur}
                sel={r.step.id === selected}
                y={it.start}
                onOpen={onOpen}
                now={r.step.status === 'running' ? now : 0}
                files={totals(outputs?.steps.get(r.step.id)?.now.filter((o) => isKept(o, now)) ?? []).files}
              />
            );
          })}
        </div>
      </div>
      <div className="tfoot">
        <span style={{ flex: 1 }}>
          {below.size
            ? `${plural(below.size, 'more workflow')} below`
            : `${p.reused?.length ? `${p.workflows.length} of ` : ''}${plural(p.workflows.length + (p.reused?.length ?? 0), 'workflow')}`}
        </span>
        <button
          onClick={() => setCollapsed(anyOpen ? new Set(p.workflows.map((w) => w.id)) : new Set())}
          data-testid="collapse-all"
        >
          {anyOpen ? 'Collapse all' : 'Expand all'}
        </button>
      </div>
    </section>
  );
}

function AttentionGroupRows({
  g,
  selected,
  onOpen,
  now,
}: {
  g: AttentionGroup;
  selected: number;
  onOpen: (s: Step) => void;
  now: number;
}) {
  const single = g.steps.length === 1 && !g.first;
  const s0 = g.steps[0]!;
  const kind = g.kind === 'cause' ? 'cause' : g.kind;
  return (
    <>
      <button
        className={'nr' + (g.first ? ' cz' : '') + (single && s0.id === selected ? ' sel' : '')}
        onClick={() => onOpen(s0)}
      >
        <Glyph kind={kind} size={12} />
        <span className="t">
          <b>{g.title}</b> <span className="i3">· {g.first ? 'first cause' : single ? s0.workflow : g.note}</span>
        </span>
        <span className="cnt">{g.steps.length}</span>
      </button>
      {!single &&
        g.steps.map((s) => (
          <button key={s.id} className={'nr sub' + (s.id === selected ? ' sel' : '')} onClick={() => onOpen(s)}>
            <Glyph kind={stepKind(s)} size={10} />
            <span className="t">
              {s.workflow} › {s.name}
            </span>
            <span className="d">{clock(stepSeconds(s, now))}</span>
          </button>
        ))}
    </>
  );
}

const WorkflowNode = memo(function WorkflowNode({
  r,
  cur,
  y,
  onToggle,
  now,
  none,
}: {
  r: Extract<TreeRow, { t: 'wf' }>;
  cur: boolean;
  y: number;
  onToggle: (id: number) => void;
  now: number;
  none: boolean;
}) {
  const { done, total } = workflowCounts(r.wf);
  const running = r.wf.status === 'running';
  return (
    <div
      className={'tn wfn' + (cur ? ' cur' : '')}
      style={{ transform: `translateY(${y}px)` }}
      onClick={() => onToggle(r.wf.id)}
      role="treeitem"
      id={'tree-' + r.key}
      aria-level={1}
      aria-expanded={r.open}
    >
      <span className="chev">
        <Icon name={r.open ? 'chev-d' : 'chev-r'} size={14} />
      </span>
      <Glyph kind={workflowKind(r.wf)} size={14} />
      <span className="nm" title={[r.wf.variant, agentNote(r.wf)].filter(Boolean).join(' · ') || undefined}>
        {r.wf.name}
        {r.wf.variant && <span className="var"> {r.wf.variant}</span>}
      </span>
      {r.wf.stopping && <span className="tag">stopping</span>}
      {none && <span className="tag">no agent</span>}
      {r.wf.superseded_by && <span className="tag">restarted in #{r.wf.superseded_by}</span>}
      <span className="cnt">
        {done} of {total}
      </span>
      <span className="d">{clock(spanSeconds(r.wf.started_at, r.wf.finished_at, running ? now : undefined))}</span>
    </div>
  );
});

const StepNode = memo(function StepNode({
  step,
  cur,
  sel,
  y,
  onOpen,
  now,
  files,
}: {
  step: Step;
  cur: boolean;
  sel: boolean;
  y: number;
  onOpen: (s: Step) => void;
  now: number;
  /** how many it left */
  files: number;
}) {
  const k = stepKind(step);
  const bad = k === 'fail' || k === 'killed';
  // a finished step ignores the clock, so the tick does not repaint it
  const secs = stepSeconds(step, now);
  const after = afterOf(step);
  return (
    <div
      className={'ts' + (bad ? ' bad' : '') + (sel ? ' sel' : '') + (cur ? ' cur' : '') + (step.ran_in ? ' was' : '')}
      style={{ transform: `translateY(${y}px)` }}
      onClick={() => onOpen(step)}
      role="treeitem"
      id={'tree-s' + step.id}
      aria-level={2}
      aria-selected={sel}
      data-step={step.id}
    >
      <Glyph kind={step.ran_in ? 'credit' : after?.runs ? after.kind : k} size={12} />
      <span className="nm">
        {step.name}
        {step.ran_in && step.ignored && <span className="i3"> · failed, ignored</span>}
      </span>
      {step.background && (
        <span className="aft" title={BESIDE}>
          background
        </span>
      )}
      {after?.runs && (
        <span className="aft">
          <code>after:</code> running
        </span>
      )}
      {step.ran_in && (
        <span className="in">
          #{step.ran_in}
          {!step.there && ' was deleted'}
        </span>
      )}
      {files > 0 && (
        <span className="of-mark" title={`${filesText(files)} kept`}>
          <Icon name="file" size={13} />
        </span>
      )}
      <span className="d">{clock(secs)}</span>
    </div>
  );
});
