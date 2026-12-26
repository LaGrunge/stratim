# Workflows

A pipeline has at least one workflow. A workflow is a set of steps that are executed in sequence using the same workspace which is a shared folder containing the repository and all the generated data from previous steps; a step with [`inputs`](./71-outputs.md#a-folder-of-its-own) works in a folder of its own.

In case there is a single configuration in `.woodpecker.yaml` Woodpecker will create a pipeline with a single workflow.

By placing the configurations in a folder which is by default named `.woodpecker/` Woodpecker will create a pipeline with multiple workflows each named by the file they are defined in. Only `.yml` and `.yaml` files, and [jsonnet configs](./26-jsonnet.md), will be used and files in any subfolders like `.woodpecker/sub-folder/test.yaml` will be ignored.

You can also set some custom path like `.my-ci/pipelines/` instead of `.woodpecker/` in the [project settings](./75-project-settings.md).

## Benefits of using workflows

- faster lint/test feedback, the workflow doesn't have to run fully to have a lint status pushed to the remote
- better organization of a pipeline along various concerns using one workflow for: testing, linting, building and deploying
- utilizing more agents to speed up the execution of the whole pipeline

## Example workflow definition

:::warning
Please note that files are only shared between steps of the same workflow (see [File changes are incremental](./20-workflow-syntax.md#file-changes-are-incremental)). That means you cannot access artifacts e.g. from the `build` workflow in the `deploy` workflow.
If you still need to pass artifacts between the workflows you need use some storage [plugin](./51-plugins/51-overview.md) (e.g. one which stores files in an Amazon S3 bucket).
:::

```bash
.woodpecker/
├── build.yaml
├── deploy.yaml
├── lint.yaml
└── test.yaml
```

```yaml title=".woodpecker/build.yaml"
steps:
  - name: build
    image: debian:stable-slim
    commands:
      - echo building
      - sleep 5
```

```yaml title=".woodpecker/deploy.yaml"
steps:
  - name: deploy
    image: debian:stable-slim
    commands:
      - echo deploying

depends_on:
  - lint
  - build
  - test
```

```yaml title=".woodpecker/test.yaml"
steps:
  - name: test
    image: debian:stable-slim
    commands:
      - echo testing
      - sleep 5

depends_on:
  - build
```

```yaml title=".woodpecker/lint.yaml"
steps:
  - name: lint
    image: debian:stable-slim
    commands:
      - echo linting
      - sleep 5
```

## Status lines

Each workflow will report its own status back to your forge.

A workflow that is skipped stays pending there until the pipeline ends. If the pipeline passed, the workflow is then reported as successful, with a description that says it was skipped, so a required check does not wait for it forever. If the pipeline did not pass, the workflow is reported as an error with the reason. A workflow canceled before it started is reported like any other canceled one.

A commit has one status of a workflow for all its pipelines of the same event. Of the pipelines of one branch, pull request, cron job or tag, the newest that has the workflow reports it. If the same commit also has pipelines of another one, the status is the last that any of them reported.

## Flow control

The workflows run in parallel on separate agents and share nothing.

Dependencies between workflows can be set with the `depends_on` element. A workflow doesn't execute until all of its dependencies finished successfully. If workflows wait for each other in a circle, by `depends_on` or by [inputs](./71-outputs.md#inputs), none of the pipeline starts, and its error names the circle, as `build -> test -> build`.

The name for a `depends_on` entry is the filename without the path, leading dots and without the file extension `.yml` or `.yaml`. If the project config for example uses `.woodpecker/` as path for CI files with a file named `.woodpecker/.lint.yaml` the corresponding `depends_on` entry would be `lint`.

```diff
 steps:
   - name: deploy
     image: debian:stable-slim
     commands:
       - echo deploying

+depends_on:
+  - lint
+  - build
+  - test
```

When triggering a pipeline manually, a single workflow can be selected. Only workflows whose `when` conditions match the `manual` event can be selected. Woodpecker then runs only this workflow and, recursively, the workflows it hard depends on.

**Run…** on the pages Main and Pipelines, on a branch and on a pull request opens the form that starts a pipeline: its branch, what to run, the [parameters](./50-environment.md#parameters) of the workflows, any other variables and a message. Beside them it tells what will start, which workflows are left out and why, and which pipelines the start [cancels](./75-project-settings.md#cancel-previous-pipelines). **Run again…** in the menu of a pipeline opens it with the branch, the workflow and the variables of that pipeline. The address of the form holds what was changed, so that it can be sent to others; the value of a variable whose name looks like that of a secret is left out of it, which is told beside the variable. **Start** or Ctrl+Enter (⌘ Enter on a Mac) starts it, Enter in a field does not. It needs push access to the repository, and runs its own branches only: a pull request from a fork is not started by hand.

Workflows that need to run even on failures should set the `status` filter.

```diff
 steps:
   - name: notify
     image: debian:stable-slim
     commands:
       - echo notifying

 depends_on:
   - deploy

+when:
+  - status: [ success, failure ]
```

This works just like the [`status` filter for steps](./20-workflow-syntax.md#status), matched against the workflows it depends on: `success` runs it when all of them succeeded, `failure` when none did, `timeout` also when one timed out, `killed` also when one was killed and `skipped` also when one was skipped. A workflow that runs after its dependency succeeded or was skipped:

```yaml
depends_on:
  - deploy

when:
  - status: [success, skipped]
```

### Optional dependencies

In a monorepo, workflows often use `when: path` to only run when relevant files change. A deploy workflow may need to wait for all check workflows, but some of them might not run because their path filter didn't match. With `depends_on`, this would block the deploy workflow entirely.

Mark a dependency as `optional: true` so it is only enforced when the referenced workflow is part of the pipeline. If the dependency is not built (e.g. its `when` conditions don't match), it is silently ignored.

```diff
 steps:
   - name: deploy
     image: debian:stable-slim
     commands:
       - echo deploying app a

 depends_on:
   - check-a
+  - name: check-b
+    optional: true
+  - name: check-c
+    optional: true
```

In this example, `deploy` always waits for `check-a`. It also waits for `check-b` and `check-c` if they are part of the pipeline, but runs without them if they were filtered out.

The same syntax works at the step level within a workflow: if a step uses `depends_on` with `optional: true` on another step that was filtered out by a `when` condition, the dependency is silently dropped.

:::info
Some workflows don't need the source code, like creating a notification on failure.
Read more about `skip_clone` at [pipeline syntax](./20-workflow-syntax.md#skip_clone)
:::

## Restarting failed workflows

When one workflow out of many fails, for example because of a flaky test or a network hiccup, you usually don't want to wait for all the others again. **Restart from failed** on the pipeline page (or `woodpecker-cli pipeline start --failed`) creates a new pipeline that only runs:

- the workflows that did not pass: the ones that failed, errored or timed out, and the ones that were canceled or skipped. Canceling a pipeline skips every workflow that had not started yet, so restarting a canceled pipeline picks up everything that did not finish. For a [matrix workflow](./30-matrix-workflows.md) only the variants that did not pass run again.
- every workflow that depends on one of them, directly or through other workflows, as the configuration of the restart declares it. `depends_on` is never skipped: a deploy that waits for the tests runs again together with them.
- workflows added to the configuration since, as they never passed;
- workflows that passed with another configuration of their own than the restart has, as a [configuration extension](./72-extensions/40-configuration-extension.md) may answer otherwise. The YAML of the workflow is compared, of a jsonnet configuration what it evaluates to for this workflow; a change to another workflow does not matter. What else may differ is not compared: the default clone plugin of the server and the settings of the repository.

Variables you give with the restart are for what it runs: a workflow that passed is not run again for them. The new pipeline warns which workflows ran with other variables, and of the names of these; restart the whole pipeline to have all of them run with yours.

The other workflows of the configuration are not run again; a workflow that is no longer in the configuration is left out. The new pipeline links to the one it was restarted from and lists the workflows it took over with the pipeline each of them ran in, where their logs are. This list is recorded when the restart is created: deleting an earlier pipeline does not change what a later restart takes over, it only removes the logs of the workflows that ran in it. In the forge their statuses stay as they are, so a commit turns green once the restarted workflows pass.

You don't have to wait for the pipeline to end: as soon as one of its workflows failed, **Restart from failed** runs it again at once in a new pipeline, while the other workflows run on in the old one. They are neither stopped nor run twice: the new pipeline takes them over, ends only once they ended too, and passes only if they pass. If you cancel the old pipeline meanwhile, they count as not passed. The restart itself does not cancel the old pipeline even if the repository cancels previous pipelines; a new push cancels both.

- A workflow that depends on both a failed and a running workflow cannot run in the new pipeline yet. The new pipeline shows a warning that names it and ends failed; restart its failed workflows once more to run it.
- A workflow that fails later can be restarted as well, from the old pipeline or from the new one: a third pipeline runs it, and takes over the workflows the second one runs again, which are not run twice. The third pipeline is the one to follow: it tells the state of all of them, while the second one ends failed. Such a failed pipeline names the one to go on with to [`ci_status` and `ci_wait`](97-mcp.md), to `woodpecker-cli pipeline watch` and in the [API](95-events-api.md).
- Restarting the failed workflows of a pipeline whose failed workflows were restarted before goes on from the newest of these restarts: what passed there is not run again. A restart that somebody or a newer push canceled is passed over; one stopped by a step of its own that failed (`failure: cancel`) is not. The new pipeline has the variables of the pipeline you restart and those you give now, not those of an earlier restart. If pipelines between them were deleted, and it cannot be told whether one that runs is a restart of this pipeline, the restart is refused and names that one.
- A deployment can only be restarted once it ended.

A workflow goes on from the steps that did not pass, on whatever agent is free: those that passed are credited, and do not run again if the steps after them name their [`inputs`](./20-workflow-syntax.md#inputs). Otherwise it runs from the start. [The plan of a restart](#the-plan-of-a-restart) tells which, and the rules. The logs and the files of a credited step are those of the run it passed in; if they were deleted meanwhile it says so, and does not run again for its log. The status on the commit tells it too, as `Passed from mtr on, 13 steps not run again (#4631)`, unless a step gave the workflow a description of its own.

A dependency on a workflow that is not run again counts with the status it finished with. That status also gates `when: status` filters, so a workflow that only runs on failure is skipped again once the restarted workflows pass.

If your workflows exchange files through some external storage, put them under `CI_PIPELINE_FIRST_NUMBER` and not under `CI_PIPELINE_NUMBER`: a restart has a number of its own, but the number of the first run is the same in the whole chain of restarts, and a deployment made of a pipeline has it too. So a workflow that runs again finds the files of those taken over, and what it publishes itself replaces the files of its failed run:

```bash
aws s3 cp app.tar.gz "s3://my-bucket/artifacts/$CI_PIPELINE_FIRST_NUMBER/app.tar.gz" # in build
aws s3 cp "s3://my-bucket/artifacts/$CI_PIPELINE_FIRST_NUMBER/app.tar.gz" .          # in test
```

If the files have to stay apart for each run, `CI_PIPELINE_REUSED_WORKFLOWS` tells you where each workflow taken over ran. The variants of a matrix workflow are listed one by one as `name/N`, with `N` the position of the variant in the matrix, like in the status the forge shows, in the matrix of the current configuration. A variant that is not in the list runs in the current pipeline. The pairs are separated by `,` and each has a single `=`: a `%`, `,` or `=` in a workflow name is written as `%25`, `%2C` or `%3D`, so to look up a name, encode those characters in it first.

```bash
# CI_PIPELINE_REUSED_WORKFLOWS=build=12,lint=12,test/1=12,test/2=13
name=$(printf '%s' "build" | sed -e 's/%/%25/g' -e 's/,/%2C/g' -e 's/=/%3D/g')
build_pipeline=$(echo "$CI_PIPELINE_REUSED_WORKFLOWS" | tr ',' '\n' | awk -F= -v n="$name" '$1 == n { print $2 }')
aws s3 cp "s3://my-bucket/artifacts/${build_pipeline:-$CI_PIPELINE_NUMBER}/app.tar.gz" .
```

### The plan of a restart

The plan tells, before you restart the failed workflows of a pipeline, what of each has to run, step by step, and why. The pipeline page tells it in a line under the title, which opens all of it; the arrow of **Restart from failed** has it in short, for each workflow the step it goes on from, beside **Full restart**. Asking for it changes nothing. A restart does the same. With `plan_key`, the key the plan tells, it does what this plan told or nothing: if that is not what a restart would do any more, as a workflow failed or files expired since, it is refused with the plan of now. So does the button of the page: it restarts by the plan it shows, or tells what is different by now and waits for another press.

A step that runs again starts, on whatever agent is free, with a clean checkout and the files of its [`inputs`](./20-workflow-syntax.md#inputs). Nothing else of the failed run is there. Of each failed workflow, each variant of a matrix by itself:

- the steps that failed, did not run or are new run, and every step after them: with `depends_on` those that wait for them, without it all that follow;
- a step that passed is credited, and so is one whose failure is ignored;
- a step that passed runs again, and every step after it, if files of its [`outputs`](./20-workflow-syntax.md#outputs) are an input of a step or a workflow that runs, and are not kept any more. For an input with `optional: true` it does not: the step starts without these files, and the plan notes it;
- if a step that runs after a success and a failure, as one that collects logs, did not pass itself, the steps it depends on run again with it, without `depends_on` all before it: it may look at what they left on the machine, which is not there on another. So does a finalizer with the steps in its `depends_on`; if it names none, the workflow runs from the start. One that was stopped before it started does not have the steps run again that were credited then: it would not have found anything of them. A step whose [`outputs`](./20-workflow-syntax.md#outputs) it takes as `inputs` does not run again for it, nor does any for one with [`on_restart: alone`](./20-workflow-syntax.md#on_restart). If it passed, none run again for it, unless `run` asks for it or files it left are needed and gone: then it has to do its work again, and they run with it;
- a step with [`on_restart: run`](./20-workflow-syntax.md#on_restart) runs again if a step after it runs;
- a step with an input of a step that runs, for whatever reason, runs again on the new files, and every step after it; a step that only comes after one that prepares, as `on_restart: run` or `run` have it, does not;
- the clone, services and detached steps start anew, and [finalizers](./20-workflow-syntax.md#on_finish) run;
- a step whose [`when`](./20-workflow-syntax.md#when---conditional-execution) left it out stays left out, and one that only runs on failure runs only if a step fails again.

So each step that runs has to name its `inputs`, finalizers too. The server does not guess: if one names none while others are credited, the workflow runs from the start, and the plan tells which steps these are and the lines to add. A restart reads the configuration its pipeline ran with: lines you add count from the next push on, not for the pipeline you add them for. `inputs: []` tells that the checkout is all a step needs:

```yaml
steps:
  - name: build
    image: debian:stable-slim
    commands:
      - ./build.sh
    outputs:
      packages: out/*.deb
  - name: smoke
    image: debian:stable-slim
    commands:
      - ./smoke.sh
    inputs:
      - build/packages
  - name: test
    image: debian:stable-slim
    commands:
      - ./run-tests.sh
    inputs:
      - build/packages
```

If `test` fails here, `build` and `smoke` are credited and only `test` has to run, with the packages of the first run. `woodpecker-cli lint` names the steps that keep a workflow from this; with `--restart-notes` it tells of each what to add, and also of the steps with `inputs` that come right after a step without `outputs`, whose files they would not have.

A workflow also runs from the start if its configuration or the variables of the pipeline are not those it ran with, if it depends on a workflow that runs again or did since, if its clone did not pass, or if its clone merges a pull request with its target branch (`merge_pull_request`), which may have moved since.

The credited steps and those that run again have to be of the same code. The agent tells which commit the clone of a workflow left. The commit tells the code only if the workflow is cloned once, by the settings of the clone plugin of the server or of another [clone plugin it trusts](../30-administration/10-configuration/10-server.md#plugins_trusted_clone), with the submodules at the revisions the commit names. With several clone steps, one with `commands`, `entrypoint` or another image, or on a backend that does not tell the commit (Kubernetes), the workflow runs from the start: clone by the settings of the plugin, and name other repositories and their revisions in [`checkout`](./20-workflow-syntax.md#checkout). If the clone of the restart leaves another commit, as one with a `ref` setting may, the clone fails and tells both, and the next restart runs the workflow from the start.

What the plan cannot settle it notes, such as a service that starts anew without the data credited steps put into it.

`run` of a request, of a plan or a restart, has more steps run, and those that take their files, each by its name or as `workflow/step`, or by the `ref` the plan gives it to mean the step of one variant alone, as `pkg(ARCH=amd64)/smoke`. A step asked for so needs `inputs` too, `inputs: []` if the checkout is all, else its workflow runs from the start:

```bash
woodpecker-cli ci --json '{"pipeline": 48213, "plan": true, "run": "smoke"}' restart
```

`from_start` runs the failed workflows from the start, whatever passed: for a restart that is to trust nothing of the run before. A whole pipeline is restarted with **Full restart**, or `failed_only` `false`.

The files the steps to run start with are kept for at least a day from the restart on, or as long as the workflow may take if that is more, so that they are there when an agent is free.

Agents ask for a plan with `plan=true` of [`ci_restart`](./97-mcp.md), programs with [`GET /api/v2/pipelines/{pipeline_id}/restart-plan`](./95-events-api.md#the-plan-of-a-restart).

## Concurrency

By default workflows run with no concurrency limit. Some workflows, however, must not run more than a given number of times at once. A typical example is a deployment workflow: running two deployments at the same time can cause race conditions or corrupt state. Cancelling the previous pipeline is often not an option either, since it could interrupt an ongoing deployment.

The `concurrency` setting limits how many instances of a workflow may run at the same time. When the limit is reached, additional instances stay queued and start only once a running one has finished. Nothing is cancelled.

```yaml title=".woodpecker/deploy.yaml"
steps:
  - name: deploy
    image: debian:stable-slim
    commands:
      - echo deploying

depends_on:
  - test

concurrency:
  limit: 1
```

You can also use the shorthand form to only set the limit:

```yaml
concurrency: 1
```

### Ordering

Queued workflows of the same group start in the order their pipelines were created, **not** in the order they become ready to run. This matters when a workflow depends on other workflows (via `depends_on`) whose duration varies: even if a later pipeline's checks finish first, its limited workflow will not overtake an earlier pipeline that is still waiting. This guarantees that, for example, deployments happen in commit order.

### Groups

By default, the limit applies per workflow within a repository. Different runs of the same workflow are limited against each other, while different workflows (and other repositories) are unaffected.

Setting a `group` is optional. You can set a custom `group` to share a limit across workflows or to make the limit more specific. The group supports [environment variable substitution](./50-environment.md), so you can, for example, limit concurrency per branch or per deployment target:

```yaml
concurrency:
  limit: 1
  group: deploy-${CI_COMMIT_BRANCH}
```

## Priority

Workflows waiting in the queue are handed to agents in the order they were queued; a workflow waiting for its dependencies is queued once they are done. A workflow can ask to go before the other workflows of its repository with `priority`: an integer from `-10` to `10`, `0` if left out.

```yaml title=".woodpecker/hotfix.yaml"
priority: 5

steps:
  - name: build
    image: golang
    commands:
      - go build
```

A priority orders the workflows of one repository, not those of other repositories:

- The queue keeps, for each repository, the places its waiting workflows were queued at. They fill these places by their priority, the highest first, ties in the order they were queued. A workflow of another repository keeps its place: one queued before a high priority workflow is still handed out before it.
- A repository has as many places ahead of another repository's workflow as it had workflows queued before it: once a workflow is handed out, its place is gone. Workflows of a higher priority queued later do not keep a low one's place for themselves.
- A negative priority lets the repository's other workflows go first, for example a nightly job that should not hold up its repository's pushes.

A priority orders the queue and nothing more:

- A workflow still waits for its [`depends_on`](#flow-control) workflows; once they are done it goes before the lower ones of its repository.
- It still runs only on an agent its [labels](./20-workflow-syntax.md#labels) match. A workflow of a higher priority that no idle agent may take does not hold up a lower one an agent may take.
- It does not stop a workflow that is running already.
- It does not order a [concurrency group](#concurrency): the free slot of a group goes to the earliest pipeline (after a pipeline moved to the top, see below), whatever the priority of its workflows.

A priority out of range fails the pipeline with a linter error.

:::note
Priorities are not fair within a repository: while workflows of a higher priority keep coming, one of a lower priority of the same repository waits. Other repositories are not held up by them.
:::

### Move to the top

A server admin can move a pipeline to the top of the queue, server-wide: the **Move to top** button of the pipeline, shown to server admins while some of its workflows wait in the queue. Its waiting workflows then go before all others waiting, of every repository and whatever their priority; the pipeline moved last goes first. Among themselves they keep their priority and dependencies, and in a concurrency group the moved pipeline gets the next free slot. Moving does not touch the workflows already running, and a workflow restarted later is queued anew. The queue keeps the move over a server restart.

The API does the same, for server admins: `POST /api/repos/{repo_id}/pipelines/{pipeline_number}/prioritize` answers `204` once the pipeline was moved, `400` if nothing of it waits in the queue and `403` for a user who is not a server admin.
