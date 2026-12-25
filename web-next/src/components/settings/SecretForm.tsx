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

// The form of a secret.
import { Fragment, useId } from 'react';
import { joined, type Secret } from '../../lib/model/held';
import { askedOn, endsLine, eventsOf, orgOf, type SecretDraft } from '../../lib/model/heldForm';
import type { FormProps } from './HeldCard';
import { Field, HeldForm, NameField } from './HeldForm';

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
