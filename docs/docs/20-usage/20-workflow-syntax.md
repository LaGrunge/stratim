# Workflow syntax

The Workflow section defines a list of steps to build, test and deploy your code. The steps are executed serially in the order in which they are defined. If a step returns a non-zero exit code, the workflow and therefore the entire pipeline terminates immediately and returns an error status.

:::note
An exception to this rule are steps with a [`status: [failure]`](#status) condition, which ensures that they are executed in the case of a failed run.
:::

:::note
We support most of YAML 1.2, but preserve some behavior from 1.1 for backward compatibility.
Read more at: [https://github.com/go-yaml/yaml](https://github.com/go-yaml/yaml/tree/v3)
:::

Example steps:

```yaml
steps:
  - name: backend
    image: golang
    commands:
      - go build
      - go test
  - name: frontend
    image: node
    commands:
      - npm install
      - npm run test
      - npm run build
```

In the above example we define two steps, `frontend` and `backend`. The names of these steps are completely arbitrary.

The name is optional, if not added the steps will be numerated.

Another way to name a step is by using dictionaries:

```yaml
steps:
  backend:
    image: golang
    commands:
      - go build
      - go test
  frontend:
    image: node
    commands:
      - npm install
      - npm run test
      - npm run build
```

## Skip Commits

Woodpecker gives the ability to skip individual commits by adding `[SKIP CI]` or `[CI SKIP]` to the commit message. Note this is case-insensitive.

```bash
git commit -m "updated README [CI SKIP]"
```

## Steps

Every step of your workflow executes commands inside a specified container.<br>
The defined steps are executed in sequence by default, if they should run in parallel you can use [`depends_on`](./20-workflow-syntax.md#depends_on).<br>
The associated commit is checked out with git to a workspace which is mounted to every step of the workflow as the working directory.

```diff
 steps:
   - name: backend
     image: golang
     commands:
+      - go build
+      - go test
```

### File changes are incremental

- Woodpecker clones the source code in the beginning of the workflow
- Changes to files are persisted through steps, as they share one volume. A step that names [`inputs`](./71-outputs.md#a-folder-of-its-own) does not: it has a folder of its own, and what it writes others get only as its `outputs`

```yaml title=".woodpecker.yaml"
steps:
  - name: build
    image: debian
    commands:
      - echo "test content" > myfile
  - name: a-test-step
    image: debian
    commands:
      - cat myfile
```

### `image`

Woodpecker pulls the defined image and uses it as environment to execute the workflow step commands, for plugins and for service containers.

When using the `local` backend, the `image` entry is used to specify the shell, such as Bash or Fish, that is used to run the commands.

```diff
 steps:
   - name: build
+    image: golang:1.6
     commands:
       - go build
       - go test

   - name: prettier
+    image: woodpeckerci/plugin-prettier

 services:
   - name: database
+    image: mysql
```

Woodpecker supports any valid Docker image from any Docker registry:

```yaml
image: golang
image: golang:1.7
image: library/golang:1.7
image: index.docker.io/library/golang
image: index.docker.io/library/golang:1.7
```

Learn more how you can use images from [different registries](./41-registries.md).

### `pull`

By default, Woodpecker does not automatically upgrade container images and only pulls them when they are not already present.

To always pull the latest image when updates are available, use the `pull` option:

```diff
 steps:
   - name: build
     image: golang:latest
+    pull: true
```

### `commands`

Commands of every step are executed serially as if you would enter them into your local shell.

```diff
 steps:
   - name: backend
     image: golang
     commands:
+      - go build
+      - go test
```

There is no magic here. The above commands are converted to a simple shell script. The commands in the above example are roughly converted to the below script:

```bash
#!/bin/sh
set -e

go build
go test
```

The above shell script is then executed as the container entrypoint. The below docker command is an (incomplete) example of how the script is executed:

```bash
docker run --entrypoint=build.sh golang
```

:::note
Only build steps can define commands. You cannot use commands with plugins or services.
:::

### `entrypoint`

Allows you to specify the entrypoint for containers. Note that this must be a list of the command and its arguments (e.g. `["/bin/sh", "-c"]`).

If you define [`commands`](#commands), the default entrypoint will be `["/bin/sh", "-e", "-c", "CI_SCRIPT=\"$(echo \"$CI_SCRIPT\" | base64 -d && echo .)\"; eval \"${CI_SCRIPT%.}\""]`: the script is decoded whole before it runs, so a command that reads stdin reads the container's, not the rest of the script.
An image whose shell has no `base64` fails such a step.
You can also use a custom shell with `CI_SCRIPT` (Base64-encoded) if you set `commands`. Decode it whole before running it, as the default does, rather than piping it into the shell: a command that reads stdin would read the rest of the script.

### `environment`

Woodpecker provides the ability to pass environment variables to individual steps.

For more details, check the [environment docs](./50-environment.md).

### `failure`

Some of the steps may be allowed to fail without causing the whole workflow and therefore pipeline to report a failure (e.g., a step executing a linting check). To enable this, add `failure: ignore` to your step. If Woodpecker encounters an error while executing the step, it will report it as failed but still executes the next steps of the workflow, if any, without affecting the status of the workflow.

```diff
 steps:
   - name: backend
     image: golang
     commands:
       - go build
       - go test
+    failure: ignore
```

If you would like to cancel the full pipeline once the step fails, you can set `failure: cancel`. For the default behaviour, use `failure: fail`.

### `timeout`

A step that runs longer than its `timeout` is stopped and ends as `timeout`, with exit code 124. A timeout is a failure: the steps after it run or not as their `when` and its `failure` say, and the workflow and the pipeline end as `timeout` too, unless its failure is ignored or a kill or an error takes priority. The timeout counts from when the step runs: pulling its image or waiting for a node does not count. A timeout is a duration (`90s`, `1h30m`) or a number of minutes. A detached step and a service have none: they run as long as the workflow. An agent from before step timeouts ignores them; one from before the `timeout` status reports a step timeout as a failure.

```diff
 steps:
   - name: test
     image: golang
     commands:
       - go test ./...
+    timeout: 20m
```

The workflow's own [`timeout`](#timeout-1) still applies around it.

### `stall_after`

A running step that writes nothing to its log for longer than its `stall_after` is told stalled: a [`step.stalled` event](../20-usage/95-events-api.md#stalled-steps) goes out, and a `step.resumed` once it writes again. The step goes on running; only its [`timeout`](#timeout) stops it. Without `stall_after` the server's default applies, 30 minutes unless the admin changed it. A duration (`90s`, `1h30m`) or a number of minutes. A detached step and a service are never told stalled.

```diff
 steps:
   - name: mtr
     image: mariadb-test
     commands:
       - ./mtr --parallel=8
+    stall_after: 10m
+    timeout: 2h
```

### `on_finish`

A step with `on_finish: true` is a finalizer: it runs at the end of its workflow whatever the outcome, after a success, a failure, a step or workflow [`timeout`](#timeout) or a cancel, once all other steps ended or were stopped. Collecting logs and artifacts and cleaning up are what it is for.

```diff
 steps:
   - name: test
     image: golang
     commands:
       - go test ./... 2>&1 | tee test.log
   - name: collect
     image: alpine
+    on_finish: true
     commands:
       - echo "the workflow ended as $STRATIM_PIPELINE_STATUS"
       - cp test.log /artifacts/
```

- **Order.** Finalizers run after all other steps, wherever they are declared, one after another in their declared order. A [`depends_on`](#depends_on) between finalizers orders them as between steps; a finalizer's dependency on another step is met by then and ignored. A step cannot depend on a finalizer.
- **Time.** After a cancel or a timeout the workflow's own time is up, so the finalizers of a workflow share a time of their own: 10 minutes, or the sum of their own `timeout`s if that is more, at most 1 hour, and never more than the workflow's own [`timeout`](#timeout-1) (as the repository's timeout bounds it): a workflow holds an agent for at most twice its timeout plus a few minutes. Counting their time in the workflow's timeout would leave none after a timeout, the case they are for. A finalizer's timeout is its own `timeout` or what is left of that time, whichever is less; the finalizers the time leaves no room for do not start and end as `timeout`. The workflow's timeout passing while they run does not stop them.
- **Cancel.** A canceled pipeline ends `killed` at once, but the finalizers of its running workflows still run: their workflows stay `running` until their agents report them done, and then end as they did, the pipeline staying `killed`. They may thus still run alongside a newer pipeline of the same branch that canceled this one. The cancel that stopped the other steps does not stop the finalizers; canceling the pipeline again, by a user in the UI or the API (`POST /api/repos/{repo_id}/pipelines/{number}/cancel`), does: the finalizer running ends `killed`, the ones after it do not start. Nothing else cancels a second time: not a newer pipeline, not a step's `failure: cancel`. A cancel that comes while the finalizers of a workflow that was not canceled run stops them too, also after the workflow's timeout. The server holds a canceled workflow for its agent until the end of the finalizers' time, as the agent reports it once they started (about their time plus three minutes from the cancel from an agent that does not), within a bound however long the agent asks; then the workflow ends `killed`.
- **Agent shutdown.** An agent shutting down (`SIGTERM`, `SIGINT`) stops its finalizers as it stops every step: the finalizer running ends `killed`, the ones after it do not start, and the workflow ends canceled. If the agent is gone without reporting the workflow done, what happens once its lease expires (about a minute) depends on the workflow: one the server did not cancel is handed to another agent and run again, as any workflow; a canceled one ends `killed`, its steps that never started `canceled`, the ones running `killed`. So does a canceled one still running when no agent can end it any more, after a server restart, once the longest finalizers' time and a few minutes passed since the cancel.
- **Status.** A failing finalizer fails a workflow that succeeded so far, unless its failure is ignored. It does not change a `timeout` or `killed` workflow: those take priority over a failure.
- **`when`.** A finalizer's [`when`](#when---conditional-execution) applies as a step's. With no `status`, it runs whatever the outcome; with one, it is matched against the outcome so far: `failure` matches a failure, a timeout and a cancel, `timeout` a timeout only, `killed` a cancel only, `success` a success only.
- **Services.** [Services](./60-services.md) and detached steps keep running while the finalizers run, after a cancel or a timeout too, so a finalizer can still reach them; they are stopped once the finalizers are done.
- **Environment.** [`STRATIM_PIPELINE_STATUS`](./50-environment.md) tells a finalizer the outcome so far: `success`, `failure`, `timeout` or `killed`.

`on_finish` is for steps: a service or a detached step cannot be one. An agent from before finalizers runs a finalizer as a step that runs on success and on failure: not after a cancel or a workflow timeout, and without `STRATIM_PIPELINE_STATUS`, which is then empty. A finalizer that may run on such agents during an upgrade can read it as `${STRATIM_PIPELINE_STATUS:-unknown}`.

### `after`

The `commands` of a step's `after` run once those of the step ended, however they did: passed, failed, ran out of memory, reached their [`timeout`](#timeout) or were stopped by a cancel or the workflow's timeout. The step ends with them. They are for what belongs to the step itself, such as collecting its logs for its [`outputs`](#outputs); what belongs to the whole workflow goes to a step with [`on_finish`](#on_finish).

```diff
 steps:
   - name: test
     image: debian:stable-slim
     commands:
       - ./run-tests.sh
     timeout: 2h
+    after:
+      commands:
+        - ./collect-logs.sh "$STRATIM_STEP_STATUS"
+      timeout: 20m
     outputs:
       logs: logs/
```

- **Where they run.** In a new container of the same image, with the workspace, environment, secrets, volumes and networks of the step; the container of the commands is stopped by then. What the commands wrote outside the workspace and the volumes is not there, nor what they installed: a package the `after` needs too it installs itself. On Kubernetes that is another pod: with a volume that one node at a time can mount it runs on that node, or not at all.
- **What they know.** `STRATIM_STEP_STATUS` is how the commands ended, `success`, `failure`, `timeout` or `killed`, and `STRATIM_STEP_EXIT_CODE` their exit code, 124 after a timeout and 130 if they were killed and gave none.
- **Time.** The `timeout` is their own, 10 minutes if left out and 50 at most; that of the step is for its commands alone. While the workflow runs, its timeout counts the `after` too. Once it was canceled or timed out, the longest `after` of its steps is what they all have, before the time of the finalizers; both together have at most 1 hour, and never more than the workflow's [`timeout`](#timeout-1).
- **Result.** An `after` that fails, or runs too long, fails a step whose commands passed, with an error that says so and the exit code of the `after`. Its cause is looked for in the lines of the part that failed only, the results of tests are read from those of the commands, and as its commands passed it counts neither as a pass nor as a failure for flakes. A step that failed, timed out or was stopped stays so whatever its `after` did. [`failure: ignore`](#failure) ignores the failure of both. `failure: cancel` cancels the pipeline as soon as the commands failed, and the `after` goes on.
- **Cancel.** A cancel stops the commands, and the `after` runs. If it runs already it goes on, unlike a finalizer: it keeps what is known of a step that ran, and its time is bounded. The answer to the cancel tells until when it may go on. A second cancel stops it, as its answer tells, and so does the shutdown of the agent. A step that passed and whose `after` was stopped so is `killed`: whether all was collected is not known.
- **Order.** The steps after this one wait for its `after`, and the outputs are read once it ended. Finalizers start after the `after` of all steps; [services](./60-services.md) run until both ended.

It does not run if the commands did not start, as of a step that was skipped or whose image could not be pulled. Only a step with `commands` can have one: not a service, a plugin, a detached step, a finalizer or a step of [`clone`](#clone).

### `on_restart`

A [restart of the failed workflows](./25-workflows.md#the-plan-of-a-restart) credits, by its plan, the steps that passed. With `on_restart: run` a step runs again though it passed, whenever a step after it runs. It is for steps that prepare what is not a file, such as a login or the data of a service:

```diff
 services:
   - name: database
     image: mariadb
 steps:
   - name: fill
     image: mariadb
     commands:
       - mariadb -h database < schema.sql
     inputs: []
+    on_restart: run
```

The steps after it do not run again for that alone. Files belong in [`outputs`](#outputs) and [`inputs`](#inputs). The step itself needs `inputs` too, `inputs: []` if the checkout is all it needs. Services and detached steps are always started again and [finalizers](#on_finish) always run, so none of them has `on_restart: run`.

A step that runs after a success and a failure, or a [finalizer](#on_finish), often looks at what the steps before it left on the machine, such as the logs in a container they started. If it did not pass itself, a restart runs those steps again with it: the ones in its `depends_on`, without `depends_on` all before it. For a finalizer that names no step the whole workflow runs from the start. So name in `depends_on` every step it looks at: in a chain of tests in one container each of them, not only the last.

One that needs nothing of that, as it notifies or cleans up, says so with `on_restart: alone`. Then it runs again without them, and they stay credited:

```yaml
steps:
  - name: test
    image: debian:stable-slim
    commands:
      - ./run-tests.sh
    inputs: []
  - name: notify
    image: debian:stable-slim
    commands:
      - ./notify.sh
    inputs: []
    when:
      - status: [success, failure]
    on_restart: alone
```

A test that runs after a failure of another test too is such a step as well: with `on_restart: alone` only the test itself runs again.

### `when` - Conditional Execution

Woodpecker supports defining a list of conditions for a step by using a `when` block. If at least one of the conditions in the `when` block evaluate to true the step is executed, otherwise it is skipped. A condition is evaluated to true if _all_ sub-conditions are true.
A condition can be a check like:

```diff
 steps:
   - name: prettier
     image: woodpeckerci/plugin-prettier
+    when:
+      - event: pull_request
+        repo: test/test
+      - event: push
+        branch: main
```

The `prettier` step is executed if one of these conditions is met:

1. The pipeline is executed from a pull request in the repo `test/test`
2. The pipeline is executed from a push to `main`

#### `repo`

Example conditional execution by repository:

```diff
 steps:
   - name: prettier
     image: woodpeckerci/plugin-prettier
+    when:
+      - repo: test/test
```

#### `branch`

:::note
Branch conditions are not applied to tags.
:::

Example conditional execution by branch:

```diff
 steps:
   - name: prettier
     image: woodpeckerci/plugin-prettier
+    when:
+      - branch: main
```

> The step now triggers on main branch, but also if the target branch of a pull request is `main`. Add an event condition to limit it further to pushes on main only.

Execute a step if the branch is `main` or `develop`:

```yaml
when:
  - branch: [main, develop]
```

Execute a step if the branch starts with `prefix/*`:

```yaml
when:
  - branch: prefix/*
```

The branch matching is done using [doublestar](https://github.com/bmatcuk/doublestar/#usage), note that a pattern starting with `*` should be put between quotes and a literal `/` needs to be escaped. A few examples:

- `*\\/*` to match patterns with exactly 1 `/`
- `*\\/**` to match patters with at least 1 `/`
- `*` to match patterns without `/`
- `**` to match everything

Execute a step using custom include and exclude logic:

```yaml
when:
  - branch:
      include: [main, release/*]
      exclude: [release/1.0.0, release/1.1.*]
```

#### `event`

The available events are:

- `push`: triggered when a commit is pushed to a branch.
- `pull_request`: triggered when a pull request is opened or a new commit is pushed to it.
- `pull_request_closed`: triggered when a pull request is closed or merged.
- `pull_request_metadata`: triggered when a pull request metadata has changed (e.g. title, body, label, milestone, ...).
- `tag`: triggered when a tag is pushed.
- `release`: triggered when a release, pre-release or draft is created. (You can apply further filters using [evaluate](#evaluate) with [environment variables](./50-environment.md#built-in-environment-variables).)
- `deployment`: triggered when a deployment is created in the repository. (This event can be triggered from Woodpecker directly. GitHub also supports webhook triggers.)
- `cron`: triggered when a cron job is executed.
- `manual`: triggered when a user manually triggers a pipeline.

Execute a step if the build event is a `tag`:

```yaml
when:
  - event: tag
```

Execute a step if the pipeline event is a `push` to a specified branch:

```diff
when:
  - event: push
+   branch: main
```

Execute a step for multiple events:

```yaml
when:
  - event: [push, tag, deployment]
```

#### `cron`

This filter **only** applies to cron events and filters based on the name of a cron job.

Make sure to have a `event: cron` condition in the `when`-filters as well.

```yaml
when:
  - event: cron
    cron: sync_* # name of your cron job
```

[Read more about cron](./45-cron.md)

#### `ref`

The `ref` filter compares the git reference against which the workflow is executed.
This allows you to filter, for example, tags that must start with **v**:

```yaml
when:
  - event: tag
    ref: refs/tags/v*
```

#### `status`

By default, steps only run when the workflow has succeeded up to that point,<br>
which is equivalent to `status: [ success ]`.

The `status` filter lets you override this behavior. It accepts:

- `success`: the steps so far succeeded (or were skipped).
- `failure`: a step failed, timed out or the workflow was canceled; a step that timed out counts as a failure.
- `timeout`: a step timed out (or, for a [finalizer](#on_finish), the workflow did).
- `killed`: the workflow was canceled; only a [finalizer](#on_finish) runs after that. For a workflow, a workflow it depends on was killed.
- `skipped`: a step of an earlier stage, one that ended before this step started, was skipped by its own `status`. It adds to the others: `status: [ success, skipped ]` runs on success and once a step was skipped. For a workflow, it runs the workflow once a workflow it [depends on](#depends_on-1) was skipped. A step or workflow skipped because it waits for a skip that did not come is no skip itself: a second one waiting for a skip after it does not run on it.

A step runs when one of the values listed matches. `timeout`, `killed` and `skipped` need agents of this release: an older one never runs a step listing only those.

A common use case is executing a step on failure, such as sending notifications for a failed workflow/pipeline.
To run a step regardless of outcome, list both values:

```diff
 steps:
   - name: notify
     image: alpine
+    when:
+      - status: [ success, failure ]
```

The filter is aware of the other filters. If you want to run on failures if the event is `tag`, but if it's a `pull_request`, run it on both success and failure:

```diff
 when:
+  - event: tag
+    status: [ failure ]
+  - event: pull_request
+    status: [ success, failure ]
```

If there's no matching filter at all or all matching filters don't have set `status`, it will use the default, which means it runs on success only. In the example above this will happen if the event is neither `tag` nor `pull_request`.

#### `platform`

:::note
This condition should be used in conjunction with a [matrix](./30-matrix-workflows.md#example-matrix-pipeline-using-multiple-platforms) workflow as a regular workflow will only be executed by a single agent which only has one arch.
:::

Execute a step for a specific platform:

```yaml
when:
  - platform: linux/amd64
```

Execute a step for a specific platform using wildcards:

```yaml
when:
  - platform: [linux/*, windows/amd64]
```

#### `matrix`

Execute a step for a single matrix permutation:

```yaml
when:
  - matrix:
      GO_VERSION: 1.5
      REDIS_VERSION: 2.8
```

#### `instance`

Execute a step only on a certain Woodpecker instance matching the specified hostname:

```yaml
when:
  - instance: stage.woodpecker.company.com
```

#### `path`

:::info
Path conditions are applied only to **push** and **pull_request** events.
:::

Execute a step only on a pipeline with certain files being changed:

```yaml
when:
  - path: 'src/*'
```

You can use [glob patterns](https://github.com/bmatcuk/doublestar#patterns) to match the changed files and specify if the step should run if a file matching that pattern has been changed `include` or if some files have **not** been changed `exclude`.

`pull_request` events always contain all changed files of the pull request **not** just the files from the last pushed commit.

A `push` to the default branch is compared with the files of the push and with those of all pushes to it before that did not pass, back to the last one that did: what failed there, or was canceled by a newer push, runs again although the new push changes something else. So a green default branch is one all of whose changes were tested. `ignore_message` and `on_empty` count for those earlier pushes too. The rules in detail:

- A push passed when its pipeline ended with `success`, or a restart of it did, also of its failed workflows only. One that failed, was canceled or declined, waits for an approval, had an error in its config, or still runs did not.
- A pipeline that passed ends the count even if it ran only some workflows: it had counted all changes before it, so the others had none to run for.
- A restart counts what the pipeline it restarts counted.
- A push without a pipeline counts too: one skipped by its commit message (`[skip ci]`), or without a config. One that no workflow matched counts as passed. The last 100 of a repository are kept.
- The pushes are followed from each to the commit the branch was at before it. One that is not known, because its webhook was lost or its pipeline was deleted, leaves a gap, and everything runs. A forge added by an addon does not tell that commit: there the pushes count in the order they came, and a gap does not show.
- Everything matches, whatever changed, when no push passed in the last 50, when more than 5000 files changed since, when there is a gap, or when the files of a push are not all known: after a force push, or when the forge tells only a part of a long list.
- Everything matches as well until the first push passes that counted all changes before it: on a new default branch, in a repository just activated, and after an update to the version with this rule.
- GitHub and Bitbucket tell a force push. GitLab, Gitea, Forgejo and Bitbucket Data Center do not: there the files count that the forge lists for it, not those of the commits it dropped. Bitbucket tells the files of the last commit only, so a push of several commits runs everything.
- A workflow whose `path` matched but whose `evaluate` was false is not run for these files later, once the push passed without it: for files that must be tested use `path` alone, without `evaluate`.

A push to the default branch does not cancel the pipelines before it, so each can finish. A repository that asks for it ([Cancel previous pipelines](./75-project-settings.md#cancel-previous-pipelines)) pays for it here: a push also runs the workflows of the one it cancels, and with frequent pushes none of them may finish.

The page of the pipeline tells under _Path filters_ which pushes were counted. `CI_PIPELINE_FILES` stays the list of the push itself. Pushes to other branches are compared with their own files only.

For pipelines without file changes (empty commits), you can use `on_empty` to set whether this condition should be **true** _(default)_ or **false** in these cases.

```yaml
when:
  - path:
      include: ['.woodpecker/*.yaml', '*.ini']
      exclude: ['*.md', 'docs/**']
      ignore_message: '[ALL]'
      on_empty: true
```

:::info
Passing a defined ignore-message like `[ALL]` inside the commit message will ignore all path conditions and the `on_empty` setting.
:::

#### `evaluate`

Execute a step only if the provided evaluate expression is equal to true. Both built-in [`CI_`](./50-environment.md#built-in-environment-variables) and custom variables can be used inside the expression.

The expression syntax can be found in [the docs](https://github.com/expr-lang/expr/blob/master/docs/language-definition.md) of the underlying library.

Run on pushes to the default branch for the repository `owner/repo`:

```yaml
when:
  - evaluate: 'CI_PIPELINE_EVENT == "push" && CI_REPO == "owner/repo" && CI_COMMIT_BRANCH == CI_REPO_DEFAULT_BRANCH'
```

Run on commits created by user `woodpecker-ci`:

```yaml
when:
  - evaluate: 'CI_COMMIT_AUTHOR == "woodpecker-ci"'
```

Skip all commits containing `please ignore me` in the commit message:

```yaml
when:
  - evaluate: 'not (CI_COMMIT_MESSAGE contains "please ignore me")'
```

Run on pull requests with the label `deploy`:

```yaml
when:
  - evaluate: 'CI_COMMIT_PULL_REQUEST_LABELS contains "deploy"'
```

Skip step only if `SKIP=true`, run otherwise or if undefined:

```yaml
when:
  - evaluate: 'SKIP != "true"'
```

### `depends_on`

Normally steps of a workflow are executed serially in the order in which they are defined. As soon as you set `depends_on` for a step a [directed acyclic graph](https://en.wikipedia.org/wiki/Directed_acyclic_graph) will be used and all steps of the workflow will be executed in parallel besides the steps that have a dependency set to another step using `depends_on`:

```diff
 steps:
   - name: build # build will be executed immediately
     image: golang
     commands:
       - go build

   - name: deploy
     image: woodpeckerci/plugin-s3
     settings:
       bucket: my-bucket-name
       source: some-file-name
       target: /target/some-file
+    depends_on: [build, test] # deploy will be executed after build and test finished

   - name: test # test will be executed immediately as no dependencies are set
     image: golang
     commands:
       - go test
```

:::note
You can define a step to start immediately without dependencies by adding an empty `depends_on: []`. By setting `depends_on` on a single step all other steps will be immediately executed as well if no further dependencies are specified.

```yaml
steps:
  - name: check code format
    image: mstruebing/editorconfig-checker
    depends_on: [] # enable parallel steps
  ...
```

:::

:::warning
As soon as one step uses `depends_on`, steps are looked up by name, so all step names of the workflow must be unique. Duplicate names are rejected.
:::

### `volumes`

Woodpecker gives the ability to define Docker volumes in the YAML. You can use this parameter to mount files or folders on the host machine into your containers.

For more details check the [volumes docs](./70-volumes.md).

### `detach`

Woodpecker gives the ability to detach steps to run them in background until the workflow finishes.

For more details check the [service docs](./60-services.md#detachment).

### `outputs`

The files of the step to keep once it ended, by name:

```yaml
steps:
  - name: test
    image: debian:stable-slim
    commands:
      - ./run-tests.sh
    outputs:
      logs: test-logs
      packages:
        path: build/*.deb
        when: success
        keep: 30d
```

They are kept too if the step fails or is canceled. See [outputs](./71-outputs.md).

### `inputs`

The outputs of other steps whose files the step needs, of the same workflow as `<step>/<output>`, or of another one:

```yaml
steps:
  - name: test
    image: debian:stable-slim
    commands:
      - ./run-tests.sh
    inputs:
      - build/packages
      - workflow: docs
        step: render
        output: html
        path: site
        optional: true
```

The files are there before the step starts. With `optional` it starts without them if there are none. `'*/packages'` is of every other step of the workflow that has an output `packages`.

A step with `inputs` works in a [folder of its own](./71-outputs.md#a-folder-of-its-own), with what was cloned and these files. What other steps left in the workspace is not in it, and what it writes is for others only as its [`outputs`](#outputs). `inputs: []` is for a step that needs only what was cloned. See [inputs](./71-outputs.md#inputs).

### `directory`

Using `directory`, you can set a subdirectory of your repository or an absolute path inside the Docker container in which your commands will run.

### `backend_options`

With `backend_options` you can define options that are specific to the respective backend that is used to execute the steps. For example, you can specify the user and/or group used in a Docker container or you can specify the service account for Kubernetes.

Further details can be found in the documentation of the used backend:

- [Docker](../30-administration/10-configuration/11-backends/10-docker.md#step-specific-configuration)
- [Kubernetes](../30-administration/10-configuration/11-backends/20-kubernetes.md#step-specific-configuration)

## `services`

Woodpecker can provide service containers. They can for example be used to run databases or cache containers during the execution of workflow.

For more details check the [services docs](./60-services.md).

## `workspace`

The workspace defines the shared volume and working directory shared by all workflow steps, but for those with [`inputs`](#inputs), which have a folder of their own at the same place.
The default workspace base is `/woodpecker` and the path is extended with the repository URL (`src/{url-without-schema}`).
So an example would be `/woodpecker/src/github.com/octocat/hello-world`.

The workspace can be customized using the workspace block in the YAML file:

```diff
+workspace:
+  base: /go
+  path: src/github.com/octocat/hello-world

 steps:
   - name: build
     image: golang:latest
     commands:
       - go get
       - go test
```

:::note
Plugins will always have the workspace base at `/woodpecker`
:::

The base attribute defines the directory the workspace is mounted at in all steps. They share it, so your source code, dependencies and compiled binaries are persisted between them. Only a step that names [`inputs`](./71-outputs.md#a-folder-of-its-own) has a folder of its own there, with what was cloned and the files of its inputs.

```diff
 workspace:
+  base: /go
   path: src/github.com/octocat/hello-world

 steps:
   - name: deps
     image: golang:latest
     commands:
       - go get
       - go test
   - name: build
     image: node:latest
     commands:
       - go build
```

This would be equivalent to the following docker commands:

```bash
docker volume create my-named-volume

docker run --volume=my-named-volume:/go golang:latest
docker run --volume=my-named-volume:/go node:latest
```

The path attribute defines the working directory of your build. This is where your code is cloned and will be the default working directory of every step in your build process. The path must be relative and is combined with your base path.

```diff
 workspace:
   base: /go
+  path: src/github.com/octocat/hello-world
```

```bash
git clone https://github.com/octocat/hello-world \
  /go/src/github.com/octocat/hello-world
```

<!-- markdownlint-disable no-duplicate-heading -->

## `matrix`

<!-- markdownlint-enable no-duplicate-heading -->

Woodpecker has integrated support for matrix builds. Woodpecker executes a separate build task for each combination in the matrix, allowing you to build and test a single commit against multiple configurations.

For more details check the [matrix build docs](./30-matrix-workflows.md).

## `labels`

You can define labels for your workflow in order to select an agent to execute the workflow. An agent takes up a workflow and executes it if **every** label assigned to it matches the label of the agent.

To specify additional agent labels, check the [Agent configuration options](../30-administration/10-configuration/30-agent.md#agent_labels). The agents have at least four default labels: `platform=agent-os/agent-arch`, `hostname=my-agent`, `backend=docker` (type of agent backend) and `repo=*`. Agents can use an `*` as a placeholder for a label. For example, `repo=*` matches any repo.

Administrators can additionally restrict an agent with [agent filters](../30-administration/10-configuration/30-agent.md#agent-filters), so a workflow might not be picked up by an agent even though its own labels match.

Workflow labels with an empty value are ignored.
By default, each workflow has at least the label `repo=your-user/your-repo-name`. If you have set the [platform attribute](#platform) for your workflow, it will also have a label such as `platform=your-os/your-arch`.

:::warning
Labels with the `woodpecker-ci.org` prefix are managed by Woodpecker and cannot be set as part of the pipeline definition.
:::

You can add additional labels as a key value map:

```diff
+labels:
+  location: europe # only agents with `location=europe` or `location=*` will be used
+  weather: sun
+  hostname: "" # this label will be ignored as it is empty

 steps:
   - name: build
     image: golang
     commands:
       - go build
       - go test
```

### Filter by platform

To configure your workflow to only be executed on an agent with a specific platform, you can use the `platform` key.
Have a look at the official [go docs](https://go.dev/doc/install/source) for the available platforms. The syntax of the platform is `GOOS/GOARCH` like `linux/arm64` or `linux/amd64`.

Example:

Assuming we have two agents, one `linux/arm` and one `linux/amd64`. Previously this workflow would have executed on **either agent**, as Woodpecker is not fussy about where it runs the workflows. By setting the following option it will only be executed on an agent with the platform `linux/arm64`.

```diff
+labels:
+  platform: linux/arm64

 steps:
   [...]
```

## `variables`

Woodpecker supports using [YAML anchors & aliases](https://yaml.org/spec/1.2.2/#3222-anchors-and-aliases) as variables in the workflow configuration.

For more details and examples check the [Advanced usage docs](./90-advanced-usage.md)

## `clone`

Woodpecker automatically configures a default clone step if it is not explicitly defined. If you are using the `local` backend, the [plugin-git](https://github.com/woodpecker-ci/plugin-git) binary must be in your `$PATH` for the default clone step to work. If this is not the case, you can still write a manual clone step.

You can manually configure the clone step in your workflow to customize it:

```diff
+clone:
+  git:
+    image: woodpeckerci/plugin-git

 steps:
   - name: build
     image: golang
     commands:
       - go build
       - go test
```

Example configuration to override the depth:

```diff
 clone:
   - name: git
     image: woodpeckerci/plugin-git
+    settings:
+      partial: false
+      depth: 50
```

Example configuration to use a custom clone plugin:

```diff
 clone:
   - name: git
+    image: octocat/custom-git-plugin
```

### Git Submodules

To use the credentials used to clone the repository to clone its submodules, update `.gitmodules` to use `https` instead of `git`:

```diff
 [submodule "my-module"]
 path = my-module
-url = git@github.com:octocat/my-module.git
+url = https://github.com/octocat/my-module.git
```

To use the ssh git url in `.gitmodules` for users cloning with ssh, and also use the https url in Woodpecker, add `submodule_override`:

```diff
 clone:
   - name: git
     image: woodpeckerci/plugin-git
     settings:
       recursive: true
+      submodule_override:
+        my-module: https://github.com/octocat/my-module.git

steps:
  ...
```

## `skip_clone`

:::warning
The default clone step is executed as `root` to ensure that the workspace directory can be accessed by any user (`0777`). This is necessary to allow rootless step containers to write to the workspace directory. If a rootless step container is used with `skip_clone`, the user must ensure a suitable workspace directory that can be accessed by the unprivileged container use, e.g. `/tmp`.
:::

By default Woodpecker is automatically adding a clone step. This clone step can be configured by the [clone](#clone) property. If you do not need a `clone` step at all you can skip it using:

```yaml
skip_clone: true
```

## `inputs`

The [`inputs`](#inputs) of each step that names none itself:

```yaml
inputs:
  - prepare/modules

steps:
  - name: prepare
    image: golang
    commands:
      - make modules
    outputs:
      modules: modules.tgz
  - name: test
    image: golang
    commands:
      - make test
  - name: lint
    image: golangci/golangci-lint
    commands:
      - make lint
    inputs: []
```

Here `test` has the files of `prepare`, and `lint`, which has a list of its own, only what was cloned. All steps then work in a [folder of their own](./71-outputs.md#a-folder-of-its-own).

- A step does not have its own outputs as inputs, so `prepare` has none.
- A step that runs after a failure, by `when.status` or [`on_finish`](#on_finish), starts without files that are not there, as with `optional`.
- `'*/modules'` may be among them. A step that makes such an output itself then runs also if no other does.
- [Detached](#detach) steps and services have none of them.
- If two steps would wait for each other by it, the pipeline tells so and does not start: give one of them `inputs` of its own.
- The list has at least one input. A step that needs none says so itself, with `inputs: []`.

## `checkout`

Other repositories the workflow builds with, beside its own. The server resolves the revision of each once, when the pipeline is created: every workflow of the pipeline, a workflow that runs after the branch moved, an approval and a restart get the same commit. A new run takes the heads of then.

```yaml
checkout:
  - repo: MariaDB/server # owner/name on the forge of the pipeline's repository
    fallback: '11.8' # the branch taken when the repository has none of the pipeline's
  - repo: mariadb-corporation/tools
    name: tools # the name in the variables; the repository's name if left out
    ref: ${TOOLS_REF} # a branch or a 40-hex commit, in place of the rule
    path: tools # where the pipeline clones it; none, and steps only get the variables below
```

The revision of a repository is the commit `ref` names, taken as written (the forge is not asked whether it has it); else the head of the first branch it has of: the pipeline's branch (for a pull request its source, then its target), `fallback`, its default branch. A `ref` it has not, a repository that is not found, or a forge that does not answer stops the pipeline with an error: it never runs on another revision. Only public repositories can be checked out yet. A workflow may list 10. On GitHub, Gitea, Forgejo, GitLab, Bitbucket and Bitbucket Data Center a missing branch leads to the next of the rule.

Every step, plugins too, gets `CI_CHECKOUT_<NAME>_SHA`, `_REF` (the branch, or the commit), `_REMOTE` (the URL to clone) and `_REPO`, `<NAME>` the `name` or the repository's name upper-cased, with `-` and `.` made `_`.

A checkout with a `path` is cloned by the pipeline itself, at its revision, into that path under the workspace base: each by a step of its own, `checkout-<name>`, side by side, before the workflow's own clone. The workflow's own repository may lie inside one, in place of a submodule:

```yaml
workspace:
  base: /src
  path: server/storage/columnstore/columnstore # the workflow's own repository

checkout:
  - repo: MariaDB/server
    ref: '11.8'
    path: server # cloned into /src/server
    depth: 1 # commits to fetch: 1 if left out, 0 for all
    submodules: # true for all; false (the default) for none
      skip: [storage/rocksdb/rocksdb, wsrep-lib]

steps:
  - name: build
    image: gcc
    commands:
      - cd /src/server && cmake -B build && cmake --build build
```

The submodule where the workflow's own repository lies, and any inside it, is always left out, and the place must hold no file of the checkout. `skip` names top-level submodules: one that is none is warned of. Submodules are fetched at the same `depth`. A `path` is relative to the workspace base, may not be or hold the workspace, nor overlap another checkout's. `skip_clone` and a `clone` section of the workflow's own leave the checkouts as they are. With `depth: 1` the clone has no tags: `git describe` needs a deeper one.

The clone runs `sh` and `git` in the server's clone image (`WOODPECKER_DEFAULT_CLONE_PLUGIN`, which must hold them), and fetches the commit by its SHA, as GitHub, GitLab, Gitea and Forgejo serve it. It tries a fetch three times. The `local` backend runs a workflow out of a workspace base: a checkout with a `path` stops it there, clone it in a step. Without a server (`woodpecker-cli exec`) there is no revision and no clone.

The forge serves a commit by its SHA while a branch or tag of the repository still has it: a force-push that drops it fails the fetch, as a restart of a pipeline whose branch was rewritten does.

The API v2 pipeline and `ci_status` tell each revision, and which moved since the previous pipeline of the same pull request, cron, or branch and event.

## `timeout`

A workflow that runs longer than its `timeout` is stopped: it, the steps it stopped and its pipeline end as `timeout`, not `killed` as after a cancel, unless a kill or an error takes priority; steps it never started end as `canceled`. An agent from before the `timeout` status reports a workflow timeout as `killed`. It takes the place of the [repository's timeout](./75-project-settings.md#timeout), which is also its ceiling: a config can make a workflow's limit shorter, not longer. Give a long workflow room by raising the repository's timeout, and the quick ones a shorter `timeout` of their own. A duration (`90s`, `1h30m`) is rounded up to whole minutes; a number is minutes.

```yaml
timeout: 3h
```

## `crons`

The crons that run this workflow, and the workflows it depends on, on the default branch: see [Crons in the config](./45-cron.md#crons-in-the-config). They add to [`when`](#when---global-workflow-conditions), which still decides what else runs the workflow.

```yaml
crons:
  nightly:
    schedule: 0 3 * * *
```

## `when` - Global workflow conditions

Woodpecker gives the ability to skip whole workflows ([not just steps](#when---conditional-execution)) based on certain conditions by a `when` block.
If all conditions in the `when` block evaluate to true the workflow is executed, otherwise it is not included in the pipeline.
Other workflows that have a `depends_on` referencing a skipped workflow will also be excluded.
Use [`optional: true` on a dependency](./25-workflows.md#optional-dependencies) if you want it to be ignored when the referenced workflow is not part of the pipeline.

For more information about the specific filters, take a look at the [step-specific `when` filters](#when---conditional-execution).

Example conditional execution by branch:

```diff
+when:
+  branch: main
+
 steps:
   - name: prettier
     image: woodpeckerci/plugin-prettier
```

The workflow now triggers on `main`, but also if the target branch of a pull request is `main`.

<!-- markdownlint-disable no-duplicate-heading -->

## `depends_on`

<!-- markdownlint-enable no-duplicate-heading -->

Woodpecker supports to define multiple workflows for a repository. Those workflows will run independent from each other. To depend them on each other you can use the [`depends_on`](./25-workflows.md#flow-control) keyword.

### Optional dependencies in `depends_on`

Each entry in `depends_on` can be a string (required dependency) or an object with `name` and `optional: true`.
Optional dependencies are silently ignored when the referenced workflow or step is not part of the pipeline (e.g. filtered out by `when` conditions).
If present, the workflow waits for them as usual. See [optional dependencies](./25-workflows.md#optional-dependencies) for details.

```yaml
depends_on:
  - check-a
  - name: check-b
    optional: true
```

## `concurrency`

By default, workflows run in parallel. See the [Concurrency section](./25-workflows.md#concurrency) for instructions on how to limit parallel execution of workflows.

## `priority`

The workflow's place among the waiting workflows of its repository: from `-10` to `10`, `0` if left out. Of the workflows of one repository, one of a higher priority is handed to an agent first; between repositories the queue keeps the order the workflows were queued in. See [Priority](./25-workflows.md#priority), and how a server admin moves a whole pipeline to the top of the queue, server-wide.

```yaml
priority: 5
```

## Advanced network options for steps

:::warning
Only allowed if 'Trusted Network' option is enabled in repo settings by an admin.
:::

### `dns`

If the backend engine understands to change the DNS server and lookup domain,
this options will be used to alter the default DNS config to a custom one for a specific step.

```yaml
steps:
  - name: build
    image: plugin/abc
    dns: 1.2.3.4
    dns_search: 'internal.company'
```

## Privileged mode

Woodpecker gives the ability to configure privileged mode in the YAML. You can use this parameter to launch containers with escalated capabilities.

:::info
Privileged mode is only available to trusted repositories and for security reasons should only be used in private environments. See [project settings](./75-project-settings.md#trusted) to enable trusted mode. Also see [security boundaries](./17-security-boundaries.md#trusted-repositories).
:::

```diff
 steps:
   - name: build
     image: docker
     environment:
       - DOCKER_HOST=tcp://docker:2375
     commands:
       - docker --tls=false ps

 services:
   - name: docker
     image: docker:dind
     commands: dockerd-entrypoint.sh --storage-driver=vfs --tls=false
+    privileged: true
```
