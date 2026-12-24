# web-next — the new Stratim UI (U1: shell and pipelines list; U2: the pipeline page and its log)

The new UI: the shell, the pipelines list and the pipeline page with its log. The stack was chosen
by the U0 spike on the hardest screen, the pipeline page of a 215-step pipeline with live events and
a log of millions of lines: [SPIKE.md](SPIKE.md) (a historical record).

Stack: React 19, TypeScript (strict), Vite, TanStack Router, TanStack Query, TanStack Virtual,
Tailwind 4 (theme tokens as CSS variables), Vitest, Playwright, pnpm, Node ≥ 24. It does not touch
`web/` or its build. CI (`.woodpecker/web.jsonnet`, on changes to `web-next/`) runs its typecheck,
format check, unit tests, build and size budgets, and every Playwright test
of `tests/` (`next-e2e-…`, in parts that `scripts/e2e-part.sh` deals) but the speed budgets, which
`perf-ui` times (`perf.jsonnet`).
Dependencies are installed under the same policy as `web/` (`pnpm-workspace.yaml`: no build
scripts, releases at least a day old).

## Run it with fixtures

```bash
cd web-next
pnpm install
pnpm fixtures          # the fixture API on :8787 (keep it running)
pnpm dev:fixtures      # http://127.0.0.1:5173, /api proxied to the fixtures
```

Open <http://127.0.0.1:5173/pipelines>: the pipelines of two repositories over a week (running,
queued, finished), filters in the URL (`?repo=a/b,c/d&branch_contains=&event=&author=&status=&scope=`,
scopes `mine`, `failed-today`, `default`, `crons`), updated live from the event stream. A row
opens the pipeline page, e.g. `/r/mariadb-corporation/mariadb-columnstore-engine/p/4518` (a
failed pipeline of 215 steps), or `/p/4519` (a running one: the fixture server moves a step on
every 400 ms and fails one step on rocky9-arm64, whose cause follows 700 ms later).

Keys: `Ctrl K` or `/` jump to a screen, repository or pipeline number. On the list, `j`/`k` move
the selection, `Enter` opens it, `f` the filters. On an open step: `j`/`k` move in the tree,
`Enter` opens, `Esc` closes the panel, `f` the step filter, `/` the grep box. The theme menu
(the user row of the rail) switches Graphite, Espresso, Porcelain and Linen; the repositories in
scope (above it) are what a list shows when its URL names none: the user's own from
`GET /api/v2/repos` (the first 20, the one of the newest pipeline first) until others are picked
there. A repository in the URL of Pipelines, Pull requests or Stats stands as a tag by the filters
(`components/filters/OnlyRepos.tsx`), which takes it out; a choice in the switcher takes it out too.
`branch_contains` is a part of the name of the branch worked on, `branch` (older links) the whole name
as the API tells it. The theme and a picked scope are kept in localStorage. "Default branches" keeps the pushes
and crons of each repository's default branch, as the API tells it.

The fixture server (`fixtures/server.ts`, plain Node, no dependencies) answers the API v2 routes
the pages use: `GET /api/v2/repos` (`limit`), `/api/v2/pipelines` (`repo`, `status` and `event` repeated or comma-separated,
`branch`, `branch_contains`, `author`, `number` with one repo, `pull_request`, `cursor`, `limit`), `/api/v2/pipelines/{id}`,
`/api/v2/whoami` (with a `csrf` token, as for a session cookie),
`POST /api/v2/pipelines/{id}/restart` and `/cancel` (they want that token as `X-CSRF-TOKEN`),
`/api/v2/steps/{id}/explain`, `/api/v2/steps/{id}/log` (from, lines, max_bytes, grep, regex,
ignore_case, around, styles; a bad regex is a 400), `/api/v2/steps/{id}/log/meta`, and `/api/v2/events` (`min_severity`, default
notice, `focus_pipeline` at debug, `repo`; hello, replay by `Last-Event-ID`, reset, pings; hello's
id is where the stream goes on from, as the server's). Its logs are made up line by line on
request: the "300 MB" log of `rocky9-arm64 › mtr: columnstore/bugfixes` has 4.2M lines and is
never stored. The U3 views, `/api/v2/pulls`, `/api/v2/pulls/{owner}/{name}/{number}` and `/api/v2/heads`, are computed from the fixture pipelines as the server computes them (`fixtures/pulls.ts`: ten open pull requests of a made-up forge, one with 30 attempts). Environment: `PORT`, `LIVE_TICK_MS`, `NO_CAUSE=1` (summaries without the step
causes, so the page has to call explain), `ROOT_PATH` (with `--static`: serve a production build
at `{ROOT_PATH}/`, replacing `/BASE_PATH` as the Go server does). `POST /__fixture/reset`
starts the live pipeline again; `POST /__fixture/create?repo=` adds a pipeline (created, then
started a second later); `POST /__fixture/deny?on=1` makes restart and cancel answer 403 (no
push access) until a reset; `POST /__fixture/pulls?crowd=190` opens as many more pull requests
(200 in all) until a reset.

The tab holds one event stream: at `notice` for the lists (a pipeline event patches its row,
then that pipeline alone is read again by `repo` + `number`, batched, at most once a second), and
reopened with `focus_pipeline` when a pipeline page opens, from the older of its cursor and the
summary's, so that the page gets its pipeline's events at debug. Going back to the list keeps it.

## Settings

`/settings` leads to those of each repository (`/r/{owner}/{name}/settings/{section}`), organization
(`/o/{org}/settings/{section}`), of the user and of the server, in one frame (`src/components/settings/Frame.tsx`).
The sections of a level are in `src/lib/model/settings.ts`; those the old UI still has are listed there with where they
are. What is picked holds at once and can be undone. All reading and changing is in `src/lib/api/settings.ts`.

## Pull requests

`/pulls`: the open pull requests of everybody in the repositories in scope, from one answer of
`GET /api/v2/pulls`; the tabs, the search, the menus, the counts and the order are told in the
browser (`src/lib/model/pullList.ts`) and live in the URL:
`?state=failing|stopped|norun|approve|running|passed&q=&repo=a/b&author=&into=&sort=updated|opened`
(no `sort`: the server's order). `e` or the arrow of a row opens its details, which read
`GET /api/v2/pulls/{owner}/{name}/{number}` once. Other keys: `j`/`k`, `Enter` the pull request, `c`
its first cause, `f` the search, `Esc` clears the filters. The event stream has the list read again,
as on Actions and Main; a merge or a new title makes no event, so it is also read each minute, every
10 seconds while a forge does not answer. A `repo` that is not in scope is asked for by itself.

## Team

`/team?view=people|waits` (none: the view chosen last on this device): who has the move and who waits for
whom, from the same answer of `GET /api/v2/pulls` as Pull requests and from `GET /api/v2/people`, those who
took part in the pull requests of the last 90 days. `src/lib/model/team.ts` tells whose each pull request is
to move (`group`, `movers` and the `task` of its reviewers) and `src/lib/model/waits.ts` the threads: from who
waits to who can move it, their places chosen so that few cross. A window narrower than 1180 px has them as a
list. Whether something waits too long is told by `isLate` alone. While the pointer is over the page or somebody is open, nobody changes places. Keys: `j`/`k`, `Enter`,
`Esc`, `v` the other view, `f` the search among more than 12 people. The fixtures' teams:
`POST /__fixture/team?mode=base|crowd|dense|edge|unread|partial|ci|none|alone&changed=1&history=1` until a reset.

## Stats

`/stats?days=14|28|56|84&repo=a/b,c/d&by=event|arch&mode=superseded&open=KEY` (none: 28 days, the
repositories in scope, by workflow, all agent time, no row open): what the pipelines took, from one
answer of `GET /api/v2/stats`; a workflow opened reads `GET /api/v2/stats/steps`. The numbers are of
whole UTC days up to yesterday, so no event has them read again: once an hour, after
midnight, and on coming back to the tab if it is time; every 15 seconds while the server counts its
history (`counting`), ever less often if that stands still (`src/lib/api/statsHold.ts`). A kept
report is read again on opening. A day or a week
that is not counted in full is said so, and never compared. All that knows the shape of the answers
is `readStats` and `readSteps` (`src/lib/model/stats.ts`); what each measure counts is told by the
hints of `src/components/stats/How.tsx`, which must say what `server/stats` does. Keys: `j`/`k`,
`Enter`. The fixtures' counts: `POST /__fixture/stats?mode=month|days|week|none|empty|quiet|error` until a reset.

## Flakes

`/flakes?days=14|28|56|84&repo=a/b,c/d&workflow=&q=&manual=true&sort=lost&view=map&step=ID&tab=failures|brief&day=YYYY-MM-DD`
(none: 28 days, the repositories in scope, the most flakes first, no step open): the steps that
failed and passed on the same code, from one answer of `GET /api/v2/flakes`. A step opened reads
`GET /api/v2/flakes/steps/{id}`, and by tab its `/failures`, a page at a time, or its `/brief`; the
lines around a cause that were not kept are read from its log (`/log?around=cause`). The days are UTC
and end today: the answers are read again each minute, every 15 seconds while the server counts its
history (`counting`). A number that is not counted, or is of code that is not known, is told as
that and never as none; an empty page says which of five reasons it is (`nothing` in
`src/lib/model/flakes.ts`, which alone knows the shape of the answers). What is counted is told by
`src/components/flakes/How.tsx`, which must say what `server/flakes` does. Titles of causes, logs
and the brief are text of the build: they are drawn as text only. Keys: `j`/`k`, `Enter`, `m` the
heat map (there Left and Right choose a day), `f` the filter, `Esc` closes the step. The fixtures'
flakes: `POST /__fixture/flakes?mode=` (`FlakesMode` in `fixtures/flakes.ts`) until a reset.

## The pipeline page

`/r/{owner}/{repo}/p/{number}`, three levels of disclosure: the overview (header, step bar, the
first cause, what else needs attention, the workflows, run details, the runs of the pull request
or of the branch), an open step (the tree on the left, the step panel on the right), and the step
panel's tabs (Log, Details). URL params:

| Param          | What                                                                                                                                                                                                                                                                                                   |
| -------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `step=ID`      | the open step                                                                                                                                                                                                                                                                                          |
| `L=N`, `L=A-B` | a line or a range of lines of its log, selected and in view; `L=40-12` is read as `12-40`                                                                                                                                                                                                              |
| `workflow=PID` | a workflow by its pid, as the forge's commit statuses link it: opens its leading failed step (the page's own rule: the surest cause shared by the most steps, else its first killed step) at its cause line, then the URL says `step` and `L`; a workflow without failures is outlined on the overview |

Keys on the page: `r` restart (the failed workflows when some failed, else all), `Shift C` cancel
(asks in place; `Esc` is no), `u` the pull request on the forge (the commit for other pipelines),
`l` open the log at the first cause. On an open step: `j`/`k`/`Enter` in the tree, `f` the step
filter, `/` the log search (`Enter` next match, `Shift Enter` previous; `.*` makes it an RE2
regex), `z` widen the log, `Esc` close. In the log: click a line number to select it, Shift-click
another to select the range; "Copy lines" copies at most 5000 lines; `End` goes to the end and,
on a step that has not ended, follows the tail again (scrolling up stops following).

The API calls: `GET /api/v2/pipelines?repo=&number=` (number → id, unless a cached list knows it)
and `GET /api/v2/pipelines/{id}` before the content; after it, `explain` of the leading failed step,
`GET /api/v2/pipelines?repo=&pull_request=` (or `&branch=`) for the runs, and the event stream.
An open step reads `log/meta` (every 3 s while it runs), log windows of 200 lines as they come into
view, with the colors of their tools (`styles=1`; `src/lib/paint.tsx` draws them), `explain` when it failed, and the log with `grep`/`regex` to search: one search goes
through 5 000 000 lines at most down, 200 000 up (and 40 asks), then says so, and searching again
goes on from there; a new search, another query or mode, or closing the step aborts the one under
way. Restart and
cancel are `POST /api/v2/pipelines/{id}/restart` (with an `Idempotency-Key`) and `/cancel`; right before the
first POST the page reads `GET /api/v2/whoami` once, and sends its `csrf` as `X-CSRF-TOKEN` (a
session cookie has one, a token none). A 401, how the server refuses a stale token, reads whoami
again and sends the POST once more if the token changed (a restart with the same
`Idempotency-Key`). The buttons are shown to everyone; a 403 says under the header that pushing
rights are needed.

## Run it against a server

```bash
STRATIM_URL=https://stratim.example.net STRATIM_TOKEN=<bot token with the read scope> pnpm dev
```

Use a [bot token](../docs/docs/20-usage/96-bot-tokens.md) with only the `read` scope, restricted
to the repositories you look at. Vite listens on 127.0.0.1 and proxies `/api` there, adding the
token (EventSource cannot send headers itself) to GET and HEAD requests of the page itself only;
any other request to `/api` is answered 403. The route takes the repository's full name and the
pipeline's number; API v2 finds pipelines by id, so the page takes the id from a cached list, or
asks `GET /api/v2/pipelines?repo=…&number=N`.

## API types

`src/lib/api/generated.ts` is generated from the server's frozen contract
(`cmd/server/testdata/api-v2.contract.json`) by `scripts/gen-types.ts` (Node, prettier only):

```bash
pnpm gen:types           # after the contract changes
pnpm gen:types --check   # CI (next-gen-types-check): fails if the file is stale
```

The contract marks no property required; `src/lib/api/types.ts` holds thin aliases that say which
ones the server always sends. Until the contract has them, `csrf` of whoami, `pid` of
workflows and steps and the cancel route are written by hand there and in `client.ts`, marked
`TODO(U2)`.

## Served by the server at the root

The server embeds `web-next/dist` (the Go package in `webnext.go`, as `web/` has `web.go`) and
serves it at `{root}/`, the old UI at `{root}/legacy/` (`{root}/next/…` redirects to `{root}/…`), where `{root}` is the server's root
path (the path of `WOODPECKER_HOST`, e.g. `/ci` of `https://example.net/ci`, else `""`). `make build-ui`, the release workflow and
`scripts/build_images.sh` build it. `dist/.gitkeep` is committed (the build puts it back after it
empties `dist/`), so the Go build compiles without a build of the UI; the server then answers
`{root}/` with 404.

The contract between the build and the server:

- **Placeholder.** The production build is made with Vite `base: '/BASE_PATH/'`. The server
  replaces every `/BASE_PATH` in the text files it serves (`.html`, `.js`, `.mjs`, `.css`,
  `.json`, `.map`, `.webmanifest`, `.svg`, `.txt`) with `{root}`, as it does for the old UI;
  binary files (fonts, images) are served as they are. So the URLs Vite writes into
  `index.html`, the chunks and the CSS (`url(...)` of the fonts) come out right for any root.
  `pnpm dev` keeps `base: '/'` (Vite's `command === 'serve'`).
- **Base at runtime.** The app reads `import.meta.env.BASE_URL`, which the build writes in as
  `/BASE_PATH/` and the server turns into `{root}/`: the router's `basepath` is it without the
  trailing slash, and it is the server's root for the API too (`src/lib/base.ts`):
  `fetch(root + 'api/v2/pipelines?…')` and `new EventSource(root + 'api/v2/events?…')`. Vite
  puts the base before the absolute paths of `index.html` and of the CSS (`/fonts/…` becomes
  `/BASE_PATH/fonts/…`), not before those in the code: there no path is written absolute
  (`/api/…`, `/fonts/…`), a file of `public/` is `BASE_URL + 'fonts/…'`.
- **Routes and caching.** Files under `assets/` (Vite's hashed names) are answered with
  `Cache-Control: public, max-age=31536000, immutable`, and 404 when missing. Any other file that
  is in `dist/` (e.g. `fonts/…` of `public/`) is answered with `no-cache` and an `ETag`. Every
  other path the server does not answer itself (the API, login, the old UI) is a route of the
  app: `index.html` with `no-cache` and an `ETag`.
- **The session.** It is the same origin as the old UI: the session cookie of a login there
  authenticates the API calls (`credentials: 'same-origin'`); `{root}/web-config.js` tells the
  user and the CSRF token, as for the old UI. A read answered 401 sends the browser to
  `{root}/login`, which the server forwards to the old UI's login.
- **Fixtures.** `pnpm build:fixtures` builds with `base: '/'` and the perf marks into
  `dist-fixtures/` (git-ignored), never into `dist/`, and `pnpm serve:fixtures` serves it from the
  fixture server. `scripts/build_images.sh --skip-ui` refuses a `dist/` that is not a production
  build (its `index.html` must have `/BASE_PATH/assets/`).

## Budgets

```bash
pnpm test              # Vitest: the event layer and the lists, the models, the log pages, the number lookup
pnpm size              # builds, then size-limit: the JS and CSS of every page and of each screen, fonts
pnpm test:budgets      # Playwright: builds with marks, serves it with the fixtures; the budgets (CPU slowed 4×)
                       # and the pipeline page's actions and log tools (tests/pipeline.spec.ts)
```

The JS and the CSS have a budget for what every page loads, and one for each screen: its chunk with
those it shares with other screens. They are in `scripts/size-parts.ts`; a new screen fails `pnpm size` until
it has its own.

What a phone or a tablet (up to 1179px) needs besides is in the `*Phone.css` files, in the layer `phone`: the frame's is
loaded by `index.html`, a screen's by the loader of its route (`loadScreen`), both with a media query, so a wide window
waits for neither. A narrow one waits for a screen's 0.4 s, then shows its title and a skeleton. They have budgets of
their own there. The frame's file has no rule of a single screen; the build checks this, and the widths (`page-css.ts`).

Both `size` and `test:budgets` build first, so they never measure a stale `dist/`. The first
`pnpm test:budgets` needs `pnpm exec playwright install chromium firefox`: the steps of the history (`back.spec.ts`)
run in both, and in CI the tests of a phone run in WebKit too. Each test prints
`BUDGET <name> <value> (budget <limit>)`. The app sets the User Timing marks the tests read
(`src/lib/perf.ts`) only in the build for them (`pnpm build:fixtures`, `VITE_PERF_MARKS=1`, base
`/`, in `dist-fixtures/`); a normal build has none.

Screenshots for comparison with the mockups (the list, the pipeline page, or both):

```bash
pnpm build:fixtures && pnpm serve:fixtures &
node tests/screenshots.ts <out dir> http://127.0.0.1:8787 graphite,espresso,porcelain,linen pipeline
```

## Layout

| Path                     | What                                                                                |
| ------------------------ | ----------------------------------------------------------------------------------- |
| `src/routes/`            | file-based routes (TanStack Router plugin → `src/routeTree.gen.ts`, committed)      |
| `src/components/`        | shell (rail, Jump to, scope, theme), pipelines list, pipeline page; CSS beside each |
| `src/lib/api/`           | generated API v2 types, their aliases, the typed client, number → id                |
| `src/lib/live/later.ts`  | asking for the stream before its code is there, and from which event it starts then |
| `src/lib/live/stream.ts` | the one EventSource per tab; events patch cached summaries in place                 |
| `src/lib/live/apply.ts`  | applying events to a summary (pure)                                                 |
| `src/lib/live/lists.ts`  | keeping the cached lists current from the events                                    |
| `src/lib/model/`         | the pipeline page's model; the list's filters, sections, selection                  |
| `src/lib/layout.ts`      | phone, tablet or wide, by the width; the CSS of narrow windows                      |
| `src/lib/reason.ts`      | why a read failed, as a sentence                                                    |
| `src/lib/sheets.ts`      | Back closes what is open over a page of a phone                                     |
| `src/styles/global.css`  | the four themes as CSS variables, Tailwind layers, base and atoms                   |
| `public/`                | the logo; Golos Text and Inconsolata (width 110), latin subsets, OFL                |
| `fixtures/`              | the fixture server and its synthetic data (two repositories, a week)                |
| `scripts/gen-types.ts`   | the generator of the API types                                                      |
| `scripts/page-css.ts`    | the check of the build: a screen's CSS begins with its root class, the frame's not  |
| `src/**/*.test.ts`       | the unit tests (Vitest)                                                             |
| `tests/budgets.spec.ts`  | the budget tests (Playwright)                                                       |
| `tests/back.spec.ts`     | the Back button of a phone with a sheet, Jump to or a filter open                   |
| `tests/phone*.spec.ts`   | the frame and the lists on a phone and a tablet                                     |
| `tests/styles.spec.ts`   | every screen looks the same whatever was open before it                             |
