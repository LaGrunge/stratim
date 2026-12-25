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

// The form of the login of a registry.
import { useId } from 'react';
import type { Registry } from '../../lib/model/held';
import { orgOf, placeWord, type RegistryDraft } from '../../lib/model/heldForm';
import type { FormProps } from './HeldCard';
import { Field, HeldForm, NameField } from './HeldForm';

export default function RegistryForm(form: FormProps<Registry, RegistryDraft>) {
  const { level, name, draft, set, of, over, fixed, faults, gone, busy } = form;
  const id = useId();
  const text = (field: 'username' | 'password') => ({
    id: id + field,
    className: faults[field] ? 'in bad' : 'in',
    'data-field': field,
    'aria-invalid': !!faults[field],
    'aria-describedby': id + field + 'h',
    autoCapitalize: 'none',
    spellCheck: false,
    readOnly: busy,
    value: draft[field],
  });
  return (
    <HeldForm form={form}>
      {gone && (
        <p className="er" role="alert">
          <b>Somebody else deleted it meanwhile.</b> Saved with a password, it is made anew.
        </p>
      )}
      {fixed && faults.address && (
        <p className="er" role="alert">
          {faults.address}
        </p>
      )}
      {!fixed && (
        <NameField
          form={form}
          label="Address"
          field="address"
          hint="The host before the name of an image: ghcr.io, registry.example.com:5000; of Docker Hub docker.io."
          value={draft.address}
          onChange={(to) => set({ address: to })}
        />
      )}
      <Field id={id + 'username'} label="Login" fault={faults.username}>
        <input {...text('username')} autoComplete="off" onChange={(e) => set({ username: e.target.value })} />
      </Field>
      <Field
        id={id + 'password'}
        label={of ? 'New password' : 'Password'}
        fault={faults.password}
        hint={
          of
            ? 'The password that is stored is never shown, to nobody. Leave this empty to keep it.'
            : `A token of the registry does too. Once saved it is never shown, to nobody.${
                fixed && over ? ` The one of ${placeWord(over.source, orgOf(level, name))} is not copied.` : ''
              }`
        }
      >
        <input
          {...text('password')}
          type="password"
          autoComplete="new-password"
          onChange={(e) => set({ password: e.target.value })}
        />
      </Field>
    </HeldForm>
  );
}
