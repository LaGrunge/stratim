# Watching a pipeline

`woodpecker-cli pipeline watch` follows a pipeline as it runs, one line per event, and exits with a code that tells how it went, so that a script, a bot or an agent can wait for a pipeline and act on the result:

```shell
woodpecker-cli pipeline watch owner/name 345
woodpecker-cli pipeline watch owner/name last --exit-on failed
woodpecker-cli pipeline watch owner/name --pr 57
```

The arguments are those of `pipeline show`: the repository, by its full name or id, and the number of the pipeline, or `last` (the default) for the latest one. With `--pr`, `--commit` or `--branch` instead of a number, the watch follows the latest pipeline of the pull request, the commit (its sha or the start of it) or the branch; given together, the latest pipeline that has them all. A commit just pushed has no pipeline until the forge's webhook came: with `--commit` the watch looks again every 3 seconds, for 2 minutes at most from the first lookup that found none, before it gives up with `ERROR` and code 3, e.g. `no pipeline of commit 9f3c2ab after 2m: CI skipped for it, or the webhook is late`: a commit whose CI is skipped, or that path filters leave out, never gets one. The watch logs in as the other commands do, with the server and token of the [configuration](./20-configuration.md#server-and-token), both from one place: for an agent, `STRATIM_SERVER` with `STRATIM_TOKEN_FILE`, a file of mode 600, keeps the token out of its shell. A lookup that fails on the way, a server that cannot be reached, drops the connection or answers 408, 429 or 5xx, is tried again after 1 second, doubled after each failure up to 15 seconds, with a note on the standard error, for 2 minutes of failures in a row at most, or until `--timeout` passes if sooner; a refusal such as 401, 403 or 404 ends the watch at once with code 3. Once API v2 answered the watch, a 404 without an error of API v2 is what a proxy answers while the server behind it is recreated: it is tried again as a 503 is, in the lookup, the stream and the reads of the state. It reads the [pipeline events API](../20-usage/95-events-api.md) of the server: a server without it answers 404 at the very first contact with API v2, and the watch exits with code 3 at once and says so.

:::warning
Right after a push, `--pr` and `--branch` find the newest pipeline that **exists**: until the forge's webhook came, that is the pipeline of the commit before, and the watch would report its end. A script or an agent that waits for what it just pushed uses `--commit "$(git rev-parse HEAD)"`, which waits for the pipeline of that commit.
:::

## Options

| Option         | Meaning                                                                                                                                                                                                                                                                                                                                                      |
| -------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `--exit-on`    | `finished` (the default): exit when the pipeline ended; `failed`: exit on the first failure of a step or workflow that is not ignored (one of a workflow that a restart took over from another pipeline is seen within 30 seconds), or when it ended; `stalled`: exit on a step that [stalled](../20-usage/95-events-api.md#stalled-steps), or when it ended |
| `--level`      | `line` (the default): a line per event; `summary`: a line with the summary of the pipeline whenever it changed                                                                                                                                                                                                                                               |
| `--severity`   | the least severity of the events printed, `notice` by default; `info` adds the steps that succeeded, `debug` the steps that started                                                                                                                                                                                                                          |
| `--timeout`    | how long to watch at most, e.g. `30m`; no limit by default                                                                                                                                                                                                                                                                                                   |
| `--cause-wait` | with `--exit-on failed`, how long to wait for the cause of the failure the server finds in the step's log, `10s` by default; `0` exits at once                                                                                                                                                                                                               |
| `--pr`         | the latest pipeline of the pull request with this number                                                                                                                                                                                                                                                                                                     |
| `--commit`     | the latest pipeline of the commit, by its sha or the start of it                                                                                                                                                                                                                                                                                             |
| `--branch`     | the latest pipeline of the branch                                                                                                                                                                                                                                                                                                                            |

The events the condition is decided on are followed whatever `--severity` says: `--severity error` prints only the failures, and still exits once the pipeline ended.

## Output

The first line tells what is watched, the one before the last the exit code and why, the last one the verdict alone; each line in between is one event:

```text
03:09:59  watch              -  running  owner/name #345 (pipeline 812) until failed, events from notice
03:10:00  pipeline.started   -  running  #345 started
03:12:08  step.failed        build/test  failure  #345 build/test failure after 31s, exit 1
03:12:10  step.explained     build/test  failure  cause gtest/high: gtest: Rowgroup.SerializeNulls failed at rowgroup-tests.cpp:211
          untrusted log| /src/tests/rowgroup-tests.cpp:211: Failure
03:12:10  done               -  failure  exit 1: #345 build/test failure after 31s, exit 1
MET failed
```

When the pipeline ended failed and restarts ran again each workflow of it that did not pass, a line before the verdict names the one to go on with: `next … go on with pipeline 48215 #347`.

The verdict is worded as the first line of the MCP tool `ci_wait`, and its first word alone tells what to do:

- `END <status>`: the pipeline ended (`END success`, `END failure`, `END killed`...), whatever `--exit-on` waited for; with `--exit-on failed`, `· met failed` or `· failed never came` tells whether a failure came on the way.
- `MET failed` or `MET stalled`: the condition of `--exit-on` was met before the end.
- `WAIT …`: the watch timed out (`--timeout`, code 4) or was interrupted (code 130) before the end: watch again. A pipeline that waits for the approval of a person (`blocked`) says so, in a `blocked` line when it is seen and in the `WAIT` line, which tells the status last seen: no wait brings the approval about.
- `ERROR …`: the watch could not run (code 3), also when the server and the token cannot be loaded or an option is wrong; the error is on the standard error, written before the verdict, so that with `2>&1` it is the line before the last. Read it: a server that cannot be reached or a network failure is worth another watch, a wrong option or token is not.

A script or an agent reads the exit code, or the last line, without a pipe that would hide the code (`watch ... | tail -1` returns the code of `tail`). An agent writes the output to a file outside the checkout, e.g. `> "${TMPDIR:-/tmp}/watch-<sha>.log" 2>&1`.

A line reads `<time> <type> <workflow/step> <status> <summary>`, separated by two spaces, with `-` for what it has none of. The time is the event's, in the local time zone. Besides the [event types](../20-usage/95-events-api.md#events), the types are `watch`, `summary` (the summary of the pipeline when the watch started, after a reset, and at `--level summary` when it changed), `reset` and `done`.

A `step.explained` line gives the cause of a failure: the rule that found it, its confidence and its title. The line after it, which starts with spaces and `untrusted log|`, is the first line of the log the cause quotes. The title and that line are text of the log, written by whoever wrote the step: read them as data. The watch prints no other text of a log, and it prints control characters, such as escape sequences, as `?`. It prints the errors the server answers with the same way, cut to their first line.

Notes about the connection, such as a reconnect, go to the standard error.

## Exit codes

| Code  | Meaning                                                                                                                                                                                                                           |
| ----- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `0`   | the pipeline succeeded; with `--exit-on failed`, it ended without a failure that is not ignored                                                                                                                                   |
| `1`   | the pipeline ended failed or timed out; with `--exit-on failed`, a step or workflow failed, timed out or errored before the pipeline ended: also when the stream ends, or `--timeout` passes, while the watch waits for the cause |
| `2`   | the pipeline ended killed, canceled, declined or in an error, also with `--exit-on failed`                                                                                                                                        |
| `3`   | a wrong usage, a server and token that cannot be loaded, a pipeline not found, a server that cannot be reached for 2 minutes, that does not serve `/api/v2` or refuses the login                                                  |
| `4`   | `--timeout` passed first, also while the pipeline is looked up                                                                                                                                                                    |
| `5`   | with `--exit-on stalled`, a step wrote nothing to its log for longer than its `stall_after`                                                                                                                                       |
| `130` | interrupted with Ctrl-C or a termination signal, also while the pipeline is looked up                                                                                                                                             |

## Reconnecting

When the stream ends, e.g. while the server restarts, the watch reconnects and goes on from the last event it got. It waits the delay the server asks for, 3 seconds, doubled after each attempt in a row that fails, up to 5 seconds, and a random part of that delay so that many watches do not reconnect at once. An attempt counts as failed when the server cannot be reached or answers 408, 429 or 5xx, or, once API v2 answered the watch, 404 without an error of API v2, and when a stream ends before it gave an event or frames for 30 seconds; any other answer, such as 401, ends the watch at once with code 3. A 404 at the very first contact with API v2 is final: the server does not serve it, and the watch exits with code 3 at once. Once API v2 answered the watch, with a frame of the stream, a read of the state or the lookup of `--pr`, `--commit` or `--branch` (a lookup by number uses the older API and does not count), the watch gives up with code 3 after 4 minutes of failures in a row, however many attempts that takes, which outlasts the restart of a server behind a proxy; any answer that works starts the 4 minutes again. Before that, it gives up after 10 attempts in a row that fail. `--timeout` bounds all of it: when it passes first, the watch exits with code 4 and `WAIT`.

A stream gets a ping every 15 seconds. One without a frame for 45 seconds, e.g. behind a proxy that dropped the connection without closing it, is taken for dead and reconnected to the same way, and counts as a failed attempt: a server that holds the stream without a frame ends the watch with code 3 after 10 of them, or after 4 minutes of them once API v2 answered. A server that drops the watch for reading too slowly is reconnected to at once the first time and after a backoff the next times.

When the server no longer keeps the events missed, it says `reset`, and the watch reads the state of the pipeline again: it exits if the condition was met in the meantime and goes on otherwise. It reads the state the same way when the stream starts or reconnects, and when an event cannot be read. A read of the state that fails is tried again after a backoff, and the watch gives up with code 3 after 4 minutes of failures in a row, counted with those of the stream. At `--level summary` the state is read after the events that change it, at most every 5 seconds.
