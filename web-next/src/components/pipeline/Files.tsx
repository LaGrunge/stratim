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

// The files the steps left, loaded when they are asked for: the Files tab of a
// step, and the list of all files of a pipeline. An output is a row; it opens
// to its files, whose list is read then, or to what is known of its only one.
import {
  createContext,
  Fragment,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type ReactNode,
} from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link, useRouter } from '@tanstack/react-router';
import { outputsQ } from '../../lib/api/outputs';
import type { Output, OutputFile, PipelineSummary, Step, TakenOver } from '../../lib/api/types';
import {
  baseName,
  bytes,
  curlOf,
  filesText,
  HOUR,
  isKept,
  outputState,
  totals,
  untilText,
  plain,
  type OutputRef,
  type PipelineOutputs,
  type StepOutputs,
} from '../../lib/model/outputs';
import {
  commonDir,
  curlAll,
  fateOf,
  findFiles,
  groupRows,
  outputRows,
  treeOf,
  type Dir,
  mayBeText,
  parseFile,
  parseLine,
} from '../../lib/model/outputFiles';
import { stepKind } from '../../lib/model/pipeline';
import { repoParams } from '../../lib/model/pipelines';
import { num } from '../../lib/model/words';
import { Glyph, Icon } from '../glyphs';
import { lazyPart } from '../lazyPart';
import { Copy, CopyCurl, Download, Path } from './FileParts';
import './Files.css';

const TextFile = lazyPart('The file could not be shown.', () => import('./TextFile'), <div className="of" />);

/** Opens a file to be read in place. */
const OpenFile = createContext<(o: Output, path: string) => void>(() => {});

/** The files, or directories, shown of a list; each press of the button below shows as many more. */
const SHOWN = 100;
/** So few files need no search. */
const FEW = 12;
const TOKEN = 'STRATIM_TOKEN is your access token.';

const plural = (n: number, word: string) => `${num(n)} ${word}${n === 1 ? '' : 's'}`;

// ---------- a file ----------

/** A command to copy. A long word of it, the address, may break after a slash. */
function Command({ text, note }: { text: string; note: string }) {
  return (
    <div className="of-cmd">
      <pre tabIndex={0}>
        {text.split('\n').map((line, i) => (
          <Fragment key={i}>
            {i > 0 && '\n'}
            <Path>{line}</Path>
          </Fragment>
        ))}
      </pre>
      <Copy text={text} label="Copy" />
      <p>{note}</p>
    </div>
  );
}

function FileMore({ o, path, file }: { o: OutputRef; path: string; file?: OutputFile }) {
  return (
    <div className="of-more">
      <Command text={curlOf(o, path, location.origin)} note={TOKEN} />
      {file && (
        <dl>
          <dt>SHA-256</dt>
          <dd className="mono">
            {file.sha256.match(/.{1,16}/g)?.map((x, i) => (
              <Fragment key={i}>
                {i > 0 && <wbr />}
                {x}
              </Fragment>
            ))}
          </dd>
          <dt>Mode</dt>
          <dd className="mono">{file.mode}</dd>
        </dl>
      )}
    </div>
  );
}

/** What is known of a file by its path: its sum and mode once the list is read. */
export function FileDetails({ o, path }: { o: OutputRef; path: string }) {
  const { data } = useQuery(outputsQ.files(o));
  return <FileMore o={o} path={path} file={data?.find((f) => f.path === path)} />;
}

const depthOf = (d: number) => ({ '--d': Math.min(d, 6) }) as CSSProperties;

function FileRow({ o, f, depth, dir }: { o: Output; f: OutputFile; depth: number; dir?: string }) {
  const [open, setOpen] = useState(false);
  const read = useContext(OpenFile);
  const text = mayBeText(f.path);
  return (
    <li className="of-f" style={depthOf(depth)}>
      <div className="of-fr">
        <button
          type="button"
          className={'of-fn' + (text ? ' text' : '')}
          title={text ? 'Read the file' : undefined}
          aria-expanded={text ? undefined : open}
          onClick={() => (text ? read(o, f.path) : setOpen(!open))}
        >
          <Icon name="file" size={14} />
          <span className="mono">
            {dir && (
              <span className="i3">
                <Path>{dir}</Path>
                <wbr />
              </span>
            )}
            <Path>{baseName(f.path)}</Path>
          </span>
        </button>
        <span className="sz">{bytes(f.size)}</span>
        <CopyCurl o={o} path={f.path} icon />
        <Download o={o} path={f.path} icon />
      </div>
      {open && <FileMore o={o} path={f.path} file={f} />}
    </li>
  );
}

// ---------- the files of an output ----------

function DirRow({ o, d, depth }: { o: Output; d: Dir; depth: number }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <li className="of-d" style={depthOf(depth)}>
        <button type="button" aria-expanded={open} onClick={() => setOpen(!open)}>
          <Icon name={open ? 'chev-d' : 'chev-r'} size={14} />
          <span className="mono">
            <Path>{d.name + '/'}</Path>
          </span>
          <span className="n">{plural(d.count, 'file')}</span>
          <span className="sz">{bytes(d.size)}</span>
        </button>
      </li>
      {open && <Inside o={o} d={d} depth={depth + 1} />}
    </>
  );
}

/** What is in a directory: a part of it, and a button for more. */
function Inside({ o, d, depth }: { o: Output; d: Dir; depth: number }) {
  const [shown, setShown] = useState(SHOWN);
  const all = d.dirs.length + d.files.length;
  return (
    <>
      {d.dirs.slice(0, shown).map((c) => (
        <DirRow key={c.path} o={o} d={c} depth={depth} />
      ))}
      {d.files.slice(0, Math.max(0, shown - d.dirs.length)).map((f) => (
        <FileRow key={f.path} o={o} f={f} depth={depth} />
      ))}
      <More shown={shown} all={all} depth={depth} onMore={setShown} />
    </>
  );
}

function More({
  shown,
  all,
  depth,
  onMore,
}: {
  shown: number;
  all: number;
  depth: number;
  onMore: (n: number) => void;
}) {
  if (all <= shown) return null;
  return (
    <li className="of-all" style={depthOf(depth)}>
      <button type="button" className="btn sm quiet" onClick={() => onMore(shown + SHOWN)}>
        Show {num(Math.min(SHOWN, all - shown))} more of {num(all)}
      </button>
    </li>
  );
}

function FileList({ o }: { o: Output }) {
  const { data: files, error, refetch } = useQuery(outputsQ.files(o));
  const [text, setText] = useState('');
  const [largest, setLargest] = useState(false);
  const [shown, setShown] = useState(SHOWN);
  const common = useMemo(() => commonDir(files ?? []), [files]);
  const root = useMemo(() => treeOf(files ?? [], common), [files, common]);
  const found = useMemo(
    () => (text.trim() || largest ? findFiles(files ?? [], text, largest) : undefined),
    [files, text, largest],
  );
  if (!files)
    return error ? (
      <p className="of-none" role="alert">
        The files could not be read: {error.message}{' '}
        <button type="button" className="btn sm" onClick={() => void refetch()}>
          Try again
        </button>
      </p>
    ) : (
      <p className="of-none">Reading the list of files…</p>
    );
  // it was deleted since
  if (!files.length) return <p className="of-none">The files are not there any more.</p>;
  const sum = found && totalsOf(found);
  const find = (t: string) => {
    setText(t);
    setShown(SHOWN);
  };
  return (
    <div className="of-files">
      {files.length > FEW && (
        <div className="of-bar">
          <label className="grep">
            <Icon name="search" size={14} />
            <input
              placeholder={`Find in ${plural(files.length, 'file')}`}
              value={text}
              onChange={(e) => find(e.target.value)}
              aria-label="Find a file by its path"
              spellCheck={false}
            />
            {text && (
              <button type="button" className="x" aria-label="Clear" onClick={() => find('')}>
                <Icon name="x" size={14} />
              </button>
            )}
          </label>
          <Pick
            label="Order"
            value={largest ? 'size' : 'name'}
            options={[
              ['name', root.dirs.length ? 'Directories' : 'By name'],
              ['size', 'Largest'],
            ]}
            onPick={(v) => setLargest(v === 'size')}
          />
          <span className="i3 cnt" role="status">
            {text.trim() && sum && `${plural(sum.count, 'file')}, ${bytes(sum.size)}`}
          </span>
        </div>
      )}
      {found?.length === 0 ? (
        <p className="of-none">No file has this in its path.</p>
      ) : (
        <ul>
          {found ? (
            <>
              {found.slice(0, shown).map((f) => (
                <FileRow
                  key={f.path}
                  o={o}
                  f={f}
                  depth={0}
                  dir={f.path.slice(common.length, f.path.length - baseName(f.path).length)}
                />
              ))}
              <More shown={shown} all={found.length} depth={0} onMore={setShown} />
            </>
          ) : (
            <Inside o={o} d={root} depth={0} />
          )}
        </ul>
      )}
    </div>
  );
}

const totalsOf = (files: OutputFile[]) => ({ count: files.length, size: files.reduce((n, f) => n + f.size, 0) });

/** One of a few, side by side, as the lines of the log have it. */
function Pick<T extends string>({
  label,
  value,
  options,
  onPick,
}: {
  label: string;
  value: T;
  options: readonly (readonly [T, ReactNode])[];
  onPick: (v: T) => void;
}) {
  return (
    <div className="seg" role="group" aria-label={label}>
      {options.map(([v, text]) => (
        <button
          key={v}
          type="button"
          className={v === value ? 'on' : undefined}
          aria-pressed={v === value}
          onClick={() => onPick(v)}
        >
          {text}
        </button>
      ))}
    </div>
  );
}

// ---------- an output ----------

function OutputSection({
  o,
  step,
  now,
  first,
  head,
  onLog,
}: {
  o: Output;
  step: Step;
  now: number;
  /** open from the start */
  first?: boolean;
  /** instead of its name */
  head?: ReactNode;
  onLog: () => void;
}) {
  const [open, setOpen] = useState(!!first);
  const [all, setAll] = useState(false);
  const read = useContext(OpenFile);
  const state = outputState(o, now);
  const { data: files } = useQuery({ ...outputsQ.files(o), enabled: open && state === 'kept' && !o.path });
  const dir = useMemo(() => commonDir(files ?? []), [files]);
  if (state !== 'kept') {
    const fate = fateOf(o, step, now);
    return (
      <section className="of-o no" data-state={state}>
        <div className="of-h">
          <div className="t">
            <div className="a">{head ?? o.name}</div>
            <div className="s">
              <b className={fate.bad ? 'bad' : undefined}>{fate.word}</b>
              <span>
                <Path>{fate.text}</Path>
              </span>
            </div>
          </div>
          {(state === 'empty' || state === 'failed') && (
            <button
              type="button"
              className="btn sm"
              title="The last lines of the log tell what became of the outputs"
              onClick={onLog}
            >
              See the log
            </button>
          )}
        </div>
      </section>
    );
  }
  return (
    <section className="of-o" data-state={state}>
      <div className="of-h">
        <button type="button" className="of-tg" aria-expanded={open} onClick={() => setOpen(!open)}>
          <span className="chev">
            <Icon name={open ? 'chev-d' : 'chev-r'} size={16} />
          </span>
          <span className="t">
            <span className="a">{head ?? o.name}</span>
            <span className="s">
              {o.path ? (
                <span className="mono">
                  <Path>{o.path}</Path>
                </span>
              ) : (
                <>
                  {filesText(o.file_count)}
                  {dir && (
                    <>
                      {' in '}
                      <span className="mono">
                        <Path>{dir}</Path>
                      </span>
                    </>
                  )}
                </>
              )}
            </span>
          </span>
          <span className="m">
            <b>{bytes(o.size)}</b>
            <span>{untilText(o, now)}</span>
          </span>
        </button>
        {o.path ? (
          <div className="of-acts">
            {mayBeText(o.path) && (
              <button type="button" className="btn sm of-read" onClick={() => read(o, o.path!)}>
                Open
              </button>
            )}
            <CopyCurl o={o} path={o.path} />
            <Download o={o} path={o.path} />
          </div>
        ) : (
          <div className="of-acts many">
            <button
              type="button"
              className={'btn sm' + (open && all ? ' on' : '')}
              aria-expanded={open && all}
              title="The command that gets all files"
              onClick={() => {
                setAll(!(open && all));
                setOpen(true);
              }}
            >
              <Icon name="down" size={15} />
              <span>Get all {num(o.file_count)}</span>
            </button>
          </div>
        )}
      </div>
      {o.reason && (
        <p className="of-left">
          Left out: <Path>{o.reason}</Path>
        </p>
      )}
      {open &&
        (o.path ? (
          <FileDetails o={o} path={o.path} />
        ) : (
          <>
            {all && (
              <div className="of-more of-get">
                <Command
                  text={curlAll(o, location.origin)}
                  note={`Gets all files into the same directories. Needs jq. ${TOKEN}`}
                />
              </div>
            )}
            <FileList o={o} />
          </>
        ))}
    </section>
  );
}

// ---------- the tab of a step ----------

/** The file an address asks for: only one that is in the list of its output is read. */
function useAsked(file: string | undefined, { now: last, earlier }: StepOutputs, step: Step, now: number) {
  const ref = file ? parseFile(file) : undefined;
  const its = ref && [...last, ...earlier].find((o) => o.attempt === ref.attempt && o.name === ref.name);
  const o = its && isKept(its, now) ? its : undefined;
  const list = useQuery({ ...outputsQ.files(o ?? { step_id: 0, attempt: 0, name: '' }), enabled: !!o && !o.path });
  const path = ref?.path ?? '';
  if (!file) return { path };
  if (o && (o.path ? o.path === path : list.data?.some((f) => f.path === path))) return { o, path };
  if (o && !o.path && !list.data)
    return list.error
      ? { path, error: true, note: 'The file could not be read: ' + list.error.message }
      : { path, note: 'Reading the list of files…' };
  if (its && !o) {
    const { word, text } = fateOf(its, step, now);
    return { path, error: its.state !== 'pending', note: `${its.name}/${plain(path)}: ${word}. ${text}` };
  }
  return { path, error: true, note: 'No such file' + (ref ? `: ${plain(ref.name)}/${plain(path)}` : '') + '.' };
}

export function FilesTab({
  outputs,
  step,
  now: told,
  onLog,
  file,
  line,
  onFile,
  onLine,
  wrap,
  onWrap,
}: {
  outputs: StepOutputs;
  step: Step;
  now: number;
  onLog: () => void;
  /** the file that is read, as the address has it (fileParam) */
  file?: string;
  line?: string;
  /** undefined: to the list again */
  onFile: (o: OutputRef | undefined, path?: string) => void;
  onLine: (n: number | undefined) => void;
  wrap: boolean;
  onWrap: (on: boolean) => void;
}) {
  // the clock of the page stands once nothing runs, but a file that is read may expire
  const [later, setLater] = useState(0);
  const now = Math.max(told, later);
  // the only one with files is open; one opened stays so when others come
  const kept = outputs.now.filter((o) => isKept(o, now));
  const asked = useAsked(file, outputs, step, now);
  const shown = asked.o;
  const term = shown?.expires_at;
  useEffect(() => {
    const ms = term ? Date.parse(term) - Date.now() : Infinity;
    // nobody has it open for days, and a timer cannot wait for weeks
    if (ms > 24 * HOUR) return;
    const t = setTimeout(() => setLater(Date.now()), ms + 1);
    return () => clearTimeout(t);
  }, [term]);
  const { history } = useRouter();
  /** opened from the list: that is the page before it, whatever line was picked since */
  const here = useRef(false);
  if (!file) here.current = false;
  const list = (
    <div className="of" data-testid="files-tab" hidden={!!shown}>
      {asked.note && (
        <p className="of-none" role={asked.error ? 'alert' : 'status'}>
          {asked.note}
        </p>
      )}
      {outputs.now.map((o) => (
        <OutputSection
          key={`${o.attempt} ${o.name} ${o.state}`}
          o={o}
          step={step}
          now={now}
          first={kept.length === 1}
          onLog={onLog}
        />
      ))}
      {[...new Set(outputs.earlier.map((o) => o.attempt))].map((n) => (
        <Earlier
          key={n}
          attempt={n}
          outputs={outputs.earlier.filter((o) => o.attempt === n)}
          step={step}
          now={now}
          onLog={onLog}
        />
      ))}
    </div>
  );
  return (
    <OpenFile
      value={(o, path) => {
        here.current = true;
        onFile(o, path);
      }}
    >
      {list}
      {shown && (
        <TextFile
          key={file}
          o={shown}
          path={asked.path}
          attempts={Math.max(step.attempts ?? 1, ...[...outputs.now, ...outputs.earlier].map((o) => o.attempt))}
          ranIn={step.ran_in}
          line={parseLine(line)}
          onLine={onLine}
          wrap={wrap}
          onWrap={onWrap}
          onClose={() => (here.current ? history.back() : onFile(undefined))}
        />
      )}
    </OpenFile>
  );
}

/** What an attempt kept before its agent was lost. */
function Earlier({
  attempt,
  outputs,
  step,
  now,
  onLog,
}: {
  attempt: number;
  outputs: Output[];
  step: Step;
  now: number;
  onLog: () => void;
}) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" className="of-early" aria-expanded={open} onClick={() => setOpen(!open)}>
        <Icon name={open ? 'chev-d' : 'chev-r'} size={14} /> Attempt {attempt} kept {filesText(totals(outputs).files)}
      </button>
      {open && outputs.map((o) => <OutputSection key={o.name} o={o} step={step} now={now} onLog={onLog} />)}
    </>
  );
}

// ---------- the files of the whole pipeline ----------

const failed = (s: Step) => ['fail', 'killed'].includes(stepKind(s));
type Show = 'kept' | 'failed' | 'not';

export function AllFiles({
  p,
  outputs,
  now,
  onStep,
  onFile,
  onClose,
}: {
  p: PipelineSummary;
  outputs: PipelineOutputs;
  now: number;
  onStep: (s: Step) => void;
  onFile: (o: OutputRef, path: string) => void;
  onClose: () => void;
}) {
  const rows = useMemo(() => outputRows(outputs, p), [outputs, p]);
  const [picked, setPicked] = useState<Show>();
  const [by, setBy] = useState<'output' | 'workflow'>('output');
  const [text, setText] = useState('');
  const kept = rows.filter((r) => isKept(r.o, now));
  const of: Record<Show, typeof rows> = {
    kept,
    failed: kept.filter((r) => failed(r.s)),
    not: rows.filter((r) => outputState(r.o, now) === 'failed'),
  };
  // nothing was kept: why not comes first
  const show = picked ?? (!kept.length && of.not.length ? 'not' : 'kept');
  const t = text.trim().toLowerCase();
  const has = (...words: (string | undefined)[]) => words.join(' ').toLowerCase().includes(t);
  const groups = groupRows(
    of[show].filter((r) => has(r.o.name, r.s.workflow, r.s.name, r.o.path)),
    by,
  );
  const taken = show === 'kept' ? outputs.takenOver.filter((w) => has(w.workflow)) : [];
  return (
    <OpenFile value={onFile}>
      <div className="of-page" data-testid="all-files">
        <div className="of-top">
          <h2>Files</h2>
          <label className="grep">
            <Icon name="search" size={14} />
            <input
              placeholder="Find an output or a step"
              value={text}
              onChange={(e) => setText(e.target.value)}
              aria-label="Find an output or a step"
              spellCheck={false}
            />
          </label>
          <Pick
            label="Show"
            value={show}
            options={[
              ['kept', <Counted text="All" n={of.kept.length} />],
              ['failed', <Counted text="Failed steps" n={of.failed.length} />],
              ['not', <Counted text="Not kept" n={of.not.length} />],
            ]}
            onPick={setPicked}
          />
          <Pick
            label="Group"
            value={by}
            options={[
              ['output', 'By output'],
              ['workflow', 'By workflow'],
            ]}
            onPick={setBy}
          />
          <button type="button" className="btn sm quiet bk" onClick={onClose}>
            <Icon name="x" size={15} />
            Close
          </button>
        </div>
        {groups.map((g) => {
          const sum = totals(g.rows.map((r) => r.o));
          return (
            <section key={g.name} className="of-g">
              <h3>
                {g.name}{' '}
                <span>
                  {show === 'not' ? plural(g.rows.length, 'output') : `${filesText(sum.files)}, ${bytes(sum.size)}`}
                </span>
              </h3>
              <div className="of card">
                {g.rows.map(({ o, s }) => (
                  <OutputSection
                    key={`${s.id} ${o.attempt} ${o.name}`}
                    o={o}
                    step={s}
                    now={now}
                    onLog={() => onStep(s)}
                    head={
                      <span className="of-st">
                        <Glyph kind={stepKind(s)} size={12} />
                        <span>
                          {by === 'workflow' ? (
                            <>
                              <b>{o.name}</b> <span className="i2">{s.name}</span>
                            </>
                          ) : (
                            `${s.workflow} › ${s.name}`
                          )}
                          {o.earlier && <span className="i3"> attempt {o.attempt}</span>}
                        </span>
                      </span>
                    }
                  />
                ))}
              </div>
            </section>
          );
        })}
        {taken.length > 0 && <Taken workflows={taken} repo={p.repo} />}
        {!groups.length && !taken.length && (
          <p className="of-none">
            {t ? 'No output or step has this in its name. Open an output to find a file in it.' : 'No files here.'}
          </p>
        )}
      </div>
    </OpenFile>
  );
}

const Counted = ({ text, n }: { text: string; n: number }) => (
  <>
    {text} <span className="i3">{num(n)}</span>
  </>
);

/** The workflows a restart did not run again: their files are where they ran. */
function Taken({ workflows, repo }: { workflows: TakenOver[]; repo: string }) {
  return (
    <section className="of-g" data-testid="taken-over">
      <h3>
        Of the workflows that did not run again <span>in the pipelines they ran in</span>
      </h3>
      <div className="of card">
        {workflows.map((w) => (
          <Link
            key={w.workflow_id}
            className="of-w"
            to="/r/$owner/$repo/p/$number"
            params={{ ...repoParams(repo), number: String(w.pipeline_number) }}
            search={{ view: 'files' }}
          >
            <b>{w.workflow}</b>
            <span>
              {filesText(w.file_count)}, {bytes(w.size)}
            </span>
            <span className="to">
              #{w.pipeline_number} <Icon name="chev-r" size={14} />
            </span>
          </Link>
        ))}
      </div>
    </section>
  );
}
