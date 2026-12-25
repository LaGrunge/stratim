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

// The form of an agent: what is set here, and what it told of itself.
import { useId, type ReactNode } from 'react';
import type { Place } from '../../lib/api/held';
import type { Agent } from '../../lib/api/types';
import {
  machineWord,
  ownLabels,
  withSpare,
  type AgentDraft,
  type AgentFaults,
  type FilterRow,
} from '../../lib/model/agents';
import { dayTime } from '../../lib/model/days';
import { Icon } from '../glyphs';
import { AgentToken } from './AgentToken';
import { Field, FormFrame } from './HeldForm';

export interface AgentFormProps {
  title: string;
  place: Place;
  /** the one that is changed */
  of?: Agent;
  /** somebody else, or the autoscaler, deleted the one that was opened */
  gone: boolean;
  draft: AgentDraft;
  set: (to: Partial<AgentDraft>) => void;
  faults: AgentFaults;
  busy: boolean;
  told?: ReactNode;
  onSave: () => void;
  onCancel: () => void;
  onAside: () => void;
}

export default function AgentForm({ title, place, of, gone, draft, set, faults, onSave, ...form }: AgentFormProps) {
  const id = useId();
  const { busy } = form;
  const change = (at: number, to: Partial<FilterRow>) =>
    set({ filters: withSpare(draft.filters.map((r, i) => (i === at ? { ...r, ...to } : r))) });
  const wrong = faults.filters;
  const input = { autoComplete: 'off', autoCapitalize: 'none', spellCheck: false, readOnly: busy } as const;
  return (
    <FormFrame
      {...form}
      title={title}
      onSave={gone ? undefined : onSave}
      note={
        of
          ? 'Workflows that run go on. The rest holds from the next one it takes.'
          : 'It gets its token once it is added.'
      }
    >
      {gone && (
        <p className="er" role="alert">
          <b>It was deleted meanwhile.</b> There is nothing to save any more.
        </p>
      )}
      <Field
        id={id + 'name'}
        label="Name"
        fault={faults.name}
        hint={of?.pool && 'The autoscaler knows it by this name: by another one it would remove its machine.'}
      >
        <input
          {...input}
          id={id + 'name'}
          className={faults.name ? 'in bad' : 'in'}
          data-field="name"
          aria-invalid={!!faults.name}
          aria-describedby={id + 'nameh'}
          readOnly={busy || !!of?.pool}
          value={draft.name}
          onChange={(e) => set({ name: e.target.value })}
        />
      </Field>
      <div className="fd" role="group" aria-labelledby={id + 'f'}>
        <span className="lb" id={id + 'f'}>
          Labels set by the server
        </span>
        <div className="kv">
          {draft.filters.map((r, i) => {
            const n = i + 1;
            const last = i === draft.filters.length - 1;
            const bad = wrong?.at === i && (wrong.value ? 'value' : 'label');
            return (
              <div key={i}>
                <input
                  {...input}
                  className={bad === 'label' ? 'in bad' : 'in'}
                  aria-label={`Label ${n}`}
                  aria-invalid={bad === 'label'}
                  aria-describedby={id + 'fh'}
                  placeholder="label"
                  value={r.key}
                  onChange={(e) => change(i, { key: e.target.value })}
                />
                <input
                  {...input}
                  className={bad === 'value' ? 'in bad' : 'in'}
                  aria-label={`Value ${n}`}
                  aria-invalid={bad === 'value'}
                  aria-describedby={id + 'fh'}
                  placeholder="value"
                  value={r.value}
                  onChange={(e) => change(i, { value: e.target.value })}
                />
                <button
                  type="button"
                  className="btn quiet icon"
                  aria-label={`Remove label ${n}`}
                  style={last ? { visibility: 'hidden' } : undefined}
                  onClick={() => !busy && set({ filters: withSpare(draft.filters.filter((_, x) => x !== i)) })}
                >
                  <Icon name="x" size={14} />
                </button>
              </div>
            );
          })}
        </div>
        <p id={id + 'fh'} className={wrong ? 'er' : 'hp'}>
          {wrong?.text ?? (
            <>
              They hold over those it tells itself. A workflow that asks for a label runs where the agent has it; with{' '}
              <b>!</b> before its name the agent takes no other workflow. <b>*</b> is any value.
            </>
          )}
        </p>
      </div>
      <div className="fd">
        <label className="ck">
          <input
            type="checkbox"
            checked={draft.no_schedule}
            disabled={busy}
            onChange={(e) => set({ no_schedule: e.target.checked })}
          />
          Turned off: it is given no work
        </label>
      </div>
      {of && !gone && (
        <>
          <div className="fd">
            <span className="lb">Token</span>
            <AgentToken place={place} agent={of.id} />
            <p className="hp">
              {of.shared_token
                ? 'It is the one all agents that add themselves share with the server.'
                : 'Its machine connects with it, as WOODPECKER_AGENT_SECRET. Whoever has it is this agent.'}
            </p>
          </div>
          <dl className="bx fx">
            {(
              [
                ['It told of itself', machineWord(of) || 'nothing yet'],
                ['Its own labels', ownLabels(of).join(', ') || 'none'],
                ['Version', of.version || 'not told yet'],
                ['Last heard of', of.last_contact_at ? dayTime(of.last_contact_at) : 'never'],
                ['Added', dayTime(of.created_at)],
                ['Id', of.id],
              ] as const
            ).map(([what, is]) => (
              <div key={what}>
                <dt>{what}</dt>
                <dd>{is}</dd>
              </div>
            ))}
          </dl>
        </>
      )}
    </FormFrame>
  );
}
