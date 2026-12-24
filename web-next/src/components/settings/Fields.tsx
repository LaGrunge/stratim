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

// A section whose settings are drawn by the registry of the server: Builds,
// Access and Extensions. What is picked holds at once and can be undone; what
// is typed waits for one button.
import { useEffect, useState, type ReactNode, type Ref } from 'react';
import { useQuery } from '@tanstack/react-query';
import { settingsQ, type SetsAt } from '../../lib/api/settings';
import type { SettingOverrides, SettingsSection } from '../../lib/api/generated';
import type { LevelSettings, SettingValue } from '../../lib/api/types';
import {
  fieldsOf,
  filesIn,
  holdsWord,
  idleWord,
  isInherited,
  isTyped,
  overridesText,
  wordOf,
  type Spec,
} from '../../lib/model/fields';
import { useWhoami } from '../../lib/hooks';
import { reasonOf } from '../../lib/reason';
import { Unread } from '../Unread';
import { Bar, inputOf, useDrafts, type Drafts } from './Bar';
import { By } from './By';
import { Control, Typed } from './controls';
import { SectionHead } from './Frame';
import { From } from './From';
import { UNREAD, useLevel } from './level';
import { Overrides } from './Overrides';
import { PublicKey } from './PublicKey';
import { ReadOnly } from './ReadOnly';
import { Foot, useSaving } from './saving';
import './Fields.css';

export interface FieldsProps {
  at: SetsAt;
  name: string;
  /** its key, in the address and in the registry */
  section: string;
}

export default function Fields({ at, name, section }: FieldsProps) {
  const { settings: s, error, retry } = useLevel(at, name);
  const schemaQ = useQuery(settingsQ.schema());
  const schema = schemaQ.data;
  if (!s || !schema) {
    const failed = error ?? (schemaQ.isFetching ? undefined : schemaQ.error);
    return failed ? (
      <Unread title={UNREAD} error={failed} onRetry={error ? retry : () => void schemaQ.refetch()} />
    ) : (
      <div className="card wait" aria-busy="true" />
    );
  }
  const of = schema.sections?.find((x) => x.key === section);
  const fields = fieldsOf(schema, s, section);
  const shown = fields.length > 0;
  const typed = fields.some((f) => isTyped(f) && s.settings[f.key]?.can_change);
  return (
    <section>
      <SectionHead title={of?.title ?? section}>
        {of?.about}
        {at === 'org' && ' This holds for the repositories that set nothing themselves.'}
        {s.can_change && shown && ` A pick holds at once${typed ? '; what is typed waits for Save' : ''}.`}
      </SectionHead>
      <ReadOnly at={at} s={s} hidden={!shown} />
      {shown && <Card key={s.id} at={at} s={s} of={of} fields={fields} />}
      {section === 'extensions' && shown && <PublicKey />}
    </section>
  );
}

function Card({ at, s, of, fields }: { at: SetsAt; s: LevelSettings; of?: SettingsSection; fields: Spec[] }) {
  const drafts = useDrafts(at, s, of, fields);
  const section = of?.key ?? '';
  const ownQ = useQuery({ ...settingsQ.overrides(s.id), enabled: at === 'org' });
  const overrides = ownQ.data?.settings;
  // the one the address names: it is here only now
  useEffect(() => {
    const aim = location.hash && document.getElementById(decodeURIComponent(location.hash.slice(1)));
    if (!aim) return;
    aim.classList.add('aim');
    aim.scrollIntoView({ block: 'center' });
  }, []);
  return (
    <div className="card flds" data-testid="fields" ref={drafts.saves.card}>
      {fields.map((spec) => {
        const is = s.settings[spec.key]!;
        const rest = { at, s, spec, is, section, others: overrides?.[spec.key] };
        return isTyped(spec) && is.can_change ? (
          <TypedField key={spec.key} {...rest} drafts={drafts} />
        ) : (
          <Picked
            key={spec.key}
            {...rest}
            onTyped={(text) => void (text ? drafts.entries.set(spec.key, text) : drafts.entries.delete(spec.key))}
          />
        );
      })}
      {!ownQ.data && ownQ.error && (
        <div className="foot bad" role="alert">
          <span>
            <b>Which repositories set their own could not be read.</b> {reasonOf(ownQ.error)}
          </span>
          <button
            type="button"
            className="btn sm"
            aria-disabled={ownQ.isFetching}
            onClick={() => void ownQ.refetch({ cancelRefetch: false })}
          >
            Try again
          </button>
        </div>
      )}
      <Bar drafts={drafts} overrides={overrides} />
    </div>
  );
}

interface FieldProps {
  at: SetsAt;
  s: LevelSettings;
  spec: Spec;
  is: SettingValue;
  section: string;
  others?: SettingOverrides;
}

function Picked({ onTyped, ...props }: FieldProps & { onTyped: (text: string) => void }) {
  const { at, s, spec, is, section } = props;
  // the button that was pressed may be gone: the focus goes on from the control
  const saves = useSaving(at, s.id, ['[role=radio][tabindex="0"]', 'input', 'button'], {
    section,
    key: spec.key,
    title: spec.title ?? spec.key,
  });
  const { pending } = saves.saving;
  const own = pending ? (pending[spec.key] ?? undefined) : is.own;
  const value = pending ? (own ?? is.inherited) : is.value;
  const set = (to: unknown) => void saves.save({ [spec.key]: to }, holdsWord(at, [spec]));
  return (
    <Row {...props} of={saves.card}>
      {is.can_change ? (
        <Control spec={spec} is={is} own={own} value={value} onSet={set} onTyped={onTyped} />
      ) : (
        <span className="val">{wordOf(spec, is.value)}</span>
      )}
      <Foot of={saves} can={is.can_change}>
        <Source at={at} spec={spec} is={is} onReset={saves.press(() => set(null))} />
      </Foot>
    </Row>
  );
}

function TypedField({ drafts, ...props }: FieldProps & { drafts: Drafts }) {
  const { at, spec, is } = props;
  const reset = drafts.saves.press(() => drafts.reset(spec), inputOf(spec.key));
  return (
    <Row {...props}>
      <Typed spec={spec} is={is} drafts={drafts} />
      <Foot can>
        {drafts.keys.includes(spec.key) ? (
          <span>
            <b>Not saved yet</b>, now it is {wordOf(spec, is.value)}
          </span>
        ) : (
          <Source at={at} spec={spec} is={is} onReset={reset} />
        )}
      </Foot>
    </Row>
  );
}

/** The names of files of the words in the font of what is typed. */
const Named = ({ text }: { text: string }) =>
  filesIn(text).map((part, i) =>
    i % 2 ? (
      <span key={i} className="mono">
        {part}
      </span>
    ) : (
      part
    ),
  );

/** Beside its words where there is room for it, else under them. */
const isSmall = ({ type }: Spec) => type === 'bool' || type === 'minutes';

function Row({
  at,
  s,
  spec,
  is,
  section,
  others,
  of,
  children,
}: FieldProps & { of?: Ref<HTMLDivElement>; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const admin = useWhoami(true)?.user?.admin;
  const idle = idleWord(spec.key, s);
  const above = spec.levels?.find((l) => l.level === at)?.change === 'server_admin';
  return (
    <>
      <div className={isSmall(spec) || !is.can_change ? 'op' : 'op w'} id={spec.key} ref={of} data-testid="field">
        <div>
          <h3 id={spec.key + '-t'}>{spec.title}</h3>
          <p id={spec.key + '-a'}>
            <Named text={spec.about ?? ''} />
            {spec.type === 'minutes' &&
              !!spec.max &&
              (admin
                ? ` Others than the admins of the server may set ${spec.max} minutes at most.`
                : ` At most ${spec.max} minutes on this server.`)}
            {above && ' Changed only by an admin of the server.'}
            {idle && <b> {idle}</b>}
          </p>
        </div>
        {children}
        {others && (
          <p className="ovt">
            {others.own?.length ? (
              <button type="button" className="lnk" aria-expanded={open} onClick={() => setOpen(!open)}>
                {overridesText(others)}
              </button>
            ) : (
              overridesText(others)
            )}
          </p>
        )}
      </div>
      {others && <Overrides open={open} spec={spec} section={section} own={others.own ?? []} />}
    </>
  );
}

/** Where the value comes from, and since when. */
function Source({ at, spec, is, onReset }: { at: SetsAt; spec: Spec; is: SettingValue; onReset: () => void }) {
  // of one without a default the forge tells what holds
  const forge = spec.default === undefined;
  const inherits = isInherited(spec);
  if (is.own === undefined)
    return (
      <span>
        {!inherits ? (
          'Set for each repository by itself'
        ) : is.from !== 'default' ? (
          <>
            From <From name={is.from_name} />
          </>
        ) : (
          'The server’s default'
        )}
        <By who={is.changed} />
      </span>
    );
  const reset = forge || inherits ? 'Reset to inherited' : 'Reset to the default';
  return (
    <>
      <span>
        {is.can_change ? (
          <b className="here">Set here</b>
        ) : (
          `Set by the ${at === 'repo' ? 'repository' : 'organization'}`
        )}
        , {forge ? 'on the forge it is' : inherits ? 'inherited is' : 'the default is'} {wordOf(spec, is.inherited)}
        <By who={is.changed} />
      </span>
      {is.can_change && (
        <button type="button" className="btn sm quiet" aria-label={`${reset}: ${spec.title}`} onClick={onReset}>
          {reset}
        </button>
      )}
    </>
  );
}
