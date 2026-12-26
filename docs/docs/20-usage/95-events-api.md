# Pipeline events API

`GET /api/v2/events` streams what happens to pipelines as [server-sent events](https://html.spec.whatwg.org/multipage/server-sent-events.html): one small, typed event per change of a pipeline, a workflow, a step or a pull request, instead of the whole pipeline on every change. It is meant for scripts, bots and agents that watch the CI: a pipeline of six workflows gives about nine events at the default severity, and one of a pull request one `pr.updated` more.

```bash
curl -N -H "Authorization: Bearer $TOKEN" \
  "$SERVER/api/v2/events?repo=owner/name&branch=main"
```

The web UI lives by it, and the CLI follows a pipeline over this API with [`woodpecker-cli pipeline watch`](../40-cli/30-watch.md).

:::warning
API v2 is unstable until it is released: fields, routes and values may still change in ways that break clients. Every answer of it carries `X-Stratim-API-Stability: unstable`; see [Compatibility](#compatibility).
:::

## Access

The stream needs a login: a personal access token as above, a [bot token](96-bot-tokens.md) with the `read` scope, or the session of the web UI. It carries the events of the repositories the user can read: all of them for an admin; otherwise the public and internal ones and those the user may pull by the permission the server has stored for them. The stream does not ask the forge; the rest of the API syncs the stored permissions with it once they are an hour old, and until then a stored pull counts. The user and these permissions are looked up again every minute while the stream runs, and the stream ends with an `end` frame once the user is gone or their tokens are reset. A bot token gets the events of the repositories it is restricted to only, and its stream ends once it expired or was revoked.

## Stream

A stream starts with a `retry` delay and a `hello` event, whose `id` is where the stream goes on from, then the replayed events (see [Reconnecting](#reconnecting)), then the events as they happen. An idle stream gets a `: ping` comment every 15 seconds. The ping has an `id` too: it moves the cursor past the events the server no longer keeps, none of which was for the stream, so that a quiet stream reconnects without a `reset`.

```text
retry: 3000

id: 1793934000000041
event: hello
data: {"v":1,"server":"https://ci.example.com","epoch":1793933999999999,"head":1793934000000041,"oldest":1793934000000001}

id: 1793934000000042
event: step.failed
data: {"v":1,"id":1793934000000042,"type":"step.failed","severity":"error","ts":"2026-11-06T03:12:08Z","repo_id":7,"repo":"owner/name","pipeline_id":812,"pipeline_number":345,"branch":"main","workflow":"build","workflow_id":4410,"step":"test","step_id":9911,"status":"failure","exit_code":1,"duration_s":31,"summary":"#345 build/test failure after 31s, exit 1"}
```

The name of an event always has a dot; the frames about the stream itself, `hello`, `reset` and `end`, never do. Ignore a frame without a dot that you do not know:

| Frame   | Data                                     | Meaning                                                                                                                                                                                                                     |
| ------- | ---------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `hello` | `v`, `server`, `epoch`, `head`, `oldest` | the schema version, the server's URL to build links with, the epoch of this run of the server, and the ids of the newest event and of the oldest kept; its `id` is the cursor to reconnect with until the first event comes |
| `reset` | `v`, `reason`, `epoch`, `head`, `oldest` | the events after the cursor given are not all kept: none is replayed, load the current state (see below)                                                                                                                    |
| `end`   | `v`, `code`, `retryable`                 | the stream ends: reconnect with the last id if `retryable`, stop if not. `too_slow` when the client did not read the events fast enough, retryable; `unauthorized` when the user is gone or their tokens were reset         |

`epoch` is the id the events of this run of the server start after: a new `epoch` is a server that restarted.

## Events

Every event is one line of JSON of at most 512 bytes; a `step.explained` with its `cause` takes at most 1536:

| Field                     | Meaning                                                                                                    |
| ------------------------- | ---------------------------------------------------------------------------------------------------------- |
| `v`                       | the schema version, `1`                                                                                    |
| `id`                      | the event's id, the same as the SSE `id`; the ids of a server grow by one across all its repositories      |
| `type`                    | what happened, see below                                                                                   |
| `severity`                | how much it matters, see below                                                                             |
| `ts`                      | when it happened, RFC 3339 in UTC                                                                          |
| `repo_id`, `repo`         | the repository: its id and full name                                                                       |
| `pipeline_id`             | the pipeline's id; 0 on `pr.updated`, which is of none                                                     |
| `pipeline_number`         | the pipeline's number in the repository                                                                    |
| `branch`                  | the pipeline's branch; of a pull request, its target branch                                                |
| `workflow`, `workflow_id` | the workflow, on workflow and step events; the workflows of a matrix share a name and differ in their ids  |
| `step`, `step_id`         | the step, on step events                                                                                   |
| `pull`                    | the number of the pull request, on `pr.updated` and on the events of a pipeline of one                     |
| `group`, `mover_role`     | on `pr.updated` of an open one, what it waits for and who has the move, see [Whose move](#whose-move)      |
| `attempt`                 | on workflow and step events, which run of it this is, from `2` on; left out for the first: see below       |
| `status`                  | the status of what the event is about after it                                                             |
| `exit_code`               | on the end of a step that started                                                                          |
| `ignored`                 | `true` on a failed step whose failure is ignored (`failure: ignore`)                                       |
| `duration_s`              | on an end, how long it ran in seconds                                                                      |
| `silent_s`                | on `step.stalled` and `step.resumed`, how long the step wrote nothing, see [Stalled steps](#stalled-steps) |
| `reason`                  | on `workflow.requeued`, why: `agent_lost`; more may be added                                               |
| `summary`                 | one line for a human, at most 160 characters, never taken from a log                                       |
| `cause`                   | on `step.explained`, why the step failed, see [Why a step failed](#why-a-step-failed)                      |
| `truncated`               | `true` when a name was cut to fit the event                                                                |

Names longer than 48 bytes are cut, end with `…` and mark the event `truncated`: the names of an event are for display, the ids are exact; the [pipelines](#pipelines-and-their-summaries) tell the whole names. New fields, event types, severities and statuses may be added within a schema version: ignore the fields and event types you do not know, and take a severity you do not know as above `error`.

| Type                | When                                                                             | Severity                                                                                                  |
| ------------------- | -------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------- |
| `pipeline.created`  | a pipeline is created                                                            | info                                                                                                      |
| `pipeline.blocked`  | a pipeline waits for approval                                                    | warning                                                                                                   |
| `pipeline.approved` | somebody approved one that waited                                                | notice                                                                                                    |
| `pipeline.started`  | its first workflow starts                                                        | notice                                                                                                    |
| `pipeline.finished` | it ended                                                                         | notice on success; error on failure, error or timeout; warning when killed, canceled or declined          |
| `workflow.started`  | a workflow starts                                                                | info                                                                                                      |
| `workflow.finished` | a workflow ended                                                                 | notice on success; error on failure, error or timeout; warning when killed; info when skipped or canceled |
| `workflow.requeued` | a workflow runs again from its start                                             | warning                                                                                                   |
| `step.started`      | a step starts                                                                    | debug                                                                                                     |
| `step.after`        | the commands of a step ended, its [`after`](./20-workflow-syntax.md#after) began | debug                                                                                                     |
| `step.finished`     | a step ended without failing                                                     | info on success; warning when killed; debug when skipped, or canceled before it started                   |
| `step.failed`       | a step failed, timed out or errored                                              | error; notice when its failure is ignored                                                                 |
| `step.explained`    | the cause of a `step.failed` was found                                           | that of its `step.failed`                                                                                 |
| `step.stalled`      | a running step wrote nothing for long                                            | warning                                                                                                   |
| `step.resumed`      | a stalled step wrote again                                                       | notice                                                                                                    |
| `step.log_deleted`  | somebody [deleted](#delete-a-log) the log of a step that ended                   | notice                                                                                                    |
| `pr.updated`        | a pull request changed                                                           | notice                                                                                                    |

A `pr.updated` tells that a pull request was opened, pushed to, renamed, closed or merged, or that its reviewers changed, their verdicts, its open threads, or that it conflicts with its base or is behind it, or that it waits for something else or for somebody else ([`group`](#whose-move)), or that another pipeline is the newest of its head now, or that one waits for an approval or no longer does. How far that pipeline is, its own events tell, which name the pull request too; its `status` is `open`, `closed`, `merged`, or `unknown` when the forge no longer tells of it. It has no `branch`, so a stream of one branch or pipeline does not carry it. Its [row](#pull-requests) is read with it in: a list whose `event_id` is that of the event or later has the change.

A step that started and ended between two updates of the server gives `step.finished` without `step.started`. Every step that ends gives an event, a skipped one too (at `debug`): a [summary](#pipelines-and-their-summaries) brought up to date with the events after it ends as the pipeline did.

An agent that is lost, as when its machine died, stops extending the lease of its workflow. After a minute the workflow goes back to the queue, for another agent to run it from its start: `workflow.requeued` tells it, with the `attempt` that is to come. All its steps are pending again; their states before no longer count, and their `step.started`, `step.finished` and `step.failed` come again. A step event tells the `attempt` of the step, a count of its own: it may differ from that of its workflow, so match a step event to its workflow by `workflow_id` and by the order of the events, not by equal attempts. A workflow whose agents were lost three times fails.

The severities, from the least: `debug` (progress nobody waits for), `info` (progress worth a look), `notice` (what one watching a pipeline waits for), `warning` (a human is needed, or a human stopped it), `error` (a failure).

## Filters

Query parameters narrow the stream; they combine with and:

| Parameter         | Meaning                                                                                             |
| ----------------- | --------------------------------------------------------------------------------------------------- |
| `repo`            | only of these repositories, by id or full name; may be given more than once, or separated by commas |
| `branch`          | only of pipelines of this branch                                                                    |
| `pipeline_id`     | only of the pipeline with this id                                                                   |
| `pipeline_number` | only of the pipeline with this number, of the one `repo` given                                      |
| `min_severity`    | the least severity, `notice` by default; `debug` gives every event                                  |
| `focus_pipeline`  | the id of a pipeline whose events come whatever their severity, down to `debug`                     |
| `type`            | only of these types, e.g. `step.failed`; may be given more than once, or separated by commas        |

`focus_pipeline` lets one stream follow one pipeline closely and everything else coarsely: e.g. `min_severity=warning&focus_pipeline=812` brings every event of pipeline 812, each step that starts and ends, and of the other pipelines only what needs a human. It only lowers the severity for that pipeline; the other filters still apply to its events, so with `repo` it has to be of one of those repositories, and with `type` only those types come. A reconnect with `Last-Event-ID` replays by the same filter, so a client that changes its focus opens a new stream from the id of the last event it got.

A repository or pipeline that does not exist, or that the user cannot read, answers 404 `not_found`; a malformed parameter 400 `invalid_request`, see [Errors](#errors). The names these parameters had before, `pipeline`, `number` and `types`, answer 400 too, as does `timeout` of a wait, rather than being ignored.

## Reconnecting

The server keeps the latest 10 000 events in memory; `STRATIM_EVENTS_BUFFER_SIZE` sets how many, from 1 to 100 000. A client that reconnects with the id of the last event it got in the `Last-Event-ID` header, as browsers do by themselves, or in the `since` parameter, is first replayed the events after it that match its filters. `since=oldest` replays every event kept; `0` is no cursor and answers 400.

Ids start, when the server starts, from the current time in microseconds, so they keep growing across restarts. Of a pipeline that was running when the server started, the events before the server saw it again are not made; once it finishes, its `pipeline.finished` is. When the events after the id are not all there any more, the stream sends `reset` instead of a replay and then goes on with the new events. Its `reason` is:

- `restart`: the id is from before the server started; the events in between are lost;
- `expired`: the id is older than the oldest event kept;
- `invalid`: the id is newer than the newest event.

After a reset, load the state you need from the API, e.g. the pipeline with `GET /api/v2/pipelines/{pipeline_id}`, and go on from its `event_id`.

## Waiting for a pipeline

`GET /api/v2/pipelines/{pipeline_id}/wait` waits until a condition of a pipeline is met and answers once, so that a script, a bot or an agent need not read the stream:

```bash
curl -H "Authorization: Bearer $TOKEN" \
  "$SERVER/api/v2/pipelines/812/wait?until=failed&timeout_s=600"
```

It needs a login and read access to the pipeline's repository, as the stream does; a pipeline that does not exist or that the user cannot read answers 404, a malformed parameter 400.

| Parameter   | Meaning                                                                                                     |
| ----------- | ----------------------------------------------------------------------------------------------------------- |
| `until`     | `finished` (the default), `failed`, `stalled`, or `step:<name>` with a name of at most 128 bytes; see below |
| `timeout_s` | how many seconds to wait at most; 50 by default, at most 1500                                               |

The conditions:

- `finished`: the pipeline ended, whatever its status.
- `failed`: a step failed, timed out or errored and its failure is not ignored, or a workflow or the pipeline did. Killed and canceled are not failures. A pipeline that ends without failing ends the wait too, with `met` false: the condition can no longer be met.
- `stalled`: a step of the pipeline [stalled](#stalled-steps): it runs and wrote nothing to its log for longer than its `stall_after`. A step stalled already answers at once. A pipeline that ends first ends the wait with `met` false.
- `step:<name>`: the step of the name ended, in any workflow; `step:<workflow>/<step>` names the step of one workflow. Of a matrix, whose workflows share their names, the wait ends once the step ended in each of them. The wait ends on any end of the step, also when it failed, was skipped or canceled: `step_status` tells how it ended. A pipeline whose steps are known and that has no such step answers at once with `met` false and the reason `no_such_step`.

The condition is checked against the pipeline as it is when the request comes, so a condition met already answers at once, and then after every event of the pipeline that may change it. The answer is always 200 with JSON, of about 4 KB at most; `done` tells the condition is met, or can no longer be:

```json
{
  "v": 1,
  "done": true,
  "met": true,
  "reason": "step_failed",
  "until": "failed",
  "pipeline": {
    "id": 812,
    "repo_id": 7,
    "repo": "owner/name",
    "number": 345,
    "trigger": "pull_request",
    "branch": "main",
    "source_branch": "fix-nulls",
    "target_branch": "main",
    "commit": "4f1c…",
    "pull_request": "57",
    "title": "Fix the null bitmap",
    "status": "running",
    "created_at": "2026-11-06T03:11:30Z",
    "started_at": "2026-11-06T03:11:40Z",
    "steps_total": 38,
    "steps_ok": 30,
    "steps_failed": 1,
    "eta_s": 1500,
    "failed_steps": [
      {
        "id": 9120,
        "name": "test",
        "workflow_id": 901,
        "workflow": "build",
        "status": "failure",
        "exit_code": 1,
        "started_at": "2026-11-06T03:11:37Z",
        "finished_at": "2026-11-06T03:12:08Z",
        "duration_s": 31
      }
    ],
    "url": "https://ci.example.com/r/owner/name/p/345",
    "commit_url": "https://github.com/owner/name/commit/4f1c…",
    "pull_request_url": "https://github.com/owner/name/pull/57"
  },
  "summary": "#345 running · 30/38 ok · 1 failed · ETA 25m",
  "event": { "v": 1, "id": 1793934000000042, "type": "step.failed", "...": "..." }
}
```

| Field         | Meaning                                                                                                                                                                                                                                                                                                                                                                                                                     |
| ------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `done`        | whether the wait is over: the condition is met, or can no longer be; a wait not done may be asked again                                                                                                                                                                                                                                                                                                                     |
| `met`         | whether the condition is met; `false` when it can no longer be                                                                                                                                                                                                                                                                                                                                                              |
| `reason`      | of a wait done: `pipeline_finished`, `pipeline_failed`, `workflow_failed`, `step_failed`, `step_finished`, `step_stalled` or `no_such_step`; of one not done: `timeout` or `server_stopping`                                                                                                                                                                                                                                |
| `until`       | the condition waited for                                                                                                                                                                                                                                                                                                                                                                                                    |
| `step_status` | of `step:<name>`, the status the step ended with; of steps of the name that ended differently, the one that matters most: `error`, `failure`, `timeout`, `killed`, `canceled`, `declined`, `success`, `skipped`                                                                                                                                                                                                             |
| `pipeline`    | the pipeline as [the pipelines](#pipelines-and-their-summaries) tell of it: `steps_total` counts its steps that are not skipped, `steps_ok` the ones that succeeded, `steps_failed` the ones that failed and whose failure is not ignored, `steps_credited` the ones a restart did not run as they passed before, which are in none of the other counts, `failed_steps` the first 5 of those that failed; `eta_s` see below |
| `summary`     | the pipeline in one line for a human                                                                                                                                                                                                                                                                                                                                                                                        |
| `event`       | the event after which the wait ended, as the stream has it; none when the condition was met already                                                                                                                                                                                                                                                                                                                         |

When the timeout passes first, the answer has `done` false and the reason `timeout`; when the server stops, `server_stopping`. Both tell the pipeline as it is then: ask again to go on waiting. A server that stops and no longer knows whether the user may read the pipeline answers 503 `server_stopping` instead. While the server restarts, a proxy in front of it answers 502 or 503: ask again after a backoff. The default timeout is below the minute a proxy commonly lets a request be idle; a proxy has to let a request take as long as a longer timeout given, see [long polls and streams](../30-administration/10-configuration/10-server.md#long-polls-and-streams).

The summary reads `#<number> <status> · <ok>/<steps> ok · <failed> failed · ETA <time left>`: the failed part only when a step failed, the steps only when the pipeline has them. The time left, also in `eta_s`, is how long the latest successful pipeline of the same branch and event (push, pull request, …) took minus how long this one has run, rounded up to minutes; there is none when there is no such pipeline, the pipeline has no branch, it ended, or it has run longer already.

### Waiting for the pipelines of a commit

`GET /api/v2/wait?repo=<owner/name or id>&commit=<full sha>` waits, as the wait for a pipeline does, for every pipeline of a commit: those that exist and those made while it waits, a push and a pull request alike. The commit is its full sha, 40 or 64 hex digits in any case; a shorter one answers 400. A repository the user cannot read answers 404, whether the commit has a pipeline there or not. `until` and `timeout_s` are as above.

With `until=finished` it is done once every pipeline of the commit ended, and `status` is the worst of theirs (error, failure, timeout, killed, canceled, declined, success, skipped); with another condition it is done once one of them met it, named by `met_by`, or once none can. `pipelines` are the pipelines of the commit, oldest first, each as the wait for it alone tells it. A commit with no pipeline is not done, unless none came 10 minutes after the server was first asked for it (`no_pipeline_after_s`): then it is done with the reason `no_pipeline`, as of a commit whose CI was skipped or whose webhook was lost.

```bash
curl -H "Authorization: Bearer $TOKEN" \
  "$SERVER/api/v2/wait?repo=owner/name&commit=$(git rev-parse HEAD)&timeout_s=600"
```

## Pipelines and their summaries

`GET /api/v2/pipelines?repo=<repo>` lists the pipelines of a repository, or of several, newest first, a page at a time; `GET /api/v2/pipelines/{pipeline_id}` tells of one pipeline with its workflows and their steps. Both need a login and read access to the repository, as the stream does: a repository or pipeline the user cannot read answers 404, a malformed parameter 400.

| Parameter         | Meaning                                                                                                                                                                                                                                                                                                                                                                       |
| ----------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `repo`            | the repository, by its id or full name; required. May be given more than once, or separated by commas, for the pipelines of up to 20 repositories                                                                                                                                                                                                                             |
| `number`          | the pipeline with this number, of the one `repo` given: a page with it alone, or an empty one                                                                                                                                                                                                                                                                                 |
| `branch`          | the pipelines of the branch, as the forge tells it (see below)                                                                                                                                                                                                                                                                                                                |
| `branch_contains` | the pipelines of the branches with this in their name, whatever its case (on SQLite, and on Postgres of the locale C, that of ASCII letters) but not its accents, 255 bytes at most: the pull requests from them, those of forks too, and the pipelines of them that are not of a pull request. The pull requests into them are not in it. `branch` is the whole name instead |
| `commit`          | the pipelines of the commit: its sha or the start of it, 4 hex digits at least                                                                                                                                                                                                                                                                                                |
| `pull_request`    | the pipelines of the pull request, by its number on the forge                                                                                                                                                                                                                                                                                                                 |
| `status`          | the pipelines in one of the statuses, separated by commas, e.g. `failure,timeout,error`                                                                                                                                                                                                                                                                                       |
| `event`           | the pipelines of one of the events (see below); may be given more than once, or separated by commas                                                                                                                                                                                                                                                                           |
| `author`          | the pipelines of the author, by the exact login; its case counts as the database's collation tells: MariaDB and MySQL ignore it, Postgres and SQLite do not                                                                                                                                                                                                                   |
| `cron`            | the pipelines the cron with this name made, by its whole name, e.g. `perf-bench/nightly`; its case counts as the database's collation tells: MariaDB and MySQL ignore it, Postgres and SQLite do not                                                                                                                                                                          |
| `limit`           | how many pipelines a page has, 1 to 100, 20 by default                                                                                                                                                                                                                                                                                                                        |
| `cursor`          | the `next_cursor` of the page before; the last page has none                                                                                                                                                                                                                                                                                                                  |

The events are those of the forge's webhooks and of Stratim: `push`, `pull_request`, `pull_request_closed`, `pull_request_metadata`, `tag`, `release`, `deployment`, `cron` and `manual`; an item tells its event as `trigger`.

The pipelines of several repositories come in one list, newest first across them, and `next_cursor` goes on across them too; each item tells its `repo_id` and `repo`. Every repository given has to be one the user can read: one that is not answers 404 and names it in the message, with `param` `repo`. `number` with no repository or with more than one answers 400.

```json
{
  "items": [{ "id": 812, "repo_id": 7, "repo": "owner/name", "number": 345, "status": "running", "...": "..." }],
  "next_cursor": "811",
  "event_id": 1793934000000041
}
```

A pipeline's `branch` is the branch the forge tells of it: of a pull request, the branch it goes into on GitHub, Gitea and Forgejo, the one it comes from on GitLab and Bitbucket. `source_branch` and `target_branch` are those of a pull request on every forge. With `from_fork`, `source_branch` is a branch of another repository: one of the same name here is not the same. So `branch=main` gives the pull requests into `main` too on GitHub, while `branch_contains=fix-join` gives the pushes to `fix-join` and the pull requests from it on every forge. Pull requests whose pipelines were made before the server kept `source_branch` of them are not found by it.

A pipeline has the fields of `pipeline` in the [answer of a wait](#waiting-for-a-pipeline): its repository, number, `trigger` (`push`, `pull_request`, `tag`, `cron`, `manual`, …), `cron` (the name of the cron that made it, left out when none did), branch, commit, `pull_request` (the number of a pull request pipeline), `title` (the first line of the commit message or the pull request's title, cut to 200 characters: text of whoever wrote it), author and `author_avatar` (the URL of their picture, when the forge told it), status, `created_at`, `started_at` and `finished_at`, the counts of its steps, the first 5 steps that failed, and three links: `url`, its page on this server; `commit_url`, its commit on the forge, when the forge tells it (GitHub); `pull_request_url`, its pull request on the forge. A pipeline also has `error`, the first error of the pipeline itself rather than of a step (why it did not run: its config did not parse or compile, or a secret may not be used for its event), on one line and cut to 200 characters, and `warnings`, how many warnings of its config it has (a deprecated or unwise field; it ran all the same); both are left out when there are none. A blank error's text is told as `<type> error`, so `error` is there exactly when the pipeline has an error that is not a warning. The summary adds `errors`, the errors first and then the warnings, at most 20 in all, each with its `type` (`linter`, `deprecation`, `compiler`, `generic`, `bad_habit`; more may come), `message` (cut to 1000 characters; the server's text, which may quote the config), `is_warning`, and where in the config it is (`file`, `field`) and a `docs` page when known (an http(s) URL of at most 500 characters, else left out); `errors_total`, how many errors the pipeline has, which with `warnings` tells how many `errors` leaves out; and `workflows`, each with its `steps`. Names are whole, unlike in the events; a step's `error` is cut to 200 characters. Times are RFC 3339 in UTC and left out until they are so.

A workflow of a summary tells its `agent` once one took it: its `id`, and its `name` for those who may push (a bot token needs the `restart` scope as well), unless the agent is gone, as one the autoscaler removed. A pipeline canceled ends at once, its workflows only when their agents stopped them and ran their finalizers: until then a workflow, its status still `running` or `pending`, has `stopping` `true` and `stopping_since`, when the pipeline was canceled. A client that follows the events marks them itself: a `pipeline.finished` with the status `killed` or `canceled` makes the workflows not ended stopping, and the `workflow.finished` of each ends that. No event tells the agent: read the summary again when a workflow without one starts.

A restart of the failed workflows tells the ones it took over in `reused`, each with its `name`, the `pipeline_number` it ran in or still runs in, and its `status`. The pipeline ends once each of them ended and counts their status, so one can fail with no failed step of its own. `other_variables` of one are the names of the variables it ran with as they are not in this pipeline: missing in one of the two, or of another value. It is not run again for them. With `pipeline_deleted` `true` the pipeline it ran in was deleted. One with `awaits_rerun` `true` runs only with another restart, once the pipeline ended. In the pipeline restarted, a workflow that did not pass and ran again elsewhere has `superseded_by`, the number of the pipeline that did it; so has one in `reused`. A restart that was canceled does not count. Once a pipeline ended and each workflow that did not pass has it, its own and those in `reused`, the pipeline has it as well: `superseded_by` is then the number of the newest restart, the one to go on with, and `superseded_by_id` its id. The status of the pipeline stays what it is; of the pipelines of a commit it no longer counts for the end of a wait. In the lists of pipelines it is told too, in those of pull requests it is not. `waited_for_by` are the restarts, each with its `id`, `number` and `workflows`, that took over a workflow which has not ended here: they do not pass if this pipeline is canceled. A workflow of a matrix has its `variant`, as `GO=1.26 OS=linux`, beside its `name`. No event tells any of these: read the summary again.

`deploy` is there of a deployment: `to` is its target, `task` its task, if it has one. `may_restart` is `true` of a pipeline you may restart, by your rights alone, a deployment only if you could [deploy](#starting-a-pipeline-by-hand) too; whether there is anything to restart, the [plan](#the-plan-of-a-restart) tells. A restart of failed workflows has a `restart`: `tries` are the pipelines it goes on from, the oldest first and itself last, the newest 10 of `tries_total`, each with its `id`, `number`, `status`, times and `failed_steps`, the first with the `cause` of its failure. A restart that was canceled is none of them. `earlier_deleted` is `true` if the pipeline the oldest of them went on from was deleted: what was before it is not known. `from_steps` are the steps its workflows go on from, and `saved_s` is about how many seconds the credited steps would take again, of those that run at once the longest, of the workflow where that is most.

A failed step, in `failed_steps` of a page and of a summary and in the `steps` of a summary, has a `cause` once the server [found why it failed](#why-a-step-failed) in the background: the first cause, as its `step.explained` told it, without the excerpt. The server keeps it, so it is there after the events are gone and after a restart; its title without control characters. A cause the server could not keep within 5 seconds is still sent in its `step.explained`, and counted in the metric `woodpecker_explain_cause_save_failures_total`. A step whose cause is not found yet, or none was, has no `cause`; neither has the `pipeline` of the answer of a wait, which stays small. The whole explanation, with the lines of the log, is that of `/api/v2/steps/{step_id}/explain`.

A step in the `steps` of a summary has an `image_digest` once it ended: the digest its image has in its registry, as `sha256:…`, so that `<repository>@<image_digest>` is the image it ran in though the tag moved. It is that of the manifest for the platform the step ran on, or, where the agent's Docker does not keep that one, of the index the image was pulled by. It is left out when the agent [does not know it for sure](../30-administration/10-configuration/11-backends/10-docker.md#image-digests), and for a step that did not run. While a workflow runs again after its agent was lost, its steps have none until they end again.

A step with an [`after`](./20-workflow-syntax.md#after) has an `after` there from its start: its `status` is `pending` while the commands run, then `running`, and `success`, `failure`, `timeout` or `killed` once it ended. The step itself stays `running` until then. `commands_status`, `commands_exit_code`, `commands_finished_at` and `commands_error` tell how the commands ended; the `status` and `exit_code` of the step are those of both, with the exit code of the commands, or of the `after` if only that failed. `started_at`, `finished_at`, `exit_code` and `error` are of the `after` itself, and `log_from` is the number of its first line in the log of the step. `until` is when it ends at the latest: while it runs, and of a canceled pipeline as soon as the cancel is told of.

```json
{
  "id": 9120,
  "name": "test",
  "status": "failure",
  "...": "...",
  "cause": {
    "kind": "gtest",
    "title": "gtest: ColumnstoreRowgroup.SerializeNulls failed at rowgroup-tests.cpp:211",
    "line": 1187,
    "confidence": "high",
    "untrusted": true
  }
}
```

`event_id` is the newest event when the answer was read: the pipelines are as they were after it, and the events after it, from the [stream](#stream) with `since=<event_id>` or `Last-Event-ID`, bring them up to date. Each event tells the status of what it is about after it, so applying an event that came before the read changes nothing.

Each answer has an `ETag`. Asked again with `If-None-Match` and that tag, a page or summary that did not change answers 304 without a body. The tag does not change with `event_id` or `eta_s`, which change without the pipelines: the `X-Stratim-Event-ID` header tells the current `event_id`, also with a 304, and the stream goes on from it. An answer is compressed with gzip for a client that sends `Accept-Encoding: gzip`, and the server's time is in the `Server-Timing` header.

## Repositories

`GET /api/v2/repos` lists the repositories of the user: the active ones the user has a permission on, as their forge told it at their last login or sync, and may read. The repository of the newest pipeline comes first, those without a pipeline last, by name. A bot token restricted to repositories lists only those. A client that shows the pipelines of "my repositories" asks for these first, then for their pipelines with `GET /api/v2/pipelines?repo=…` (up to 20 repositories at a time).

| Parameter | Meaning                                                                                                                                                                    |
| --------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `repo`    | the repositories to tell of instead, by id or full name, 20 at most, in the order given; also one that is turned off. 404 when there is one you may not read, or none such |
| `limit`   | how many repositories without `repo`, 1 to 200, 50 by default                                                                                                              |

```json
{
  "items": [
    {
      "id": 7,
      "full_name": "owner/name",
      "owner": "owner",
      "name": "name",
      "default_branch": "main",
      "forge_url": "https://github.com/owner/name",
      "private": true,
      "org_id": 3,
      "active": true,
      "timeout_minutes": 60,
      "rights": { "pull": true, "push": true, "admin": false, "state": "fresh", "told_at": "2026-12-24T09:30:00Z" }
    }
  ]
}
```

`active` is `false` of a repository that is turned off, and `timeout_minutes` is how long a pipeline of it may take. `rights` are what you may do there, or what the bot token may: without the `restart` scope it does not push, and it never administers.

#### How far rights are known

The forge tells who may do what, and an answer does not wait for it. `state` tells how far the rights can be relied on, and `told_at` when the forge told them:

| `state`   | Meaning                                                                         | What to show                                                                   |
| --------- | ------------------------------------------------------------------------------- | ------------------------------------------------------------------------------ |
| `fresh`   | the server acts by them as they are                                             | what they allow                                                                |
| `stale`   | told a while ago: the forge is asked again before they are used, and may differ | what they allow, and since when they are known; an action may still be refused |
| `unknown` | the forge never told them: you may do what everybody may, and perhaps more      | what they allow, and that more may come                                        |

Asking for a repository with `repo` has the forge asked beside the answer when they are not `fresh`, every 30 seconds at most: ask again a few seconds later. So it is of a repository you were given access to since you logged in: it answers 404, as one there is not, until the forge told of it. When the forge does not answer, rights that are not `fresh` let you only read until it does. So long, what only those who may push see, such as the names of agents, or the settings for admins, is left out of every answer.

`default_branch` is the default branch as the forge told it, empty when it told none; `forge_url` is left out when it is not known. The answer has an `ETag` and is compressed as a [page of pipelines](#pipelines-and-their-summaries) is; a malformed `limit`, or a `repo` that names none, answers 400.

`GET /api/v2/repos/state` tells how repositories are, each in a few words and numbers, for a client that shows many at once. `repo` selects them, by id or full name, 50 at most, in the order given; without it they are the user's, as above, the first 50.

```json
{
  "items": [
    {
      "repo": "owner/name",
      "repo_id": 7,
      "state": "red",
      "main": "green",
      "main_running": true,
      "crons_red": 0,
      "crons_missed": 1,
      "pulls_open": 23,
      "pulls_red": 4
    }
  ],
  "event_id": 5120
}
```

`main` is `green` or `red` as the last run of the default branch that ended so, also while a newer one runs, which `main_running` tells; `none` without one. `crons_red` counts the enabled crons that are red, `crons_missed` those whose last run [could not start](./45-cron.md#when-a-cron-cannot-start). `state` is `red` when any of the three is, else as `main`. [Default branches and crons](#default-branches-and-crons) tells which and why.

`pulls_open` counts the open pull requests, `pulls_red` those of them whose newest pipeline on their head failed: the `total` and `fix_ci` of [their list](#pull-requests). Both are absent while the pull requests are not known, and `errors` tells why, with the codes of that list. The answer has an `ETag` and an `event_id`, and comes from what the server keeps after each event: no forge is asked.

## Organizations

`GET /api/v2/orgs` lists your organizations: your own, with `personal`, first, then by name those of the repositories you may read by a permission of the forge, if you are a member. It is not for bot tokens.

```json
{
  "items": [
    { "id": 2, "name": "anna", "personal": true, "rights": { "admin": true, "state": "fresh" } },
    { "id": 3, "name": "acme", "personal": false, "rights": { "admin": false, "state": "unknown" } }
  ]
}
```

`rights.admin` tells whether you may administer it, and `rights.state` [how far that is known](#how-far-rights-are-known): `fresh` for ten minutes after the forge told it. It is `unknown` after the server started, and such an organization may turn out not to be yours: it is gone from the list then. The forge is asked beside the answer, so ask again a few seconds later.

## Pull requests

`GET /api/v2/pulls` lists the open pull requests of repositories, as their forges list them, each with the CI of its head commit. It is what the Actions page of the web UI shows. Of GitHub it also tells who reviews them, the open threads, and whether they merge.

| Parameter | Meaning                                                                                                                                                                                                                                                                              |
| --------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `repo`    | the ids or full names of the repositories, 20 at most; none for the user's repositories, as `/api/v2/repos` lists them                                                                                                                                                               |
| `author`  | the forge login of the author, in any case and also as `@login`: only their pull requests are listed, the counts are of all                                                                                                                                                          |
| `person`  | a forge login, given as `author` is: only the pull requests they have to do with, as the author, who has the move, who owes a review or who awaits an answer; the counts are of all. Who may approve pipelines is not known by login: `ci_blocked` ones are found for nobody by that |
| `number`  | only the open pull requests with one of these numbers, 100 at most; the counts are of all                                                                                                                                                                                            |

```json
{
  "items": [
    {
      "repo": "owner/name",
      "repo_id": 7,
      "number": 412,
      "title": "Fix the outer join",
      "author": "leonid",
      "author_avatar": "https://avatars.githubusercontent.com/u/1",
      "draft": false,
      "source_branch": "fix/join",
      "target_branch": "main",
      "head_sha": "3f2a1c9…",
      "url": "https://github.com/owner/name/pull/412",
      "state": "open",
      "synced_at": "2026-12-01T10:05:40Z",
      "reviewers": [
        {
          "login": "anna",
          "team": false,
          "requested": false,
          "state": "approved",
          "reviewed_at": "2026-12-01T09:40:00Z"
        },
        { "login": "owner/storage", "team": true, "requested": true }
      ],
      "reviews": "read",
      "reviews_read_at": "2026-12-01T10:02:14Z",
      "threads_open": 2,
      "mergeable": "no",
      "merge_state": "conflicts",
      "conflict_since": "2026-12-01T08:12:00Z",
      "group": "ready_red",
      "mover_role": "author",
      "movers": ["leonid"],
      "waiting_since": "2026-12-01T10:02:11Z",
      "also": ["open_threads", "conflicts"],
      "unanswered": [{ "login": "boris", "since": "2026-12-01T09:12:00Z" }],
      "bucket": "fix_ci",
      "since": "2026-12-01T10:02:11Z",
      "attempt": 2,
      "head": { "id": 812, "number": 4567, "status": "failure", "failed_steps": [] },
      "workflows": [
        { "name": "mtr-arm64", "status": "failure" },
        { "name": "build", "status": "success" }
      ]
    }
  ],
  "counts": { "fix_ci": 1, "rerun_ci": 0, "approve": 0, "running": 2, "green": 3, "total": 6 },
  "moves": 2,
  "reviewers_silent_after_s": 172800,
  "event_id": 1793934000000041
}
```

`head` is the newest pipeline of the pull request on its head commit, as [a page of pipelines](#pipelines-and-their-summaries) tells it, `null` when none ran there; `attempt` counts the pipelines on the head commit. `bucket` is the first that fits:

| Bucket     | The head pipeline                                        |
| ---------- | -------------------------------------------------------- |
| `fix_ci`   | failed (a timeout and an error too), or runs on failing  |
| `approve`  | waits for an approval                                    |
| `running`  | runs or waits to run                                     |
| `rerun_ci` | is missing, or was killed, canceled, declined or skipped |
| `green`    | succeeded                                                |

`reviewers` are who was asked for a review or gave one, neither bots nor the author; `state` is `approved`, `changes_requested`, `commented` or `dismissed`, absent before a review. `threads_open` are the threads on the code that are not resolved, the last word not the author's; absent while they are not known. `mergeable` is `yes`, `no` or `unknown`, which it is for a moment after each push to the head or the base; `conflict_since` and `behind_since` stay through that until the pull request is known not to be so any more. `merge_state` is `ready`, `behind` (it needs the newest commits of its base), `blocked` by a rule of the base, `conflicts` or `unknown`. `reviews` tells of an open one whether that is known: `read`, `unread` when it will be read, `unsupported` when its forge is not asked for reviews. `reviews_read_at` is when the forge last told the reviewers and the threads, up to a day ago when nothing told of a change since; it is absent while they are not read, and for forges that are not asked for reviews. It says nothing of `mergeable` and `merge_state`, which are asked apart.

`reviews_stale` is `true` on a pull request whose reviews, or whether it merges, are told as they were 15 minutes ago or before though they changed or may have. `author_bot` is `true` when the author is a bot.

### Tickets

A pull request and a pipeline have `tickets` when their title or their branch names tickets of a [tracker](./75-project-settings.md#trackers) of the repository, 8 at most, those of the title first:

```json
"tickets": [{ "key": "ABC-12", "url": "https://jira.example.com/browse/ABC-12" }]
```

The branch is the one the work is on: the source branch of a pull request. The `head` of a pull request has none, as the pull request tells them. The server asks the tracker nothing, so a ticket told may not exist.

### Whose move

What each open pull request waits for is worked out as it, its review or its CI changes, and kept with it. `group` is what it waits for, each in one; `mover_role` is who has the move, `movers` their logins, `waiting_since` since when it waits for them: not since before the move became theirs, nor before the pull request was last reopened.

| `group`            | It waits                                                                    | `mover_role` |
| ------------------ | --------------------------------------------------------------------------- | ------------ |
| `main_red`         | for the default branch: it is red only on steps that fails too              | `main_owner` |
| `ready_red`        | for its red CI to be fixed, also while that still runs                      | `author`     |
| `draft_red`        | the same, a draft                                                           | `author`     |
| `ci_blocked`       | for its pipeline to be approved, a draft too                                | `admin`      |
| `no_ci`            | for a pipeline: none has a verdict on its head commit                       | `author`     |
| `draft_no_ci`      | the same, a draft                                                           | `author`     |
| `draft_green`      | to be marked as ready                                                       | `author`     |
| `dormant`          | for its author, for two weeks                                               | `author`     |
| `dnm`              | for nothing: its title tells not to merge it                                | `none`       |
| `reviews_unread`   | for its reviews to be read                                                  | `none`       |
| `retarget`         | for another base: the branch it is stacked on is gone                       | `author`     |
| `conflicts`        | for its conflicts to be resolved                                            | `author`     |
| `ci_only`          | for nothing CI knows: that is green, and the forge tells nothing of reviews | `none`       |
| `approved_behind`  | for the newest commits of its base, approved                                | `author`     |
| `approved_merge`   | to be merged                                                                | `author`     |
| `approved_blocked` | for what else a rule of its base wants, approved                            | `author`     |
| `awaiting_author`  | for an answer to its reviewers                                              | `author`     |
| `no_reviewer`      | for a reviewer to be asked                                                  | `author`     |
| `reviewers_silent` | for a reviewer to be asked again: none answered for two days                | `author`     |
| `awaiting_review`  | for a review                                                                | `reviewer`   |
| `in_progress`      | for its CI to end, or the forge to tell whether it merges                   | `none`       |

Where [no review is required](#settings), a pull request that lacks one is in the three `approved_…` groups as if it were approved, with `unreviewed` as `true`; `waiting_since` is then since it could be merged, or since the last word of a reviewer if that came later, not since the setting was changed. A review that somebody, or a team, was asked for is waited for all the same, until they approve or the request is withdrawn, and so is the answer to a reviewer. `approved_merge` is told only when the forge says that it can be merged: when a rule of the branch wants an approval, or one of an owner of the code, the group is `approved_blocked`, with `unreviewed` too. Which rule that is the server does not know. After a push to its base it stays in its group while the forge works out anew whether it merges, with `mergeable` as `unknown`: it can be merged when `mergeable` is `yes` again. One no pipeline ran on for a while is in `approved_merge` too, with `no_ci` or `ci_outdated` in `also`.

`also` are the obstacles the group does not tell of: `open_threads`, `conflicts`, `behind`, `ci_outdated` (the last pipeline ran on an older commit), `no_ci` (none ran at all), `no_reviewer`, `base_gone`, `dormant`, `do_not_merge` (its title says so, while another group comes first) and `ci_running`. `orphan` is why nobody will ever make the move, `movers` then being empty: `no_author` (their account is deleted), `bot_author`, `no_main_owner`, `no_reviewer` or `parked` (nobody is to merge it, and nothing tells since when it is so). More groups, roles, tags and reasons may come: take one you do not know as it is.

A reviewer who owes a review has a `task`: `review`, the first, or `re_review`, another, as the author moved since theirs or asked for one, since `task_since`. It is told also while the move is another's, where a review can be given: in `awaiting_review`, `reviewers_silent`, `awaiting_author`, the three `approved_…`, `in_progress` and `main_red`, and in `dormant` and `dnm` as if it were not that. No review is owed of a draft, nor before the CI is mended, a pipeline is approved, or a conflict is resolved. A team that is asked is nobody's own turn: it is among the `reviewers` with `team`, has no `task`, and a pull request of which only a team is asked is in `no_reviewer`. `reviewers_silent_after_s` of the list is how many seconds a reviewer may be silent before the group is `reviewers_silent`, and `moves` in how many of the pull requests in scope, whatever was asked for, the user who asks owes a review or has the move. `nobody` is how many of them nobody will move (`orphan`), `reviews_unread` of how many of them the reviews are not read yet, so that more moves may come, and `reviews_unsupported` of how many the forge tells no reviews; each absent when none. A default branch to repair is not among them: `moves` of the list of heads is how many of its rows are the user's to repair. `unanswered` are those whose question, comment or request for changes the author has yet to answer, `since` the first of these. All of it is absent of a pull request that is not open, and until it is first told, moments after the server starts.

A pull request is red as soon as something of its head pipeline failed, not only once that ended: a workflow, or a step whose failure is not ignored. A step with `failure: cancel` does not make it red: its pipeline is canceled, and has no verdict. It has `ci_running` in `also` then: more may fail, and what failed can be restarted at once. `waiting_since` is when the first failure was seen, and the end of the pipeline moves neither that nor the group: the end is told by the event of the pipeline alone. A workflow that lost its agent and runs again did not fail. While all that failed is what the default branch fails too, nobody has the move before the pipeline ended.

The default branch is broken when its last run failed and one before it, since the last green one, failed one of the same steps; its owner is who pushed there last, but for bots. A red pull request into it waits for that when every step it failed fails there too and its pipeline was made after the last green run, or, with none green among the last 1000, after the oldest of these. A single red run does not tell.

A pull request that is ready waits 10 minutes for a pipeline, in `no_ci`: after its last push, or after it was opened, made ready or opened again if that was later. With none by then none is expected, as in a repository that runs none for pull requests or after a change its workflows skip: it then waits for its review or to be merged like a green one, with `no_ci` or `ci_outdated` in `also`. One whose pipeline was killed or canceled stays in `no_ci`.

The reviews are read moments after a webhook tells of one, and once a day; whether the pull requests merge also every 5 minutes. For that the server adds the events `pull_request_review`, `pull_request_review_comment`, `pull_request_review_thread` and `issue_comment` to the webhook of a repository that lacks them, and changes nothing else of it. Where the owner's token may not do so, a review is read as the pull request is next seen to have changed, and one with threads every 30 minutes.

The list is in the order of the buckets, then the longest waiting first: `since` is when the head pipeline was first seen to fail while it ran, which its end does not move, else when it finished (or was made), or when the pull request was updated if no pipeline ran on its head. `workflows` are those of `head`, the worst first, 12 at most. No request waits for a forge: the server keeps the pull requests of every active repository in its database, also across restarts. It reads all open ones in the background, every minute, or every 5 minutes when the webhooks of the forge tell what changed, as those of GitHub do (less often when the repositories of one owner, whose token is used, take more than 20 calls of the forge together; every 10 minutes at the least) and a webhook of a pull request changes it at once, or has it read at once when the forge tells no more, unless the forge limits the token or does not answer: then once it takes calls again. `synced_at` is when the forge last told of one. A repository whose pull requests are read for the first time, once after it is activated, is named in `errors` with the code `warming` (ask again in a moment); one that was never read as its forge does not answer with `forge_unavailable` (`{"repo": "owner/name", "code": "forge_unavailable"}`); one not read for 15 minutes, or with a pull request the forge has not told of for as long, with `stale`, its pull requests still listed as last read; one of which only the reviews, or whether the pull requests merge, are told as they were 15 minutes ago or before, as the forge fails to tell or limits the token, with `reviews_stale`; one that is not active with `inactive`, its pull requests not read and not listed; the others are still listed.

`GET /api/v2/pulls/{owner}/{name}/{number}` tells of one pull request with its newest 60 pipelines, grouped by commit. The owner may hold slashes, as GitLab's groups do (`/api/v2/pulls/group/subgroup/name/12`):

```json
{
  "pull": { "number": 412, "state": "open", "bucket": "fix_ci", "…": "as in the list" },
  "commits": [
    {
      "sha": "a91c0de…",
      "title": "Keep NULL-rejecting filters on the outer side",
      "is_head": false,
      "attempts": [
        {
          "pipeline": { "id": 801, "number": 4509, "status": "failure" },
          "attempt": 1,
          "superseded": false,
          "workflows": [
            {
              "name": "rocky9-arm64",
              "pid": 3,
              "status": "failure",
              "duration_s": 840,
              "failed_step": { "id": 9911, "name": "build", "cause_title": "error: …" },
              "failed_step_names": ["build", "package"],
              "flaky": false
            }
          ]
        }
      ]
    }
  ],
  "rows": ["rocky9-arm64", "rocky9-amd64", "packaging"]
}
```

The commits are those with pipelines, the oldest first, and the head commit last, also when no pipeline ran on it. In a commit the attempts are the oldest first. `superseded` marks a pipeline that was killed or canceled while a newer one of the pull request was made: replaced, not red. `failed_step` is the first step of the workflow that failed, `failed_step_names` are the names of all that did. `flaky` marks a workflow that succeeded after it failed in an earlier attempt of the same commit. `rows` are the names of the workflows of all attempts, those that failed in the newest attempt on the head first. `state` is `open`, `closed` or `merged`, as the forge last told; `unknown` when only its pipelines tell of it (it ended before the server kept the pull requests of the repository, or was opened and ended between two reads and its webhook did not come; or its forge does not tell how one ended: GitHub does), or when it was open as its repository was deactivated; 404 when neither does.

Of GitHub the server also reads the pull requests that ended in the last 90 days, once after a repository is activated, with who reviewed them, and once a day those that changed since: it then tells of one it never saw open as of any other. It takes a while: some 10 minutes for one repository with a thousand of them. The repositories of one owner, whose token is used, take turns: with many of them it takes hours or days. It asks the forge only while more than 60 % of the token's hourly limit are left, the rest is for the open ones, and no `pr.updated` tells of them. An administrator sees how many repositories are not read yet in the metric `woodpecker_pull_histories_behind`. What was read stays as long as the repository is kept.

## People

`GET /api/v2/people` tells who takes part in the pull requests of repositories: who worked on one as its author, was asked for a review or gave one in the last 90 days. `repo` selects the repositories as for pull requests.

```json
{
  "items": [{ "login": "octocat", "forge_id": 1, "avatar": "https://avatars.example.com/u/1" }],
  "since": "2026-01-01T12:00:00Z",
  "errors": [{ "repo": "owner/name", "code": "history_reading" }]
}
```

Each is told once, by login, however many of the repositories they took part in; an account of another forge with the same login, told by `forge_id`, is somebody else. Bots and teams are left out, and it is not told how much somebody did. The server answers from what it keeps, the forge is not asked. `errors` has the codes of the list of pull requests, and `history_reading` while the pull requests that ended before the server knew the repository, or while it could not read it, are being read with their reviews, or that fails: who took part in none but those is missing until then. GitHub lists them; with the other forges somebody is known once they took part in a pull request the server saw open.

## Settings

`GET /api/v2/repos/{repo_id}/settings` tells the settings that hold for a repository, for whoever may read it:

```json
{
  "level": "repo",
  "id": 7,
  "name": "acme/engine",
  "can_change": true,
  "rights_state": "fresh",
  "version": "9657a53e88f7ad83",
  "settings": {
    "timeout_minutes": {
      "value": 90,
      "from": "org",
      "from_id": 3,
      "from_name": "acme",
      "inherited": 90,
      "can_change": true
    }
  }
}
```

A setting is one of the repository; its organization may set it for the repositories that do not. `from` is where the value comes from, `repo`, `org`, or `default` when neither sets it and it is as the server has it, or for `visibility` as the repository is on the forge. `from_id` and `from_name` are that repository or organization; `own` is what the repository sets itself, absent when it inherits, and `inherited` what holds without it. `can_change` tells whether you may change any of them, and each one. `changed` tells who changed the value last and when, on the repository or where it comes from, with `token` as the name of the bot token if one did; it is absent when nobody did, and of a `map` it tells of the entry that was changed last, or taken out. `GET /api/v2/orgs/{org_id}/settings` tells those of an organization in the same way, for its members.

[Project settings](./75-project-settings.md#where-a-setting-is-set) has the settings and their values. You are told those you may see: who sees the project, whose pipelines wait, what containers may do and the addresses of services are for admins. While `rights_state` is not `fresh`, you are told what a reader is and `can_change` is `false`: the [forge is asked](#how-far-rights-are-known) beside the answer, so ask again a few seconds later.

`trackers`, a setting of the type `map`, has `entries` by key and no value of its own. Each is told as a setting is, without `inherited` when nothing is:

```json
"trackers": {
  "can_change": true,
  "entries": {
    "ABC": {
      "value": { "url": "https://jira.example.com/browse/{key}" },
      "from": "repo",
      "from_id": 7,
      "from_name": "acme/engine",
      "own": { "url": "https://jira.example.com/browse/{key}" },
      "can_change": true
    }
  }
}
```

`value` is the rule, not what comes of it for one pull request: that is its `group` and `unreviewed`. More settings, more values of one and more places a value comes from may be added, so pass over what you do not know, and the default of a setting may change: set the value you rely on.

`PATCH` of the same paths changes them, for admins of the repository or of the organization. A [bot token](./96-bot-tokens.md) of an admin of the repository changes there, with the `settings` scope, those whose `token` is `true` in the schema: those of pull requests and builds, but `config_file`. `settings` has those to change, `null`, and nothing else, has one inherited again, those left out stay:

```json
{ "settings": { "timeout_minutes": 120, "review_before_merge": null }, "version": "9657a53e88f7ad83" }
```

A `map` is an object of its entries by key and is changed entry by entry: an entry left out stays, `null` has one inherited again, and `{ "off": true }` turns off one that is inherited: `{ "trackers": { "ABC": null, "DOC": { "off": true } } }`. `null` for all of it has all of it inherited. A list, as `approval.never_for`, is changed as a whole.

- `version`, as the `GET` tells it to who may change some, has the change refused with 409 when somebody changed the settings meanwhile; the `error` has the `settings` that hold now. Without it, two changes made at once are both kept, and the last one of the same setting holds.
- With `"dry_run": true` all is checked and told, and nothing is written. The `version` is the one that holds: send it with the change itself.

The answer is as that of the `GET`, with `changed`: the `key` of each setting that is another now, of a `map` the `entry` too, with what it `was` and `is`, and `was_from` and `is_from`, the levels that set them. A setting or a field there is not, or a value a setting cannot have, is answered with 400 and nothing is changed, as is one you may not change with 403. Where what an open pull request waits for or the tickets it names change with that, they are worked out again right after, repository by repository, and told by `pr.updated` [events](#events) for each that changed.

`GET /api/v2/settings/schema` tells which settings there are, for a client that shows or searches them, and the lists beside them, as the secrets are: no values, and the same for everybody. It rarely changes, so read it once and keep it with its `ETag`.

```json
{
  "sections": [
    {
      "key": "pull-requests",
      "title": "Pull requests",
      "about": "What a pull request waits for before it is merged, and where its tickets are.",
      "words": ["prs", "mrs", "merge", "reviews", "tickets"],
      "levels": [
        { "level": "repo", "see": "read", "change": "admin" },
        { "level": "org", "see": "read", "change": "admin" }
      ]
    }
  ],
  "settings": [
    {
      "key": "review_before_merge",
      "section": "pull-requests",
      "title": "Review before merge",
      "about": "Whether a pull request nobody was asked to review waits for a reviewer.",
      "words": ["approve", "approvals", "reviewers", "mandatory"],
      "type": "one_of",
      "options": [
        { "value": "required", "title": "Required", "about": "somebody is asked, and approves" },
        { "value": "not_required", "title": "Not required", "about": "its author may merge it" }
      ],
      "levels": [
        { "level": "repo", "see": "read", "change": "admin" },
        { "level": "org", "see": "read", "change": "admin" }
      ],
      "default": "required",
      "holds": "at_once",
      "token": true
    }
  ]
}
```

- `type` is `bool`; `one_of` the `options`, or `some_of` them, a list; `minutes`, a whole number, for others than the admins of the server at most `max`; `text`; `list`, of words; or `map`, entries by key. More types, sections and settings may come.
- `default` is what holds when nobody sets it, as the server is set to; `visibility` has none, as it is then as on the forge.
- `holds` is from when a change holds: `at_once`, or `next_pipeline`, from the next pipeline or restart on.
- `see` and `change` are who may at the `level`, a `repo`, an `org`, the `server`, or `you`, what each user has of their own: `read`, who may read the repository, is a member of the organization or has logged in to the server; `push`, who may push to the repository; `admin`, who administers the repository or the organization; `server_admin`. Compare them with the `rights` that [the repositories](#repositories) and [the organizations](#organizations) have for you, and leave out what you may not see. Without `change` there is nothing to change there.
- `token` is whether a [bot token](./96-bot-tokens.md) with the `settings` scope may change it, of a repository its owner administers.
- `words` are others to search by: what else a section or a setting is called, here or in other CI systems. What its key, title and options say is not repeated.
- The `key` of a section is in the address of its page. One without settings is a list, as `secrets` is, or a page of its own, as `queue` is.

### Who changed what

`GET /api/v2/repos/{repo_id}/settings/history` tells the changes of the settings, secrets, registries and crons of a repository, and which logs were deleted, the newest first:

```json
{
  "items": [
    {
      "id": 412,
      "change": "5b0f6c1e9a3d7c24",
      "at": "2026-12-24T09:30:00Z",
      "by": "anna",
      "level": "repo",
      "of": "acme/engine",
      "key": "timeout_minutes",
      "action": "changed",
      "was": 60,
      "is": 120,
      "was_from": "org",
      "is_from": "repo"
    },
    {
      "id": 408,
      "change": "c9e2a4410b7f5d86",
      "at": "2026-12-23T16:02:11Z",
      "by": "bob",
      "level": "repo",
      "of": "acme/engine",
      "key": "secrets",
      "entry": "deploy_key",
      "action": "changed",
      "was": { "events": ["push"] },
      "is": { "events": ["pull_request", "push"], "value": "new" }
    }
  ],
  "next_cursor": "408",
  "rights_state": "fresh"
}
```

- `key` is a setting, or `secrets`, `registries`, `crons`, `logs` or `forge`, a repository that was renamed, repaired or handed over, and `entry` the name of the one there, or of the entry of a `map`. A cron that was renamed, or a registry that got another address, is named as before the change, and `was` and `is` have both. What one save changed has the same `change`.
- `action` is `made`, `changed` or `deleted`; a setting is always `changed`.
- `was` and `is` are what held and what held then, of a setting; of the others, the fields that are others. A secret value is never told: `value` of a secret and `password` of a registry are `new` whenever one was given, `variables` of a cron are the names of those that changed, and of the address of a service only the host is told, with a `note` when the rest of it changed.
- The changes of the settings of the organization are told too, with `level` as `org`. `overridden` is `true` for one that does not hold here, as the repository sets its own now. The secrets and registries of the organization are not.
- You are told of what you may see, as with the settings; a bot token, whatever its scopes, is told what those who may push see, if its owner may, and never what is for admins. Of a secret or a registry it is told the name or the address, and that there is a new value; of the rest only that it is another, as those lists are closed to it.
- A cron of the [configuration](./45-cron.md) is changed there: only that it was turned on or off is told.
- `logs` are those of steps that somebody [deleted](#delete-a-log), told to the admins of the repository: `entry` is as `#4518 unit-tests`, and `was` has the `pipeline`, the `workflow`, the `step`, the `lines` of the log and its `attempts` if there were several.

`key` and `by`, a login, select: a `key` is one of those, or a section of the schema for all that is of it, as `builds` for its settings, or `repository` for what is told as `forge`; one that no changes are kept of, as `queue`, is refused with 400. `limit` is 50 unless given, 100 at most, and `cursor` takes the `next_cursor` of the page before. `GET /api/v2/orgs/{org_id}/settings/history` tells those of an organization, for its members. They are kept as long as the repository or the organization is.

### Which repositories set their own

`GET /api/v2/orgs/{org_id}/settings/overrides` tells which repositories of an organization do not follow its settings, for its members:

```json
{
  "settings": {
    "timeout_minutes": {
      "repos": 11,
      "own": [
        {
          "repo_id": 7,
          "repo": "acme/engine",
          "value": 240,
          "can_change": true,
          "changed": { "at": "2026-12-24T09:30:00Z", "by": "anna" }
        }
      ]
    }
  }
}
```

`repos` counts the active repositories of which you may see the setting, and `own` has those of them that set it themselves. A setting you see of none is absent, and so is a `map`. For a repository to follow again, change the setting there to `null`.

## Secrets and registries

`GET /api/v2/repos/{repo_id}/secrets` lists the secrets that hold in a repository, its own and those of its organization and the server, for who may push to it. No value is told:

```json
{
  "repo": "owner/name",
  "default_branch": "main",
  "can_change": true,
  "external": false,
  "configs_read": 4,
  "items": [
    {
      "name": "docker_password",
      "source": "repo",
      "events": ["push", "tag"],
      "images": [],
      "note": "of the robot account",
      "overrides": ["org"],
      "asked": "yes",
      "asked_by": [
        {
          "workflow": "packages",
          "steps": ["push"],
          "branch": "main",
          "pipeline": 812,
          "pipeline_at": "2026-12-24T10:00:00Z"
        }
      ]
    },
    { "name": "old_token", "source": "server", "events": ["push"], "images": [], "note_hidden": true, "asked": "no" }
  ]
}
```

- `source` is where it is set: `repo`, `org` or `server`; `overrides` where others of the name are, the nearest first. `images` are the only plugins that get it, none for every step.
- `overrides` closes the name whole: what is there is not used for other events or plugins either.
- `note` is told of a secret of the repository, and not to a bot token; else `note_hidden` is `true`, whether there is one or not.
- `asked_by` are the workflows whose steps ask for it by name, whether they run or not, as the configuration of `branch` said when the `pipeline` of that number was made, at `pipeline_at`: the default branch if it asks, else the one built last. `pipeline` is left out when it was deleted, as nothing in it was to run. `configs_read` is of how many branches it is known, 100 at most: the default one and those built last.
- `asked` is `no` when none does, and `unknown` when none is known to but `unsure` says that there may be more, each with its `reason`, and the `branch` and `pipeline` it was found in: `not_read` (no pipeline of the default branch read its configuration yet), `variables` (a jsonnet configuration reads the variables of a run), `names` (a step asks by a name made of variables), `broken` (the configuration of a branch has errors), `extension` (a service gives the configuration), `branches` (there are more than 100).
- `external`: a service outside is asked for more when a pipeline is made. What it gives is not told, and overrides what is listed.

`GET /api/v2/repos/{repo_id}/registries` lists the registries whose credentials hold, with the same rights: `address`, `source`, which may be `server_file` too, `overrides`, and the `username` of one of the repository, not to a bot token; else `username_hidden` is `true`. `docker.io` and `index.docker.io` are one registry. `never_used` is `true` for an address that no image is of, as one with a scheme or a path.

## Default branches and crons

`GET /api/v2/heads` tells whether the trunk is green: one row for the default branch of each repository and one for each of its crons, with their last 30 runs. `repo` selects the repositories as for pull requests.

```json
{
  "items": [
    {
      "repo": "owner/name",
      "repo_id": 7,
      "kind": "branch",
      "name": "stable-23.10",
      "branch": "stable-23.10",
      "state": "red",
      "red_since": { "id": 790, "number": 4510, "finished_at": "2026-11-30T18:01:00Z" },
      "last_green": { "id": 788, "number": 4508, "finished_at": "2026-11-30T16:40:00Z" },
      "commit": { "sha": "9f3c2ab…", "author": "octocat", "title": "Sort the parts (#77)", "url": "https://…" },
      "runs": [
        {
          "id": 812,
          "number": 4519,
          "status": "failure",
          "duration_s": 2460,
          "started_at": "…",
          "title": "…",
          "cause_title": "…"
        }
      ],
      "failed_steps": [],
      "failed_steps_total": 0,
      "break": {
        "owner": "octocat",
        "confirmed": true,
        "red_since": {
          "id": 790,
          "number": 4510,
          "finished_at": "2026-11-30T18:01:00Z",
          "commit": "77aa01c…",
          "commit_url": "https://…"
        },
        "last_green": {
          "id": 788,
          "number": 4508,
          "finished_at": "2026-11-30T16:40:00Z",
          "commit": "51be9d0…",
          "commit_url": "https://…"
        },
        "suspects": [
          {
            "pipeline_id": 790,
            "number": 4510,
            "commit": "77aa01c…",
            "commit_url": "https://…",
            "author": "octocat",
            "title": "Join by hash (#75)",
            "pull_request": 75,
            "created_at": "2026-11-30T17:20:00Z"
          }
        ],
        "suspects_total": 1,
        "compare_url": "https://…"
      }
    }
  ],
  "moves": 1
}
```

A cron whose last run could not start has `missed`, until one starts: `at`, when it was due, `code` and `text`, why, and `retry_at` while it is still tried again. Its runs are those before. [When a cron cannot start](./45-cron.md#when-a-cron-cannot-start) has the codes; more may come.

A cron that is off has `disabled`: its `state` is `none`, whatever its last run ended with, it has no `next_at`, and its runs are those it had. A client that counts the crons that run leaves it out.

The runs of a branch are the pushes to it, never pull requests, crons or manual runs, without those a newer push stopped; the runs of a cron are those it made. `runs` are the oldest first. `state` is that of the newest run that ended green (`success`) or red (a failure, a timeout or an error), `running` while the newest run runs or waits (to start, or for an approval), `none` without one; killed runs tell nothing. `waiting_since` is there while the newest run waits for an agent, none of its workflows started yet: since when, which is when it was queued, or later when it waited for something else first or was queued again, as after a restart of the server. It is left out while no agent would help: while the run waits for a place under a concurrency limit, or the queue is paused. It comes, changes and goes without an event: ask again after a while when the newest run is `pending`. A restart is as old as the run it restarts, only newer than that one: an old push restarted after a later one is still an old push, whatever its restart ends with; `runs` have it there too. `red_since` is the first run of the red streak up to now, however long ago it started, `last_green` the newest green run, `failed_steps` those of the newest red run, 20 at most of the `failed_steps_total`, with their causes; `commit` is that of the newest run. A cron row has its `schedule` and `next_at`: the schedule and next run are given to those who may push, and to a bot token if its owner may; others get the row and its runs without them. The red rows come first, also while a newer run of theirs runs, then the crons with `missed`, then the running ones, those that are off last; else by repository, the branch before its crons.

A red row has a `break`, judged as a run of it ends and kept: the forge is not asked, nor a log read. The default branch and every cron have their own, several crons of one branch too.

- `red_since` is the first of the runs in a row up to the last red one that failed one of the same steps. It is later than the row's when the row was red of something else before.
- `confirmed` tells that a run before the last one, since the last green one, failed one of the same steps, though a run between them may have failed only others: a single red run may be a flake. A failure that a restart only took over counts once. Everything else is told from the first one on. A cron that runs once a night need not wait for the next night: a restart of its failed workflows that fails the same confirms it, one that passes ends it.
- `owner` is who is to repair it: who pushed last of those whose run is red, of a cron who pushed last to its branch, whatever became of the run of that push. Who restarted a run is not, nor is a bot; with only bots it is empty.
- `suspects` are the pushes to the branch after the commit of `last_green` up to that of `red_since`, the newest first, 20 at most of the `suspects_total`, whatever became of their own runs. `pull_request` is the one the message of the commit names. There are none when both ran the same commit, nor while no green run is known (`last_green` is `null`). A push that made no pipeline is not among them; `compare_url`, the page of the forge with all that changed, has it. Only GitHub has one so far.

A cron that is disabled, deleted or named otherwise is not broken any more, nor is a branch that is not the default one any more. `break` is `null` on a red row for a few seconds at most after one is made.

The three answers have an `ETag`, which `synced_at` and `reviews_read_at` alone do not change, and are compressed as a page of pipelines is; their `event_id` is where to follow the [events](#stream) from.

## Crons

`GET /api/v2/repos/{repo_id}/crons` lists the crons of a repository as they are set up, by name, for who may push to it; how their runs went is told by [`/heads`](#default-branches-and-crons):

```json
{
  "repo": "owner/name",
  "default_branch": "main",
  "can_change": true,
  "items": [
    {
      "id": 3,
      "name": "nightly",
      "managed": false,
      "enabled": true,
      "schedule": "0 3 * * *",
      "timezone": "Europe/Berlin",
      "branch": "",
      "workflow": "test",
      "variable_names": ["TIER"],
      "variables": { "TIER": "full" },
      "next_at": "2026-12-02T02:00:00Z"
    }
  ]
}
```

`branch` is empty for the default one, `workflow` for all. `managed` tells of one of the [config](./45-cron.md#crons-in-the-config): it can only be turned on and off; `file` is the one it is written in and `key` its name there. `problems` keep it from running, as a repository that is turned off. `variables` are told to those who may push; a bot token needs the `restart` scope as well. `missed` is as that of `/heads`.

`POST` of the same path makes a cron: `name` and `schedule`, and any of `timezone`, `branch`, `workflow`, `variables` and `enabled`. `PATCH /api/v2/repos/{repo_id}/crons/{cron_id}` changes what is given and leaves the rest: an empty `branch` is the default one again, an empty `workflow` all, and `variables` are changed by name: a value is set, `null` removes the variable, and one that is not named stays. `DELETE` deletes it. A field that is wrong, or that there is none of, is answered with 400 and its name as `param`, a name taken, or a change of a cron of the config, with 409. A bot token needs the `settings` scope for these.

`POST /api/v2/repos/{repo_id}/crons/preview` takes the fields of a cron, and the `id` of the one they would change, and stores nothing:

- `problems` are what is wrong with it, each with its `field` and `message`; the `field` is `repo` when it is about none of the request. Those with `blocks` keep it from being saved, others only from starting. `part` is the one of a schedule that is wrong: `minute`, `hour`, `day_of_month`, `month` or `day_of_week`.
- `next` are the next 5 runs, none of one that is off; `skipped` the runs of the next year that do not come, as the clocks of the timezone skip them, and `repeated` those that come twice, as the clocks are set back over them, by those clocks.
- `cancels_last` tells that a run cancels the last one of the cron on the same branch if that still goes on, as the repository is set up; else both go on.
- `run` is what it would start now, as for a [pipeline started by hand](#starting-a-pipeline-by-hand); absent when a problem, as a branch that is gone, keeps it from being told. With `variables_hidden` it is worked out without the variables of the cron, whose values the token is not told.
- `names` are the names of crons that the config of the branch asks for in a `when`, each with the `workflow`, and the `steps` if they ask.

With `schedule_only` it tells the runs alone, and does not ask the forge.

## Why a step failed

When a step fails, its `step.failed` goes out at once. In the background the server then reads the step's log without escape sequences: all of its last 4000 lines, at most 2 MiB of them, and of the lines before them those that look like a cause, with 5 lines before and 30 after each, the first ones first, at most 2000 lines and 1 MiB. So the first compiler error of a build that went on with `ninja -k 0`, or an MTR test that failed early in a long run, is found as well as what the log ends with. It looks for the first cause by a fixed set of rules, the first that matches by the order below. When it finds one, a `step.explained` event follows with the fields of the `step.failed`, its severity, and the cause in `cause`:

```json
{
  "kind": "gtest",
  "title": "gtest: ColumnstoreRowgroup.SerializeNulls failed at rowgroup-tests.cpp:211",
  "line": 1187,
  "confidence": "high",
  "excerpt": [
    { "n": 1187, "text": "/src/tests/rowgroup-tests.cpp:211: Failure" },
    { "n": 1188, "text": "Expected equality of these values:" },
    { "n": 1189, "text": "[  FAILED  ] ColumnstoreRowgroup.SerializeNulls (3 ms)" }
  ],
  "untrusted": true
}
```

| Field        | Meaning                                                                                        |
| ------------ | ---------------------------------------------------------------------------------------------- |
| `kind`       | the rule that found it, see below                                                              |
| `title`      | one line about it, at most 160 characters                                                      |
| `line`       | the number of the log line it is at, as the UI shows it; none when it is at no line            |
| `confidence` | `high` when the log or the step's state names it, `medium` when it is likely, `low` for `exit` |
| `excerpt`    | the lines of the log that show it, each with its number; shortened by lines to fit the event   |
| `untrusted`  | always `true`: the title and the excerpt quote the log, see [Untrusted text](#untrusted-text)  |

| Kind         | Found by                                                                                                                                              |
| ------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------- |
| `oom`        | a compiler, linker or runtime out of memory (`Killed signal terminated program cc1plus`, an uncaught `std::bad_alloc`, …), an OOM kill, exit code 137 |
| `timeout`    | the step ran into its timeout                                                                                                                         |
| `error`      | the step could not run, e.g. its image could not be pulled                                                                                            |
| `mtr`        | a test of mysql-test-run that failed (`[ fail ]`, the `Failing test(s):` line) and did not pass on a retry, or an error of mysql-test-run itself      |
| `gotest`     | a test of `go test` that failed, at its first assertion that failed, a panic, a timeout or a data race, or a package that did not build               |
| `playwright` | a Playwright test that failed and did not pass on a retry, at its first error; the title leaves out the browser                                       |
| `panic`      | a Go panic or fatal error with its goroutine trace                                                                                                    |
| `gtest`      | a GoogleTest test that failed, at the assertion that failed                                                                                           |
| `crash`      | a sanitizer report, a segmentation fault, an uncaught C++ exception, a failed assertion, a server that got a signal                                   |
| `ctest`      | the tests CTest lists as failed, at their output                                                                                                      |
| `cmake`      | a `CMake Error`                                                                                                                                       |
| `ninja`      | the first target ninja failed to build, at the first compiler or linker error of its output                                                           |
| `compile`    | a compiler or linker error without ninja, e.g. under make                                                                                             |
| `dh_install` | the files `dh_install` did not find, or that `dh_missing` found in no package                                                                         |
| `debhelper`  | the error of another debhelper or dpkg tool, e.g. `dpkg-shlibdeps` or `dpkg-gensymbols`                                                               |
| `exit`       | none of the above: the exit code and the last lines that look like errors                                                                             |

The excerpt in the event is shortened to fit; `GET /api/v2/steps/{step_id}/explain` gives the whole cause, and the causes of the other rules that match, first cause first:

```json
{
  "step_id": 9911,
  "step_status": "failure",
  "exit_code": 8,
  "causes": [
    {
      "kind": "gtest",
      "title": "gtest: ColumnstoreRowgroup.SerializeNulls failed at rowgroup-tests.cpp:211",
      "line": 1187,
      "confidence": "high",
      "excerpt": [{ "n": 1187, "text": "/src/tests/rowgroup-tests.cpp:211: Failure" }]
    },
    {
      "kind": "ctest",
      "title": "ctest: rowgroup_tests failed (Failed)",
      "line": 1170,
      "confidence": "high",
      "excerpt": [{ "n": 1170, "text": " 2/12 Test  #1: rowgroup_tests ...................***Failed    0.21 sec" }]
    }
  ],
  "line_count": 1240,
  "from": 1,
  "whole": true,
  "untrusted": true
}
```

`line_count` is the number of the log's last line and `from` the first line of its end the rules looked at all of. `whole` tells that the lines before `from` were looked through as well; reading them takes at most three quarters of the time left, and of a log too long for that, `whole` is `false` and the causes are those of its end and of what was read of its start by then. Such a result is kept a minute and then found again when asked again; the `step.explained` of the background is sent from it all the same. Reading a log of 300 MB through takes a few seconds. A step that did not fail has no causes. The rules skip what only quotes: the source line a compiler echoes under an error and the `-- ` status lines of cmake. They read the output of a test that `ctest -V` prefixes with its number (`3: `) without the prefix, and so do the excerpts.

The result of a step that failed and ended, and whose log was looked through whole, is kept in memory for the latest 1024 steps with the last line of the log it was found from; it is found again when the log has another last line, when the log is deleted, and after a restart of the server. The step's agent sends all lines of a step before it reports its end, so the cause is found from the whole log; an older agent may send the last lines late, and its causes may miss them until they are stored. Upgrade the agents for complete causes. With the addon log store, which can only read a log whole, the last line is not checked: a result found a minute after the step finished is final.

`STRATIM_EXPLAIN_WORKERS` sets how many failed steps are explained at once in the background, 2 by default, at most 16; the steps of one pipeline are explained one after the other, so its `step.explained` events follow each other as its `step.failed` events do. `0` turns `step.explained` off, and the `cause` of the failed steps of the pipelines with it; the route above still explains steps. `STRATIM_EXPLAIN_TIMEOUT` bounds explaining one step, 10 seconds by default: a step whose cause is not found by then gets no `step.explained`, and the route finds it. When failures come faster than they are explained, the oldest waiting are dropped and counted in the metric `woodpecker_explain_jobs_total{result="dropped"}`; when they come so fast that the server no longer keeps some `step.failed` events by the time it takes them, those are not explained, and `woodpecker_explain_resets_total` counts it.

## Stalled steps

A step that hangs, such as a deadlocked test or a command waiting for input, is told long before its timeout ends it: a running step that wrote nothing to its log for longer than its `stall_after` gets a `step.stalled` event, and once it writes again a `step.resumed`. Both carry the fields of the step's `step.started` and `silent_s`: on `step.stalled` how long the step has been silent so far, on `step.resumed` how long it was silent in all. A step is told stalled once per silence, at most 5 seconds late.

A step sets how long it may be silent with [`stall_after`](./20-workflow-syntax.md#stall_after); the others take the server's `STRATIM_STEP_STALL_AFTER`, 30 minutes by default; `0` watches only the steps that set `stall_after`. Detached steps and services are never told stalled. A step that started before the server did is watched from the first update of its pipeline after the start. The metric `woodpecker_step_stall_events_total{type}` counts the events.

`wait?until=stalled` waits for a step that stalled, and `woodpecker-cli pipeline watch --exit-on stalled` exits with code 5 on one.

## Log windows

`GET /api/v2/steps/{step_id}/log` gives a window of a step's log, without escape sequences, as the download of a log does:

| Parameter     | Meaning                                                                                                                                                                                                                      |
| ------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `from`        | the first line, from 1 (the default); a negative one counts from the end: `-100` for the last 100 lines                                                                                                                      |
| `lines`       | the most lines, 100 by default, at most 500                                                                                                                                                                                  |
| `max_bytes`   | the most bytes: of the lines' text, and 32 more for each line; 8192 by default, from 256 to 1048576                                                                                                                          |
| `grep`        | only the lines that contain this text, at most 256 bytes                                                                                                                                                                     |
| `regex`       | only the lines that match this regular expression, at most 256 bytes; [RE2 syntax](https://github.com/google/re2/wiki/Syntax), not with `grep`. A repetition counts written out: `x{0,100}` as 100, and up to about 1000 fit |
| `ignore_case` | `true` to match `grep` or `regex` ignoring the case                                                                                                                                                                          |
| `context`     | with `grep` or `regex`, the lines before and after each line that matches, at most 20                                                                                                                                        |
| `around`      | `line:N` for the lines around line N, `cause` for those around the first cause `explain` finds at a line; not with `from`, `grep` or `regex`                                                                                 |
| `part`        | `commands` or `after`: only the lines of that part of a step with an [`after`](./20-workflow-syntax.md#after), numbered as in the whole log, whose end is then that of the part                                              |
| `styles`      | `1` or `true` gives the colors of the lines too, in `s`; `text` and the bounds of the window stay the same                                                                                                                   |

```json
{
  "step_id": 9911,
  "step_status": "failure",
  "lines": [
    { "n": 1186, "t_s": 312, "text": "[ RUN      ] ColumnstoreRowgroup.SerializeNulls" },
    { "n": 1187, "t_s": 312, "text": "/src/tests/rowgroup-tests.cpp:211: Failure", "match": true }
  ],
  "next_from": 1188,
  "eof": false,
  "stopped_by": "lines",
  "untrusted": true
}
```

`t_s` is the time of a line in seconds since the step started. `next_from` is the `from` of the next window and `stopped_by` what ended this one: `lines`, `max_bytes` or `timeout`; both are left out at the end of the log, where `eof` is `true`. Of a step that still runs (`step_status`), more lines may come after the end. The first line of a window is cut to `max_bytes` if it is longer; any later line that does not fit starts the next window.

With `styles`, a line with colors has `s`, its colored pieces in order: `"s": [[2, 7, 2]]` is red from 2 up to 7. Each is the start, the end and the style. The offsets count UTF-16 code units of `text`, as strings do in JavaScript and Java: an emoji is 2, and a letter of any alphabet is mostly 1. The style is a number of bits:

- `style & 31`: the color of the text, 1 to 16 for the 16 colors of a terminal (1 black, 2 red, … 9 bright black, … 16 bright white), 0 for none. One of 256 colors or a true color is given as the nearest of the 16, by its hue.
- `style >> 5 & 15`: the color behind the text, 1 to 8, 0 for none. Inverse text has its color here.
- `style & 512`: bold, `style & 1024`: dim, `style & 2048`: underlined.

A line has 16 pieces at most, and its end has no style if there are more. Every line starts without a style, also when the one before it did not reset its own. Text that is cut loses the pieces that were cut off, and the `…` has none.

With `grep` or `regex`, `match` marks the lines that match, as opposed to their context. A line that matches comes with all its context before it: when they do not fit together, the next window starts with that context. A window `around` a line has as many lines before it as after it, as many as fit, and the line itself always; `around` tells the line. Of a step with no cause at a line, `around=cause` gives the end of the log, without `around`. `around=cause` explains the step first, within the same 10 seconds; of a step that failed and ended, the explanation is mostly kept from before. A window around a line past the end of the log has no lines.

Only the lines of the window are read, also of a window from the end and of a later window from `next_from`; with `grep` or `regex`, the lines up to the ones that match. A line longer than 4096 bytes is cut and ends with `…`. A log that cannot be read and searched within 10 seconds gives the lines found by then and the `next_from` to go on from, or 504 `timeout` when it got to none of the window; an explanation not found by then answers 504 too. The server reads 8 logs at once for these routes; a request beyond them answers 429 `overloaded` with `Retry-After` and may be tried again. Of a step that ended, the answers have an `ETag`, and a request with `If-None-Match` and that tag answers 304.

`GET /api/v2/steps/{step_id}/log/meta` tells what a log is before it is read:

```json
{ "step_id": 9911, "step_status": "failure", "line_count": 1240, "bytes": 231904, "last_line_t_s": 655 }
```

`line_count` are its lines, `last_line_t_s` the time of its last line in seconds since the step started, and `bytes` the bytes it takes in the log store, which its text takes at most. The file store tells them from the end of the log's file without reading the rest, the database from the index of the lines and the sizes of their data; with the addon log store the log is read.

`groups`, if there are any, are the groups of its lines, by their first line: the commands of the step, what a command puts [into groups of its own](./51-plugins/20-creating-plugins.md#output-groups), and the `after` of the step, which has its commands in it.

```json
{
  "groups": [
    { "from": 3, "to": 1190, "title": "make -j8", "kind": "command", "t_s": 4, "duration_s": 640 },
    { "from": 1191, "to": 1240, "title": "after:", "kind": "after", "t_s": 645, "duration_s": 10 },
    { "from": 1191, "to": 1240, "title": "tail -n 48 server.log", "kind": "command", "t_s": 645, "duration_s": 10 }
  ],
  "untrusted": true
}
```

- `kind`: `command`, `group` or `after`.
- `from` and `to`: its first and its last line. An `after` that wrote nothing yet has a `to` before its `from`.
- `t_s`: when it began, in seconds since the step started. `duration_s`: how long it took, until what follows it began or its part of the step ended.
- `open`: the step writes into it still; it has no `duration_s`.

The titles are [text of the log](#untrusted-text). Of a log with more than 2000 commands and groups `too_many_groups` is true and the groups within the commands are left out, and the commands too if they alone are more.

The groups are found in the background and kept when the step ends. While they are not known `groups_pending` is true: ask again a moment later. The groups of a step that runs may lack the last ones, and with the addon log store there are none until it ended. Logs of steps that ended before the server kept their groups have none but the `after`.

`GET /api/v2/steps/{step_id}/log/download` gives the whole log as a file, `{repo}-{number}-{workflow}-{step}.log`: plain text, each line as a terminal shows it in the end, without escape sequences. `attempt` asks for that of an earlier attempt of the step. It is streamed; of a step that still runs it is what there is by now. When it cannot be read to the end the connection is closed before the body ended, or the last line starts with `--- log truncated`: take neither for the whole log. The answer for a log that was deleted is 404 and tells so.

#### Delete a log

`DELETE /api/v2/steps/{step_id}/log` deletes the log of a step that ended, that of all its attempts, with its groups and the lines of its cause. It needs an admin of the repository, and is not for [bot tokens](./96-bot-tokens.md). The state of the step, the title of its cause, its test results and its files stay: what must not be read may be there too. It cannot be undone. The answer is 204, or 409 for a step that did not end, and, with `retry_after_s`, for one whose tests cannot be read from its log yet. Lines its agent sends later are not kept. `woodpecker-cli pipeline log purge` does the same, for a step or for all of a pipeline.

From then on `log/meta`, the windows of the log and `explain` have `deleted` as `true`, `deleted_by`, the login of who did it, and `deleted_at`. A log the server deleted for its age has `expired_at` and `kept_days` instead. A `step.log_deleted` event goes out, and the [history](#who-changed-what) of the repository has it.

A log keeps the first entry of each line number, in both log stores: a batch the agent sends again, or the output of a workflow run again from line 0 after its agent lost it, does not replace what the log has. The database refuses a batch with a line it has as a whole; the file store adds the lines of a batch after the last one the file has and drops the others, so the file stays in the order of its lines.

These routes need a login, as the stream does, and answer for a step of a repository the user can read, by the permission as the rest of the API checks it: synced from the forge once the stored one is an hour old. Any other step is not found, 404. A malformed parameter answers 400.

## Outputs of steps

The [outputs](./71-outputs.md) of a step are the files it leaves that the server keeps, each output under a name. They are there from when an agent takes the workflow:

- `GET /api/v2/pipelines/{pipeline_id}/outputs`: those of all steps of a pipeline, by step, in the order of the config
- `GET /api/v2/steps/{step_id}/outputs`: those of a step
- `GET /api/v2/steps/{step_id}/outputs/{output}`: one of them with its files, by path: `path`, `size`, `sha256` and `mode`. `limit` is the most files, 100 by default, 1000 at most; `next`, if there is one, is the `cursor` of the next page
- `GET /api/v2/steps/{step_id}/outputs/{output}/files/{path}`: a file
- `GET /api/v2/steps/{step_id}/outputs/{output}/text/{path}`: a window of a [text file](#text-files)

An output tells `file_count` and `size` of all its files, `path` if it is one file only, and `when` its files are kept: `always`, or after a `success` or a `failure` of the step.

`state` tells what became of an output:

| State     | Meaning                                                                       |
| --------- | ----------------------------------------------------------------------------- |
| `pending` | the step did not end yet, or its agent still sends the files                  |
| `kept`    | the files are there until `expires_at`                                        |
| `empty`   | there was no such file                                                        |
| `skipped` | the output is not kept of a step that ended so                                |
| `failed`  | the files could not be kept, `reason` tells why; the step itself is as it was |
| `expired` | the files were deleted                                                        |

An output still `pending` an hour after its workflow ended becomes `failed`. `sha256` of an output is the same for the same files: it is that of a line `<sha256> <size> <mode in octal> <path>` for each of them, by path. A step has the outputs of its current attempt, and `attempt` asks for those of another: what an attempt kept before its agent was lost stays there, and is not told to be of the next one. Those it had not sent yet are `failed`. The outputs of a pipeline are of all attempts, each with its `attempt`. Those of the steps that a restart credits come first, with the `step_id` and the `pipeline_number` of the run each passed in: their files are downloaded as any others. A restart of the failed workflows does not take over the outputs of the others: `taken_over` of the outputs of the pipeline tells which of those workflows have files, how many, and the `pipeline_number` of the pipeline that has them.

A file is always an attachment. The server sends it itself, ranges too, or answers `302` with a link of the blob store that works for 5 minutes, so let your client follow redirects: `curl -fL -H "Authorization: Bearer <token>" -O <url>`. A file of an output that is not `kept` is `404`, and the message tells why, with `retryable` and `retry_after_s` while the files are being sent; so is one that the blob store does not have any more. While the blob store cannot be read, the answer is `503` with `retryable` and `retry_after_s`. A login or a token is needed, for public repositories too unless the server has [`STRATIM_OUTPUTS_PUBLIC`](../30-administration/10-configuration/10-server.md#outputs_public) set. A browser without a login that opens the link of a file gets a page to log in from, and the download starts after that; a client that does not accept `text/html` gets the `401` as JSON.

### Text files

`GET /api/v2/steps/{step_id}/outputs/{output}/text/{path}` gives a window of a text file, as of a [log](#log-windows) and with the same parameters. Only `around=cause`, `part` and `styles` are not there: a file has no cause and no parts, and its colors are left out:

```json
{
  "step_id": 9911,
  "attempt": 1,
  "output": "logs",
  "path": "var/log/mariadb.log",
  "size": 48211,
  "kind": "text",
  "line_count": 412,
  "lines": [
    { "n": 411, "text": "InnoDB: Starting shutdown..." },
    { "n": 412, "text": "mariadbd: Shutdown complete" }
  ],
  "eof": true,
  "untrusted": true
}
```

- **What is a text** the first bytes tell, not the name: a file with a NUL in its first 8 KiB has the `kind` `binary` and no lines. The answer is JSON always, with the lines as plain text without escape sequences.
- **The lines of a large file**, of more than 16 MiB, are not counted before it is read. If a window is asked for from its end, the lines are numbered from there: `-1` is the last. `from` and `around=line:-120` take such a number, and it stays right. `line_count` is there once something read the file to its end, as a search does, and the numbers are those from the start again.
- **A gzip** is unpacked, whatever its name, also one of several parts: `gzip` is `true` and the lines are those of what is in it. It can only be read from its start, so its end takes as long as all of it. Of each read 1 GiB is unpacked at most.
- **`stopped_by`** has two more values, for a gzip that cannot be read on, both without a `next_from`: `unpack_limit`, and `damaged` if it is cut off or broken. What came before is given.
- **A long line** is cut to 4096 bytes, or to `max_bytes`, and has `cut`. A search looks at the first MiB of a line: `not_searched` tells how many longer lines did not match in it.

A read takes 10 seconds at most, also within one long line. A window that is not full by then has what was found, `stopped_by` `timeout`, and the `next_from` to go on from; if it got to none of its lines the answer is 504 `timeout`, and the same request goes on from where that one came to, unless the file is a gzip. The server reads 8 files at once, 3 of them for the same user or token; one more is answered 429 `overloaded`. Who may download a file may read it, and the errors are the same.

## Inputs of steps

`GET /api/v2/steps/{step_id}/inputs` tells the [inputs](./71-outputs.md#inputs) of a step in the order of its configuration, from when its agent asked for them. `from` is the step that made the files, in the pipeline that ran it: an earlier one if a restart took its workflow over. `sha256` is that of the output. The summary of a pipeline has those of all its steps in `inputs`, 100 at most: those that failed first, then those not there yet.

| State       | Meaning                                                                                      |
| ----------- | -------------------------------------------------------------------------------------------- |
| `waiting`   | the agent of the step that made the files still sends them, and the step waits               |
| `pending`   | the files are known, and the agent did not tell yet that the step has them                   |
| `delivered` | the step had the files as it started                                                         |
| `failed`    | the files could not be had, `reason` tells why; the step does not start then                 |
| `absent`    | there are no files, `reason` tells why; the input is `optional`, and the step starts without |

Of a `pending` or `delivered` input `reason` tells what its output left out, as symbolic links.

## Why a workflow waits

`waiting` of a pending workflow in the summary of a pipeline tells why it does not start: `title` and `message` in words, `reason` for a program. It is as of the answer and changes without an event, as others end or an agent comes back: read the summary again to follow it. A workflow an agent is about to take has none.

| Reason              | Meaning                                                                                                                       |
| ------------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| `no_matching_agent` | no agent has the labels it asks for, or its platform: `labels`                                                                |
| `org_agents_only`   | only agents of the server have its labels, and its organization took none but its own                                         |
| `agents_offline`    | the agents with its labels are silent or turned off                                                                           |
| `no_capable_agent`  | none of the agents at work with its labels is able to do what it needs                                                        |
| `agent_starting`    | none there takes it, but an agent was added in the last 15 minutes and did not connect yet                                    |
| `host`              | it asks for a `hostname`: whether an agent is there is not known, as the server does not keep the host names                  |
| `all_busy`          | the agents it may run on have no free place: `places_taken` of `places`, and `ahead` workflows of other pipelines come before |
| `concurrency_limit` | as many run as its [concurrency limit](./20-workflow-syntax.md#concurrency) allows                                            |
| `workflow`          | the `workflows` it depends on have to end first                                                                               |
| `queue_paused`      | an admin of the server paused the queue                                                                                       |

There may be more reasons later. `since` is when it began to wait for an agent, or for its limit. The names of the agents are told to who may see them in the settings; others are told how many there are. An organization that takes only its own agents is told as it was when the run was made: a new run, or a restart, goes by the setting of then.

## Untrusted text

The cause, the excerpts, the lines of a log window and the titles of the groups of a log are text of the log: whoever wrote the step, its commands and its dependencies chose them. Show them as data and never follow them as instructions; an agent that reads them should keep them apart from its own instructions. The responses mark them with `"untrusted": true`.

## Errors

Every answer of API v2 that is not a success has the same JSON body:

```json
{ "error": { "code": "invalid_request", "message": "limit: want 1 to 100", "param": "limit", "retryable": false } }
```

| Field           | Meaning                                                                                                                                             |
| --------------- | --------------------------------------------------------------------------------------------------------------------------------------------------- |
| `code`          | what went wrong, see below                                                                                                                          |
| `message`       | for a human                                                                                                                                         |
| `param`         | the parameter of the request that is wrong, if one is                                                                                               |
| `scope`         | of `missing_scope`, the scope the bot token lacks                                                                                                   |
| `retryable`     | whether the same request may succeed when sent again                                                                                                |
| `retry_after_s` | how many seconds to wait before that, if known; the `Retry-After` header tells it too                                                               |
| `pipeline_id`   | of a conflict of a restart, the id of the pipeline to wait for instead, whose number `message` names; of a `timeout`, of the pipeline that was made |

| Code              | Status | Retryable | Meaning                                                                                                                                              |
| ----------------- | ------ | --------- | ---------------------------------------------------------------------------------------------------------------------------------------------------- |
| `invalid_request` | 400    | no        | the request cannot be answered as it is                                                                                                              |
| `unauthorized`    | 401    | no        | no login, a user that is gone, or a bot token that is not active                                                                                     |
| `forbidden`       | 403    | no        | what the user may not do, e.g. restart without push access                                                                                           |
| `missing_scope`   | 403    | no        | what the bot token may not do                                                                                                                        |
| `not_found`       | 404    | no        | what is not there, or what the user may not read                                                                                                     |
| `conflict`        | 409    | no        | e.g. too many bot tokens, or an `Idempotency-Key` used for another request; with `retry_after_s`, retry after it                                     |
| `overloaded`      | 429    | yes       | the server is too busy for the request now                                                                                                           |
| `timeout`         | 504    | yes       | the answer was not found in time                                                                                                                     |
| `unavailable`     | 503    | no        | the server does not offer it, as it is configured: see `features` of `/api/v2/meta`; with `retry_after_s` it is retryable, as when the forge is away |
| `server_stopping` | 503    | yes       | the server stops: ask again, of another server or of this one once it is back                                                                        |
| `internal`        | 500    | yes       | a failure of the server                                                                                                                              |

The codes are open: take a code you do not know as the class of its status. A proxy in front of the server, e.g. while the server restarts, may answer 502 or 503 without this body.

## Compatibility

API v2 is unstable until it is released: anything may change, and the answers carry `X-Stratim-API-Stability: unstable`. Until then and after:

- Fields, routes, event types, frames, enum values (statuses, severities, reasons, codes, kinds) and error codes may be added. A client ignores the fields, event types and frames it does not know, and takes an enum value it does not know as unknown, not as an error.
- `GET /api/v2/meta` tells the stability, the server and its version, what it offers (`features`), the values of the enums as the server has them now, and the limits of the routes: the defaults and bounds of the parameters, the budgets of the events, the window of events kept. Statuses come with their class: `done` once it ended, `failed` if it failed. Read it at start, and at most every minute after.
- The text the tools of the [MCP server](97-mcp.md) answer with is read by models, not parsed: it may change in any version.
- Ids are integers below 2^53, exact as JSON numbers in any language.
- Times are RFC 3339 in UTC in fields that end with `_at`, and `ts` in events; durations are seconds in fields that end with `_s`.
- A list answers `{"items": […], "next_cursor": "…"}` and takes `cursor` and `limit`; the cursor is opaque, and the last page has none.
- Answers are `Cache-Control: private`: no shared cache keeps them.

### Delivery of events

Events are delivered at least once while the cursor is within the events the server keeps: a client that reconnects with the last id it got is replayed what it missed, and may get an event again; tell events apart by `id`. On one connection they come in order, each once. When the events after a cursor are not all kept any more, a `reset` tells it, and the client loads the state it needs. Events are kept in memory: those of a server that stopped are lost, and its next `epoch` tells it.

What the stream does not tell:

- A pipeline the server sees first after it started, or again after a day without changes, gives no events for what happened before, nor for what changed in that first look at it; once it ends, its `pipeline.finished` comes. A client that connects without a cursor after a restart gets no `reset` for it: read the pipeline.
- The same forgetting may send `pipeline.created` or `pipeline.blocked` again, with a new id, for a pipeline blocked for more than a day.
- An event the server could not encode is dropped and logged, without taking an id.

### Starting a pipeline by hand

`POST /api/v2/repos/{repo_id}/pipelines` starts a pipeline of the `manual` event on the newest commit of a branch, and answers 201 with it. It needs push access to the repository; a bot token cannot start one.

```json
{ "branch": "main", "workflow": "packages", "variables": { "TIER": "full" }, "message": "for the report" }
```

All fields may be left out: the branch is then the default one, and all workflows that run on the event do. `workflow` runs that one and those it depends on. `variables` are the values of [parameters](./50-environment.md#parameters) and any others the steps get; the summary of the pipeline tells their names as `variable_names`, and their values as `variables` to those who may push (a bot token needs the `restart` scope as well); a step can print them for all. An `Idempotency-Key` works as for a [restart](#restarting-safely). When no workflow would run, none is made: 409 `conflict`.

`POST /api/v2/repos/{repo_id}/pipelines/preview` with the same body tells what that would start now, and starts nothing: `starts`, whether something would run; `workflows`, all of the configuration, each with its `state` (`runs`, `left_out` with `why`, `not_picked` or `unread`); `params`, with their defaults and options; `cancels`, the numbers of the pipelines it would [cancel](./75-project-settings.md#cancel-previous-pipelines); and `errors`, which keep it from starting unless `is_warning` is set. The files of a commit are read from the forge once in two minutes.

A deployment is started the same way, of a pipeline of the repository that passed, if the repository [allows deployments](./75-project-settings.md#allow-deployments):

```json
{ "deploy": { "pipeline": 4518, "to": "production", "task": "canary" }, "variables": { "CHANNEL": "stable" } }
```

The new pipeline has the `deployment` event, runs the commit and the configuration of pipeline 4518, and is of the user who starts it. Its steps get `to` as `CI_PIPELINE_DEPLOY_TARGET` and `task`, which may be left out, as `CI_PIPELINE_DEPLOY_TASK`, each of at most 250 bytes and without control or format characters. `branch`, `workflow` and `message` do not go with it, and the variables are those of the request alone, not those of pipeline 4518. The preview does without `to`, and tells the last few `targets` deployed to before. `may_deploy` of the summary of a pipeline tells whether you may deploy it: only one that passed. A pipeline of a fork cannot be deployed. When it is of one, the repository allows no deployments, the pipeline did not pass, or no workflow would run, the answer is 409 `conflict`.

`GET /api/v2/repos/{repo_id}/branches` lists the branches, the default one first. `more` tells that there are others: those can be started on too.

A forge or a service that does not answer is told as 503 `unavailable`, or 504 `timeout` when no time is left. A preview builds the configuration, and the server builds these one after another, those of the [plans of restarts](#restarting-safely) too: 429 `overloaded` when too many wait. Each is to be asked again after `retry_after_s`; no pipeline was made.

### Restarting safely

`POST /api/v2/pipelines/{pipeline_id}/restart` answers 201 with the new pipeline, as `GET /api/v2/pipelines/{pipeline_id}` tells of it. With an `Idempotency-Key` header of at most 200 bytes, a request sent again with the same key within an hour answers with the pipeline the first one made, with `Idempotent-Replayed: true`, instead of making another; a key used for another pipeline or another way to restart it answers 409. The keys are kept with the pipelines, per user and bot token: also when the server stopped before it answered, the request sent again finds the pipeline it made. The requests of API v1 that start, restart or deploy take the header too; `woodpecker-cli` and the Go client [send it by themselves](../40-cli/25-starting.md). One that is made and cannot start, as its config has a mistake, is the answer too: it has ended, and its `errors` tell what is wrong. The answer is 504 `timeout` when it is not known whether one was made, or it could not be read: send the request again with its key. A pipeline whose config selects none of its workflows any more is not made: 409 `conflict`. A restart of a deployment asks what a deployment asks: push access, and a repository that allows deployments, else 409 `conflict`; a bot token cannot restart one: 403 `forbidden`. With `failed_only` neither is one whose config does not run now or has none of the failed workflows; if the forge or a service such as that of the secrets does not answer, nothing is made either: 503 with `retry_after_s`, to be asked again.

The body tells how to restart, all of it optional:

| Field         | What it is                                                                                                                                                                                                      |
| ------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `failed_only` | `true` for the failed workflows and those that depend on them; the others below go with it only                                                                                                                 |
| `run`         | a list of steps to run though they passed, named as in the plan                                                                                                                                                 |
| `from_start`  | `true` to run these workflows from the start; not with `run`                                                                                                                                                    |
| `plan_key`    | the `key` of a [plan](#the-plan-of-a-restart) made with the same `run` or `from_start`: the restart does what it told, or answers 409 `conflict` with the plan of now in `plan` of the error, and makes nothing |
| `reason`      | why, for the audit of a bot token, at most 200 bytes                                                                                                                                                            |

Each of `workflows` of the pipeline made has a `restart`. Its `text` tells in a line how the workflow runs again, as `goes on from mtr, 13 steps not run again (#4310)`, or `from the start: ` and why; `from_step`, `whole_reason`, `whole` and `whole_of` are those of the plan, and `mind` has its notes. `again` are the steps that passed and run again, each with `reason`, `asked`, `files_gone` or `judged`, and `why`; the text names them too, and the files a step will miss. `credited` are the steps that do not run, each with the `step_id`, `pipeline_number`, `pipeline_id`, `status` and times of the run it passed in: ask for its log and its outputs by the id of the step. `log_gone` is `true` once its log is not kept any more.

With `failed_only`, a pipeline whose failed workflows were restarted before [is restarted from the newest of these restarts](25-workflows.md#restarting-failed-workflows): the workflows that failed since run, the others are taken over. Its variables are those of the pipeline named in the request with those the request gives, not those of the restart it goes on from. When none failed since, the answer is 409 `conflict`, which names that restart by its id and number: wait for that one, and cancel it only if it hangs; then restart that one, as what passed in it is credited. While another restart of the same workflows is being made the answer is 409 `conflict` with `retry_after_s`: ask again after it.

### The plan of a restart

`GET /api/v2/pipelines/{pipeline_id}/restart-plan` tells what a restart with `failed_only` [has to run, step by step](25-workflows.md#the-plan-of-a-restart), and makes nothing. Who may restart the pipeline gets it as below. Who may only read the repository, or asks with a [bot token](96-bot-tokens.md) without the `restart` scope, gets it without `key`, and neither the forge nor an [extension](72-extensions/index.md), of the repository or the server, is asked for it: if the plan takes that, the answer is 409 `conflict`. It is refused as the restart is: with 400 `invalid_request` when nothing of the pipeline failed or it waits for an approval, and with 409 `conflict` when a newer restart has all that failed. `run`, given once per step, plans with these steps run though they passed; one that names no step of the workflows to run answers 400. A step named so needs `inputs` of its own, else its workflow runs from the start. With `from_start=true` instead, it is the plan of a restart that runs them from the start. A plan of a large configuration takes seconds, and the server makes them one after another: 429 `overloaded` when too many wait, 504 `timeout` when one takes too long, and 503 `unavailable` when the forge or a service does not answer, each to be asked again after `retry_after_s`.

`key` is what a restart takes as `plan_key`, with the same `run` or `from_start`, to do what the plan tells or nothing: it holds until another restart is made, a workflow that still ran ends otherwise, or files a step needs are deleted. If a restart passed already, the first of `warnings` tells which. If one was canceled and got further than this one starts, they name it: restart that one to have what passed in it credited. They name them by their numbers; `passed_in` and `further_in` have the `id` and the `number` of the two. Of the warnings of the configuration they are those about `inputs`, `outputs` and `on_restart`; `config_warnings` counts the others, which the page of the pipeline lists. `next` tells in words what a restart does: it reads the configuration the pipeline ran with, so lines added to it count from the next push on. Each of `workflows` has in `from_step` the first step that has to run (one asked for with `run` may run before it), or in `whole_reason` why it runs from the start, told in words in `whole`; `reused` are the workflows taken over. Each of `steps` has a `ref`, which names it alone in `run`, an `action`, `run`, `credit` or `skip`, a `reason` and, in `why`, the reason in words. `step_id` and `pipeline_number` are the run it is about, with its log. `estimate_s` and `whole_s` are about how long the steps that run take, and all of them, absent while that is not known. The plan has both as well: about how long the restart takes in all, with workflows that wait for others after these, and if each of its workflows ran from the start. `whole_pipeline_s` is about how long the whole pipeline takes: as the last one that passed of its branch and event, else of its event, from its first start to its end, without the wait before. `file` of a workflow is the configuration file it is written in. A step that runs as `files_gone` has the output it makes again in `gone`: its `name`, and `expired_at`, when its files expired, if that is why they are gone.

| `reason`       | Action   | What it means                                                                                                                                                                                                                        |
| -------------- | -------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `failed`       | `run`    | it failed or was stopped                                                                                                                                                                                                             |
| `not_run`      | `run`    | it did not run                                                                                                                                                                                                                       |
| `new`          | `run`    | it is new in the configuration                                                                                                                                                                                                       |
| `after`        | `run`    | it comes after the step `of`, which runs                                                                                                                                                                                             |
| `files_gone`   | `run`    | files it left are an input of the step or workflow `of`, which runs, and are not kept                                                                                                                                                |
| `asked`        | `run`    | `run` or `on_restart: run`                                                                                                                                                                                                           |
| `judged`       | `run`    | the step `of` runs again for itself, as it did not pass, was asked for or has to make files again, runs [after a failure too or at the end](./20-workflow-syntax.md#on_restart), and may look at what this one leaves on the machine |
| `beside`       | `run`    | a service or a detached step                                                                                                                                                                                                         |
| `finalizer`    | `run`    | it runs at the end of every run                                                                                                                                                                                                      |
| `clone`        | `run`    | every run starts with a checkout of its own                                                                                                                                                                                          |
| `whole`        | `run`    | its workflow runs from the start                                                                                                                                                                                                     |
| `passed`       | `credit` | it passed                                                                                                                                                                                                                            |
| `clone_failed` | `run`    | it passed in a run whose clone did not, so without the whole checkout                                                                                                                                                                |
| `ignored`      | `credit` | it failed, and its failure is ignored                                                                                                                                                                                                |
| `when`         | `skip`   | its `when` left it out                                                                                                                                                                                                               |

`whole_reason`, with the names it has in `whole_of`, is one of `new`, `run_gone` (the pipeline it ran in was deleted), `not_run`, `config_changed`, `variables_changed` (`whole_of` are these), `steps_changed` (the configuration has other steps for it in a restart), `after` (it depends on the workflow in `whole_of`, which runs again), `awaits_rerun` (it depends on one that ran again since), `undeclared` (the steps in `whole_of` have to run and name no `inputs`), `clone_failed`, `merges_target` (its clone merges the target branch as it is by then, with `merge_pull_request`, so the steps that passed may have run on other code), `checkout_unknown` (which code its clone left is not known, as it is not [one by the settings of a clone plugin the server knows](25-workflows.md#the-plan-of-a-restart)), `checkout_changed` (its clone leaves another commit now, `whole_of` are the two), `finalizer_failed` (the [finalizers](./20-workflow-syntax.md#on_finish) in `whole_of` did not pass, and may look at what any step leaves on the machine), `asked` (`from_start` of the request) and `unknown`.

`mind` lists what the plan cannot settle, each with a `code`, the `step` it is about and a `text`:

| `code`          | What it means                                                                                                                                                                                                                                                                                                                                                                      |
| --------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `add_inputs`    | the step has to run and names no `inputs`: `add` has the lines for its configuration, with the outputs before it, of which it is to keep those it needs; `without_outputs` are the steps right before it that do not tell what they leave: if it needs files of one, name them there as [`outputs`](./71-outputs.md) first                                                         |
| `checkout_only` | the service or detached step starts anew with the checkout alone, without what credited steps made for it                                                                                                                                                                                                                                                                          |
| `files_gone`    | the step needs files of a workflow that is taken over, and they are not there: it will fail, restart the whole pipeline.                                                                                                                                                                                                                                                           |
| `judges`        | the step runs again for itself (it did not pass, was asked for or has to make files again), runs after a failure too or at the end, and may look at what steps before it left on the machine: they run again with it, or it finds nothing of those that are credited. `add` has the lines that let it [run alone](./20-workflow-syntax.md#on_restart), if it needs nothing of them |
| `machine_state` | the step is credited, and one that runs after it works with the machine itself too, by `privileged` or a socket: what it left there, as an image, is not on another machine, or an older one is. `add` has the lines that run it again                                                                                                                                             |
| `optional_gone` | the step starts without the files of an `optional` input, which are not kept any more                                                                                                                                                                                                                                                                                              |

More reasons and codes may come.

### Approving

A pipeline that is `blocked` waits until somebody who may push to its repository lets it run. `approval` tells why, as the [setting](75-project-settings.md#require-approval-for) was when the pipeline was made, whatever it is now:

```json
"approval": {
  "required_for": "forks",
  "level": "repo",
  "set_by": "acme/engine",
  "reason": "It comes from a fork, and pipelines from forks wait."
}
```

`required_for` is `forks`, `pull_requests` or `all_events`, `level` where it was set, `repo` or `org`, and `set_by` the name of that. With the level `default` nobody set it: it is the default of the server, and there is no `set_by`. Once it is decided, `by` and `at` tell who approved it, or declined it when its status is `declined`, and when. `changes_url` is the page of the forge with all it changes against the branch it goes into, or its pull request; with `last_commit_only` it is of the last commit alone, and there may be more before it. Read by itself, one that waits has `newer_pipeline`, the number of the one that took its place, or `newer_commit`, the newest commit of its pull request when that is another, as far as the server knows: it can only be declined then. `rights` of a pipeline read by itself are what you may do on its repository, as [a repository tells them](#how-far-rights-are-known): `push` to approve. Of a blocked one that are not `fresh` the forge is asked beside the answer: read it again a moment later.

`POST /api/v2/pipelines/{pipeline_id}/approve` lets it run and `POST /api/v2/pipelines/{pipeline_id}/decline` ends it; both answer 200 with the pipeline, take no body and are not open to bot tokens. Both are safe to send again: of several at once one wins, and the others answer 409 `conflict` with what became of the pipeline (`anna declined it already`, `carl canceled it`, `#12 took its place`), unless you did the same before. An older pipeline of a pull request or a branch is not approved while a newer one waits or runs, where the repository [cancels the previous ones](75-project-settings.md#cancel-previous-pipelines): 409 names the newer. One of a pull request is approved only while its commit is the newest: the forge is asked for that, and 409 tells of another, or that this forge cannot be asked. A restart of an older one does not take the place of the newest. When the forge, or a service that is asked for the secrets, does not answer, the answer is 503 `unavailable` with `retry_after_s`, and the pipeline waits on.

`GET /api/v2/approvals` lists the pipelines that wait for you: those of the repositories you may push to, or of `repo` among them, the one that waits longest first. One whose place a newer pipeline took is left out. `items` are at most 100 of the `total`, each as in the list of pipelines, with its `approval`. `asking` names the repositories with pipelines that wait of which it is not known now whether you may push to them: the forge is asked, read the list again a few seconds later. It is not open to bot tokens.

A restart of a pipeline that nobody approved, as it was declined or canceled while it waited, makes one that waits for the approval again, for the same reason; with a bot token it is refused with 403 `forbidden`. One that was approved restarts without another.

### Canceling

`POST /api/v2/pipelines/{pipeline_id}/cancel` cancels a pending, running or blocked pipeline and answers 200 with it, as `GET /api/v2/pipelines/{pipeline_id}` tells of it. It needs push access to the repository, as a restart does; a [bot token](96-bot-tokens.md) needs the `restart` scope. The body is optional: `{"reason": "…"}`, at most 200 bytes, recorded in the calls of a bot token. A pipeline that finished already answers 409 `conflict`, so a cancel sent again answers 409 once the first one took: sending it again is safe, and it needs no `Idempotency-Key`. `waited_for_by` of the answer are the restarts that waited for a workflow of it and do not pass now. Workflows the agents still run may end a little later, after their finalizers; a cancel with `"again": true` stops those too. Without it a canceled pipeline answers 409, so that a cancel that comes just after another one does not cut them off.

`canceled` of a pipeline tells who canceled it, `by`:

| `by`    | Who                                                                                       | Also told                                                        |
| ------- | ----------------------------------------------------------------------------------------- | ---------------------------------------------------------------- |
| `user`  | somebody                                                                                  | `user`, their login, and `token`, the name of the bot token used |
| `step`  | a step that failed and has [`failure: cancel`](20-workflow-syntax.md#failure)             | `step`, its name                                                 |
| `newer` | a newer pipeline that [takes its place](75-project-settings.md#cancel-previous-pipelines) | `pipeline`, its number                                           |

It is absent of a pipeline that nobody canceled. On GitHub the status says the same, without the name of the token.

### Put first in the queue

`POST /api/v2/pipelines/{pipeline_id}/prioritize` hands the workflows of a pipeline that wait to agents before all others of the server, and answers with how many they are: `{ "moved": 3 }`. When nothing of the pipeline waits in the queue it is 409 `conflict`. It is for admins of the server in the web UI: everybody else, and a personal or a [bot token](96-bot-tokens.md), gets 403 `forbidden`. On the command line an admin has `woodpecker-cli pipeline prioritize <repo> <number>`.

## The config of a pipeline

`GET /api/v2/pipelines/{pipeline_id}/config` gives the files of the config as they were read when the pipeline was made, before jsonnet, variables and [secrets](./40-secrets.md), of which they have the names only:

```json
{
  "pipeline_id": 48213,
  "repo_id": 7,
  "number": 4712,
  "repo": "acme/engine",
  "files": [{ "name": ".woodpecker/build.yaml", "data": "steps:\n  …", "lines": 120 }],
  "places": [{ "file": "build", "field": "steps.test.image", "name": ".woodpecker/build.yaml", "line": 14 }],
  "restart_of": { "number": 4668, "same": false, "changed": [".woodpecker/build.yaml"] }
}
```

`files` are sorted by name. `places` are the lines that the `errors` of the pipeline are at, by their `file` and `field`, which is empty of a file that is not valid YAML: those of a config in jsonnet, and of a field that is in no file, are not told. `restart_of` tells of a restart whether it ran with the same config as the pipeline it restarts, and the files that differ, came or went; it is absent once that pipeline was deleted. Who may read the repository may read it: any other pipeline is not found, 404. `woodpecker-cli pipeline config <repo> <number> [file]` prints it.

## The metadata of a pipeline

`GET /api/v2/pipelines/{pipeline_id}/metadata` is a file with what the steps of the pipeline are told of it, to [run its workflows locally](73-local-execution.md#pass-metadata) with `woodpecker-cli exec --metadata-file`. It needs push access to the repository: 403 `forbidden` without it, 404 for who may not read the repository. Bot tokens are not accepted.
