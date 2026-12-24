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

// The variables of a run: the parameters its workflows declare, each with its
// default, and any others.
import { useRef } from 'react';
import type { RunParam, RunPreview } from '../../lib/api/types';
import { APP_BASE } from '../../lib/base';
import { defaultWords, isSet, newVariable, type Sorted, type Variable } from '../../lib/model/run';
import { Icon } from '../glyphs';

export interface VarsProps {
  repoId: number;
  preview: RunPreview | undefined;
  /** the branch has been read, or could not be */
  settled: boolean;
  /** some file cannot be read: it may declare more */
  unread: boolean;
  sorted: Sorted;
  faults: ReadonlyMap<number | string, string>;
  /** typed: more is likely to come */
  onChange: (change: (vars: Variable[]) => Variable[], typed?: boolean) => void;
}

export function Params({ repoId, preview, settled, unread, sorted, faults, onChange }: VarsProps) {
  const box = useRef<HTMLDivElement>(null);
  const addRef = useRef<HTMLButtonElement>(null);
  const set = (name: string, value: string | undefined, typed: boolean) =>
    onChange((vars) => {
      const at = vars.findIndex((v) => v.name === name && !v.added);
      if (value === undefined) return vars.filter((_, i) => i !== at);
      if (at < 0) return [...vars, newVariable(name, value)];
      return vars.map((v, i) => (i === at ? { ...v, value } : v));
    }, typed);
  const edit = (id: number, to: Partial<Variable>) =>
    onChange((vars) => vars.map((v) => (v.id === id ? { ...v, ...to } : v)), true);
  const takeOut = (id: number) => {
    addRef.current?.focus();
    onChange((vars) => vars.filter((v) => v.id !== id));
  };
  const add = () => {
    onChange((vars) => [...vars, newVariable('', '', true)], true);
    requestAnimationFrame(() => [...(box.current?.querySelectorAll<HTMLElement>('.free .name') ?? [])].at(-1)?.focus());
  };
  return (
    <section className="f after" ref={box}>
      <h2>Parameters</h2>
      {!settled ? (
        <div className="sk" aria-hidden="true">
          <i style={{ width: '60%' }} />
          <i style={{ width: '44%' }} />
        </div>
      ) : preview?.params.length ? (
        <div className="par">
          {preview.params.map((p) => (
            <Param key={p.name} p={p} v={sorted.given.get(p.name)} fault={faults.get(p.name)} onSet={set} />
          ))}
        </div>
      ) : (
        <p className="hp">
          {!preview
            ? 'They are not known until the files are read.'
            : unread
              ? 'They are read from the files, once these are in order.'
              : 'These workflows declare no parameters.'}
        </p>
      )}
      {sorted.gone.map((v) => (
        <div key={v.id} className="unk" role="alert" data-fault>
          <span>{faults.get(v.id)}</span>
          <button type="button" className="btn sm" onClick={() => takeOut(v.id)}>
            Take out<span className="vh"> {v.name}</span>
          </button>
        </div>
      ))}
      {settled &&
        sorted.free.map((v) => (
          <Free
            key={v.id}
            v={v}
            fault={faults.get(v.id)}
            onChange={(to) => edit(v.id, to)}
            onTakeOut={() => takeOut(v.id)}
          />
        ))}
      <div className="more">
        <button type="button" className="btn" ref={addRef} onClick={add} data-testid="run-add">
          Add another variable
        </button>
        <p className="hp">
          Values are seen by everyone who can see the pipeline. Secrets go to{' '}
          <a className="lnk" href={`${APP_BASE}legacy/repos/${repoId}/settings/secrets`}>
            Secrets
          </a>
          .
        </p>
      </div>
    </section>
  );
}

function Param({
  p,
  v,
  fault,
  onSet,
}: {
  p: RunParam;
  v: Variable | undefined;
  fault: string | undefined;
  onSet: (name: string, value: string | undefined, typed: boolean) => void;
}) {
  const id = 'param-' + p.name;
  const field = useRef<HTMLInputElement & HTMLSelectElement>(null);
  const value = v?.value ?? '';
  const set = isSet(p, value);
  const common = {
    ref: field,
    id,
    'aria-describedby': id + '-is',
    'aria-invalid': !!fault || undefined,
    'data-fault': fault ? true : undefined,
  };
  const words = defaultWords(p);
  // the choice that leaves it as it is by default, where that is none of the values
  const none = p.required ? 'Choose one' : p.defaults ? 'As each workflow has it' : undefined;
  const cls = 'in' + (fault ? ' bad' : set ? ' set' : '');
  return (
    <div className="p" data-testid={id}>
      <label htmlFor={id}>
        <span>{p.name}</span>
        {set && <i className="dot" aria-hidden="true" />}
        {set && <span className="vh">, changed</span>}
      </label>
      {p.options ? (
        <span className={cls}>
          <select
            {...common}
            value={value || (none ? '' : p.default)}
            onChange={(e) =>
              onSet(p.name, e.target.value === p.default && !p.defaults ? undefined : e.target.value, false)
            }
          >
            {none && <option value="">{none}</option>}
            {value && !p.options.includes(value) && <option value={value}>{value}, not allowed</option>}
            {p.options.map((o) => (
              <option key={o} value={o}>
                {o || 'nothing'}
              </option>
            ))}
          </select>
          <Icon name="chev-d" size={14} />
        </span>
      ) : (
        <input
          {...common}
          className={cls}
          value={value}
          placeholder={words}
          autoCapitalize="off"
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => onSet(p.name, e.target.value || undefined, true)}
        />
      )}
      <div className="d" id={id + '-is'}>
        {fault && <span className="bad">{fault} </span>}
        {!p.required && (
          <span>
            {set ? `${words} if left alone` : 'the default'}
            {set && (
              <>
                {' · '}
                <button
                  type="button"
                  className="lnk"
                  onClick={() => {
                    field.current?.focus();
                    onSet(p.name, undefined, false);
                  }}
                >
                  reset<span className="vh"> {p.name}</span>
                </button>
              </>
            )}
          </span>
        )}
        {p.description && <span className="t">{p.description}</span>}
        <small>{p.workflows.join(', ')}</small>
      </div>
    </div>
  );
}

function Free({
  v,
  fault,
  onChange,
  onTakeOut,
}: {
  v: Variable;
  fault: string | undefined;
  onChange: (to: Partial<Variable>) => void;
  onTakeOut: () => void;
}) {
  const id = 'var-' + v.id;
  const common = { autoCapitalize: 'off', autoComplete: 'off', spellCheck: false } as const;
  return (
    <div className="free" role="group" aria-label={v.name ? `Variable ${v.name}` : 'A variable'}>
      <input
        {...common}
        className={'in name' + (fault ? ' bad' : '')}
        value={v.name}
        placeholder="NAME"
        aria-label="Name"
        aria-invalid={!!fault || undefined}
        aria-describedby={id}
        data-fault={fault ? true : undefined}
        onChange={(e) => onChange({ name: e.target.value })}
      />
      <input
        {...common}
        className="in"
        value={v.value}
        placeholder="value"
        aria-label="Value"
        onChange={(e) => onChange({ value: e.target.value })}
      />
      <button
        type="button"
        className="btn icon quiet"
        aria-label={`Take out ${v.name || 'the variable'}`}
        onClick={onTakeOut}
      >
        <Icon name="x" />
      </button>
      <p id={id} className={fault ? 'bad' : 'hp'}>
        {fault ?? (v.name && !v.added ? 'No workflow that runs declares it; its steps get it all the same.' : '')}
      </p>
    </div>
  );
}
