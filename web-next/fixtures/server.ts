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

// A tiny fixture server of API v2 for web-next: the user's repositories,
// pipelines, summaries, explain, log windows and meta, and /api/v2/events
// with a scripted live pipeline. Lets the budgets be measured without a
// Stratim server.
//
//   node fixtures/server.ts                 # API on :8787 (pnpm dev proxies to it)
//   node fixtures/server.ts --static dist-fixtures   # also serves the fixture build (budget tests)
//
// Options in the environment: PORT, LIVE_TICK_MS (how often the live pipeline
// moves on), NO_CAUSE=1 (summaries without the G2 step causes).
// POST /__fixture/reset starts again, with ?live=0 the live pipeline stands; POST /__fixture/create?repo= adds a
// pipeline (pipeline.created, then pipeline.started a second later);
// POST /__fixture/after?step= sends the event that the after of a step began;
// POST /__fixture/groups?step=&log=&pending=&exit=&cause=&line= gives a step a log with groups (GroupsMode in groups.ts);
// POST /__fixture/delete-log?step=&by= has somebody delete the log of a step, with its event;
// POST /__fixture/cut breaks the event streams off;
// POST /__fixture/canceled?by=user|token|step|newer has #4502 canceled so, and POST /__fixture/config-error warns #4509 of
// a key of its config that is none, or has the one of ?number= fail by a config that is no YAML, with its event;
// POST /__fixture/many-repos gives the user 240 repositories more;
// POST /__fixture/workflow-errors gives errors to the workflows of #4509, or with ?steps=0 of #4502, none of whose steps failed;
// POST /__fixture/finishing has #4519 canceled while its agents still run its finishing steps;
// POST /__fixture/waits has #4524 wait for agents, with ?now=taken one takes its first workflow, with ?now=lost
// that one ended and nothing runs;
// POST /__fixture/pulls?crowd=190 opens as many more
// pull requests (200 in all) until a reset; POST /__fixture/merge?number=
// merges one, with its event, and POST /__fixture/touch?number= sends the
// event alone; POST /__fixture/stats?mode= sets
// how far the statistics are counted, or makes them fail, and
// POST /__fixture/team?mode=&changed=1&history=1 has other people and pull requests (TeamMode in team.ts), and
// sends the events of what changed;
// POST /__fixture/flakes?mode= what the flakes tell (FlakesMode),
// POST /__fixture/run?mode= how a start by hand goes (RunMode in run.ts),
// POST /__fixture/heads?mode=&owner= how the branches and the crons stand (HeadsMode), and who broke those that are red,
// POST /__fixture/secrets?mode=&external=&unsure=&gone=&made=&events= the secrets (SecretsMode), what others do,
// POST /__fixture/tokens?mode=&as=&docs=&calls= the tokens of the user (TokensMode),
// POST /__fixture/login?out=1&csrf=&forges=1|2|0|down&who=down nobody signed in, and the logins of the server,
// POST /__fixture/agents?mode=&gone=&silent=&heard=&busy=&idle=&renamed=&only=&other=&far=&matrix=&labels=&off= what agents there are (AgentsMode),
// and what became of one by its id
// POST /__fixture/queue?mode=&paused=&skew= what the queue of the server holds (QueueMode),
// POST /__fixture/forges?mode=&gone=&client= the forges of the server (ForgesMode), and what others do,
// POST /__fixture/repository?state=&as=&off=&private=&last= how the repositories stand with the forge (setRepository),
// POST /__fixture/people?mode=&gone=&org=&admin=&open=&answers=&refuses=&running= the users, organizations and repositories of
// the server (PeopleMode), and what others do,
// POST /__fixture/settings?mode=&org=&repo=&timeout=&agents=&trackers=&own= who asks for the settings, and what is set (SettingsMode),
// POST /__fixture/restarts adds pipelines that failed, for the plans of their restarts, and POST /__fixture/plan?number=
// changes that of one (restart.ts),
// POST /__fixture/rights?mode= what the user may do: push, pull, asking (told once the summary was read twice) or
// away (the forge does not tell). whoami
// tells a CSRF token, as for a session cookie: a POST without it is refused
// (403).
import { createHash } from 'node:crypto';
import { createServer, type IncomingMessage, type ServerResponse } from 'node:http';
import { readFile, stat } from 'node:fs/promises';
import { extname, join, normalize, resolve, sep } from 'node:path';
import { gzipSync } from 'node:zlib';
import type { LogWindow, PipelineEvent, PipelineSummary, SettingsPatch, Step } from '../src/lib/api/types.ts';
import { agentsApi, agentsDown, agentsV2, orgApi, setAgents, type AgentsMode } from './agents.ts';
import { putFirstInQueue, queueDown, queueV2, setPausedInQueue, setQueue, type QueueMode } from './queue.ts';
import { forgesApi, forgesDown, forgesV2, setForges, type ForgesMode } from './forges.ts';
import {
  cancelOfOrg,
  dropOrg,
  handOver,
  peopleChange,
  peopleDown,
  peopleV2,
  setPeople,
  usersApi,
  type Answer,
  type PeopleMode,
} from './people.ts';
import { registriesApi, registriesDown, registriesV2, setRegistries, type RegistriesMode } from './registries.ts';
import { hasDocs, ownNow, resetOwn, setTokens, signedAs, tokensApi, type TokensMode } from './tokens.ts';
import {
  cancelOf,
  contentsOf,
  forgeRepos,
  idOf,
  badgeSVG,
  isOff,
  nameNow,
  repositoryApi,
  setRepository,
  standsOf,
} from './repository.ts';
import { secretsApi, secretsDown, secretsV2, setSecrets, type SecretsMode } from './secrets.ts';
import {
  buildErrored,
  buildPipeline,
  ERRORED_ID,
  WARNED_ID,
  STEPS_AND_ERROR_ID,
  STEPS_AND_ERROR_MESSAGE,
  WARNED_MESSAGE,
  explainOf,
  GO_FAILED,
  GO_PACKAGE,
  lineOf,
  stylesOf,
  logs,
  logSpec,
  type LogSpec,
  MTR_CAUSE_TITLE,
  REPO_ID,
  SHAPES,
  ticketsOf,
} from './data.ts';
import { setGroups, type GroupsMode } from './groups.ts';
import { buildLight, LIGHTS, ME, REPOS, STR_REPO, type Light } from './history.ts';
import { canceledBy, CONFIG_ERROR, CONFIG_WARNING, configOf } from './config.ts';
import { cronHeads, cronsApi, cronsV2, setCrons, type CronsMode } from './crons.ts';
import { headList, repoStates, setHeads, withMoves, type HeadsMode } from './heads.ts';
import { endPull, pullDetail, pullList, reopenPulls, setCrowd } from './pulls.ts';
import { outputFile, outputPage, outputsPage, outputText } from './outputs.ts';
import { CHANGED, peopleList, PICTURES, setTeam, teamPulls } from './team.ts';
import { first, lose, queue, take } from './waits.ts';
import { branchList, givenVariables, runMode, deployPreview, runPreview, setRun, type RunMode } from './run.ts';
import { failedPipelines, movePlan, planOf, resetPlans } from './restart.ts';
import { statsReport, statsSteps, type StatsMode } from './stats.ts';
import {
  changeSettings,
  isServerAdmin,
  mayHaveAgents,
  overridesOf,
  PUBLIC_KEY,
  settingsName,
  orgList,
  ORGS,
  OTHER,
  FAR,
  orgOf,
  setSettings,
  settingsMode,
  settingsOf,
  settingsSchema,
  type SettingsMode,
} from './settings.ts';
import { isDay } from '../src/lib/format.ts';
import { flakeFailures, flakeLog, flakesReport, flakyBrief, flakyStep, type FlakesMode } from './flakes.ts';

const PORT = Number(process.env.PORT ?? 8787);
const TICK = Number(process.env.LIVE_TICK_MS ?? 400);
const NO_CAUSE = process.env.NO_CAUSE === '1';
/** With --static: the root path a production build is served under, as the Go server would ("" or e.g. /ci). */
const ROOT_PATH = process.env.ROOT_PATH;
const staticIdx = process.argv.indexOf('--static');
const STATIC = staticIdx > 0 ? resolve(process.argv[staticIdx + 1] ?? 'dist') : undefined;

const EPOCH = 1_793_934_000_000_000;
let nextId = EPOCH + 1;
const events: { ev: PipelineEvent; data: string }[] = [];
/** The open event streams, each with the filter of its query. */
const clients = new Map<ServerResponse, (ev: PipelineEvent) => boolean>();
const pipelines = new Map<number, PipelineSummary>();
const LIVE_ID = 9119;
/** The CSRF token whoami tells, as the server does for a session cookie. */
const CSRF = 'fixture-csrf-token';
/** Nobody is signed in (out=1), whoami fails (who=down), how many forges there are: POST /__fixture/login, one user and one forge until then. */
let login = new URLSearchParams();
/** Another for each session: POST /__fixture/login?csrf=. */
const csrf = () => login.get('csrf') ?? CSRF;
/** How far the statistics are counted: POST /__fixture/stats?mode=month|days|week|none|empty|quiet|error, whole until then. */
let statsMode: StatsMode = 'whole';
/** The outputs cannot be read: POST /__fixture/outputs?fail=1. */
let outputsFail = false;
/** What the user may do in the repositories: POST /__fixture/rights?mode=push|pull|asking|away, all until then. */
let rightsMode = 'admin';
let rightsAsked = 0;
/** What the flakes tell (FlakesMode): POST /__fixture/flakes?mode=, whole until then. */
let flakesMode: FlakesMode = 'whole';
/** The time they are told at: that of the reset, so that the runs of today stay where they are. */
let flakesNow = Date.now();
/** Idempotency-Key → the pipeline its restart made. */
const restarts = new Map<string, number>();

function init() {
  const now = Date.now();
  logs.clear();
  deleted.clear();
  pipelines.clear();
  restarts.clear();
  resetPlans();
  setCrowd(0);
  login = new URLSearchParams();
  reopenPulls();
  setTeam(new URLSearchParams());
  setCrons('few');
  setSettings('admin');
  setAgents('few');
  setSecrets('many');
  setQueue('few');
  setRegistries('few');
  setTokens('few');
  setForges('few');
  setRepository({});
  setPeople('some');
  statsMode = 'whole';
  setHeads('whole');
  setRun('whole');
  outputsFail = false;
  rightsMode = 'admin';
  rightsAsked = 0;
  flakesMode = 'whole';
  flakesNow = Date.now();
  for (const shape of SHAPES) pipelines.set(shape.id, buildPipeline(shape, now));
  for (const l of LIGHTS) pipelines.set(l.id, buildLight(l, now));
  pipelines.set(ERRORED_ID, buildErrored(now));
  const both = pipelines.get(STEPS_AND_ERROR_ID)!;
  both.error = STEPS_AND_ERROR_MESSAGE;
  both.errors_total = 1;
  both.errors = [{ type: 'generic', message: STEPS_AND_ERROR_MESSAGE }];
  const warned = pipelines.get(WARNED_ID)!;
  warned.warnings = 1;
  warned.errors = [
    {
      type: 'bad_habit',
      message: WARNED_MESSAGE,
      is_warning: true,
      file: 'build',
      field: 'steps.build',
    },
  ];
  givenVariables(pipelines.values());
  created = 0;
  startLive(now);
}

// ---------- the live pipeline: every TICK one workflow's step ends and the next starts ----------
let liveTimer: ReturnType<typeof setInterval> | undefined;
let tickN = 0;
/** The tick on which rocky9-arm64's running step fails; its cause comes 700 ms later. */
const FAIL_TICK = 3;

function startLive(now: number) {
  clearInterval(liveTimer);
  tickN = 0;
  const p = pipelines.get(LIVE_ID)!;
  p.status = 'running';
  delete p.finished_at;
  p.started_at = new Date(now - 25 * 60_000).toISOString();
  p.created_at = new Date(now - 26 * 60_000).toISOString();
  p.eta_s = 25 * 60;
  p.workflows.forEach((w, wi) => {
    const done = 8 + ((wi * 5) % 14);
    w.status = 'running';
    w.started_at = new Date(now - 25 * 60_000 + wi * 7000).toISOString();
    delete w.finished_at;
    w.steps.forEach((s, si) => {
      delete s.cause;
      delete s.attempts;
      s.exit_code = si < done ? 0 : undefined;
      if (si < done) {
        s.status = 'success';
      } else if (si === done) {
        s.status = 'running';
        s.started_at = new Date(now - (20 + si) * 1000).toISOString();
        delete s.finished_at;
        delete s.duration_s;
      } else {
        s.status = 'pending';
        delete s.started_at;
        delete s.finished_at;
        delete s.duration_s;
      }
    });
  });
  p.event_id = nextId - 1;
  liveTimer = setInterval(tick, TICK);
}

function emit(p: PipelineSummary, type: string, severity: string, extra: Partial<PipelineEvent>, summary: string) {
  const ev: PipelineEvent = {
    v: 1,
    id: nextId++,
    type,
    severity,
    ts: new Date().toISOString().replace(/\.\d{3}Z$/, 'Z'),
    repo_id: p.repo_id,
    repo: p.repo,
    pipeline_id: p.id,
    pipeline_number: p.number,
    branch: p.branch,
    pull: p.trigger === 'pull_request' ? Number(p.pull_request) : undefined,
    status: p.status,
    summary,
    ...extra,
  };
  p.event_id = ev.id;
  send_(ev);
}

/** The logs somebody deleted, by step. */
const deleted = new Map<number, { deleted: true; deleted_by: string; deleted_at: string }>();

function deleteLog(id: number, by: string) {
  deleted.set(id, { deleted: true, deleted_by: by, deleted_at: new Date().toISOString() });
  for (const p of pipelines.values())
    for (const w of p.workflows)
      for (const s of w.steps)
        if (s.id === id)
          emit(
            p,
            'step.log_deleted',
            'notice',
            { workflow: w.name, workflow_id: w.id, step: s.name, step_id: id, status: s.status },
            `#${p.number} ${w.name}/${s.name}: its log was deleted`,
          );
}

/** The event of a pull request of the engine's repository. */
function pullEvent(number: number, state: string) {
  const { repo, repo_id } = pipelines.get(LIVE_ID)!;
  send_({
    v: 1,
    id: nextId++,
    type: 'pr.updated',
    severity: 'notice',
    ts: new Date().toISOString().replace(/\.\d{3}Z$/, 'Z'),
    repo_id,
    repo,
    pipeline_id: 0,
    pipeline_number: 0,
    pull: number,
    status: state,
    summary: `pull request #${number} changed: ${state}`,
  });
}

function send_(ev: PipelineEvent) {
  const data = JSON.stringify(ev);
  events.push({ ev, data });
  if (events.length > 10_000) events.shift();
  const frame = `id: ${ev.id}\nevent: ${ev.type}\ndata: ${data}\n\n`;
  for (const [c, f] of clients) if (f(ev)) c.write(frame);
}

function stepEvent(p: PipelineSummary, s: Step, type: string, severity: string, extra: Partial<PipelineEvent> = {}) {
  emit(
    p,
    type,
    severity,
    {
      workflow: s.workflow,
      workflow_id: s.workflow_id,
      step: s.name,
      step_id: s.id,
      status: s.status,
      ...extra,
    },
    `#${p.number} ${s.workflow}/${s.name} ${s.status}`,
  );
}

function tick() {
  const p = pipelines.get(LIVE_ID)!;
  const wi = tickN % p.workflows.length;
  tickN++;
  const w = p.workflows[wi]!;
  const i = w.steps.findIndex((s) => s.status === 'running');
  if (i < 0) {
    if (p.workflows.every((x) => !x.steps.some((s) => s.status === 'running' || s.status === 'pending'))) {
      clearInterval(liveTimer);
      p.status = p.workflows.some((x) => x.status === 'failure') ? 'failure' : 'success';
      p.finished_at = new Date().toISOString();
      emit(
        p,
        'pipeline.finished',
        p.status === 'success' ? 'notice' : 'error',
        { status: p.status },
        `#${p.number} ${p.status}`,
      );
    }
    return;
  }
  const s = w.steps[i]!;
  const now = Date.now();
  const d = Math.max(1, Math.round((now - Date.parse(s.started_at ?? new Date(now).toISOString())) / 1000));
  s.finished_at = new Date(now).toISOString();
  s.duration_s = d;
  if (tickN === FAIL_TICK * p.workflows.length + 2 && w.name === 'rocky9-arm64') {
    // the scripted failure: the step fails at once, its cause follows
    s.status = 'failure';
    s.exit_code = 1;
    logs.set(s.id, {
      ...logSpec('mtr: columnstore/bugfixes', d),
      lines: 21_950,
      causeLine: 18_402,
      cause: { kind: 'mtr', title: MTR_CAUSE_TITLE, line: 18_402, confidence: 'high', untrusted: true },
    });
    stepEvent(p, s, 'step.failed', 'error', { exit_code: 1, duration_s: d });
    const failed = s;
    setTimeout(() => {
      const cause = explainOf(failed).causes[0];
      if (!NO_CAUSE) failed.cause = { ...cause!, excerpt: undefined };
      stepEvent(p, failed, 'step.explained', 'error', { cause });
    }, 700);
  } else {
    s.status = 'success';
    s.exit_code = 0;
    stepEvent(p, s, 'step.finished', 'info', { exit_code: 0, duration_s: d });
  }
  const n = w.steps[i + 1];
  if (n) {
    n.status = 'running';
    n.started_at = new Date(now).toISOString();
    stepEvent(p, n, 'step.started', 'debug');
  } else {
    w.status = w.steps.some((x) => x.status === 'failure') ? 'failure' : 'success';
    w.finished_at = new Date(now).toISOString();
    emit(
      p,
      'workflow.finished',
      'notice',
      { workflow: w.name, workflow_id: w.id, status: w.status },
      `${w.name} ${w.status}`,
    );
  }
}

// ---------- HTTP ----------
/**
 * The pictures of the fixture's people, as a forge tells them: drawn here for
 * three of them; denis's does not load (the page draws his initials), the
 * bot has none.
 */
const AVATARS: Record<string, string | null> = {
  [ME]: '#71bae9',
  anna: '#f2a4c8',
  rsergeev: '#9ae0c0',
  denis: null,
  ...PICTURES,
};

function avatarURL(req: IncomingMessage, login: string): string | undefined {
  if (!(login in AVATARS)) return undefined;
  return `http://${req.headers.host ?? '127.0.0.1'}/__fixture/avatar/${AVATARS[login] ? login : 'missing-' + login}.svg`;
}

/** Each view with an author gets its picture, as the server's views carry it. */
function withAvatars(req: IncomingMessage, v: unknown): unknown {
  if (Array.isArray(v)) return v.map((x) => withAvatars(req, x));
  if (!v || typeof v !== 'object') return v;
  const o: Record<string, unknown> = {};
  for (const [k, x] of Object.entries(v)) o[k] = withAvatars(req, x);
  if (typeof o.author === 'string' && o.author_avatar === undefined) {
    const a = avatarURL(req, o.author);
    if (a) o.author_avatar = a;
  }
  return o;
}

/** A drawn picture of a person: a head and shoulders on their colour. */
function avatarSVG(res: ServerResponse, name: string) {
  const login = name.replace(/\.svg$/, '');
  const color = AVATARS[login];
  if (!color) {
    res.writeHead(404).end();
    return;
  }
  res.writeHead(200, { 'Content-Type': 'image/svg+xml', 'Cache-Control': 'max-age=3600' });
  res.end(
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><rect width="40" height="40" fill="${color}"/>` +
      `<circle cx="20" cy="16" r="7" fill="#0f0f14" fill-opacity=".55"/>` +
      `<path d="M7 40c1-8 6-12 13-12s12 4 13 12z" fill="#0f0f14" fill-opacity=".55"/></svg>`,
  );
}

function send(
  req: IncomingMessage,
  res: ServerResponse,
  status: number,
  body: unknown,
  headers: Record<string, string> = {},
) {
  const asOf = (body as { event_id?: number } | null)?.event_id;
  if (asOf !== undefined && status === 200 && req.method === 'GET') {
    // as the server: the tag does not change with the event, which the header tells with a 304 too
    const same = JSON.stringify(body, (k, v: unknown) => (k === 'event_id' || k === 'eta_s' ? undefined : v));
    const tag = `W/"${createHash('sha1').update(same).digest('hex')}"`;
    headers = { ETag: tag, 'X-Stratim-Event-ID': String(asOf), ...headers };
    if (req.headers['if-none-match'] === tag) {
      res.writeHead(304, { 'Cache-Control': 'private, no-cache', ...headers }).end();
      return;
    }
  }
  let data: Buffer = Buffer.from(JSON.stringify(withAvatars(req, body)));
  const h: Record<string, string> = {
    'Content-Type': 'application/json; charset=utf-8',
    'Cache-Control': 'private, no-cache',
    'X-Stratim-API-Stability': 'unstable',
    ...headers,
  };
  if ((req.headers['accept-encoding'] ?? '').includes('gzip') && data.length > 1024) {
    data = gzipSync(data, { level: 1 });
    h['Content-Encoding'] = 'gzip';
  }
  res.writeHead(status, h);
  res.end(data);
}

const notFound = (req: IncomingMessage, res: ServerResponse) =>
  send(req, res, 404, { error: { code: 'not_found', message: 'not found' } });

function stepById(id: number): Step | undefined {
  for (const p of pipelines.values()) for (const w of p.workflows) for (const s of w.steps) if (s.id === id) return s;
  return undefined;
}

function rights(): PipelineSummary['rights'] {
  const told = rightsMode === 'asking' ? rightsAsked++ > 0 : rightsMode !== 'away';
  if (!told) return { pull: true, push: false, admin: false, state: 'stale', told_at: iso(Date.now() - 3600_000) };
  return { pull: true, push: rightsMode !== 'pull', admin: rightsMode === 'admin', state: 'fresh' };
}

function summary(of: PipelineSummary): PipelineSummary {
  const p = { ...of, tickets: ticketsOf(of.title, of.source_branch ?? of.branch), rights: rights() } as PipelineSummary;
  p.may_restart = p.rights.push === true;
  p.may_deploy = p.may_restart && p.repo_id === REPO_ID && !p.from_fork && p.status === 'success';
  if (!NO_CAUSE) return p;
  return {
    ...p,
    workflows: p.workflows.map((w) => ({ ...w, steps: w.steps.map(({ cause: _c, ...s }) => s) })),
  };
}

function view(p: PipelineSummary) {
  // a list row tells error and warnings, not the errors
  const { workflows: _w, event_id: _e, rights: _r, errors: _x, errors_total: _t, ...rest } = p;
  const all = p.workflows.flatMap((w) => w.steps);
  const failed = all.filter((s) => s.status === 'failure');
  return {
    ...rest,
    steps_total: all.filter((s) => s.status !== 'skipped').length,
    steps_ok: all.filter((s) => s.status === 'success').length,
    steps_failed: failed.length,
    // G2: each failed step with its first cause
    failed_steps: failed.slice(0, 5).map(({ cause, ...s }) => (cause && !NO_CAUSE ? { ...s, cause } : s)),
  };
}

const MAX_GREP_SCAN = 400_000;

function logWindow(step: Step, u: URL): LogWindow {
  const spec = logs.get(step.id)!;
  const lines = Math.min(500, Math.max(1, Number(u.searchParams.get('lines') ?? 100)));
  const maxBytes = Math.min(1_048_576, Math.max(256, Number(u.searchParams.get('max_bytes') ?? 8192)));
  const around = u.searchParams.get('around');
  const grep = u.searchParams.get('grep');
  const re = regexOf(u.searchParams.get('regex'), u.searchParams.get('ignore_case') === 'true');
  let from = Number(u.searchParams.get('from') ?? 1);
  if (from < 0) from = Math.max(1, spec.lines + from + 1);
  let center: number | undefined;
  if (around) {
    center = around === 'cause' ? (spec.causeLine ?? spec.lines) : Number(around.replace('line:', ''));
    from = Math.max(1, center - Math.floor(lines / 2));
  }
  const out: LogWindow = { step_id: step.id, step_status: step.status, lines: [], eof: false, untrusted: true };
  if (center) out.around = center;
  let bytes = 0;
  let n = Math.max(1, from);
  const ic = u.searchParams.get('ignore_case') === 'true';
  const needle = grep ? (ic ? grep.toLowerCase() : grep) : '';
  let scanned = 0;
  for (; n <= spec.lines && out.lines.length < lines; n++) {
    const l = lineOf(spec, n);
    if (needle || re) {
      if (++scanned > MAX_GREP_SCAN) {
        out.stopped_by = 'timeout';
        out.next_from = n;
        return out;
      }
      if (re ? !re.test(l.text) : !(ic ? l.text.toLowerCase() : l.text).includes(needle)) continue;
      l.match = true;
    }
    bytes += l.text.length + 32;
    if (bytes > maxBytes) {
      out.stopped_by = 'max_bytes';
      break;
    }
    const s = u.searchParams.get('styles') === '1' ? stylesOf(spec, l) : undefined;
    out.lines.push(s ? { ...l, s } : l);
  }
  if (n > spec.lines) out.eof = true;
  else {
    out.next_from = n;
    out.stopped_by ??= 'lines';
  }
  return out;
}

/** The regex of a log window, as RE2 reads it (a leading (?i) is the i flag); throws on a bad one. */
function regexOf(raw: string | null, ignoreCase: boolean): RegExp | undefined {
  if (raw === null) return undefined;
  let src = raw;
  let flags = ignoreCase ? 'i' : '';
  if (src.startsWith('(?i)')) {
    src = src.slice(4);
    flags = 'i';
  }
  try {
    return new RegExp(src, flags);
  } catch (e) {
    throw new BadParam('regex', 'regex: error parsing regexp: ' + (e instanceof Error ? e.message : String(e)));
  }
}

class BadParam extends Error {
  readonly param: string;
  constructor(param: string, message: string) {
    super(message);
    this.param = param;
  }
}

const SEVERITIES = ['debug', 'info', 'notice', 'warning', 'error'];

/** A repository by full name or id, as the server takes it. */
/** A repository by id or by its name in any case, as the server finds it. */
function repoOf(v: string): string | undefined {
  const moved = idOf(v);
  if (moved !== undefined) return moved ? Object.keys(REPOS).find((name) => REPOS[name] === moved) : undefined;
  for (const [name, id] of Object.entries(REPOS))
    if (v.toLowerCase() === name.toLowerCase() || v === String(id)) return name;
  return undefined;
}

function events_(req: IncomingMessage, res: ServerResponse, u: URL) {
  const repoParam = u.searchParams.get('repo');
  const repo = repoParam ? repoOf(repoParam) : undefined;
  if (repoParam && !repo) return notFound(req, res);
  const min = SEVERITIES.indexOf(u.searchParams.get('min_severity') ?? 'notice');
  if (min < 0) return send(req, res, 400, { error: { code: 'invalid_param', message: 'min_severity' } });
  // focus_pipeline: that pipeline's events at debug, the others at min_severity
  const focus = Number(u.searchParams.get('focus_pipeline') ?? 0);
  const wanted = (ev: PipelineEvent) =>
    (!repo || ev.repo === repo) && (ev.pipeline_id === focus || SEVERITIES.indexOf(ev.severity) >= min);
  res.writeHead(200, {
    'Content-Type': 'text/event-stream',
    'Cache-Control': 'no-store',
    Connection: 'keep-alive',
    'X-Accel-Buffering': 'no',
  });
  const cursorRaw = (req.headers['last-event-id'] as string | undefined) ?? u.searchParams.get('since') ?? '';
  const head = nextId - 1;
  const oldest = events[0]?.ev.id ?? head;
  const cursor = !cursorRaw ? undefined : cursorRaw === 'oldest' ? oldest - 1 : Number(cursorRaw);
  const reset =
    cursor !== undefined && (!Number.isFinite(cursor) || cursor > head || (cursor < oldest - 1 && events.length > 0));
  // as the server: hello's id is where the stream goes on from, the cursor
  // given when its events are replayed, else the newest event
  const resume = cursor === undefined || reset ? head : cursor;
  res.write('retry: 3000\n\n');
  res.write(
    `id: ${resume}\nevent: hello\ndata: ${JSON.stringify({ v: 1, server: 'fixture', epoch: EPOCH, head, oldest })}\n\n`,
  );
  if (reset) {
    res.write(`event: reset\ndata: ${JSON.stringify({ v: 1, reason: 'expired', epoch: EPOCH, head, oldest })}\n\n`);
  } else if (cursor !== undefined) {
    for (const { ev, data } of events)
      if (ev.id > cursor && wanted(ev)) res.write(`id: ${ev.id}\nevent: ${ev.type}\ndata: ${data}\n\n`);
  }
  clients.set(res, wanted);
  // no id: a ping leaves the cursor at the last event written
  const ping = setInterval(() => res.write(': ping\n\n'), 15_000);
  req.on('close', () => {
    clearInterval(ping);
    clients.delete(res);
  });
}

const TRIGGERS = [
  'push',
  'pull_request',
  'pull_request_closed',
  'pull_request_metadata',
  'tag',
  'release',
  'deployment',
  'cron',
  'manual',
];

/** GET /api/v2/pipelines: repo, status and event repeat; number with one repo is that pipeline only. */
function list(req: IncomingMessage, res: ServerResponse, u: URL) {
  const q = u.searchParams;
  const bad = (param: string) =>
    send(req, res, 400, { error: { code: 'invalid_param', message: `invalid ${param}`, param } });
  const all_ = (k: string) =>
    q
      .getAll(k)
      .flatMap((v) => v.split(','))
      .filter(Boolean);
  const repoParams = all_('repo');
  if (!repoParams.length) return bad('repo');
  const repos = new Set<string>();
  for (const r of repoParams) {
    const name = repoOf(r);
    if (!name) return notFound(req, res);
    repos.add(name);
  }
  const statuses = new Set(all_('status'));
  const triggers = new Set(all_('event'));
  for (const t of triggers) if (!TRIGGERS.includes(t)) return bad('event');
  const branch = q.get('branch') ?? '';
  const contains = (q.get('branch_contains') ?? '').trim().toLowerCase();
  const author = q.get('author') ?? '';
  const pr = q.get('pull_request') ?? '';
  const number = q.get('number');
  if (number !== null && (repos.size !== 1 || !/^\d+$/.test(number))) return bad('number');
  const limit = Math.min(100, Math.max(1, Number(q.get('limit') ?? 20) || 20));
  const offset = Number(q.get('cursor') ?? 0) || 0;
  const all = [...pipelines.values()]
    .filter(
      (p) =>
        repos.has(p.repo) &&
        (number === null || p.number === Number(number)) &&
        (!statuses.size || statuses.has(p.status)) &&
        (!triggers.size || triggers.has(p.trigger)) &&
        (!branch || p.branch === branch) &&
        (!contains ||
          ((p.trigger.startsWith('pull_request') ? p.source_branch : p.branch) ?? '')
            .toLowerCase()
            .includes(contains)) &&
        (!author || p.author === author) &&
        (!pr || p.pull_request === pr),
    )
    .sort((a, b) => Date.parse(b.created_at ?? '') - Date.parse(a.created_at ?? '') || b.id - a.id);
  const items = all.slice(offset, offset + limit).map(view);
  const next = offset + limit < all.length ? String(offset + limit) : undefined;
  return send(req, res, 200, { items, next_cursor: next, event_id: nextId - 1 });
}

/** The default branch of each fixture repository. */
const DEFAULT_BRANCHES: Record<string, string> = { [STR_REPO]: 'main' };

/** Repositories without a pipeline (/__fixture/many-repos). */
let crowd: [string, number][] = [];

/** GET /api/v2/repos: the user's repositories, the one of the newest pipeline first. */
function repos(req: IncomingMessage, res: ServerResponse, u: URL) {
  const limitRaw = u.searchParams.get('limit');
  const limit = limitRaw === null ? 50 : Number(limitRaw);
  if (!Number.isInteger(limit) || limit < 1 || limit > 200)
    return send(req, res, 400, { error: { code: 'invalid_request', message: 'limit: want 1 to 200', param: 'limit' } });
  const newest = new Map<string, number>();
  for (const p of pipelines.values()) newest.set(p.repo, Math.max(newest.get(p.repo) ?? 0, p.id));
  // one asked for by name is told turned off too, and how it stands with the forge
  const asked = u.searchParams.getAll('repo');
  const others = crowd.filter(([name]) => asked.includes(name));
  const named = asked.filter((r) => !others.some(([name]) => name === r)).map(repoOf);
  if (named.includes(undefined)) return notFound(req, res);
  const mode = settingsMode();
  const items = Object.entries(REPOS)
    .filter(([name, id]) => (asked.length ? named.includes(name) : idOf(String(id)) && !isOff(id)))
    .concat(asked.length ? others : crowd)
    .sort(([a], [b]) => (newest.get(b) ?? 0) - (newest.get(a) ?? 0) || a.localeCompare(b))
    .slice(0, limit)
    .map(([is, id]) => {
      const full_name = nameNow(id) ?? is;
      const [owner, name] = full_name.split('/') as [string, string];
      const push = mode !== 'reader';
      return {
        id,
        full_name,
        owner,
        name,
        default_branch: DEFAULT_BRANCHES[is] ?? 'stable-23.10',
        forge_url: 'https://github.com/' + full_name,
        active: !isOff(id),
        org_id: orgOf(is)?.id ?? 99,
        rights: {
          pull: true,
          push,
          admin: push && mode !== 'asking' && mode !== 'writer',
          state: mode === 'asking' ? 'stale' : 'fresh',
        },
        ...(named.length ? standsOf(id, push) : { private: false }),
      };
    });
  return send(req, res, 200, { items });
}

/** POST /__fixture/create?repo=: a new pipeline, queued, then running a second later. */
let created = 0;
function create(u: URL): PipelineSummary {
  const repo = repoOf(u.searchParams.get('repo') ?? STR_REPO) ?? STR_REPO;
  const top = Math.max(...[...pipelines.values()].filter((p) => p.repo === repo).map((p) => p.number));
  const l: Light = {
    id: 30_000 + created++,
    number: top + 1,
    repo,
    title: 'feat(web-next): the pipelines list, live (U1)',
    author: ME,
    trigger: 'push',
    branch: 'main',
    status: 'pending',
    ago: 0,
    dur: 12 * 60,
    workflows: ['ci'],
    steps: ['clone', 'deps', 'lint', 'build', 'test', 'publish'],
  };
  const p = buildLight(l, Date.now());
  pipelines.set(p.id, p);
  emit(p, 'pipeline.created', 'notice', { status: p.status }, `#${p.number} created`);
  setTimeout(() => {
    p.status = 'running';
    p.started_at = new Date().toISOString().replace(/\.\d{3}Z$/, 'Z');
    const w = p.workflows[0]!;
    w.status = 'running';
    w.steps[0]!.status = 'running';
    w.steps[0]!.started_at = p.started_at;
    emit(p, 'pipeline.started', 'notice', { status: p.status }, `#${p.number} started`);
  }, 1000);
  return p;
}

// ---------- restart and cancel ----------
const iso = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');

/** A POST the server would not take: without the CSRF token of the session. */
function refused(req: IncomingMessage, res: ServerResponse): boolean {
  if (req.headers['x-csrf-token'] !== csrf()) {
    // as the server: 403 would say that the user has no right
    res.writeHead(401).end();
    return true;
  }
  return false;
}

async function body(req: IncomingMessage): Promise<Record<string, unknown>> {
  let raw = '';
  for await (const chunk of req) raw += String(chunk);
  try {
    return raw ? (JSON.parse(raw) as Record<string, unknown>) : {};
  } catch {
    return {};
  }
}

/** The new pipeline of a restart: the same commit, its steps waiting; queued, then running a second later. */
function restartOf(src: PipelineSummary, failedOnly: boolean): PipelineSummary {
  const id = 40_000 + created++;
  const number = Math.max(...[...pipelines.values()].filter((p) => p.repo === src.repo).map((p) => p.number)) + 1;
  const now = Date.now();
  let seq = 0;
  const workflows = src.workflows.map((w, wi) => {
    // restart failed: the workflows that passed are not run again
    const keep = failedOnly && !w.steps.some((s) => ['failure', 'killed', 'error'].includes(s.status));
    return {
      id: id * 10 + wi,
      pid: w.pid,
      name: w.name,
      status: keep ? 'skipped' : 'pending',
      steps: w.steps.map((s) => {
        const step: Step = {
          id: id * 1000 + seq++,
          pid: s.pid,
          name: s.name,
          workflow_id: id * 10 + wi,
          workflow: w.name,
          status: keep ? 'skipped' : 'pending',
        };
        logs.set(step.id, logSpec(s.name, s.duration_s ?? 60));
        return step;
      }),
    };
  });
  const p: PipelineSummary = {
    ...src,
    id,
    number,
    status: 'pending',
    created_at: iso(now),
    started_at: undefined,
    finished_at: undefined,
    eta_s: undefined,
    steps_total: 0,
    steps_ok: 0,
    steps_failed: 0,
    failed_steps: undefined,
    url: src.url.replace(/\/\d+$/, '/' + number),
    workflows,
  };
  pipelines.set(id, p);
  emit(p, 'pipeline.created', 'notice', { status: p.status }, `#${p.number} created`);
  setTimeout(() => {
    p.status = 'running';
    p.started_at = iso(Date.now());
    const w = p.workflows.find((x) => x.status === 'pending');
    if (w) {
      w.status = 'running';
      w.started_at = p.started_at;
      w.steps[0]!.status = 'running';
      w.steps[0]!.started_at = p.started_at;
    }
    emit(p, 'pipeline.started', 'notice', { status: p.status }, `#${p.number} started`);
  }, 1000);
  return p;
}

async function restart(req: IncomingMessage, res: ServerResponse, src: PipelineSummary) {
  if (refused(req, res)) return;
  const b = await body(req);
  const key = req.headers['idempotency-key'] as string | undefined;
  const again = key ? pipelines.get(restarts.get(key) ?? 0) : undefined;
  if (again) return send(req, res, 201, { ...summary(again), event_id: nextId - 1 }, { 'Idempotent-Replayed': 'true' });
  if (['pending', 'running', 'blocked'].includes(src.status))
    return send(req, res, 409, { error: { code: 'conflict', message: 'the pipeline has not finished' } });
  const plan = planOf(src);
  if (b.plan_key && plan && b.plan_key !== plan.key)
    return send(req, res, 409, {
      error: { code: 'conflict', message: 'the restart would not do what the plan told: it changed', plan },
    });
  const p = restartOf(src, b.failed_only === true);
  if (key) restarts.set(key, p.id);
  return send(req, res, 201, { ...summary(p), event_id: nextId - 1 });
}

/** Approve: the steps wait for agents, and run a second later; decline: nothing runs. The user is ME. */
function decide(req: IncomingMessage, res: ServerResponse, p: PipelineSummary, approve: boolean) {
  if (refused(req, res)) return;
  if (rightsMode === 'pull')
    return send(req, res, 403, { error: { code: 'forbidden', message: 'needs push access to the repo' } });
  const by = p.approval?.by;
  if (p.status !== 'blocked')
    return send(req, res, 409, {
      error: {
        code: 'conflict',
        message: `the pipeline does not wait for an approval: ${by ? `${by} ${p.status === 'declined' ? 'declined' : 'approved'} it already` : `it is ${p.status}`}`,
      },
    });
  p.status = approve ? 'pending' : 'declined';
  if (p.approval) p.approval = { ...p.approval, by: ME, at: iso(Date.now()) };
  for (const w of p.workflows) {
    w.status = p.status;
    for (const s of w.steps) s.status = p.status;
  }
  if (!approve) {
    emit(p, 'pipeline.finished', 'warning', { status: p.status }, `#${p.number} declined`);
    return send(req, res, 200, { ...summary(p), event_id: nextId - 1 });
  }
  emit(p, 'pipeline.approved', 'notice', { status: p.status }, `#${p.number} approved`);
  setTimeout(() => {
    if (pipelines.get(p.id) !== p) return; // reset since
    p.status = 'running';
    p.started_at = iso(Date.now());
    const w = p.workflows[0]!;
    w.status = w.steps[0]!.status = 'running';
    w.started_at = w.steps[0]!.started_at = p.started_at;
    emit(p, 'pipeline.started', 'notice', { status: p.status }, `#${p.number} started`);
  }, 1000);
  return send(req, res, 200, { ...summary(p), event_id: nextId - 1 });
}

/** Puts what waits of a pipeline first in the queue. */
function prioritize(req: IncomingMessage, res: ServerResponse, p: PipelineSummary) {
  if (refused(req, res)) return;
  if (!isServerAdmin())
    return send(req, res, 403, { error: { code: 'forbidden', message: 'needs an admin of the server' } });
  const moved = p.workflows.filter((w) => w.status === 'pending').length;
  first(p);
  if (moved) return send(req, res, 200, { moved });
  return send(req, res, 409, { error: { code: 'conflict', message: 'nothing of the pipeline waits in the queue' } });
}

/** A file to keep. */
function file(res: ServerResponse, name: string, data: string) {
  res.writeHead(200, {
    'Content-Type': 'application/octet-stream',
    'Content-Disposition': `attachment; filename*=UTF-8''${encodeURIComponent(name)}`,
  });
  res.end(data);
}

/** Cancel: the running steps are killed, the waiting ones skipped, the pipeline killed. */
async function cancel(req: IncomingMessage, res: ServerResponse, p: PipelineSummary) {
  if (refused(req, res)) return;
  const { again } = await body(req);
  // its agent ends the finishing steps, and tells so a moment later
  if (again && p.status === 'killed' && p.workflows.some((w) => w.stopping)) {
    setTimeout(() => {
      for (const w of p.workflows.filter((w) => w.stopping)) {
        w.status = 'killed';
        w.finished_at = iso(Date.now());
        delete w.stopping;
        for (const s of w.steps) if (s.status === 'running') s.status = 'killed';
        emit(p, 'workflow.finished', 'info', { workflow_id: w.id, status: 'killed' }, `${w.name} killed`);
      }
    }, 500);
    return send(req, res, 200, summary(p));
  }
  if (!['pending', 'running', 'blocked'].includes(p.status))
    return send(req, res, 409, { error: { code: 'conflict', message: 'the pipeline has already finished' } });
  if (p.id === LIVE_ID) clearInterval(liveTimer);
  const now = iso(Date.now());
  for (const w of p.workflows) {
    for (const s of w.steps) {
      if (s.status === 'running') {
        s.status = 'killed';
        s.finished_at = now;
        s.exit_code = 137;
        s.duration_s = Math.max(0, Math.round((Date.now() - Date.parse(s.started_at ?? now)) / 1000));
      } else if (s.status === 'pending' || s.status === 'blocked') s.status = 'skipped';
    }
    if (['pending', 'running', 'blocked'].includes(w.status)) {
      w.status = 'killed';
      w.finished_at = now;
    }
  }
  p.status = 'killed';
  p.finished_at = now;
  p.canceled = canceledBy('user');
  delete p.eta_s;
  emit(p, 'pipeline.finished', 'warning', { status: p.status }, `#${p.number} killed`);
  return send(req, res, 200, { ...summary(p), event_id: nextId - 1 });
}

/** The branches of a repository, what a start by hand would run, and the start. */
async function run(req: IncomingMessage, res: ServerResponse, repoId: string, what: string) {
  const repo = repoOf(repoId);
  if (!repo) return notFound(req, res);
  const error = (status: number, code: string, message: string) => send(req, res, status, { error: { code, message } });
  const defaultBranch = DEFAULT_BRANCHES[repo] ?? 'stable-23.10';
  if (what !== 'branches' && refused(req, res)) return;
  const asked = await body(req);
  const mode = runMode();
  if (mode === 'denied') return error(403, 'forbidden', 'starting a pipeline needs push access to the repo');
  if (mode === 'slow') await new Promise((done) => setTimeout(done, 5000));
  if (mode === 'down') return error(503, 'unavailable', 'the forge did not answer as it should: try again');
  if (what === 'branches') return send(req, res, 200, branchList(defaultBranch));
  const deploy = asked.deploy as { pipeline: number } | undefined;
  const of = deploy && [...pipelines.values()].find((x) => x.repo === repo && x.number === deploy.pipeline);
  if (deploy && !of) return error(400, 'invalid_request', `deploy: there is no pipeline #${deploy.pipeline}`);
  if (of && mode === 'no-deploys') return error(409, 'conflict', 'the repo does not allow deployments');
  if (of?.from_fork)
    return error(409, 'conflict', `#${of.number} is of a fork: a pipeline of a fork cannot be deployed`);
  if (of && of.status !== 'success')
    return error(409, 'conflict', `#${of.number} did not pass: only a pipeline that passed can be deployed`);
  const p = of ? deployPreview(of, asked) : runPreview(repo, defaultBranch, asked);
  if (!p) return error(400, 'invalid_request', `branch: there is no ${String(asked.branch)}`);
  if (what === 'pipelines/preview') return send(req, res, 200, p);
  const key = req.headers['idempotency-key'] as string | undefined;
  const again = key ? pipelines.get(restarts.get(key) ?? 0) : undefined;
  if (again) return send(req, res, 201, { ...summary(again), event_id: nextId - 1 }, { 'Idempotent-Replayed': 'true' });
  if (mode === 'refused' || !p.starts) return error(409, 'conflict', `no workflow of ${p.branch} would run`);
  const made = create(new URL('http://fixture/?repo=' + repo));
  made.trigger = of ? 'deployment' : 'manual';
  if (of) made.deploy = asked.deploy as PipelineSummary['deploy'];
  made.branch = p.branch;
  made.title = of ? of.title : asked.message ? String(asked.message) : made.title;
  made.variables = asked.variables as Record<string, string> | undefined;
  if (key) restarts.set(key, made.id);
  return send(req, res, 201, { ...summary(made), event_id: nextId - 1 });
}

async function api(req: IncomingMessage, res: ServerResponse, u: URL) {
  const path = u.pathname;
  let m: RegExpExecArray | null;
  if (login.has('out') && path !== '/api/forges') {
    if (path.startsWith('/api/v2/'))
      return send(req, res, 401, { error: { code: 'unauthorized', message: 'sign in' } });
    return void res.writeHead(401).end('User not authorized');
  }
  if (login.get('who') === 'down' && path === '/api/v2/whoami')
    return void res.writeHead(502, { 'Content-Type': 'text/html' }).end('<h1>Bad Gateway</h1>');
  const canceled =
    (m = /^\/api\/v2\/pipelines\/(\d+)\/cancel$/.exec(path)) && (cancelOf(Number(m[1])) ?? cancelOfOrg(Number(m[1])));
  if (canceled === 200) return send(req, res, 200, {});
  if (canceled)
    return send(req, res, canceled, {
      error: {
        code: 'conflict',
        message: 'the pipeline is created: only a pending, running or blocked pipeline can be canceled',
      },
    });
  if (
    req.method === 'POST' &&
    (m = /^\/api\/v2\/pipelines\/(\d+)\/(restart|cancel|approve|decline|prioritize)$/.exec(path))
  ) {
    // one that only the queue has
    if (
      m[2] === 'prioritize' &&
      isServerAdmin() &&
      req.headers['x-csrf-token'] === csrf() &&
      putFirstInQueue(Number(m[1]))
    )
      return send(req, res, 200, { moved: 1 });
    const p = pipelines.get(Number(m[1]));
    if (!p) return notFound(req, res);
    if (m[2] === 'prioritize') return prioritize(req, res, p);
    if (m[2] === 'approve' || m[2] === 'decline') return decide(req, res, p, m[2] === 'approve');
    return m[2] === 'restart' ? restart(req, res, p) : cancel(req, res, p);
  }
  if ((m = /^\/api\/queue\/(pause|resume)$/.exec(path))) {
    const no =
      req.headers['x-csrf-token'] !== csrf() ? 401 : settingsMode() === 'refused' || !isServerAdmin() ? 403 : 0;
    if (!no) setPausedInQueue(m[1] === 'pause');
    return void res.writeHead(no || 204).end();
  }
  if ((m = /^\/api\/v2\/repos\/(\d+)\/(branches|pipelines|pipelines\/preview)$/.exec(path)))
    return run(req, res, m[1]!, m[2]!);
  if ((m = /^\/api\/v2\/repos\/(\d+)\/crons(?:\/(\d+|preview))?$/.exec(path))) {
    const repo = repoOf(m[1]!);
    if (!repo) return notFound(req, res);
    const read = req.method === 'GET';
    if (!read && refused(req, res)) return;
    const asked = read ? {} : await body(req);
    // as of a start by hand, the forge may be slow, or silent
    if (m[2] === 'preview' && !asked.schedule_only) {
      if (runMode() === 'slow') await new Promise((done) => setTimeout(done, 5000));
      if (runMode() === 'down')
        return send(req, res, 503, {
          error: { code: 'unavailable', message: 'the forge did not answer as it should: try again' },
        });
    }
    const a = cronsV2(req.method!, m[2] ?? '', DEFAULT_BRANCHES[repo] ?? 'stable-23.10', asked);
    return send(req, res, a.status, a.body ?? {});
  }
  if ((m = /^\/api\/v2\/repos\/(\d+)\/contents$/.exec(path))) return send(req, res, 200, contentsOf(Number(m[1])));
  if (
    path === '/api/user/repos' ||
    path === '/api/user/repos/refresh' ||
    /^\/api\/repos(\/\d+(\/(repair|chown|move))?)?$/.test(path)
  ) {
    if (req.method !== 'GET' && req.headers['x-csrf-token'] !== csrf())
      return void res.writeHead(401).end('Unauthorized');
    if (path === '/api/user/repos') return send(req, res, 200, forgeRepos());
    if (path === '/api/user/repos/refresh') return send(req, res, 200, 'Ok');
    const a = repositoryApi(req.method!, path, u.searchParams);
    return typeof a.body === 'object'
      ? send(req, res, a.status, a.body)
      : void res.writeHead(a.status, { 'Content-Type': 'text/plain' }).end(a.body);
  }
  if ((m = /^\/api\/v2\/repos\/(\d+)\/(secrets|registries)$/.exec(path))) {
    if (!settingsName('repo', Number(m[1]))) return notFound(req, res);
    if (settingsMode() === 'reader')
      return send(req, res, 403, { error: { code: 'forbidden', message: `the ${m[2]} need push access to the repo` } });
    if (m[2] === 'secrets' ? secretsDown() : registriesDown())
      return send(req, res, 503, { error: { code: 'unavailable', message: 'the store does not answer' } });
    return send(req, res, 200, (m[2] === 'secrets' ? secretsV2 : registriesV2)(Number(m[1])));
  }
  if ((m = /^\/api\/v2\/bot-tokens(?:\/(\d+)(?:\/(renew|calls))?)?$/.exec(path))) {
    const read = req.method === 'GET';
    if (!read && refused(req, res)) return;
    const asked = read ? {} : await body(req);
    const a = tokensApi(req.method!, m[1] ? Number(m[1]) : undefined, m[2], u.searchParams, asked);
    return a.status === 204 ? void res.writeHead(204).end() : send(req, res, a.status, a.body ?? {});
  }
  if (path === '/api/user/token' && req.method !== 'GET') {
    if (req.headers['x-csrf-token'] !== csrf()) return void res.writeHead(401).end('Unauthorized');
    if (req.method === 'DELETE') resetOwn();
    return void res.writeHead(200, { 'Content-Type': 'text/plain; charset=utf-8' }).end(ownNow());
  }
  if ((m = /^\/api\/v2\/(?:orgs\/(\d+)\/)?agents$/.exec(path))) {
    const org = m[1] === undefined ? undefined : Number(m[1]);
    if (org === undefined ? !isServerAdmin() : settingsMode() === 'reader')
      return send(req, res, 403, { error: { code: 'forbidden', message: 'only an admin sees the agents' } });
    if (org !== undefined && !mayHaveAgents()) return notFound(req, res);
    if (agentsDown())
      return send(req, res, 503, { error: { code: 'unavailable', message: 'the store does not answer' } });
    return send(req, res, 200, agentsV2(org === undefined ? 'server' : 'org', org ?? 0));
  }
  if (
    (m =
      /^\/api\/(?:orgs\/(\d+)\/)?agents(?:\/(\d+))?$/.exec(path) ??
      (req.method === 'DELETE' ? null : /^\/api\/orgs\/(\d+)$/.exec(path)))
  ) {
    const read = req.method === 'GET';
    const say = (status: number, text: string) =>
      void res.writeHead(status, { 'Content-Type': 'text/plain' }).end(text);
    if (!read && req.headers['x-csrf-token'] !== csrf()) return say(401, 'Unauthorized');
    if (settingsMode() === 'refused' && !read) return say(403, 'User not authorized');
    const asked = read || req.method === 'DELETE' ? {} : await body(req);
    const [, org, id] = m;
    const a = path.includes('/agents')
      ? agentsApi(req.method!, org ? 'org' : 'server', Number(org ?? 0), id ? Number(id) : undefined, asked)
      : orgApi(req.method!, Number(org), asked);
    if (typeof a.body === 'object') return send(req, res, a.status, a.body);
    return say(a.status, String(a.body ?? ''));
  }
  if (path === '/api/v2/forges') {
    if (!isServerAdmin()) return send(req, res, 403, { error: { code: 'forbidden', message: 'only an admin' } });
    if (forgesDown())
      return send(req, res, 503, { error: { code: 'unavailable', message: 'the store does not answer' } });
    return send(req, res, 200, forgesV2());
  }
  // those of the page of the login
  if (path === '/api/forges' && login.size) {
    const many = login.get('forges') ?? '1';
    if (many === 'down') return void res.writeHead(500).end('Error getting forge list. the store does not answer');
    const forges = [
      { id: 1, type: 'github', url: 'https://github.com', client: '' },
      { id: 2, type: 'gitea', url: 'http://gitea:3000', oauth_host: 'https://git.example.com', client: '' },
    ];
    return send(req, res, 200, forges.slice(0, Number(many)));
  }
  if ((m = /^\/api\/forges(?:\/(\d+))?$/.exec(path))) {
    const read = req.method === 'GET';
    const say = (status: number, text: string) =>
      void res.writeHead(status, { 'Content-Type': 'text/plain' }).end(text);
    if (!read && req.headers['x-csrf-token'] !== csrf()) return say(401, 'Unauthorized');
    if (settingsMode() === 'refused' && !read) return say(403, 'User not authorized');
    const a = forgesApi(req.method!, m[1] ? Number(m[1]) : undefined, read ? {} : await body(req));
    return typeof a.body === 'object' ? send(req, res, a.status, a.body) : say(a.status, String(a.body ?? ''));
  }
  if ((m = /^\/api\/v2\/(users(?:\/\d+\/contents)?|orgs\/\d+\/contents|server\/(?:orgs|repos))$/.exec(path))) {
    if (!isServerAdmin())
      return send(req, res, 403, { error: { code: 'forbidden', message: 'only an admin of the server may do that' } });
    if (peopleDown())
      return send(req, res, 503, { error: { code: 'unavailable', message: 'the store does not answer' } });
    const is = peopleV2(m[1]!);
    return is ? send(req, res, 200, is) : notFound(req, res);
  }
  if (
    req.method !== 'GET' &&
    (m = /^\/api\/(?:users(?:\/([^/]+)(\/token)?)?|orgs\/(\d+)|v2\/repos\/(\d+)\/acts-as)$/.exec(path))
  ) {
    const [, login = '', token, org, repo] = m;
    const asked = req.method === 'DELETE' ? {} : await body(req);
    const signed = req.headers['x-csrf-token'] === csrf();
    const a: Answer = signed
      ? await peopleChange(() =>
          org
            ? dropOrg(Number(org))
            : repo
              ? handOver(Number(repo), Number(asked.user_id))
              : usersApi(req.method!, decodeURIComponent(login), !!token, u.searchParams, asked),
        )
      : { status: 401, body: 'Unauthorized' };
    // as of a proxy; a socket that is closed the browser would ask anew by itself
    if (!a.status) return void res.writeHead(504, { 'Content-Type': 'text/html' }).end('<html>');
    if (typeof a.body === 'object') return send(req, res, a.status, a.body);
    return void res.writeHead(a.status, { 'Content-Type': 'text/plain' }).end(a.body as string | undefined);
  }
  if ((m = /^\/api\/(?:(repo|org)s\/(\d+)\/)?(secrets|registries)(?:\/([^/]+))?$/.exec(path))) {
    const read = req.method === 'GET';
    const level = (m[1] ?? 'server') as 'repo' | 'org' | 'server';
    const say = (status: number, text: string) =>
      void res.writeHead(status, { 'Content-Type': 'text/plain' }).end(text);
    if (!read && req.headers['x-csrf-token'] !== csrf()) return say(401, 'Unauthorized');
    if (settingsMode() === 'refused' && !read) return say(403, 'User not authorized');
    const name = m[4] === undefined ? undefined : decodeURIComponent(m[4]);
    const page = Number(u.searchParams.get('page') ?? 1);
    const api = m[3] === 'secrets' ? secretsApi : registriesApi;
    const a = api(req.method!, level, Number(m[2] ?? 0), name, page, read ? {} : await body(req));
    if (typeof a.body === 'object') return send(req, res, a.status, a.body);
    return say(a.status, String(a.body ?? ''));
  }
  if ((m = /^\/api\/v2\/(repo|org)s\/(\d+)\/settings$/.exec(path))) {
    const level = m[1] as 'repo' | 'org';
    const id = Number(m[2]);
    const name = settingsName(level, id);
    if (!name) return notFound(req, res);
    if (settingsMode() === 'down')
      return send(req, res, 503, { error: { code: 'unavailable', message: 'the store does not answer' } });
    if (req.method === 'PATCH') {
      if (refused(req, res)) return;
      if (settingsMode() === 'refused')
        return send(req, res, 403, { error: { code: 'forbidden', message: 'only an admin changes the settings' } });
      const change: { settings?: SettingsPatch; version?: string; dry_run?: boolean } = await body(req);
      const wrong = changeSettings(level, id, change);
      if (wrong) {
        const { status, ...error } = wrong;
        const settings = status === 409 ? settingsOf(level, id, name) : undefined;
        return send(req, res, status, { error: { ...error, settings } });
      }
    }
    return send(req, res, 200, settingsOf(level, id, name));
  }
  if ((m = /^\/api\/v2\/orgs\/(\d+)\/settings\/overrides$/.exec(path)))
    return send(req, res, 200, overridesOf(Number(m[1])));
  if (path === '/api/signature/public-key') {
    res.writeHead(200, { 'Content-Type': 'text/plain; charset=utf-8' }).end(PUBLIC_KEY);
    return;
  }
  if ((m = /^\/api\/repos\/(\d+)\/cron(?:\/(\d+))?$/.exec(path))) {
    const read = req.method === 'GET';
    if (!read && req.headers['x-csrf-token'] !== csrf()) return void res.writeHead(401).end('Unauthorized');
    const page = Number(u.searchParams.get('page') ?? 1);
    const key = req.headers['idempotency-key'] as string | undefined;
    const id = m[2] ? Number(m[2]) : undefined;
    const a = cronsApi(req.method!, Number(m[1]), id, page, read ? {} : await body(req), key);
    if (typeof a.body === 'object') return send(req, res, a.status, a.body);
    return void res.writeHead(a.status, { 'Content-Type': 'text/plain' }).end(a.body);
  }
  if ((m = /^\/api\/v2\/steps\/(\d+)\/log$/.exec(path)) && req.method === 'DELETE') {
    const step = stepById(Number(m[1]));
    if (!step) return notFound(req, res);
    if (!rights().admin)
      return send(req, res, 403, {
        error: { code: 'forbidden', message: 'deleting a log needs an admin of the repo' },
      });
    if (!step.finished_at)
      return send(req, res, 409, { error: { code: 'conflict', message: 'the step has not ended' } });
    deleteLog(step.id, 'LaGrunge');
    res.writeHead(204);
    return void res.end();
  }
  if (req.method !== 'GET' && req.method !== 'HEAD') return notFound(req, res);
  if (path === '/api/v2/events') return events_(req, res, u);
  if (path === '/api/v2/pipelines') return list(req, res, u);
  if (path === '/api/v2/repos') return repos(req, res, u);
  if (
    path === '/api/v2/pulls' ||
    path === '/api/v2/heads' ||
    path === '/api/v2/approvals' ||
    path === '/api/v2/repos/state' ||
    path === '/api/v2/people'
  ) {
    const names = u.searchParams
      .getAll('repo')
      .flatMap((v) => v.split(','))
      .filter(Boolean);
    const scope = new Set<string>();
    for (const r of names) {
      const name = repoOf(r);
      if (!name) return notFound(req, res);
      scope.add(name);
    }
    if (!scope.size) for (const name of Object.keys(REPOS)) scope.add(name);
    const now = Date.now();
    const picture = (login: string) => avatarURL(req, login);
    if (path === '/api/v2/people') return send(req, res, 200, peopleList(scope, now, picture));
    const author = u.searchParams.get('author') ?? '';
    const person = u.searchParams.get('person') ?? '';
    const numbers = u.searchParams.getAll('number').map(Number);
    const team = path === '/api/v2/pulls' && teamPulls(scope, author, person, numbers, now, nextId - 1, picture);
    if (team) return send(req, res, 200, team);
    if (path === '/api/v2/approvals') {
      const held = [...pipelines.values()]
        .filter((p) => p.status === 'blocked' && scope.has(p.repo))
        .sort((a, b) => a.id - b.id);
      const { push, state } = rights();
      const asking = push || state === 'fresh' ? [] : [...new Set(held.map((p) => p.repo))];
      const items = push ? held.map(view) : [];
      return send(req, res, 200, { items, total: items.length, asking, event_id: nextId - 1 });
    }
    if (path === '/api/v2/heads')
      return send(
        req,
        res,
        200,
        withMoves(cronHeads(headList([...pipelines.values()], scope, REPOS, view, now, nextId - 1), scope, now)),
      );
    if (path === '/api/v2/repos/state') {
      const all = [...pipelines.values()];
      const heads = headList(all, scope, REPOS, view, now, nextId - 1).items;
      return send(req, res, 200, {
        ...repoStates(heads, pullList(all, scope, '', view, now, nextId - 1, []).items),
        errors: [],
        event_id: nextId - 1,
      });
    }
    return send(
      req,
      res,
      200,
      pullList([...pipelines.values()], scope, author, view, now, nextId - 1, numbers, person),
    );
  }
  if ((m = /^\/api\/v2\/pulls\/([^/]+\/[^/]+)\/(\d+)$/.exec(path))) {
    const repo = repoOf(decodeURIComponent(m[1]!));
    if (!repo) return notFound(req, res);
    const d = pullDetail([...pipelines.values()], repo, Number(m[2]), view, Date.now(), nextId - 1);
    return d ? send(req, res, 200, d) : notFound(req, res);
  }
  if (path === '/api/v2/stats' || path === '/api/v2/stats/steps') {
    if (statsMode === 'error')
      return send(req, res, 500, { error: { code: 'internal', message: 'the store does not answer' } });
    const days = Number(u.searchParams.get('days') ?? 28);
    if (days < 14 || days > 84 || days % 7)
      return send(req, res, 400, { error: { code: 'invalid_request', message: 'days: want 14 to 84, whole weeks' } });
    const names = u.searchParams.getAll('repo').map(repoOf);
    if (names.includes(undefined)) return notFound(req, res);
    const scope = new Set(names.length ? (names as string[]) : Object.keys(REPOS));
    if (path === '/api/v2/stats') return send(req, res, 200, statsReport(scope, days, statsMode, Date.now()));
    const [repo] = scope;
    return send(
      req,
      res,
      200,
      statsSteps(REPOS[repo!]!, u.searchParams.get('workflow') ?? '', days, statsMode, Date.now()),
    );
  }
  if ((m = /^\/api\/v2\/flakes(?:\/steps\/(\d+)(?:\/(failures|brief))?)?$/.exec(path))) {
    if (flakesMode === 'error')
      return send(req, res, 500, { error: { code: 'internal', message: 'the store does not answer' } });
    const days = Number(u.searchParams.get('days') ?? 28);
    if (days < 14 || days > 84 || days % 7)
      return send(req, res, 400, { error: { code: 'invalid_request', message: 'days: want 14 to 84, whole weeks' } });
    const manual = u.searchParams.get('manual') === 'true';
    const now = flakesNow;
    if (m[1]) {
      const id = Number(m[1]);
      const day = u.searchParams.get('day');
      if (day !== null && !isDay(day))
        return send(req, res, 400, { error: { code: 'invalid_request', message: 'day: want a day as 2006-01-02' } });
      const found =
        m[2] === 'failures'
          ? flakeFailures(id, u, flakesMode, now)
          : m[2] === 'brief'
            ? flakyBrief(id, days, manual, flakesMode, now, `http://${req.headers.host ?? '127.0.0.1'}`)
            : flakyStep(id, days, manual, flakesMode, now);
      return found ? send(req, res, 200, found) : notFound(req, res);
    }
    const names = u.searchParams.getAll('repo').map(repoOf);
    if (names.includes(undefined)) return notFound(req, res);
    const scope = new Set(names.length ? (names as string[]) : Object.keys(REPOS));
    return send(
      req,
      res,
      200,
      flakesReport(scope, u.searchParams.get('workflow') ?? '', days, manual, flakesMode, now),
    );
  }
  if (path === '/api/v2/settings/schema') return send(req, res, 200, settingsSchema());
  if (path === '/api/v2/meta')
    return send(req, res, 200, {
      server: {
        version: 'next-27b30a3891',
        url: 'https://ci.example.com',
        started_at: iso(Date.now() - 26 * 3600_000),
      },
      features: { api_docs: hasDocs() },
    });
  if (path === '/api/v2/queue') {
    if (!isServerAdmin())
      return send(req, res, 403, {
        error: { code: 'forbidden', message: 'only an admin of the server sees its queue' },
      });
    if (queueDown())
      return send(req, res, 503, { error: { code: 'unavailable', message: 'the store does not answer' } });
    return send(req, res, 200, queueV2());
  }
  if (path === '/api/v2/orgs') return send(req, res, 200, orgList());
  if ((m = /^\/api\/orgs\/lookup\/([^/]+)$/.exec(path))) {
    const forge = Number(u.searchParams.get('forge_id') ?? 1);
    const org = (forge === 1 ? [...ORGS, OTHER] : forge === FAR.forge_id ? [FAR] : []).find(
      (o) => o.name === decodeURIComponent(m![1]!),
    );
    if (org && (org.id < OTHER.id || isServerAdmin())) return send(req, res, 200, org);
    return void res.writeHead(404, { 'Content-Type': 'text/plain' }).end('');
  }
  if (path === '/api/v2/whoami') {
    const name = signedAs() || ME;
    const id = signedAs() ? 9 : 1;
    const user = { id, login: name, avatar_url: avatarURL(req, name), admin: isServerAdmin(), org_id: 2 };
    return send(req, res, 200, { user, csrf: csrf(), token: { kind: 'session' } });
  }
  if ((m = /^\/api\/v2\/pipelines\/(\d+)$/.exec(path))) {
    const p = pipelines.get(Number(m[1]));
    if (!p) return notFound(req, res);
    return send(req, res, 200, { ...summary(p), event_id: nextId - 1 }, { 'X-Stratim-Event-ID': String(nextId - 1) });
  }
  if ((m = /^\/api\/v2\/pipelines\/(\d+)\/(config|metadata)$/.exec(path))) {
    const p = pipelines.get(Number(m[1]));
    if (!p) return notFound(req, res);
    if (m[2] === 'config') return send(req, res, 200, configOf(p));
    if (!rights().push) return send(req, res, 403, { error: { code: 'forbidden', message: 'needs push access' } });
    return file(res, `${p.repo.slice(p.repo.lastIndexOf('/') + 1)}-${p.number}-metadata.json`, '{}');
  }
  if ((m = /^\/api\/v2\/steps\/(\d+)\/log\/download$/.exec(path))) {
    const step = stepById(Number(m[1]));
    return step && logs.has(step.id) ? file(res, `${step.name}.log`, 'of the fixture') : notFound(req, res);
  }
  if ((m = /^\/api\/v2\/pipelines\/(\d+)\/restart-plan$/.exec(path))) {
    const p = pipelines.get(Number(m[1]));
    if (!p) return notFound(req, res);
    const plan = planOf(p);
    if (!plan)
      return send(req, res, 503, {
        error: { code: 'unavailable', message: 'the forge does not answer', retry_after_s: 5 },
      });
    // who may not restart gets it without its key
    return send(req, res, 200, rights().push ? plan : { ...plan, key: undefined });
  }
  if ((m = /^\/api\/v2\/pipelines\/(\d+)\/tests$/.exec(path))) {
    const p = pipelines.get(Number(m[1]));
    if (!p) return notFound(req, res);
    const pages = p.workflows.flatMap((w) => w.steps).map((s) => testsOf(s, logs.get(s.id)));
    const keys = ['total', 'passed', 'failed', 'flaky', 'skipped', 'disabled', 'duration_ms'];
    const total = Object.fromEntries(keys.map((k) => [k, pages.reduce((a, x) => a + (x.total[k] ?? 0), 0)]));
    const unlisted = pages.some((x) => 'passed_unlisted' in x.total) || undefined;
    const status = u.searchParams.get('status') || 'failed,flaky';
    const want = status === 'all' ? ['failed', 'flaky', 'skipped', 'disabled'] : status.split(',');
    const limit = Number(u.searchParams.get('limit') || 200);
    const results = pages.flatMap((x) => x.results).filter((r) => want.includes(r.status));
    return send(req, res, 200, {
      pipeline_id: p.id,
      repo_id: 1,
      steps: pages.flatMap((x) => x.steps),
      results: results.slice(0, limit),
      total: { ...total, passed_unlisted: unlisted },
      more: results.length > limit,
    });
  }
  if ((m = /^\/api\/v2\/pipelines\/(\d+)\/outputs$/.exec(path))) {
    const p = pipelines.get(Number(m[1]));
    if (!p) return notFound(req, res);
    if (outputsFail) return send(req, res, 500, { error: { code: 'internal', message: 'the fixture fails' } });
    return send(req, res, 200, outputsPage(p, Date.now()));
  }
  if ((m = /^\/api\/v2\/steps\/(\d+)\/outputs\/([^/]+)(?:\/(files|text)\/(.+))?$/.exec(path))) {
    const id = Number(m[1]);
    // of a step a restart did not run again they are made with the restart
    const p =
      [...pipelines.values()].find((p) =>
        p.workflows.some((w) => w.restart?.credited?.some((c) => c.step_id === id)),
      ) ?? pipelines.get(Math.floor(id / 1000));
    if (!p || outputsFail) return notFound(req, res);
    if (!m[4]) {
      const page = outputPage(p, id, m[2]!, u, Date.now());
      return page ? send(req, res, 200, page) : notFound(req, res);
    }
    const file = outputFile(p, id, m[2]!, m[4].split('/').map(decodeURIComponent).join('/'), u, Date.now());
    if (!file) return notFound(req, res);
    if (m[3] === 'text') {
      const attempt = Number(u.searchParams.get('attempt')) || 1;
      return send(req, res, 200, outputText({ step: id, attempt, name: m[2]! }, file, u));
    }
    const name = encodeURIComponent(file.path.slice(file.path.lastIndexOf('/') + 1));
    res.writeHead(200, {
      'Content-Type': 'application/octet-stream',
      'Content-Disposition': `attachment; filename*=UTF-8''${name}`,
    });
    return void res.end('of the fixture');
  }
  if ((m = /^\/api\/v2\/steps\/(\d+)\/tests(\/history)?$/.exec(path))) {
    const step = stepById(Number(m[1]));
    if (!step) return notFound(req, res);
    const page = testsOf(step, logs.get(step.id));
    if (m[2]) {
      const name = u.searchParams.get('name') ?? '';
      if (!name)
        return send(req, res, 400, { error: { code: 'invalid_request', message: 'name: want a test', param: 'name' } });
      return send(req, res, 200, testHistoryOf(step, page, name));
    }
    const status = u.searchParams.get('status') || 'failed,flaky';
    const want = status === 'all' ? ['failed', 'flaky', 'skipped', 'disabled'] : status.split(',');
    return send(req, res, 200, { ...page, results: page.results.filter((r) => want.includes(r.status)) });
  }
  if ((m = /^\/api\/v2\/steps\/(\d+)\/(explain|log|log\/meta)$/.exec(path))) {
    const flaked = m[2] === 'log' && flakeLog(Number(m[1]), flakesNow);
    if (flaked) return send(req, res, 200, flaked);
    const step = stepById(Number(m[1]));
    if (!step) return notFound(req, res);
    const spec = logs.get(step.id);
    // removed for its age (restart.ts)
    if (!spec) {
      if (m[2] !== 'log/meta' || !step.finished_at) return notFound(req, res);
      const expired_at = new Date(Date.now() - 86_400_000).toISOString();
      return send(req, res, 200, { step_id: step.id, line_count: 0, deleted: true, expired_at, kept_days: 30 });
    }
    const gone = deleted.get(step.id);
    if (gone && m[2] === 'explain') {
      const e = explainOf(step);
      const causes = e.causes.map((c) => ({ ...c, line: undefined, excerpt: [] }));
      return send(req, res, 200, { ...e, causes, line_count: 0, ...gone });
    }
    if (gone)
      return send(req, res, 200, {
        step_id: step.id,
        step_status: step.status,
        line_count: 0,
        lines: [],
        eof: true,
        ...gone,
      });
    if (m[2] === 'explain') return send(req, res, 200, explainOf(step));
    if (m[2] === 'log/meta')
      return send(req, res, 200, {
        step_id: step.id,
        step_status: step.status,
        line_count: spec.lines,
        bytes: spec.lines * 72,
        last_line_t_s: spec.seconds,
        ...(spec.pending && spec.pending-- > 0
          ? { groups_pending: true }
          : spec.groups?.length && { groups: spec.groups, untrusted: true }),
      });
    try {
      return send(req, res, 200, logWindow(step, u));
    } catch (e) {
      if (!(e instanceof BadParam)) throw e;
      return send(req, res, 400, { error: { code: 'invalid_param', message: e.message, param: e.param } });
    }
  }
  return notFound(req, res);
}

const TYPES: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript',
  '.css': 'text/css',
  '.woff2': 'font/woff2',
  '.svg': 'image/svg+xml',
  '.map': 'application/json',
};

async function serveStatic(req: IncomingMessage, res: ServerResponse, u: URL) {
  const root = STATIC!;
  // ROOT_PATH set: serve a production build (base /BASE_PATH/) as the Go
  // server does, at {ROOT_PATH}/ with /BASE_PATH replaced in text files
  let path = decodeURIComponent(u.pathname);
  if (ROOT_PATH !== undefined) {
    const prefix = ROOT_PATH;
    if (path !== prefix && !path.startsWith(prefix + '/')) return notFound(req, res);
    path = path.slice(prefix.length) || '/';
  }
  let file = normalize(join(root, path));
  if (file !== root && !file.startsWith(root + sep)) return notFound(req, res);
  try {
    if (!(await stat(file)).isFile()) throw new Error('dir');
  } catch {
    file = join(root, 'index.html'); // the app routes itself
  }
  const ext = extname(file);
  let body = await readFile(file);
  if (ROOT_PATH !== undefined && ['.html', '.js', '.css', '.json', '.map', '.svg'].includes(ext))
    body = Buffer.from(body.toString('utf8').replaceAll('/BASE_PATH', ROOT_PATH));
  const h: Record<string, string> = {
    'Content-Type': TYPES[ext] ?? 'application/octet-stream',
    'Cache-Control': ext === '.html' ? 'no-cache' : 'public, max-age=31536000, immutable',
  };
  if (ext !== '.woff2' && (req.headers['accept-encoding'] ?? '').includes('gzip')) {
    body = gzipSync(body);
    h['Content-Encoding'] = 'gzip';
  }
  res.writeHead(200, h);
  res.end(body);
}

init();
createServer((req, res) => {
  const u = new URL(req.url ?? '/', 'http://fixture');
  if (u.pathname === '/__fixture/reset' && req.method === 'POST') {
    init();
    crowd = [];
    if (u.searchParams.get('live') === '0') clearInterval(liveTimer);
    res.writeHead(204).end();
    return;
  }
  if (u.pathname.startsWith('/__fixture/avatar/')) {
    avatarSVG(res, u.pathname.slice('/__fixture/avatar/'.length));
    return;
  }
  if (u.pathname === '/__fixture/waits' && req.method === 'POST') {
    const p = [...pipelines.values()].find((x) => x.number === 4524)!;
    const to = u.searchParams.get('now');
    (to === 'taken' ? take : to === 'lost' ? lose : queue)(p, Date.now());
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/delete-log' && req.method === 'POST') {
    deleteLog(Number(u.searchParams.get('step')), u.searchParams.get('by') ?? 'anna');
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/canceled' && req.method === 'POST') {
    const p = pipelines.get(WARNED_ID)!;
    p.status = 'killed';
    p.canceled = canceledBy(u.searchParams.get('by'));
    return void res.writeHead(204).end();
  }
  if (u.pathname === '/__fixture/finishing' && req.method === 'POST') {
    const p = pipelines.get(LIVE_ID)!;
    clearInterval(liveTimer);
    p.status = 'killed';
    p.finished_at = iso(Date.now());
    p.canceled = canceledBy('user');
    for (const w of p.workflows)
      if (w.status === 'running') w.stopping = true;
      else if (w.status === 'pending') w.status = 'skipped';
    emit(p, 'pipeline.finished', 'warning', { status: p.status }, `#${p.number} killed`);
    return void res.writeHead(204).end();
  }
  if (u.pathname === '/__fixture/many-repos' && req.method === 'POST') {
    crowd = Array.from({ length: 240 }, (_, i) => [`acme/tool-${String(i).padStart(3, '0')}`, 7000 + i]);
    return void res.writeHead(204).end();
  }
  if (u.pathname === '/__fixture/workflow-errors' && req.method === 'POST') {
    // steps=0: of a pipeline without a failed step
    const p = pipelines.get(u.searchParams.get('steps') === '0' ? WARNED_ID : STEPS_AND_ERROR_ID)!;
    p.status = 'failure';
    const texts = [
      'the agent was lost 3 times',
      'the agent was lost 3 times',
      'no space left on device',
      'the workspace could not be made: permission denied',
      'the network of the workflow is gone',
      'the runtime does not answer',
    ];
    p.workflows.forEach((w, i) => (w.error = texts[i]));
    return void res.writeHead(204).end();
  }
  if (u.pathname === '/__fixture/config-error' && req.method === 'POST') {
    const number = Number(u.searchParams.get('number'));
    const p = [...pipelines.values()].find((x) => x.number === number) ?? pipelines.get(STEPS_AND_ERROR_ID)!;
    if (number) {
      p.status = 'error';
      p.error = CONFIG_ERROR.message;
      p.errors = [CONFIG_ERROR];
      emit(p, 'pipeline.finished', 'warning', { status: p.status }, `#${p.number} failed: its config is wrong`);
    } else {
      p.warnings = 1;
      p.errors = [{ type: 'generic', message: STEPS_AND_ERROR_MESSAGE }, CONFIG_WARNING];
    }
    return void res.writeHead(204).end();
  }
  if (u.pathname === '/__fixture/cut' && req.method === 'POST') {
    for (const c of clients.keys()) c.destroy();
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/pulls' && req.method === 'POST') {
    setCrowd(Number(u.searchParams.get('crowd') ?? 190));
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/team' && req.method === 'POST') {
    setTeam(u.searchParams);
    if (u.searchParams.has('changed')) for (const n of CHANGED) pullEvent(n, 'open');
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/merge' && req.method === 'POST') {
    const number = Number(u.searchParams.get('number'));
    endPull(number);
    pullEvent(number, 'merged');
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/after' && req.method === 'POST') {
    const id = Number(u.searchParams.get('step'));
    const p = [...pipelines.values()].find((x) => x.workflows.some((w) => w.steps.some((s) => s.id === id)));
    if (p) stepEvent(p, { ...stepById(id)!, status: 'running' }, 'step.after', 'debug');
    res.writeHead(p ? 204 : 404).end();
    return;
  }
  if (u.pathname === '/__fixture/groups' && req.method === 'POST') {
    const id = Number(u.searchParams.get('step'));
    const step = [...pipelines.values()].flatMap((p) => p.workflows.flatMap((w) => w.steps)).find((s) => s.id === id);
    if (step)
      setGroups(step, u.searchParams.get('log') as GroupsMode, Number(u.searchParams.get('pending')), {
        exit: Number(u.searchParams.get('exit')),
        cause: u.searchParams.get('cause'),
        line: Number(u.searchParams.get('line')),
      });
    res.writeHead(step ? 204 : 404).end();
    return;
  }
  if (u.pathname === '/__fixture/touch' && req.method === 'POST') {
    pullEvent(Number(u.searchParams.get('number')), 'open');
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/stats' && req.method === 'POST') {
    statsMode = (u.searchParams.get('mode') ?? 'whole') as StatsMode;
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/flakes' && req.method === 'POST') {
    flakesMode = (u.searchParams.get('mode') ?? 'whole') as FlakesMode;
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/crons' && req.method === 'POST') {
    const { mode, ...change } = Object.fromEntries(u.searchParams);
    setCrons((mode ?? 'few') as CronsMode, change);
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/secrets' && req.method === 'POST') {
    const { mode, ...given } = Object.fromEntries(u.searchParams);
    setSecrets(mode as SecretsMode | undefined, given);
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/people' && req.method === 'POST') {
    const { mode, ...given } = Object.fromEntries(u.searchParams);
    setPeople(mode as PeopleMode | undefined, given);
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/registries' && req.method === 'POST') {
    const { mode, ...given } = Object.fromEntries(u.searchParams);
    setRegistries(mode as RegistriesMode | undefined, given);
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/tokens' && req.method === 'POST') {
    const { mode, ...given } = Object.fromEntries(u.searchParams);
    setTokens(mode as TokensMode | undefined, given);
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/agents' && req.method === 'POST') {
    const { mode, ...given } = Object.fromEntries(u.searchParams);
    setAgents(mode as AgentsMode | undefined, given);
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/queue' && req.method === 'POST') {
    const { mode, ...given } = Object.fromEntries(u.searchParams);
    setQueue(mode as QueueMode | undefined, given);
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/forges' && req.method === 'POST') {
    const { mode, ...given } = Object.fromEntries(u.searchParams);
    setForges(mode as ForgesMode | undefined, given);
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/login' && req.method === 'POST') {
    login = u.searchParams;
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/repository' && req.method === 'POST') {
    setRepository(Object.fromEntries(u.searchParams));
    res.writeHead(204).end();
    return;
  }
  if (/^\/api\/badges\/\d+\/status\.svg$/.test(u.pathname)) {
    res.writeHead(200, { 'Content-Type': 'image/svg+xml' }).end(badgeSVG(u.searchParams.get('workflow') ?? 'pipeline'));
    return;
  }
  if (u.pathname === '/__fixture/settings' && req.method === 'POST') {
    const { mode, ...given } = Object.fromEntries(u.searchParams);
    setSettings((mode ?? 'admin') as SettingsMode, given);
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/heads' && req.method === 'POST') {
    setHeads((u.searchParams.get('mode') ?? 'whole') as HeadsMode, u.searchParams.get('owner') ?? undefined);
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/run' && req.method === 'POST') {
    setRun((u.searchParams.get('mode') ?? 'whole') as RunMode);
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/restarts' && req.method === 'POST') {
    for (const p of failedPipelines(Date.now())) pipelines.set(p.id, p);
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/plan' && req.method === 'POST') {
    movePlan(Number(u.searchParams.get('number')), Number(u.searchParams.get('passed')));
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/rights' && req.method === 'POST') {
    rightsMode = u.searchParams.get('mode') ?? 'admin';
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/outputs' && req.method === 'POST') {
    outputsFail = u.searchParams.get('fail') === '1';
    res.writeHead(204).end();
    return;
  }
  if (u.pathname === '/__fixture/create' && req.method === 'POST') {
    const p = create(u);
    send(req, res, 201, { id: p.id, number: p.number });
    return;
  }
  if (ROOT_PATH && u.pathname.startsWith(ROOT_PATH + '/api/')) u.pathname = u.pathname.slice(ROOT_PATH.length);
  if (u.pathname.startsWith('/api/')) {
    api(req, res, u).catch((e: unknown) => send(req, res, 500, { error: { code: 'internal', message: String(e) } }));
    return;
  }
  if (STATIC) {
    serveStatic(req, res, u).catch(() => notFound(req, res));
    return;
  }
  notFound(req, res);
}).listen(PORT, '127.0.0.1', () => {
  console.log(`fixture API on http://127.0.0.1:${PORT}${STATIC ? ` serving ${STATIC}` : ''}`);
});

// ---------- tests ----------

interface FixtureTests {
  pipeline_id: number;
  repo_id: number;
  steps: Record<string, unknown>[];
  results: {
    step_id: number;
    name: string;
    status: string;
    runs: number;
    line: number;
    message?: string;
    duration_ms?: number;
    framework?: string;
  }[];
  total: Record<string, number>;
}

/**
 * The tests of a step: an MTR step that ended has 467 tests, the one its
 * cause names failed and one flaky when it failed; other steps have none.
 */
function testsOf(step: Step, spec: LogSpec | undefined): FixtureTests {
  const none: FixtureTests = {
    pipeline_id: 0,
    repo_id: 1,
    steps: [],
    results: [],
    total: { total: 0, passed: 0, failed: 0, flaky: 0, skipped: 0, disabled: 0, duration_ms: 0 },
  };
  if (spec?.kind === 'gotest') return goTestsOf(step, spec, none);
  if (!spec || spec.kind !== 'mtr' || step.status === 'running' || step.status === 'pending') return none;
  const results: FixtureTests['results'] = [];
  if (spec.causeLine) {
    results.push({
      step_id: step.id,
      name: 'columnstore/bugfixes.mcol-5512',
      status: 'failed',
      runs: 2,
      line: spec.causeLine,
      message: 'result content mismatch',
      framework: 'mtr',
    });
    results.push({
      step_id: step.id,
      name: "columnstore/basic.mcol-4740 'innodb'",
      status: 'flaky',
      runs: 2,
      line: Math.max(1, spec.causeLine - 1200),
      duration_ms: 4210,
    });
  }
  for (let i = 0; i < 9; i++)
    results.push({
      step_id: step.id,
      name: `columnstore/${spec.suite}.big-${String(i + 1).padStart(2, '0')}`,
      status: 'skipped',
      runs: 0,
      line: 40 + i,
      message: 'Need --big-test',
    });
  results.push({
    step_id: step.id,
    name: `columnstore/${spec.suite}.mcol-1000`,
    status: 'disabled',
    runs: 0,
    line: 60,
    message: 'MCOL-1000',
  });
  const failed = results.filter((r) => r.status === 'failed').length;
  const flaky = results.filter((r) => r.status === 'flaky').length;
  const counts = {
    total: 467,
    passed: 467 - failed - flaky - 10,
    failed,
    flaky,
    skipped: 9,
    disabled: 1,
    duration_ms: spec.seconds * 1000,
  };
  return {
    pipeline_id: 0,
    repo_id: 1,
    steps: [{ step_id: step.id, framework: 'mtr', ...counts }],
    results,
    total: counts,
  };
}

/** The tests of a step of go test without -v: only those that failed are told. */
function goTestsOf(step: Step, spec: LogSpec, none: FixtureTests): FixtureTests {
  const results = (spec.causeLine ? GO_FAILED : []).map(([name, line]) => ({
    step_id: step.id,
    name: `${GO_PACKAGE}.${name}`,
    status: 'failed',
    runs: 1,
    line,
    message: 'pipeline_test.go:438: Received unexpected error: PipelineCheckoutBaseline: no such column',
    framework: 'gotest',
  }));
  const counts = { ...none.total, total: results.length, failed: results.length };
  const told = { ...counts, passed_unlisted: true };
  return {
    ...none,
    steps: [{ step_id: step.id, framework: 'gotest', ...told } as FixtureTests['steps'][number]],
    results,
    total: told as unknown as FixtureTests['total'],
  };
}

/** The history of a test: twenty runs, the step's own the first, failing now and then before. */
function testHistoryOf(step: Step, page: FixtureTests, name: string) {
  const own = page.results.find((r) => r.name === name);
  // a log that lists only what failed does not tell a run that passed
  const passed = page.steps.some((s) => s.passed_unlisted) ? 'unknown' : 'passed';
  const runs = Array.from({ length: 20 }, (_, i) => ({
    step_id: step.id - i * 1000,
    pipeline_id: 0 - i,
    number: 30 - i,
    status: i === 0 ? (own?.status ?? 'passed') : i % 7 === 3 ? 'failed' : i % 5 === 2 ? 'flaky' : passed,
    created_at: new Date(Date.now() - i * 86_400_000).toISOString(),
  }));
  return { step_id: step.id, pipeline_id: 0, repo_id: 1, name, framework: own?.framework ?? 'mtr', runs };
}
