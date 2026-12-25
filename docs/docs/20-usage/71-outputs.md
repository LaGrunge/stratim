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

A name has lowercase letters, digits, `.`, `_` and `-`, 64 at most. A step has 50 outputs at most. `outputs: {}` tells that a step leaves nothing [for others](#a-folder-of-its-own).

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
- empty directories: put a file in one others need
- files whose path has a control character, as a line break, or a `\`, is no valid UTF-8, or is longer than 1000 bytes

The other files of the output are kept. The log of the step and the `reason` of the output in the API tell how many links and other files were left out, and name the first. Directories are not told of.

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

A text file can be read without a download, as the log of a service or of a test. A click on its name opens it on the page, at its start or its end, and finds the lines a text or a regex matches. A click on the number of a line puts it into the address of the page, so that a link leads to it. The same windows are in the [API](./95-events-api.md#text-files), and an agent reads them with [`ci_log`](./97-mcp.md#tools). A `.gz` is unpacked for it, while other archives are only to be downloaded. So keep a log a step wrote as a file of its own, not in an archive.

If only the failed workflows ran again, the list names the pipelines that have the files of the others.

## Inputs

A step names the outputs of other steps it needs in `inputs`. Their files are there before it starts, in a [folder of its own](#a-folder-of-its-own):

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

`*` in place of the step is every other step of the workflow that has an output of the name. A step that is added later needs no word here:

```yaml
steps:
  - name: unit
    image: golang
    commands:
      - make test
    outputs:
      coverage: coverage/unit.out
  - name: e2e
    image: golang
    commands:
      - make e2e
    outputs:
      coverage: coverage/e2e.out
  - name: report
    image: golang
    commands:
      - make report
    inputs:
      - '*/coverage'
```

The quotes are needed, as YAML has a meaning of its own for a `*`. With `path` or `optional` it is `{ step: '*', output: coverage, optional: true }`. More about it:

- Steps that their `when` leaves out are not among them. If none is left, the step with the input does not run either, and the pipeline has a warning that tells so; with `optional` it runs without the files.
- [`on_finish`](./20-workflow-syntax.md#on_finish) steps are not among them, and neither are steps of other workflows, which are given by their names.
- If the steps run one after another, all of them have to be before it.
- One the step names too is as named there, for a `path` of its own.

Inputs that most steps need are written once, as the [`inputs` of the workflow](./20-workflow-syntax.md#inputs-1).

| Setting    | What it is                                                                                                                       |
| ---------- | -------------------------------------------------------------------------------------------------------------------------------- |
| `step`     | the step that has the output, or `*`                                                                                             |
| `output`   | the name of the output                                                                                                           |
| `workflow` | the workflow of the step, if it is another one                                                                                   |
| `path`     | the directory the files are put in, relative to the working directory of the workflow; without it, they are where they were left |
| `optional` | `true`: the step starts all the same if there are no files; the default is `false`                                               |

- **The files are there before the step starts.** You need not order the workflows yourself with [`depends_on`](./25-workflows.md#flow-control), and a workflow with an input of one that does not run does not run either. If `depends_on` has that one as `optional`, the pipeline does not start instead: give the step with the input the same `when` as that workflow then. For now a workflow starts once those it has inputs of ended; rely on the files, not on that. A step runs after the one of its input if the steps of its workflow use [`depends_on`](./20-workflow-syntax.md#depends_on); if they run one after another, the one with the output has to be before it.
- **`inputs: []`** tells that a step needs no files of other steps, only what was cloned.
- **Of a [matrix](./30-matrix-workflows.md)** the input is of the one workflow whose variables have the same values as those this workflow has under the same names. If there is none, or more than one, the pipeline tells so and does not start.
- **Without `path`** the files are where their step left them. With one, they are put there with their own paths, as `pkg/build/a.deb` for `path: pkg`. The directory has to be in the [workspace](./20-workflow-syntax.md#workspace).
- **If the files cannot be had the step does not run**, and fails with the reason: the output was empty, was left out by its `when`, or could not be kept. Give an output others need a `when` that fits.
- **With `optional: true` the step does without** in all of these cases, and also if the step or the workflow of the input did not run. Its log tells which files are not there, and why. That is for a step that comes after a failure, as one that collects what the tests left; an input the step cannot work without should not have it. A workflow with only optional inputs of another one runs though that does not. If that workflow runs, a step or an output it does not have is still an error, and so are files that are kept but could not be brought.
- **Expired files are not made again.** The step fails and tells when they expired. If they are of a step of the same workflow, [restart the failed workflows](./25-workflows.md#restarting-failed-workflows): that step runs again for them, though it passed. If the input is `optional`, name it in `run`, as nothing else asks for it. If they are of another workflow, one that passed, restart the whole pipeline: a restart of the failed workflows only takes the same files again. A longer `keep` of the output prevents it.
- **A restart of the failed workflows** gives them the files of the workflows that passed, from the pipeline those ran in.

An input has what its output has: [symbolic links and empty directories](#paths) are not brought. If links or other files were left out, the log of the step with the input tells so again. A library with links to its versions, or a directory tree a program expects, is best packed into an archive.

Files that are brought are checked against their SHA-256, and put in the workspace once all of them are there. One that was cloned under the same name is replaced. They are of the time they were put there. If two inputs have the same file at the same place, with the same content but another mode, it gets the rights of both: who may run one of them may run it. Two files of another content at the same place are an error.

With Docker the files, and the directories made for them, belong to the user the step runs as, so that it can read a file only its owner may, and write in those directories. If that user is not known, as the image has no `/etc/passwd` that names it, all may read what its owner may. An empty file `.stratim-inputs` stays in the base of the workspace.

The log of a step that names `inputs` begins with what is in its folder, and tells where the files are from, how long it took to get them, and how long until they were in place:

```text
folder of the step: what was cloned and the files of its inputs; files other steps left are not in it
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

A step has 50 inputs at most, with all that a `*` is. A [detached](./20-workflow-syntax.md#detach) step and a service cannot have any.

Only an agent that is able to gets a workflow with a step that names `inputs`: one with the Docker backend, whose daemon can make [folders](#a-folder-of-its-own), and that may keep files (`STRATIM_OUTPUTS_MAX_DISK_MIB` is not `0`, and its directory for temporary files is writable). It tries that when it starts, and again after a while if the daemon did not answer. While none of the connected agents that have the labels of the workflow is, it stays pending, and `waiting` of the workflow in the [API](./95-events-api.md#inputs-of-steps) tells why they are not, as does `lacks` of an agent. The log of the agent has the details. `woodpecker-cli exec` gives no step a folder of its own: all share the workspace, where an input of the same workflow without a `path` is as its step left it. It refuses other inputs.

### A folder of its own

A step that names `inputs` works in a folder of its own, at the place of the workspace. In it is what was cloned, with the submodules and [`checkout`](./20-workflow-syntax.md#checkout), and the files of its inputs, and nothing else:

- **What it needs of other steps it has to name.** A file another step only left in the workspace is not there. So the step does the same whichever steps ran before it, and beside it.
- **What it writes nobody else sees**, but through its [`outputs`](#settings). Steps that run at the same time may write files of the same name. The folder is removed after the step. The linter warns of a step with `inputs` that does not tell of `outputs` if a step after it names no `inputs`, as that one may count on its files. Name both ends then: the files in the `outputs` of the one, and these in the `inputs` of the other. A step that leaves nothing for others, as a linter or a test, says so with `outputs: {}`.
- **What it replaces it replaces for itself.** If a step signs the packages of another, a step after it without `inputs` still finds the unsigned ones in the workspace. The linter warns of that if both have an output with the same path.
- **`inputs: []`** is for a step that needs only what was cloned, as a linter.

Steps without `inputs` share one workspace, as do [services](./60-services.md) and [detached](./20-workflow-syntax.md#detach) steps: they do not see what is in the folder of a step. A service sees what steps without `inputs` write. If no step of a workflow names `inputs`, all of them share the workspace.

```yaml
steps:
  - name: build
    image: golang
    commands:
      - make packages
    outputs:
      packages: build/*.deb
  - name: lint
    image: golang
    commands:
      - make lint
    inputs: []
    outputs: {}
  - name: install
    image: debian:stable-slim
    commands:
      - apt-get install -y ./build/*.deb
    inputs:
      - build/packages
```

A step with the socket of the Docker daemon starts containers beside its own, for which the workspace is not at the path the step sees:

- **`docker run --volumes-from "$(hostname)"`** gives such a container the folder of the step, at the same place. `docker cp` copies files to and from one.
- **The volume with the name of the workflow**, `wp_…_default`, cannot be mounted if a step of the workflow names `inputs`: the workspace is not in it, and a container that wants it does not start.
- **Remove these containers in the step.** One that is left has the folder still, and the log of the step names it. The folder is removed at the end of the workflow then, or stays on the machine if the container still runs.
- **What a daemon in a container stores** needs a volume of its own: it cannot be on an overlay.

What was cloned is not copied for it: the folder is an overlay on it, and takes room only for what the step changes. It takes about 0.1 seconds to make, whatever the size of the repository. The daemon has to be one of Linux that can mount overlays with `redirect_dir` and `metacopy`; one without root may not be able to, and one with SELinux is not used for it. A file of the checkout the step writes to in place is copied first, which takes some milliseconds each. A `chown` or `chmod` copies no content.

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

| Backend    | Outputs                                                             | Steps with `inputs`                                      |
| ---------- | ------------------------------------------------------------------- | -------------------------------------------------------- |
| Docker     | kept                                                                | run in folders of their own, with their files            |
| Local      | kept, from the working directory only: a path that leaves it is not | not run yet: a workflow with one waits for another agent |
| Kubernetes | not kept yet; the log of the step tells so                          | not run yet: a workflow with one waits for another agent |

An agent of an older version keeps none: the outputs are `failed` in the API, with that as the `reason`. `woodpecker-cli exec` leaves the files where they are.
