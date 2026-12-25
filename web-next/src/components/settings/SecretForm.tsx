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

// The form of what is set by name: its frame, which is of any kind, and the
// fields of a secret.
import { Fragment, useEffect, useId, useRef, type ReactNode } from 'react';
import { joined, type Held, type Secret } from '../../lib/model/held';
import { askedOn, endsLine, eventsOf, orgOf, placeWord, type SecretDraft } from '../../lib/model/heldForm';
import { useLayout } from '../../lib/layout';
import { useSecondClick } from '../../lib/secondClick';
import type { FormProps } from './HeldCard';

/** The frame: its name, how the last try went, and its buttons. */
export function HeldForm<T extends Held, D>({
  form: { title, level, name, of, first, fixed, taken, busy, told, onSave, onCancel, onAside },
  children,
}: {
  form: FormProps<T, D>;
  children: ReactNode;
}) {
  const sheet = useLayout() === 'phone';
  const ref = useRef<HTMLFormElement>(null);
  useSecondClick();
  useEffect(() => {
    const form = ref.current!;
    const field =
      (first && form.querySelector<HTMLElement>(`[data-field="${CSS.escape(first)}"]`)) ||
      form.querySelector<HTMLElement>('[data-field]');
    field?.focus({ preventScroll: true });
    (sheet ? field : form)?.scrollIntoView({ block: 'nearest' });
  }, []);
  return (
    <form
      className="fm"
      ref={ref}
      noValidate
      aria-label={title}
      aria-busy={busy}
      onSubmit={(e) => {
        e.preventDefault();
        onSave();
      }}
      // of a sheet Escape is its own
      onKeyDown={(e) => {
        if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) return onSave();
        if (e.key !== 'Escape' || sheet) return;
        e.preventDefault();
        onAside();
      }}
    >
      {!sheet && <h3>{title}</h3>}
      {children}
      {(told || (fixed && taken)) && (
        <p className="er" role="alert">
          {told ?? <b>Somebody else has set one here meanwhile.</b>}{' '}
          {fixed && taken && (
            <button type="button" className="lnk" onClick={taken}>
              Change that one
            </button>
          )}
        </p>
      )}
      <div className="bt">
        <span>
          {level === 'org' && !of && `Every repository of ${name} gets it. `}
          {level === 'server' && !of && 'Every repository on this server gets it. '}A running pipeline keeps what it
          started with.
        </span>
        <button type="button" className="btn quiet" aria-disabled={busy} onClick={onCancel}>
          Cancel
        </button>
        <button type="submit" className="btn pri" aria-disabled={busy}>
          {busy ? 'Saving…' : 'Save'}
        </button>
      </div>
    </form>
  );
}

/** A field with its name, what is wrong with it, and else a hint. */
export function Field({
  id,
  label,
  fault,
  hint,
  children,
}: {
  id: string;
  label: string;
  fault?: ReactNode;
  hint?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="fd">
      <label htmlFor={id}>{label}</label>
      {children}
      <p id={id + 'h'} className={fault ? 'er' : 'hp'}>
        {fault || hint}
      </p>
    </div>
  );
}

/** The name of a new one: it may be there already, here or further away. */
export function NameField<T extends Held, D>({
  form: { level, name, over, taken, faults, busy },
  label,
  field,
  hint,
  ...input
}: {
  form: FormProps<T, D>;
  label: string;
  field: string;
  hint?: string;
  value: string;
  onChange: (value: string) => void;
}) {
  const id = useId();
  const org = orgOf(level, name);
  return (
    <Field
      id={id}
      label={label}
      fault={
        taken ? (
          <>
            There is one of this name here already.{' '}
            <button type="button" className="lnk" onClick={taken}>
              Change that one
            </button>
          </>
        ) : (
          faults[field]
        )
      }
      hint={over ? `It takes the place of the one of ${placeWord(over.source, org)}.` : hint}
    >
      <input
        id={id}
        className={taken || faults[field] ? 'in bad' : 'in'}
        data-field={field}
        aria-invalid={!!(taken || faults[field])}
        aria-describedby={id + 'h'}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        readOnly={busy}
        value={input.value}
        onChange={(e) => input.onChange(e.target.value)}
      />
    </Field>
  );
}

export default function SecretForm(form: FormProps<Secret, SecretDraft>) {
  const { level, name, draft, set, of, over, fixed, faults, gone, busy } = form;
  const id = useId();
  const org = orgOf(level, name);
  const asks = of ?? (fixed ? over : undefined);
  const picks = eventsOf([...(of?.events ?? over?.events ?? []), ...draft.events]);
  const text = (field: 'value' | 'images' | 'note') => ({
    id: id + field,
    className: faults[field] ? 'in bad' : 'in',
    'data-field': field,
    'aria-invalid': !!faults[field],
    'aria-describedby': id + field + 'h',
    autoComplete: 'off',
    readOnly: busy,
    value: draft[field],
  });
  return (
    <HeldForm form={form}>
      {gone && (
        <p className="er" role="alert">
          <b>Somebody else deleted it meanwhile.</b> Saved with a value, it is made anew.
        </p>
      )}
      {!fixed && (
        <NameField
          form={form}
          label="Name"
          field="name"
          hint="Steps ask for it by this name, in upper or lower case alike."
          value={draft.name}
          onChange={(to) => set({ name: to })}
        />
      )}
      <Field
        id={id + 'value'}
        label={of ? 'New value' : 'Value'}
        fault={faults.value}
        hint={
          endsLine(draft.value) ? (
            <b>It ends with a line break, and steps get that too.</b>
          ) : of ? (
            'The value that is stored is never shown, to nobody. Leave this empty to keep it.'
          ) : fixed && over ? (
            `Once saved it is never shown, to nobody. The one of ${over.source === 'org' ? org : 'the server'} is not copied.`
          ) : (
            'Once saved it is never shown, to nobody.'
          )
        }
      >
        <textarea
          {...text('value')}
          rows={3}
          autoCapitalize="none"
          autoCorrect="off"
          spellCheck={false}
          onChange={(e) => set({ value: e.target.value })}
        />
      </Field>
      <p className="bx">
        <b>
          {level === 'repo'
            ? 'Any step that asks for it by name gets it.'
            : `Any step of ${level === 'server' ? 'every repository on the server' : level === 'org' ? `every repository of ${org}` : 'your own repositories'} that asks for it by name gets it.`}
        </b>{' '}
        {asks?.asked === 'yes' && (
          <>
            {askedOn(asks).map(({ branch, workflows }, i) => (
              <Fragment key={branch}>
                {i ? '; on ' : 'On '}
                {branch} <span className="mono">{joined(workflows, 5)}</span> {workflows.length > 1 ? 'do' : 'does'}
              </Fragment>
            ))}
            .{' '}
          </>
        )}
        {asks?.asked === 'no' && 'None does now. '}
        {asks?.asked === 'unknown' && 'It is not known which do. '}
        The events and images below are the only limits.
        {asks && !of && over && level === 'repo' && ' It holds in this repository alone.'}
      </p>
      <div className="fd" role="group" aria-labelledby={id + 'e'} aria-describedby={id + 'eh'}>
        <b className="lb" id={id + 'e'}>
          For which events
        </b>
        <div className="cks">
          {picks.map(([event, word], i) => (
            <label key={event} className="ck">
              <input
                type="checkbox"
                data-field={i ? undefined : 'events'}
                aria-invalid={!!faults.events}
                checked={draft.events.includes(event)}
                onChange={(e) =>
                  set({
                    events: e.target.checked ? [...draft.events, event] : draft.events.filter((x) => x !== event),
                  })
                }
              />
              {word}
            </label>
          ))}
        </div>
        <p id={id + 'eh'} className={faults.events ? 'er' : 'hp'}>
          {faults.events ||
            (draft.events.includes('pull_request') ? (
              <b>With Pull request, the steps of a pull request can read it too.</b>
            ) : (
              'With Pull request, the steps of a pull request can read it too.'
            ))}
        </p>
      </div>
      <Field
        id={id + 'images'}
        label="Only for these images"
        fault={faults.images}
        hint="Of plugins, one after another. Then steps with commands of their own do not get it."
      >
        <input
          {...text('images')}
          placeholder="any; or plugins/docker-buildx"
          autoCapitalize="none"
          spellCheck={false}
          onChange={(e) => set({ images: e.target.value })}
        />
      </Field>
      <Field id={id + 'note'} label="Note" hint="For people: what it is, and whom to ask for a new one.">
        <textarea {...text('note')} rows={1} onChange={(e) => set({ note: e.target.value })} />
      </Field>
    </HeldForm>
  );
}
