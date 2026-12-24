# Outputs

The outputs of a step are the files it leaves that the server keeps once the step ended: the packages it built, the logs of its tests, the core of a crash. A step names them, each under a name:

```yaml
steps:
  - name: test
    image: debian:stable-slim
    commands:
      - ./run-tests.sh
    outputs:
      # a file or a directory with all in it
      logs: test-logs
      # several, with globs
      reports:
        - reports/**/*.xml
        - '!reports/tmp'
      # with more settings
      packages:
        path: build/*.{deb,rpm}
        when: success
        keep: 30d
```

No image and no plugin is needed, and no credentials of a store: the agent takes the files. They are on the [page of the pipeline](#where-they-are) and in the [API](./95-events-api.md#outputs-of-steps).

## Settings

| Setting | What it is                                                                                                                                   |
| ------- | -------------------------------------------------------------------------------------------------------------------------------------------- |
| `path`  | a path or a list of them                                                                                                                     |
| `when`  | the outcome of the step the files are kept after: `always` (the default), `success` or `failure`, which a timeout and a cancel are as well   |
| `keep`  | for how long they are kept, in days or hours, as `14d` or `12h`, from `1h` to `365d`; the server has a default, 14 days if not set otherwise |

A name has lowercase letters, digits, `.`, `_` and `-`, 64 at most. A step has 50 outputs at most.

A failed step keeps its files as well, unless `when` tells otherwise. So does a step a cancel stopped, and one with [`on_finish`](./20-workflow-syntax.md#on_finish). A step that did not run has none. A [detached](./20-workflow-syntax.md#detach) step and a service cannot have outputs.

## Paths

- They are relative to the working directory of the workflow, the one the repository is cloned to. The [`directory`](./20-workflow-syntax.md#directory) of the step does not change that.
- `*` is any part of a name, `**` any directories, `?` a letter, `[ab]` one of them and `{a,b}` one or the other. A name with one of these letters is written with brackets: `[*]`.
- A path after a `!` is left out. Quote it, as YAML has a meaning for `!`. A file whose own name starts with one is `./!name`.
- A path may leave the working directory, as `../pkg/*.rpm`, but not the [workspace](./20-workflow-syntax.md#workspace), which the steps of a workflow share. Files outside it are not there any more once the step ended: copy them to the workspace in the step.
- If a path of an output leaves the working directory, all files of that output have their paths from the base of the workspace, as `src/github.com/octocat/hello/build/a.deb`.
- Start a glob with a directory. `**/*.log` looks at every file of the workspace, `.git` too, while the next step waits; the linter warns of it.

Only plain files are kept, with their permissions. Left out are:

- symbolic links, which are not followed, also in place of a directory a path starts with
- pipes, sockets and devices
- files whose path has a control character, as a line break, or a `\`, is no valid UTF-8, or is longer than 1000 bytes

The other files of the output are kept. The log of the step and the `reason` of the output in the API tell how many were left out, and name the first.

## What becomes of them

The files are copied when the step ended, before the next step starts, and sent while it runs. So the next steps may change or delete them. The time of the step does not count the copying.

The last lines of the log of the step tell what became of its outputs:

```text
outputs: logs: kept 12 files, 3.4 MiB (read in 200ms, sent 1.1 MiB in 700ms)
outputs: packages: nothing matched build/*.{deb,rpm}
```

Nothing is told there of an output that `when` leaves out, nor of files whose sending ended more than four minutes after the workflow did. The API always tells: an output is `kept`, `empty`, `skipped` or `failed`, that with a `reason`.

**The result of a step never changes for its outputs.** If none of the files are there, if they are too large, or if they cannot be sent, the log and the API tell so, and the step has the state it ended with.

The end of a workflow waits for its files for a minute. If they take longer the workflow ends, and the agent sends the rest beside the next one, for an hour at most. What is not sent when the agent stops is not kept, nor is what a blob store that does not answer agents for ten minutes was to have. The output is `failed` then, and tells why.

A restart makes a new pipeline, whose steps have outputs of their own. If only the failed workflows run again, the outputs of the others stay in the pipeline they ran in.

## Where they are

On the page of a pipeline:

- A step with outputs has a tab **Files** beside its log. It has every output with what became of it, and the files of an output once it is opened. A file has a button to download it and one that copies a `curl` command.
- **Files**, beside the counts of the steps, opens a list of the files of all steps, cores and packages first. It can be searched, and shows only those of failed steps, or only the outputs that could not be kept.
- A core of a failed step is right at the first cause of the failure. An output is taken for cores if it has `when: failure` and its name, or that of its only file, says so, as `cores` or `core.4711`.

**Get all** at an output of several files gives the commands that download them, with `curl` and `jq`. The commands take your access token from `STRATIM_TOKEN`.

The address of a file can be passed on. Who opens it in a browser and is not logged in is asked to log in, and the download begins then. A program gets the status 401 and needs a token.

If only the failed workflows ran again, the list names the pipelines that have the files of the others.

## Inputs

A step names the outputs of other steps it needs in `inputs`. Their files are there before it starts:

```yaml title=".woodpecker/packages.yaml"
steps:
  - name: build
    image: golang
    commands:
      - make packages
    outputs:
      packages: build/*.deb
```

```yaml title=".woodpecker/test.yaml"
steps:
  - name: install
    image: debian:stable-slim
    commands:
      - apt-get install -y ./build/*.deb
    inputs:
      - workflow: packages
        step: build
        output: packages
```

An input of the same workflow is written shortly as `<step>/<output>`, unless the name of the step has a `/`, `:` or `@`:

```yaml
inputs:
  - build/packages
```

| Setting    | What it is                                                                                                                       |
| ---------- | -------------------------------------------------------------------------------------------------------------------------------- |
| `step`     | the step that has the output                                                                                                     |
| `output`   | the name of the output                                                                                                           |
| `workflow` | the workflow of the step, if it is another one                                                                                   |
| `path`     | the directory the files are put in, relative to the working directory of the workflow; without it, they are where they were left |
| `optional` | `true`: the step starts all the same if there are no files; the default is `false`                                               |

- **The files are there before the step starts.** You need not order the workflows yourself with [`depends_on`](./25-workflows.md#flow-control), and a workflow with an input of one that does not run does not run either. If `depends_on` has that one as `optional`, the pipeline does not start instead: give the step with the input the same `when` as that workflow then. For now a workflow starts once those it has inputs of ended; rely on the files, not on that. A step runs after the one of its input if the steps of its workflow use [`depends_on`](./20-workflow-syntax.md#depends_on); if they run one after another, the one with the output has to be before it.
- **`inputs: []`** tells that a step needs no files of other steps, only what was cloned. For now nothing checks it: the steps of a workflow share one directory.
- **Of a [matrix](./30-matrix-workflows.md)** the input is of the one workflow whose variables have the same values as those this workflow has under the same names. If there is none, or more than one, the pipeline tells so and does not start.
- **Without `path`** an input of the same workflow is where its step left it: nothing is copied nor checked, and the step starts with what is there. With one, the files are put there with their own paths, as `pkg/build/a.deb` for `path: pkg`. The directory has to be in the [workspace](./20-workflow-syntax.md#workspace).
- **If files that are to be brought cannot be had the step does not run**, and fails with the reason: the output was empty, was left out by its `when`, or could not be kept. Give an output others need a `when` that fits.
- **With `optional: true` the step does without** in all of these cases, and also if the step or the workflow of the input did not run. Its log tells which files are not there, and why. That is for a step that comes after a failure, as one that collects what the tests left; an input the step cannot work without should not have it. A workflow with only optional inputs of another one runs though that does not. If that workflow runs, a step or an output it does not have is still an error, and so are files that are kept but could not be brought.
- **Expired files are not made again.** The step fails and tells when they expired. Restart the whole pipeline then, as a restart of the failed workflows only takes the same files again. A longer `keep` of the output prevents it.
- **A restart of the failed workflows** gives them the files of the workflows that passed, from the pipeline those ran in.

Files that are brought are checked against their SHA-256, and put in the workspace once all of them are there. One that is there already under the same name is replaced, unless it is the same file, which other steps may be using; others stay. They are of the time they were put there. If two inputs have the same file at the same place, with the same content but another mode, it gets the rights of both: who may run one of them may run it. Two files of another content at the same place are an error.

With Docker the files, and the directories made for them, belong to the user the step runs as, so that it can read a file only its owner may, and write in those directories. If that user is not known, as the image has no `/etc/passwd` that names it, or if steps of two users need the same file, all may read what its owner may. An empty file `.stratim-inputs` stays in the base of the workspace.

Give an input of many files a `path` of its own. If several steps of a workflow have the same input, the files that are there are compared before each of them. For 1000 files that takes about 0.3 seconds in a directory of their own, but 5 to 18 seconds in one with very many other files.

The log of the step tells where they are from, how long it took to get them, and how long until they were in place:

```text
inputs: build/packages of workflow pkg: getting 2 files, 310.4 MiB, for 16 min at most
inputs: build/packages of workflow pkg: 2 files, 310.4 MiB of pipeline #812 (got in 2.1s, in place after 3.4s)
```

If something does not work it is tried again, and what broke off, or stood still for 45 seconds, is read on from there. The limits are:

| Waiting for                                | At most                                            |
| ------------------------------------------ | -------------------------------------------------- |
| files that are still sent by another agent | 10 minutes from the end of the step that left them |
| room on the disk of the agent              | 5 minutes                                          |
| the files                                  | 10 minutes, and a second more for each MiB         |
| the list of which files there are          | 5 minutes                                          |

The time to get the files does not count waiting for room, nor for other steps that get theirs. All of this does not count for the `timeout` of the step, but for that of the workflow, and it is part of the duration that is shown of the step. The files need their size twice on the disk of the agent: where they wait, and in the workspace.

**A file has to be where the step finds it.** A symbolic link on the way is followed if it stays in the workspace. The step fails before it starts, and tells which file it is about, if a directory on the way is a link out of the workspace, or if the step has a volume or a `tmpfs` there.

With [`failure: ignore`](./20-workflow-syntax.md#failure) a step that cannot start for its inputs fails as any other: the next steps run, and the workflow is not affected.

A step has 50 inputs at most. A [detached](./20-workflow-syntax.md#detach) step and a service cannot have any.

Only an agent that is able to bring files gets a workflow with such inputs: one with the Docker or the local backend, that may keep files (`STRATIM_OUTPUTS_MAX_DISK_MIB` is not `0`, and its directory for temporary files is writable). While none of the connected agents that have the labels of the workflow is, it stays pending and `waiting` of the workflow in the [API](./95-events-api.md#inputs-of-steps) tells so. `woodpecker-cli exec` has only the files that are in the workspace anyway, and refuses the others.

## Limits

The administrator of the server sets how much is kept. If not set otherwise a step may keep 5 GiB in 2000 files, and copying them may take two minutes. A content that is in several files or outputs counts once. An output over a limit is not kept as a whole; the other outputs of the step are. Put a directory of many small files into an archive: it is faster, too.

A file with the same content is stored once, whichever step it is of, and is not sent again.

:::warning
Files are kept as they are: unlike in logs, [secrets](./40-secrets.md) are not masked in them. Do not keep files with credentials, as `.env` or the configuration of a client. Who may read a repository may read its outputs.
:::

## Cores of crashes

A core is written where the kernel of the host of the agent is set to write it, `/proc/sys/kernel/core_pattern`. If that is a plain name, as `core.%p`, it is in the directory the program ran in:

```yaml
steps:
  - name: test
    image: debian:stable-slim
    commands:
      - ulimit -c unlimited
      - cd build && ./unit-tests
    outputs:
      cores:
        path: build/core.*
        when: failure
```

## Backends

| Backend    | Outputs                                                             | Inputs of other workflows, or with a `path`              |
| ---------- | ------------------------------------------------------------------- | -------------------------------------------------------- |
| Docker     | kept                                                                | brought                                                  |
| Local      | kept, from the working directory only: a path that leaves it is not | brought, to the working directory only                   |
| Kubernetes | not kept yet; the log of the step tells so                          | not brought yet: such a workflow waits for another agent |

An agent of an older version keeps none: the outputs are `failed` in the API, with that as the `reason`. `woodpecker-cli exec` leaves the files where they are.
