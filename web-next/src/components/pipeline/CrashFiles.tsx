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
// The files of a pipeline at a glance: the core of a crash at its cause, the
// label of the Files tab, and the button of the list of all files.
import type { Output, Step } from '../../lib/api/types';
import {
  baseName,
  bytes,
  filesText,
  isCore,
  isKept,
  outputState,
  totals,
  untilText,
  type PipelineOutputs,
} from '../../lib/model/outputs';
import { TERMINAL } from '../../lib/model/kind';
import { stepKind } from '../../lib/model/pipeline';
import { num } from '../../lib/model/words';
import { Icon } from '../glyphs';
import { CopyCurl, Download, Path } from './FileParts';
import './CrashFiles.css';

/** The cores told at a cause; the rest are in the list of all files. */
const CORES = 4;

/** The cores the steps left; in the card also how many files more the first of them has. */
export function CrashFiles({
  outputs,
  steps,
  card,
  now,
  onFiles,
  onAll,
}: {
  outputs?: PipelineOutputs;
  steps: Step[];
  card?: boolean;
  now: number;
  onFiles: (stepId: number) => void;
  /** more cores than are told: to the list of all files */
  onAll?: () => void;
}) {
  const keptBy = (s: Step) => outputs?.steps.get(s.id)?.now.filter((o) => isKept(o, now)) ?? [];
  const cores = steps.flatMap((s) =>
    keptBy(s)
      .filter(isCore)
      .map((o) => ({ s, o })),
  );
  const first = steps[0]!;
  const rest = totals(keptBy(first).filter((o) => !isCore(o)));
  if (!cores.length && !(card && rest.files)) return null;
  return (
    <div className={'of-core' + (card ? ' card' : '') + (cores.length ? '' : ' none')} data-testid="crash-files">
      {cores.slice(0, CORES).map(({ s, o }) => (
        <div key={`${s.id} ${o.name}`} className="r">
          <Icon name="file" size={16} />
          <div className="t">
            <b>{o.path ? 'Core' : 'Cores'}</b>{' '}
            <span className="mono">
              <Path>{o.path ? baseName(o.path) : filesText(o.file_count)}</Path>
            </span>
            <span className="d">
              {bytes(o.size)}, {untilText(o, now)}
              {steps.length > 1 && ` · ${s.workflow}`}
            </span>
          </div>
          {o.path ? (
            <>
              <CopyCurl o={o} path={o.path} />
              <Download o={o} path={o.path} />
            </>
          ) : (
            <button type="button" className="btn sm" onClick={() => onFiles(s.id)}>
              Show the files
            </button>
          )}
        </div>
      ))}
      {cores.length > CORES && onAll && (
        <button type="button" className="lnk of-rest" onClick={onAll}>
          {cores.length - CORES} more core{cores.length === CORES + 1 ? '' : 's'}
        </button>
      )}
      {card && rest.files > 0 && (
        <button type="button" className="lnk of-rest" onClick={() => onFiles(first.id)}>
          {cores.length
            ? `${num(rest.files)} more file${rest.files === 1 ? '' : 's'} of ${first.workflow}`
            : `${filesText(rest.files)} of this step, ${bytes(rest.size)}`}
        </button>
      )}
    </div>
  );
}

/** After the name of the tab: how many files, or that they are on their way. */
export function FilesLabel({ outputs, step, now }: { outputs: Output[]; step: Step; now: number }) {
  const waits = outputs.some((o) => o.state === 'pending');
  const failed = outputs.filter((o) => outputState(o, now) === 'failed').length;
  if (waits && !TERMINAL.has(stepKind(step))) return null;
  return (
    <span className="of-n">
      {waits ? 'sending' : num(totals(outputs.filter((o) => isKept(o, now))).files)}
      {failed > 0 && <span className="bad">{failed} not kept</span>}
    </span>
  );
}

/** The button of the list of all files, once there is one or it is told why not. */
export function FilesEntry({
  outputs,
  number,
  on,
  now,
  onToggle,
}: {
  outputs?: PipelineOutputs;
  /** of the pipeline on the page */
  number: number;
  on: boolean;
  now: number;
  onToggle: () => void;
}) {
  if (!outputs) return null;
  const all = [...outputs.steps.values()];
  const kept = totals(all.flatMap((s) => [...s.now, ...s.earlier]).filter((o) => isKept(o, now)));
  const failed = all.flatMap((s) => s.now).filter((o) => outputState(o, now) === 'failed').length;
  // all of them of one run before
  const of = new Set(
    all
      .flatMap((s) => s.now)
      .filter((o) => isKept(o, now))
      .map((o) => o.pipeline_number),
  );
  const from = of.size === 1 && [...of][0];
  if (!on && !kept.files && !failed && !outputs.takenOver.length) return null;
  return (
    <button
      type="button"
      className={'chip tests-entry files-entry' + (on ? ' sel' : '')}
      aria-pressed={on}
      data-testid="files-entry"
      onClick={onToggle}
      title="All files the steps left"
    >
      <Icon name="file" size={14} />
      <b>Files</b>
      {kept.files > 0 ? (
        <>
          {' ' + num(kept.files)}
          <span className="w"> · {bytes(kept.size)}</span>
        </>
      ) : (
        failed > 0 && ` ${failed} not kept`
      )}
      {from && from !== number && ` from #${from}`}
      <Icon name={on ? 'chev-d' : 'chev-r'} size={13} />
    </button>
  );
}
