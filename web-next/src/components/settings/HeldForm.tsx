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

// What the forms of all that is set by name share.
import { useEffect, useId, useRef, type ReactNode } from 'react';
import type { Held } from '../../lib/model/held';
import { orgOf, placeWord } from '../../lib/model/heldForm';
import { useLayout } from '../../lib/layout';
import { useSecondClick } from '../../lib/secondClick';
import type { FormProps } from './HeldCard';

/** The frame of a form: its name, how the last try went, and its buttons. */
export function FormFrame({
  title,
  first,
  busy,
  told,
  note,
  onSave,
  onCancel,
  onAside,
  children,
}: Pick<FormProps<Held, unknown>, 'title' | 'first' | 'busy' | 'told' | 'onCancel' | 'onAside'> & {
  /** what a change does, beside the buttons */
  note: ReactNode;
  /** none: there is nothing to save any more */
  onSave?: () => void;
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
        onSave?.();
      }}
      // of a sheet Escape is its own
      onKeyDown={(e) => {
        if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) return onSave?.();
        if (e.key !== 'Escape' || sheet) return;
        e.preventDefault();
        onAside();
      }}
    >
      {!sheet && <h3>{title}</h3>}
      {children}
      {told && (
        <p className="er" role="alert">
          {told}
        </p>
      )}
      <div className="bt">
        <span>{note}</span>
        <button type="button" className="btn quiet" aria-disabled={busy} onClick={onCancel}>
          Cancel
        </button>
        {onSave && (
          <button type="submit" className="btn pri" aria-disabled={busy}>
            {busy ? 'Saving…' : 'Save'}
          </button>
        )}
      </div>
    </form>
  );
}

/** That of what is set by name. */
export function HeldForm<T extends Held, D>({
  form: { level, name, of, fixed, taken, told, ...form },
  children,
}: {
  form: FormProps<T, D>;
  children: ReactNode;
}) {
  return (
    <FormFrame
      {...form}
      told={
        (told || (fixed && taken)) && (
          <>
            {told ?? <b>Somebody else has set one here meanwhile.</b>}{' '}
            {fixed && taken && (
              <button type="button" className="lnk" onClick={taken}>
                Change that one
              </button>
            )}
          </>
        )
      }
      note={
        <>
          {level === 'org' && !of && `Every repository of ${name} gets it. `}
          {level === 'server' && !of && 'Every repository on this server gets it. '}A running pipeline keeps what it
          started with.
        </>
      }
    >
      {children}
    </FormFrame>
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
