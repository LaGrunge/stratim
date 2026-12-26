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
import { useRef, type ComponentProps } from 'react';
import { flushSync } from 'react-dom';
import { Link } from '@tanstack/react-router';
import type { RunParam, RunPreview } from '../../lib/api/types';
import { withModifier } from '../../lib/focus';
import { defaultWords, isSet, newVariable, optionsOf, type Sorted, type Variable } from '../../lib/model/run';
import { repoSettingsLink } from '../../lib/settingsLinks';
import { Icon } from '../glyphs';

/** Lines of a value shown: the others are scrolled to. */
const MAX_LINES = 12;

export interface VarsProps {
  /** its full name */
  repo: string;
  preview: RunPreview | undefined;
  /** the branch has been read, or could not be */
  settled: boolean;
  /** some file cannot be read: it may declare more */
  unread: boolean;
  /** said where there are none */
  none?: string;
  /** what runs is not known yet: nothing is told of who declares a variable */
  undecided?: boolean;
  sorted: Sorted;
  faults: ReadonlyMap<number | string, string>;
  /** the address is without the value of it */
  unsaid: (v: Variable) => boolean;
  /** the variable whose name has the focus */
  onNaming?: (id: number | undefined) => void;
  /** typed: more is likely to come */
  onChange: (change: (vars: Variable[]) => Variable[], typed?: boolean) => void;
}

export function Params({
  repo,
  preview,
  settled,
  unread,
  none = 'These workflows declare no parameters.',
  undecided = false,
  sorted,
  faults,
  unsaid,
  onNaming,
  onChange,
}: VarsProps) {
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
    // at once: later it would take the focus from what is typed by then
    flushSync(() => onChange((vars) => [...vars, newVariable('', '', true)], true));
    [...(box.current?.querySelectorAll<HTMLElement>('.free .name') ?? [])].at(-1)?.focus();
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
            <Param
              key={p.name}
              p={p}
              v={sorted.given.get(p.name)}
              fault={faults.get(p.name)}
              unsaid={unsaid}
              onSet={set}
            />
          ))}
        </div>
      ) : (
        <p className="hp">
          {!preview
            ? 'They are not known until the files are read.'
            : unread
              ? 'They are read from the files, once these are in order.'
              : none}
        </p>
      )}
      {settled &&
        sorted.free.map((v) => (
          <Free
            key={v.id}
            v={v}
            fault={faults.get(v.id)}
            undeclared={!v.added && !undecided}
            unsaid={unsaid(v)}
            onNaming={(on) => onNaming?.(on ? v.id : undefined)}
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
          <Link className="lnk" {...repoSettingsLink(repo, 'secrets')}>
            Secrets
          </Link>
          .
        </p>
      </div>
    </section>
  );
}

const UNDECLARED = 'No workflow that runs declares it; its steps get it all the same.';
const UNSAID = 'It looks like a secret: its value is not in the address, and a copied link is without it.';

/** At the field while it has the focus: a value rarely has a second line. */
const NewLine = ({ dot = false }) => <span className="ln">{dot && ' · '}Shift+Enter adds a line</span>;

/** The field of a value: as tall as its lines, up to a height. Enter alone breaks no value of one line. */
function Value(props: ComponentProps<'textarea'> & { value: string }) {
  return (
    <textarea
      {...props}
      rows={Math.min(props.value.split('\n').length, MAX_LINES)}
      wrap="off"
      autoCapitalize="off"
      autoComplete="off"
      spellCheck={false}
      onKeyDown={(e) => {
        const breaks = e.shiftKey || withModifier(e) || e.nativeEvent.isComposing || props.value.includes('\n');
        if (e.key === 'Enter' && !breaks) e.preventDefault();
      }}
    />
  );
}

function Param({
  p,
  v,
  fault,
  unsaid,
  onSet,
}: {
  p: RunParam;
  v: Variable | undefined;
  fault: string | undefined;
  unsaid: (v: Variable) => boolean;
  onSet: (name: string, value: string | undefined, typed: boolean) => void;
}) {
  const id = 'param-' + p.name;
  const field = useRef<HTMLTextAreaElement & HTMLSelectElement>(null);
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
            {optionsOf(p).map((o) => (
              <option key={o} value={o}>
                {o || 'nothing'}
              </option>
            ))}
          </select>
          <Icon name="chev-d" size={14} />
        </span>
      ) : (
        <Value
          {...common}
          className={cls}
          value={value}
          placeholder={words}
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
        {!p.options && <NewLine dot={!p.required} />}
        {v && unsaid(v) && <span className="t">{UNSAID}</span>}
        {p.description && <span className="t">{p.description}</span>}
        <small>{p.workflows.join(', ')}</small>
      </div>
    </div>
  );
}

function Free({
  v,
  fault,
  undeclared,
  unsaid,
  onNaming,
  onChange,
  onTakeOut,
}: {
  v: Variable;
  fault: string | undefined;
  undeclared: boolean;
  unsaid: boolean;
  onNaming: (on: boolean) => void;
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
        onFocus={() => onNaming(true)}
        onBlur={() => onNaming(false)}
        onChange={(e) => onChange({ name: e.target.value })}
        onKeyDown={(e) => {
          if (e.key !== 'Enter' || withModifier(e)) return;
          e.preventDefault();
          e.currentTarget.parentElement!.querySelector('textarea')!.focus();
        }}
      />
      <Value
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
        {fault ?? [v.name && undeclared && UNDECLARED, unsaid && UNSAID].filter(Boolean).join(' ')} <NewLine />
      </p>
    </div>
  );
}
