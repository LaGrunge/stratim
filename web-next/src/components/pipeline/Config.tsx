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

// The config a pipeline ran with, read in place of its overview: its files in
// tabs, each line with an address, and over them what is wrong in the file
// shown. Read only; a secret is there by its name.
import { memo, useEffect, useLayoutEffect, useMemo, useRef, type CSSProperties } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link, useNavigate, useRouter } from '@tanstack/react-router';
import { configQuery } from '../../lib/api/menu';
import type { ConfigFile, PipelineConfig, PipelineErrorView, PipelineSummary } from '../../lib/api/types';
import { useCopy } from '../../lib/clipboard';
import { useShortcuts } from '../../lib/hooks';
import { useLayout } from '../../lib/layout';
import { configLink } from '../../lib/links';
import { errorsIn, fileToShow, tabNames, type ConfigError } from '../../lib/model/config';
import { saveAs } from '../../lib/save';
import { BackButton } from '../Back';
import { Icon } from '../glyphs';
import { Tabs } from '../Tabs';
import { Unread } from '../Unread';
import { Reading } from './configLazy';
import './TextFile.css';
import './Config.css';

export default function Config({
  p,
  file: asked,
  line,
  onClose,
}: {
  p: PipelineSummary;
  file?: string;
  line?: number;
  onClose: () => void;
}) {
  const phone = useLayout() === 'phone';
  const { data: config, error, refetch } = useQuery(configQuery(p));
  const navigate = useNavigate({ from: '/r/$owner/$repo/p/$number' });
  const file = config && fileToShow(config, asked);
  const panel = useRef<HTMLElement>(null);
  useShortcuts({ Escape: onClose });
  // opened from the page it has the focus; loaded with the page it takes it from nobody
  const { over } = useRouter().history.location.state;
  const opened = useRef(over !== undefined).current;
  useEffect(() => {
    if (opened) panel.current?.focus({ preventScroll: true });
  }, [opened]);
  const go = (name: string, line?: number) =>
    void navigate({ search: configLink(p, { file: name, line }).search, replace: true, state: true });
  const names = config ? tabNames(config.files) : [];
  const n = config?.files.length;
  const at = config && file ? config.files.indexOf(file) : -1;
  return (
    <div className="open whole cfg">
      <section className="panel" aria-label="Config" tabIndex={-1} ref={panel} data-testid="config">
        <div className="ph">
          {phone ? <BackButton label="Back to the pipeline" onClick={onClose} /> : <Icon name="file" size={18} />}
          <div className="ti">
            <h2 className="a">Config</h2>
            <div className="s">
              #{p.number}
              {n !== undefined && ` · ${n} file${n === 1 ? '' : 's'}`}
            </div>
          </div>
          {file && <Get file={file} name={names[at]!} small={phone} />}
          {!phone && (
            <button className="btn sm quiet" title="Close" onClick={onClose}>
              <Icon name="x" size={15} />
              <kbd>Esc</kbd>
            </button>
          )}
        </div>
        {error && !config ? (
          <Unread title="The config could not be read." error={error} onRetry={() => void refetch()} />
        ) : !config ? (
          <Reading />
        ) : !n ? (
          <p className="log-none" role="status">
            {p.status === 'created' ? 'The config is still being read.' : `No config is kept of #${p.number}.`}
          </p>
        ) : (
          <>
            <Tabs
              label="Files"
              id="cfg"
              value={String(at)}
              onPick={(i) => go(config.files[Number(i)]!.name)}
              tabs={names.map((name, i) => [String(i), name] as const)}
            />
            <About p={p} config={config} />
            {file ? (
              <File
                key={file.name}
                tab={'cfg-tab-' + at}
                file={file}
                line={file.name === asked ? line : undefined}
                errors={errorsIn(config, p.errors, file.name)}
                wrap={phone}
                focus={opened}
                onLine={(l) => go(file.name, l)}
              />
            ) : (
              <p className="log-none" role="tabpanel" id="cfg-tabpanel" aria-label="Files">
                {asked} is not in the config of #{p.number}.
              </p>
            )}
          </>
        )}
      </section>
    </div>
  );
}

/** Copies the file, or keeps it. */
function Get({ file, name, small }: { file: ConfigFile; name: string; small: boolean }) {
  const { copy, state } = useCopy();
  const s = state(file.name);
  const said = s === 'copied' ? 'Copied' : s && 'Could not copy';
  const cls = 'btn sm quiet' + (small ? ' icon' : '');
  const keep = () => saveAs(name.replaceAll('/', '-'), new Blob([file.data], { type: 'application/yaml' }));
  return (
    <>
      <button className={cls} aria-label="Copy the file" onClick={() => void copy(file.name, file.data)}>
        <Icon name={s === 'copied' ? 'check' : s ? 'x' : 'copy'} size={small ? 17 : 15} />
        {!small && (said ?? 'Copy')}
      </button>
      <button className={cls} aria-label="Download the file" onClick={keep}>
        <Icon name="down" size={small ? 17 : 15} />
        {!small && 'Download'}
      </button>
      <span className="of-said" role="status">
        {said}
      </span>
    </>
  );
}

/** Whether a restart ran with the same, and what of the secrets is here. */
function About({ p, config }: { p: PipelineSummary; config: PipelineConfig }) {
  const was = config.restart_of;
  return (
    <div className="cbar">
      {was && (
        <b>
          {was.same ? 'The same as in ' : 'Differs from '}
          <Link className="lnk" {...configLink({ repo: p.repo, number: was.number })}>
            #{was.number}
          </Link>
        </b>
      )}
      <span>
        Secrets are here by name only, as <span className="mono">from_secret</span>.
      </span>
    </div>
  );
}

function File({
  file,
  tab,
  line,
  errors,
  wrap,
  focus,
  onLine,
}: {
  file: ConfigFile;
  tab: string;
  line?: number;
  errors: ConfigError[];
  wrap: boolean;
  focus: boolean;
  onLine: (n: number | undefined) => void;
}) {
  const box = useRef<HTMLDivElement>(null);
  const lines = useMemo(() => file.data.replace(/\n$/, '').split('\n'), [file]);
  const at = useRef(line);
  // opened at a line, or at the first that is wrong: that one is in view, with what is around it
  useLayoutEffect(() => {
    const el = box.current!;
    const row = el.querySelector<HTMLElement>(`[data-n="${at.current ?? errors[0]?.line}"]`);
    if (row) el.scrollTop = row.offsetTop - el.clientHeight * 0.35;
    // a tab keeps the focus for the arrows
    if (focus && !document.activeElement?.closest('[role=tab]')) el.focus({ preventScroll: true });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const show = (n: number) => {
    onLine(n);
    box.current?.querySelector(`[data-n="${n}"]`)?.scrollIntoView({ block: 'center' });
  };
  const wrong = new Map<number, PipelineErrorView>();
  // of an error and a warning in one line the error, which comes first
  for (const { line, error } of errors) if (!wrong.has(line)) wrong.set(line, error);
  return (
    <div className="cfg-f" role="tabpanel" id="cfg-tabpanel" aria-labelledby={tab}>
      {line !== undefined && line > lines.length && (
        <p className="cfg-no" role="status">
          The file has {lines.length} line{lines.length === 1 ? '' : 's'}.
        </p>
      )}
      {errors.length > 0 && (
        <ul className="cfg-e" data-testid="config-errors">
          {errors.map(({ line: n, error }, i) => (
            <li key={i} className={error.is_warning ? 'warn' : undefined}>
              <button type="button" onClick={() => show(n)}>
                <b>Line {n}:</b> {error.message}
              </button>
            </li>
          ))}
        </ul>
      )}
      <div
        className={'txf-l' + (wrap ? ' wrap' : '')}
        ref={box}
        tabIndex={0}
        role="region"
        aria-label="Lines"
        style={{ '--g': `${String(lines.length).length + 3}ch` } as CSSProperties}
        data-testid="config-lines"
      >
        <ol>
          {lines.map((text, i) => {
            const e = wrong.get(i + 1);
            return (
              <Row
                key={i}
                n={i + 1}
                text={text}
                on={line === i + 1}
                wrong={e && (e.is_warning ? 'warn' : 'bad')}
                onLine={onLine}
              />
            );
          })}
        </ol>
      </div>
    </div>
  );
}

const Row = memo(
  function Row({
    n,
    text,
    on,
    wrong,
    onLine,
  }: {
    n: number;
    text: string;
    on: boolean;
    wrong?: 'bad' | 'warn';
    onLine: (n: number | undefined) => void;
  }) {
    return (
      <li className={'ln' + (on ? ' sel sel-a sel-z' : '') + (wrong ? ' ' + wrong : '')} data-n={n}>
        <button
          type="button"
          className="n"
          title="Link to this line"
          aria-label={`Line ${n}`}
          aria-pressed={on}
          onClick={() => onLine(on ? undefined : n)}
        >
          {n}
        </button>
        <span className="x">{text || ' '}</span>
      </li>
    );
  },
  // onLine is of the file, which has a key
  (a, b) => a.on === b.on && a.wrong === b.wrong && a.text === b.text,
);
