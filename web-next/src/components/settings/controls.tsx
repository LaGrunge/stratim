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

// What a setting is picked or typed with, by its type.
import { useEffect, useRef, useState } from 'react';
import type { SettingOption } from '../../lib/api/generated';
import type { SettingValue } from '../../lib/api/types';
import { overRadios } from '../../lib/focus';
import { added, toggled, wordOf, type Spec } from '../../lib/model/fields';
import { reasonOf } from '../../lib/reason';
import { Icon } from '../glyphs';
import { Segments } from '../Segments';
import type { Drafts } from './Bar';

const ON_OFF: readonly (readonly [string, string])[] = [
  ['on', 'On'],
  ['off', 'Off'],
];

interface ControlProps {
  spec: Spec;
  is: SettingValue;
  /** what is set here, or on its way */
  own: unknown;
  value: unknown;
  /** null: nothing here */
  onSet: (to: unknown) => void;
  /** what is typed of a new entry, and not added yet */
  onTyped: (text: string) => void;
}

export function Control(props: ControlProps) {
  const { spec, value, onSet, onTyped } = props;
  switch (spec.type) {
    case 'bool':
      return (
        <Segments
          label={spec.title ?? spec.key}
          value={value ? 'on' : 'off'}
          options={ON_OFF}
          onChange={(v) => {
            if ((v === 'on') !== value) onSet(v === 'on');
          }}
          saved
        />
      );
    case 'one_of':
      return <Choice {...props} />;
    case 'some_of': {
      const on = (value ?? []) as readonly string[];
      return (
        <div className="cks" role="group" aria-labelledby={spec.key + '-t'}>
          {spec.options?.map((o) => (
            <label key={o.value} className="ck">
              <input
                type="checkbox"
                checked={on.includes(o.value!)}
                onChange={() => onSet(toggled(spec, on, o.value!))}
              />
              {o.title}
            </label>
          ))}
        </div>
      );
    }
    case 'list':
      return <Entries spec={spec} value={(value ?? []) as readonly string[]} onSet={onSet} onTyped={onTyped} />;
    default:
      // one of a kind this page does not know is only told
      return <span className="val">{wordOf(spec, value)}</span>;
  }
}

/** One of a few, one under the other with what each means. */
function Choice({ spec, is, own, value, onSet }: ControlProps) {
  // of one without a default the forge tells what holds: not to set it is a choice of its own
  const forge = spec.default === undefined;
  const options: readonly SettingOption[] = [
    ...(forge ? [{ value: '', title: 'As on the forge', about: `there it is ${wordOf(spec, is.inherited)} now` }] : []),
    ...(spec.options ?? []),
  ];
  const on = forge ? (own ?? '') : value;
  const at = options.findIndex((o) => o.value === on);
  return (
    <div className="rad" role="radiogroup" aria-labelledby={spec.key + '-t'} onKeyDown={overRadios}>
      {options.map((o, i) => (
        <button
          key={o.value}
          type="button"
          role="radio"
          aria-checked={i === at}
          tabIndex={i === Math.max(0, at) ? 0 : -1}
          onClick={() => o.value !== on && onSet(o.value || null)}
        >
          <b>{o.title}</b> <span>{o.about}</span>
        </button>
      ))}
    </div>
  );
}

/** What an entry of a list is called. */
const ENTRY: Record<string, { add: string; hint: string }> = {
  'approval.never_for': { add: 'Add a login', hint: 'login' },
  'git_credentials.images': { add: 'Add an image', hint: 'registry.example.com/name' },
};

function Entries({
  spec,
  value,
  onSet,
  onTyped,
}: Pick<ControlProps, 'spec' | 'onSet' | 'onTyped'> & { value: readonly string[] }) {
  const [text, setText] = useState<string>();
  const { add, hint } = ENTRY[spec.key] ?? { add: 'Add one', hint: '' };
  const input = useRef<HTMLInputElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const open = text !== undefined;
  const was = useRef(open);
  useEffect(() => {
    if (open !== was.current) (open ? input : button).current?.focus();
    was.current = open;
  }, [open]);
  const typed = useRef(onTyped);
  useEffect(() => void (typed.current = onTyped));
  useEffect(() => {
    typed.current(text?.trim() ?? '');
    return () => typed.current('');
  }, [text]);
  return (
    <div className="cks" role="group" aria-labelledby={spec.key + '-t'}>
      {value.map((v) => (
        <button
          key={v}
          type="button"
          className="btn sm"
          aria-label={`Remove ${v}`}
          onClick={() => onSet(value.filter((x) => x !== v))}
        >
          <span>{v}</span>
          <Icon name="x" size={12} />
        </button>
      ))}
      {open ? (
        <form
          className="new"
          onSubmit={(e) => {
            e.preventDefault();
            const to = added(value, text);
            setText(undefined);
            if (to.length > value.length) onSet(to);
          }}
          onKeyDown={(e) => {
            if (e.key !== 'Escape') return;
            e.preventDefault();
            setText(undefined);
          }}
        >
          <input
            ref={input}
            className="in"
            aria-label={add}
            placeholder={hint}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
          <button type="submit" className="btn pri">
            Add
          </button>
          <button type="button" className="btn quiet" onClick={() => setText(undefined)}>
            Cancel
          </button>
        </form>
      ) : (
        <button type="button" className="btn sm quiet" ref={button} onClick={() => setText('')}>
          {add}
        </button>
      )}
    </div>
  );
}

export function Typed({ spec, is, drafts }: { spec: Spec; is: SettingValue; drafts: Drafts }) {
  const { key } = spec;
  const minutes = spec.type === 'minutes';
  const url = key.endsWith('.url');
  const fault = drafts.fault?.key === key ? drafts.fault.fault : undefined;
  return (
    <div className="ty">
      <label className={'in' + (minutes ? ' min' : '') + (fault ? ' bad' : '')}>
        <input
          aria-labelledby={key + '-t'}
          aria-describedby={`${key}-a ${key}-f`}
          aria-invalid={!!fault}
          inputMode={minutes ? 'numeric' : url ? 'url' : undefined}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          placeholder={url ? 'https://' : is.value === '' ? spec.placeholder : undefined}
          value={drafts.text(key)}
          onChange={(e) => drafts.type(key, e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') void drafts.save();
          }}
        />
        {minutes && <span aria-hidden="true">minutes</span>}
      </label>
      <p className="er" id={key + '-f'} role="alert">
        {fault && reasonOf(fault)}
      </p>
    </div>
  );
}
