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

// If everybody does what their Actions tells them, no open pull request is
// left: each is somebody's move, with a verb and a link that does it, or is
// told as what passes by itself, is parked, or is nobody's.
import { describe, expect, it } from 'vitest';
import judged from '../../../fixtures/moves.json';
import type { HeadView, Pipeline, PullView } from '../api/types';
import { pipe, pull } from '../testing';
import { againOf, doOf, mineOf, ofCI, type Mine } from './mine';
import { countMoves } from './moves';
import { elseOf, kindsOf, reminderOf, WAIT_KINDS, waitOf } from './pullWaits';
import { alsoOf, isBase, markOf, myPulls, nobodyWhy, personKey, teamOf, whyOf } from './team';

// every word the server can say, as its source has them
const { words } = judged;
const GROUPS = [...words.Group, 'a_group_of_tomorrow'];
const TIME = '2026-11-20T12:00:00Z';

/** Who has the move by role, and who is named: a role that is new has to be told of here. */
const ROLES: Record<string, Partial<PullView>[]> = {
  author: [{ movers: ['ann'] }, { author: '', orphan: 'no_author' }, { author_bot: true, orphan: 'bot_author' }],
  main_owner: [{ movers: ['bob'] }, { movers: ['ann'] }, { orphan: 'no_main_owner' }],
  // their tasks are told beside it, and may not be known
  reviewer: [{ movers: ['carl', 'Dora'] }, { movers: ['Dora'] }, { orphan: 'no_reviewer' }],
  admin: [{}],
  none: [{}, { orphan: 'parked' }, { author: '', orphan: 'no_author' }, { author_bot: true, orphan: 'bot_author' }],
};
/** What the author does in each of their groups; Run CI in place of it where the commit has no run. */
const VERBS: Record<string, string> = {
  ready_red: 'Fix CI',
  draft_red: 'Fix CI',
  no_ci: 'Rerun CI',
  draft_no_ci: 'Rerun CI',
  draft_green: 'Mark ready',
  dormant: 'Pick up',
  retarget: 'Retarget',
  conflicts: 'Rebase',
  approved_behind: 'Update',
  approved_blocked: 'Unblock',
  approved_merge: 'Merge',
  awaiting_author: 'Answer',
  no_reviewer: 'Ask a reviewer',
  reviewers_silent: 'Remind',
};
/** The groups in which it is nobody's to do and not said why: they pass, or only their author is told of them. */
const PASS: Record<string, string> = { in_progress: 'ci', reviews_unread: 'unread', dnm: 'rest', ci_only: 'rest' };
const owed = (kind: string): Partial<PullView> => ({
  reviewers: [
    { login: 'carl', team: false, requested: true, task: kind as 'review', task_since: TIME },
    { login: 'eve', team: false, requested: false, state: 'approved' },
    { login: 'crew', team: true, requested: true },
  ],
});
const TASKS = [{}, ...words.TaskKind.map(owed)];
const ALSO = [[], ...words.Tag.map((t) => [t]), words.Tag];
const step = { id: 5, name: 's', workflow: 'w', workflow_id: 1, status: 'failure' as const };
const cause = { kind: 'mtr', title: 't', confidence: 'high' as const };
const HEADS: Partial<PullView>[] = [
  { bucket: 'rerun_ci', head: null },
  { bucket: 'rerun_ci', head: null, from_fork: true },
  { bucket: 'rerun_ci', head: pipe(1, 'killed') },
  { bucket: 'fix_ci', head: pipe(2, 'failure', { failed_steps: [{ ...step, cause }] }) },
  { bucket: 'fix_ci', head: pipe(3, 'error') },
  { bucket: 'approve', head: pipe(4, 'blocked') },
  { bucket: 'running', head: pipe(5, 'running') },
  { bucket: 'green', head: pipe(6, 'success') },
];

const ALL: PullView[] = [];
// that nobody has the move is only of some groups, or has a reason
for (const group of GROUPS)
  for (const mover_role of words.Role)
    for (const who of ROLES[mover_role] ?? [])
      if (mover_role !== 'none' || who.orphan || PASS[group])
        for (const tasks of TASKS)
          for (const also of ALSO)
            for (const head of HEADS)
              ALL.push(
                pull(ALL.length + 1, 'green', {
                  author: 'ann',
                  source_branch: 'fix',
                  target_branch: 'main',
                  url: 'https://forge.example/pull/' + (ALL.length + 1),
                  reviews: group === 'ci_only' ? 'unsupported' : 'read',
                  waiting_since: TIME,
                  group,
                  mover_role,
                  also,
                  ...tasks,
                  ...head,
                  ...who,
                }),
              );

const PEOPLE = ['ann', 'bob', 'carl', 'dora', 'eve'];
const everybody = (of: PullView[]) => new Map(PEOPLE.map((l) => [l, mineOf(of, undefined, [], l)]));
const movesOf = (m: Mine) => [...m.own, ...m.reviews];

/** Why a move cannot be done from its row, if it cannot. */
function stuck(m: Mine['own'][number], login: string): string {
  const { p } = m;
  const idle = ['no_ci', 'draft_no_ci'].includes(p.group!) && !p.head;
  const run = idle || (p.group === 'approved_merge' && p.also?.includes('ci_outdated'));
  const task = p.reviewers?.find((r) => personKey(r.login) === personKey(login))?.task;
  const verb =
    m.slot === 'review'
      ? task === 're_review'
        ? 'Review again'
        : 'Review'
      : run
        ? 'Run CI'
        : (VERBS[p.group!] ?? 'Move it');
  if (m.verb !== verb) return `${m.verb}, not ${verb}`;
  const does = doOf(m);
  // only the words of a restart, and a push where no run can be started, are others than the verb
  const label = does.t === 'restart' ? /^Restart( from failed)?$/ : p.from_fork && ofCI(m) ? /^Push$/ : verb;
  if (!(typeof label === 'string' ? does.label === label : label.test(does.label))) return 'says ' + does.label;
  if (does.t === 'forge') return does.href ? '' : 'no link';
  if (does.t === 'restart') return does.again.id && does.again.id === againOf(m)?.id ? '' : 'nothing to restart';
  return does.to?.to ? '' : 'no link';
}

describe('everybody’s Actions together', () => {
  it('know every word of the server', () => {
    expect(Object.keys(ROLES).sort()).toEqual([...words.Role].sort());
    const orphans = new Set(ALL.flatMap((p) => p.orphan ?? []));
    expect([...orphans].sort()).toEqual([...words.Orphan].sort());
    for (const w of words.Orphan) expect(nobodyWhy({ orphan: w } as PullView), w).not.toBe(w.replaceAll('_', ' '));
    // each group that is the author's says what to do; the others are told by who has the move
    const others = [
      ...['main_red', 'ci_blocked', 'dnm', 'reviews_unread', 'ci_only', 'awaiting_review', 'in_progress'],
      'draft_no_ci', // as no_ci
    ];
    for (const group of words.Group.filter((g) => !others.includes(g)))
      expect(whyOf({ group, mover_role: 'author' } as PullView), group).not.toBe(group.replaceAll('_', ' '));
  });

  it('leave no pull request to nobody', () => {
    const actions = everybody(ALL);
    const has = new Map(
      [...actions].map(([login, m]) => [
        login,
        {
          rows: new Map(movesOf(m).map((x) => [x.p, x])),
          base: new Set(m.broken.map((b) => `${b.repo}:${b.name}`)),
          waits: new Set(m.waits.flatMap((g) => g.waits.map((w) => `${w.p.number} ${w.kind}`))),
        },
      ]),
    );
    const team = teamOf(ALL, undefined, undefined);
    expect(team.unsupported).toBe(ALL.filter((p) => p.group === 'ci_only').length);
    const nobodys = new Set(team.nobody);
    const wrong: string[] = [];
    for (const p of ALL) {
      const fault = (what: string) =>
        wrong.push(`${what}: ${p.group} ${p.mover_role} ${p.movers} ${p.orphan} ${p.bucket} ${p.also}`);
      const row = (login: string) => {
        const m = has.get(personKey(login))?.rows.get(p);
        const no = m ? stuck(m, login) : 'no row of ' + login;
        if (no) fault(no);
      };
      for (const r of p.reviewers ?? []) if (r.task) row(r.login);
      if (p.movers?.length) {
        for (const login of p.movers) {
          // the base is repaired once, in the card, for all that wait for it
          if (p.mover_role === 'main_owner') {
            if (!has.get(login)!.base.has('o/r:main')) fault('no card');
          } else row(login);
        }
        continue;
      }
      const told = (...kinds: string[]) => kinds.some((k) => has.get(p.author!)?.waits.has(`${p.number} ${k}`));
      if (p.author && !p.author_bot && !told('admin', 'nobody', 'ci', 'unread', 'rest'))
        fault('its author is not told');
      if (p.mover_role === 'admin') {
        if (!told('admin')) fault('not told as an approval');
      } else if (p.orphan) {
        if (!nobodys.has(p)) fault('not in the list of nobody');
        if (!nobodyWhy(p)) fault('no reason');
        if (p.author && !p.author_bot && !told('nobody')) fault('its author is told something else');
      } else {
        if (!told(PASS[p.group!]!)) fault('not told as what passes');
        // everybody is told of how many the forge tells no reviews
        if (p.group === 'ci_only' && p.reviews !== 'unsupported') fault('told to its author alone');
      }
    }
    expect(wrong.slice(0, 10)).toEqual([]);
  });

  it('leave none of a bot, or of one who is gone, without a word', () => {
    const all = judged.pulls as unknown as PullView[];
    const nobodys = new Set(teamOf(all, undefined, undefined).nobody);
    const alone = all.filter((p) => (p.author_bot || !p.author) && !p.movers?.length && p.mover_role !== 'admin');
    expect(new Set(alone.map((p) => p.group))).toContain('dnm');
    const passes = ['in_progress', 'reviews_unread'];
    expect(alone.filter((p) => !nobodys.has(p) && !passes.includes(p.group!)).map((p) => p.group)).toEqual([]);
  });

  it('call nobody’s move what is counted as that, and nothing else', () => {
    const all = judged.pulls as unknown as PullView[];
    const { people, nobody } = teamOf(all, undefined, undefined);
    const told = people.flatMap((x) => x.waits.filter((w) => w.kind === 'nobody').map((w) => w.p));
    expect(new Set(told)).toEqual(new Set(nobody.filter((p) => p.author && !p.author_bot)));
    expect(told.map((p) => p.orphan)).toContain('parked');
    const rest = people.flatMap((x) => x.waits.filter((w) => w.kind === 'rest').map((w) => w.p));
    expect(rest.map((p) => p.group)).toEqual(['dnm', 'ci_only']);
  });

  it('have the approval of a run with whoever may give it', () => {
    const p = pull(1, 'approve', { author: 'ann', group: 'ci_blocked', mover_role: 'admin', head: pipe(4, 'blocked') });
    expect(mineOf([p], undefined, [], 'ann').waits.map((g) => g.kind)).toEqual(['admin']);
    // it is theirs then, as a row of what others wait for
    expect(mineOf([p], undefined, [p.head as Pipeline], 'ann').waits).toEqual([]);
    expect(countMoves({ moves: 0 }, { moves: 0 }, { total: 1 })).toBe(1);
  });

  it('tell the same as Team, and as the number in the menu', () => {
    const now = judged.pulls as unknown as PullView[];
    for (const of of [ALL, now]) {
      const team = teamOf(of, undefined, undefined);
      const people = of === now ? Object.keys(judged.moves) : PEOPLE;
      const ids = (ms: Mine['own']) => ms.map((m) => `${m.p.number} ${m.verb}`).sort();
      for (const login of people) {
        const mine = mineOf(of, undefined, [], login);
        const there = team.people.find((x) => x.key === personKey(login));
        const base = (there?.moves ?? []).filter((m) => m.p.mover_role === 'main_owner' && m.slot === 'fix');
        expect(ids(movesOf(mine)), login).toEqual(ids((there?.moves ?? []).filter((m) => !base.includes(m))));
        expect(
          mine.broken.reduce((n, b) => n + b.blocked, 0),
          login,
        ).toBe(base.length);
        // counted by the server of the same pull requests
        if (of === now)
          expect(myPulls(movesOf(mine)).length, login).toBe(judged.moves[login as keyof typeof judged.moves]);
      }
      // nobody has a move that is not in their Actions
      const known = new Set(people.map((l) => personKey(l)));
      expect(team.people.filter((x) => x.moves.length && !known.has(x.key)).map((x) => x.key)).toEqual([]);
      if (of === now) expect(team.nobody).toHaveLength(judged.nobody);
    }
  });
});

describe('the list of all pull requests', () => {
  const byPull = (moves: Mine['own']) => {
    const by = new Map<PullView, Mine['own']>();
    for (const m of moves) by.set(m.p, [...(by.get(m.p) ?? []), m]);
    return by;
  };
  const now = Date.parse(TIME) + 5 * 86_400_000;
  // and those marked not to be merged whose reviews are still being read
  const told = [
    ...(judged.pulls as unknown as PullView[]),
    pull(901, 'green', { author: 'me', group: 'dnm', mover_role: 'none', reviews: 'unread' }),
    pull(903, 'green', { author: 'me', group: 'dnm', mover_role: 'none', reviews: 'read' }),
    pull(902, 'green', {
      author: 'x[bot]',
      author_bot: true,
      group: 'dnm',
      mover_role: 'none',
      reviews: 'unread',
      orphan: 'bot_author',
    }),
  ];

  it('tells of each what Actions and Team tell, to whoever looks', () => {
    const wrong: string[] = [];
    for (const [of, people] of [
      [ALL, PEOPLE],
      [told, Object.keys(judged.moves)],
    ] as const) {
      const team = teamOf(of, undefined, undefined);
      const moves = new Map(team.people.map((x) => [x.key, byPull(x.moves)]));
      const nobodys = new Set(team.nobody);
      for (const me of people) {
        const key = personKey(me);
        for (const p of of) {
          const fault = (what: string) =>
            wrong.push(`${what}: ${me} ${p.group} ${p.mover_role} ${p.movers} ${p.orphan} ${p.also}`);
          const w = waitOf(p, me);
          const words = elseOf(w, me);
          const first = w.who[0]?.login;
          const mine = moves.get(key)?.get(p) ?? [];
          // the user's own moves, in the words of their Actions and as old
          for (const m of mine) {
            if (m.slot === 'review' && !words.some((x) => x.startsWith('your review'))) {
              if (!first || personKey(first) !== key) fault('a review of theirs is not told');
              else if (w.verb !== m.verb || w.since !== m.since || markOf(w, now) !== markOf(m, now))
                fault('a review told otherwise');
            }
            if (m.slot === 'review') continue;
            const reminds = m.verb === 'Remind' && w.verb !== 'Remind';
            if (reminds ? reminderOf(p, me) !== 'reminder is yours' : w.verb !== m.verb || w.since !== m.since)
              if (!(p.group === 'dnm' && w.of === 'review')) fault('a move told otherwise');
            if (!reminds && !(p.group === 'dnm' && w.of === 'review') && !w.who.some((x) => personKey(x.login) === key))
              fault('not told as theirs');
          }
          // whom it names has a row for it, or the card of the branch
          for (const { login } of w.who) {
            if (!moves.get(personKey(login))?.has(p)) fault(`${login} has nothing to do`);
          }
          if (w.text === 'its author' && !moves.get(personKey(p.author!))?.has(p))
            fault('its author has nothing to do');
          if (first && personKey(first) === key && !mine.length) fault('told as theirs');
          // nobody's is so in Team, and the other way round but for a review that goes on
          if (w.text === 'nobody’s move' && p.movers?.length && p.group !== 'dnm')
            fault('nobody’s, and somebody has it');
          // as many are nobody's as Actions and Team count
          if (
            of === told &&
            /^(nobody’s move|opened by a bot)$/.test(w.text ?? '') !== (nobodys.has(p) && !w.who.length)
          )
            fault('nobody’s here and not there');
          // what is not read yet, or not known, is so on Team and in the Actions of its author
          const its = of === told && !w.who.length && team.people.find((x) => x.key === personKey(p.author ?? ''));
          const passes = its && its.waits.find((x) => x.p === p)?.kind;
          if (passes) {
            if ((w.text === 'its reviews are being read') !== (passes === 'unread')) fault('not as unread there');
            if (p.group === 'dnm' && (w.text === 'its title says so') !== (passes === 'rest'))
              fault('not as unknown there');
          }
          if (
            nobodys.has(p) &&
            !w.who.length &&
            !/^(nobody’s move|opened by a bot|its reviews are being read)$/.test(w.text!)
          )
            fault(`of nobody told as of ${w.text}`);
          if (!w.verb || (!w.who.length && w.text === undefined && kindsOf(p).size)) fault('nothing is told');
        }
      }
      expect(team.people.some((x) => x.moves.some(isBase))).toBe(true);
    }
    expect([...new Set(wrong)].slice(0, 10)).toEqual([]);
  });

  it('is filtered by what its rows say', () => {
    const label = new Map(WAIT_KINDS.map((k) => [k.code, k.label]));
    const beside: Record<string, RegExp> = {
      remind: /^reminder/,
      rebase: /^conflict/,
      update: /^behind/,
      retarget: /^its base/,
      ask: /^no reviewer/,
      pick_up: /^author silent/,
      run: /^Run CI/,
      review: /^(your review|review of)/,
    };
    const wrong: string[] = [];
    for (const p of [...ALL, ...told]) {
      const w = waitOf(p, undefined);
      const says = [...elseOf(w, undefined), reminderOf(p, undefined)].filter(Boolean);
      const verb = w.verb === 'CI' ? 'CI to finish' : w.verb.replace(/ again$/, '');
      const of = kindsOf(p);
      for (const [code, word] of label) {
        const unread = code === 'unread' && w.text === 'its reviews are being read';
        const seen = unread || word === verb || says.some((x) => beside[code]?.test(x));
        // the open threads have a mark of their own
        if (code === 'answer' && p.also?.includes('open_threads')) continue;
        if (seen !== of.has(code)) wrong.push(`${code} ${seen}: ${p.group} ${p.mover_role} ${p.also} ${verb} ${says}`);
      }
    }
    expect([...new Set(wrong)].slice(0, 10)).toEqual([]);
  });
});

describe('mineOf', () => {
  const head = (extra: Partial<HeadView>): HeadView =>
    ({ repo: 'o/r', name: 'main', kind: 'branch', state: 'red', runs: [], failed_steps: [], ...extra }) as HeadView;
  const red = (owner: string) => ({ owner, confirmed: true }) as HeadView['break'];

  it('has a base that the user broke once, with how many wait for it', () => {
    const wait = (n: number) =>
      pull(n, 'fix_ci', {
        author: 'x' + n,
        group: 'main_red',
        mover_role: 'main_owner',
        movers: ['Ann'],
        target_branch: 'main',
      });
    const heads = { items: [head({ break: red('ann') }), head({ name: 'old', break: red('bob') })] };
    expect(mineOf([wait(1), wait(2)], heads, [], 'ann').broken).toMatchObject([{ name: 'main', blocked: 2 }]);
    // the lists tell of two moments: it is told all the same
    expect(mineOf([wait(1)], { items: [] }, [], 'ann').broken).toMatchObject([{ name: 'main', blocked: 1 }]);
    expect(mineOf([], { items: [head({ break: red('ann'), disabled: true })] }, [], 'ann').broken).toEqual([]);
  });

  it('counts of what waits for others only what is not the user’s move as well', () => {
    const review = { login: 'bob', team: false, requested: true, task: 'review' as const, task_since: TIME };
    const waits = pull(1, 'green', {
      author: 'ann',
      group: 'awaiting_review',
      mover_role: 'reviewer',
      movers: ['bob'],
      reviewers: [review],
    });
    const remind = { ...waits, number: 2, group: 'reviewers_silent', mover_role: 'author', movers: ['ann'] };
    const m = mineOf([waits, remind], undefined, [], 'ann');
    expect([m.own.map((x) => x.verb), m.waiting]).toEqual([['Remind'], 1]);
    expect(m.waits).toHaveLength(1);
    expect(m.waits[0]!.waits).toHaveLength(2);
  });

  it('is of the user whatever the case of their login', () => {
    const wait = pull(1, 'fix_ci', {
      author: 'x',
      group: 'main_red',
      mover_role: 'main_owner',
      movers: ['ANN'],
      target_branch: 'main',
    });
    const own = pull(2, 'green', { author: 'Ann', group: 'conflicts', mover_role: 'author', movers: ['Ann'] });
    const m = mineOf([wait, own], { items: [head({ break: red('aNN') })] }, [], 'ann');
    expect(m.broken).toMatchObject([{ name: 'main', blocked: 1, h: { state: 'red' } }]);
    expect(m.own.map((x) => x.p.number)).toEqual([2]);
  });

  it('does not have the pull requests of a base wait for a cron', () => {
    const wait = pull(1, 'fix_ci', {
      author: 'x',
      group: 'main_red',
      mover_role: 'main_owner',
      movers: ['ann'],
      target_branch: 'main',
    });
    const cron = head({ kind: 'cron', name: 'nightly', break: red('ann') });
    const told = (items: HeadView[]) => mineOf([wait], { items }, [], 'ann').broken.map((b) => [b.name, b.blocked]);
    expect(told([cron, head({ break: red('ann') })])).toEqual([
      ['nightly', 0],
      ['main', 1],
    ]);
    expect(told([cron])).toEqual([
      ['nightly', 0],
      ['main', 1],
    ]);
  });

  it('counts as waiting for others neither the pull requests of others nor those nobody will move', () => {
    const ci = { group: 'in_progress', mover_role: 'none' };
    const of = (...all: PullView[]) => mineOf(all, undefined, [], 'ann').waiting;
    expect(of(pull(1, 'running', { author: 'Ann', ...ci }))).toBe(1);
    expect(of(pull(1, 'green', { author: 'ann', group: 'dnm', mover_role: 'none', orphan: 'parked' }))).toBe(0);
    expect(of(pull(1, 'green', { author: 'ann', group: 'reviews_unread', mover_role: 'none' }))).toBe(0);
    // the user asked its author something: they wait, and it is not theirs
    const asked = { unanswered: [{ login: 'ann', since: TIME }] };
    const theirs = pull(1, 'green', {
      author: 'bob',
      group: 'awaiting_author',
      mover_role: 'author',
      movers: ['bob'],
      ...asked,
    });
    expect(mineOf([theirs], undefined, [], 'ann').waits).toHaveLength(1);
    expect(of(theirs)).toBe(0);
  });

  it('of a login that no pull request has it is that of nobody, with nothing', () => {
    const m = mineOf([pull(1, 'green', { author: 'bob', group: 'dnm', mover_role: 'none' })], undefined, [], 'Xyz');
    expect(m.me).toEqual({ key: 'xyz', login: 'Xyz', avatar: undefined, pulls: [], moves: [], waits: [] });
    expect([m.broken, m.own, m.reviews, m.waits, m.waiting]).toEqual([[], [], [], [], 0]);
  });

  it('says once that a run is missing', () => {
    const p = pull(1, 'rerun_ci', {
      group: 'approved_merge',
      mover_role: 'author',
      movers: ['ann'],
      also: ['ci_outdated', 'behind'],
    });
    expect(whyOf(p)).toBe('no build of this commit');
    expect(alsoOf(p)).toEqual(['behind']);
    expect(alsoOf({ ...p, group: 'conflicts' })).toEqual(['Run CI', 'behind']);
    expect(alsoOf({ ...p, also: ['do_not_merge', 'dormant'] })).toEqual(['do not merge', 'author silent']);
  });
});
