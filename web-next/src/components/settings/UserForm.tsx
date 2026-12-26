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

// The form of a user who may sign in: their login on a forge.
import { useId, useState } from 'react';
import type { NewUser } from '../../lib/api/people';
import type { UserList } from '../../lib/api/types';
import { useLayout } from '../../lib/layout';
import { Why } from '../SignedOut';
import { Field, FormFrame } from './HeldForm';
import { useTyped } from './useRows';

export interface UserFormProps {
  list: UserList;
  busy: boolean;
  failed?: { known: boolean; why: string };
  /** whom the last try was to add */
  adding: string;
  onAdd: (to: NewUser) => void;
  onClose: () => void;
}

export default function UserForm({
  list: { items, forges, open },
  busy,
  failed,
  adding,
  onAdd,
  onClose,
}: UserFormProps) {
  const id = useId();
  const phone = useLayout() === 'phone';
  const [login, setLogin] = useState('');
  const [forge, setForge] = useState(forges[0]?.id ?? 0);
  const [admin, setAdmin] = useState(false);
  const [tried, setTried] = useState(false);
  const typed = login.trim();
  useTyped(!!typed || admin);
  const there = items.some((u) => u.login.toLowerCase() === typed.toLowerCase() && u.forge_id === forge);
  // one the last try has added is told by what became of that
  const fault = !typed
    ? 'Whom?'
    : /[\s/]/.test(typed)
      ? 'A login has no spaces and no “/”.'
      : there && !(failed && typed === adding)
        ? 'They are here already.'
        : undefined;
  const shown = tried ? fault : undefined;
  return (
    <FormFrame
      title="Add a user"
      busy={busy}
      told={
        failed && (
          <>
            <b>{failed.known ? `${adding} was not added.` : `It is not known whether ${adding} was added.`}</b>{' '}
            <Why text={failed.why} />
          </>
        )
      }
      note={
        open
          ? 'Anybody whom the forge lets in may sign in here by themselves too.'
          : 'Registration is closed: only who is added here, or named by the server’s configuration, may sign in.'
      }
      onSave={() => {
        if (busy) return;
        setTried(true);
        if (!fault) return onAdd({ login: typed, forge_id: forge, admin });
        document.getElementById(id)?.focus();
      }}
      onCancel={onClose}
      onAside={onClose}
    >
      <Field id={id} label="Login on the forge" fault={shown} hint="They are known by it till they sign in first.">
        <input
          id={id}
          className={shown ? 'in bad' : 'in'}
          data-field="login"
          aria-invalid={!!shown}
          aria-describedby={id + 'h'}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          readOnly={busy}
          value={login}
          onChange={(e) => setLogin(e.target.value)}
        />
      </Field>
      {forges.length > 1 && (
        <Field id={id + 'f'} label="Forge">
          <select
            id={id + 'f'}
            className="in"
            disabled={busy}
            value={forge}
            onChange={(e) => setForge(Number(e.target.value))}
          >
            {forges.map((f) => (
              <option key={f.id} value={f.id}>
                {f.name}
              </option>
            ))}
          </select>
        </Field>
      )}
      <div className="fd">
        <label className="ck">
          <input type="checkbox" checked={admin} disabled={busy} onChange={(e) => setAdmin(e.target.checked)} />
          {phone ? 'An admin of the server' : 'An admin of the server: they see and change everything here'}
        </label>
      </div>
    </FormFrame>
  );
}
