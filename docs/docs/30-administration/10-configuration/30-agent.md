---
toc_max_heading_level: 3
---

# Agent

Agents are configured by the command line or environment variables. At the minimum you need the following information:

```ini
WOODPECKER_SERVER=localhost:9000
WOODPECKER_AGENT_SECRET="your-shared-secret-goes-here"
```

The following are automatically set and can be overridden:

- `WOODPECKER_HOSTNAME` if not set, becomes the OS' hostname
- `WOODPECKER_MAX_WORKFLOWS` if not set, defaults to 1

## Workflows per agent

By default, the maximum workflows that are executed in parallel on an agent is 1. If required, you can add `WOODPECKER_MAX_WORKFLOWS` to increase your parallel processing for an agent.

```ini
WOODPECKER_SERVER=localhost:9000
WOODPECKER_AGENT_SECRET="your-shared-secret-goes-here"
WOODPECKER_MAX_WORKFLOWS=4
```

## Agent registration

When the agent starts it connects to the server using the token from `WOODPECKER_AGENT_SECRET`. The server identifies the agent and registers the agent in its database if it wasn't connected before.

Also see [security boundaries](../../20-usage/17-security-boundaries.md#agents-and-backends).

The server and its agents have to be of the same release, or at least speak the same version of the protocol between them. The server refuses every call of an agent that speaks another one, and tells so in its log once an hour for each. Such an agent ends with a message that names both versions: update it. If its container is set to restart, it is refused again at each start.

There are two types of tokens to connect an agent to the server:

### Using system token

A _system token_ is a token that is used system-wide, e.g. when you set the same token in `WOODPECKER_AGENT_SECRET` on both the server and the agents.

In that case registration process would be as following:

1. The first time the agent communicates with the server, it is using the system token
1. The server registers the agent in its database if not done before and generates a unique ID which is then sent back to the agent
1. The agent stores the received ID in a file (configured by `WOODPECKER_AGENT_CONFIG_FILE`)
1. At the following startups, the agent uses the system token **and** its received ID to identify itself to the server

### Using agent token

An _agent token_ is a token that is used by only one particular agent. This unique token is applied to the agent by `WOODPECKER_AGENT_SECRET`.

To get an _agent token_ you have to register the agent manually in the server using the UI:

1. The administrator registers a new agent manually at `Settings -> Agents -> Add agent`
   ![Agent creation](./new-agent-registration.png)
   ![Agent created](./new-agent-created.png)
1. The generated token from the previous step has to be provided to the agent using `WOODPECKER_AGENT_SECRET`
1. The agent will connect to the server using the provided token and will update its status in the UI:
   ![Agent connected](./new-agent-connected.png)

## Agent filters

Labels set with [`WOODPECKER_AGENT_LABELS`](#agent_labels) are reported by the agent itself. An agent can therefore claim any label it likes, which makes them unsuitable to restrict what an agent is allowed to pick up.

_Agent filters_ are the server-side counterpart: they are stored in the server database and are applied by the server every time the agent asks for work. An agent cannot see, change or drop them.

Filters use the same syntax as agent labels:

- `key=value` matches workflows whose label `key` is `value`
- `key=*` matches workflows with any value for `key`
- `!key=value` additionally requires the workflow to have that label set and matched

Filters are managed as a key-value list in the UI when creating or editing an agent:

- instance-wide agents at `Settings -> Agents`
- organization agents at `Organization settings -> Agents`
- personal agents at `User settings -> Agents`

If a filter uses the same key as a label reported by the agent, the filter wins.

:::info
Changes to the filters of an agent apply the next time that agent requests a workflow.
:::

Organization and personal agents always get the `org-id` filter enforced on top of the configured filters, so they can never pick up workflows of another organization.

### Organization agents only

By default, instance-wide agents can also pick up workflows of an organization. To run them only on the organization's own agents, enable the option at:

- `Organization settings -> Agents` for organizations
- `User settings -> Agents` for personal repositories

Instance-wide agents and agents of other organizations then never pick up these workflows. If no organization agent is online, the workflows stay pending.

:::info
The option applies to pipelines started after it was changed. Workflows already waiting in the queue keep their previous behavior.
:::

## Environment variables

### SERVER

- Name: `WOODPECKER_SERVER`
- Default: `localhost:9000`

Configures gRPC address to the server. If you want to use an unix socket add `unix://` prefix and the path.

---

### USERNAME

- Name: `WOODPECKER_USERNAME`
- Default: `x-oauth-basic`

The gRPC username.

---

### AGENT_SECRET

- Name: `WOODPECKER_AGENT_SECRET`
- Default: none

A shared secret used by server and agents to authenticate communication. A secret can be generated by `openssl rand -hex 32`.

---

### AGENT_SECRET_FILE

- Name: `WOODPECKER_AGENT_SECRET_FILE`
- Default: none

Read the value for `WOODPECKER_AGENT_SECRET` from the specified filepath, e.g. `/etc/woodpecker/agent-secret.conf`

---

### LOG_LEVEL

- Name: `WOODPECKER_LOG_LEVEL`
- Default: `info`

Configures the logging level. Possible values are `trace`, `debug`, `info`, `warn`, `error`, `fatal`, `panic`, `disabled` and empty.

---

### DEBUG_PRETTY

- Name: `WOODPECKER_DEBUG_PRETTY`
- Default: `false`

Enable pretty-printed debug output.

---

### DEBUG_NOCOLOR

- Name: `WOODPECKER_DEBUG_NOCOLOR`
- Default: `true`

Disable colored debug output.

---

### HOSTNAME

- Name: `WOODPECKER_HOSTNAME`
- Default: none

Configures the agent hostname.

---

### AGENT_CONFIG_FILE

- Name: `WOODPECKER_AGENT_CONFIG_FILE`
- Default: `/etc/woodpecker/agent.conf`

Configures the path of the agent config file.

---

### MAX_WORKFLOWS

- Name: `WOODPECKER_MAX_WORKFLOWS`
- Default: `1`

Configures the number of parallel workflows.

---

### AGENT_SINGLE_WORKFLOW

- Name: `WOODPECKER_AGENT_SINGLE_WORKFLOW`
- Default: `false`

Configures the agent to exit (shutdown) after executing one workflow. When configured,
`WOODPECKER_MAX_WORKFLOWS` is forced to 1.

This one-shot mode is useful in ephemeral environments that are provisioned on demand
by external automation — for example, when an autoscaler spins up a dedicated machine. In these setups, the agent starts, executes exactly one workflow, and exits, allowing the environment to be cleanly torn down afterward.

---

### AGENT_LABELS

- Name: `WOODPECKER_AGENT_LABELS`
- Default: none

Configures custom labels for the agent, to let workflows filter by it.
Use a list of key-value pairs like `key=value,second-key=*`. `*` can be used as a wildcard.
If you use `!` as key prefix it is mandatory for the workflow to have that label set (without !) set and matched.
By default, agents provide four additional labels `platform=os/arch`, `hostname=my-agent`, `backend=my-backend` and `repo=*` which can be overwritten if needed.
To learn how labels work, check out the [pipeline syntax page](../../20-usage/20-workflow-syntax.md#labels).

Labels set here are reported by the agent and can be overruled by the server-side [agent filters](#agent-filters).

---

### HEALTHCHECK

- Name: `WOODPECKER_HEALTHCHECK`
- Default: `true`

Enable healthcheck endpoint.

---

### HEALTHCHECK_ADDR

- Name: `WOODPECKER_HEALTHCHECK_ADDR`
- Default: `:3000`

Configures healthcheck endpoint address.

---

### KEEPALIVE_TIME

- Name: `WOODPECKER_KEEPALIVE_TIME`
- Default: none

After a duration of this time of no activity, the agent pings the server to check if the transport is still alive.

---

### KEEPALIVE_TIMEOUT

- Name: `WOODPECKER_KEEPALIVE_TIMEOUT`
- Default: `20s`

After pinging for a keepalive check, the agent waits for a duration of this time before closing the connection if no activity.

---

### GRPC_SECURE

- Name: `WOODPECKER_GRPC_SECURE`
- Default: `false`

Configures if the connection to `WOODPECKER_SERVER` should be made using a secure transport (tls).

---

### GRPC_SKIP_VERIFY

- Name: `WOODPECKER_GRPC_SKIP_VERIFY`
- Default: `true`

Configures if the gRPC server certificate should be verified, only valid when `WOODPECKER_GRPC_SECURE` is `true`.

---

## RETRY_TIMEOUT

- Name: `WOODPECKER_RETRY_TIMEOUT`
- Default: `30m`

Set how long the agent keeps retrying to reconnect to the server after the gRPC connection is lost before giving up.
Workflows keep running meanwhile: their state and their logs reach the server once it is back. Logs wait on disk, in `WOODPECKER_LOG_SPOOL_DIR`.

:::warning
If set to 0 we retry forever.
:::

---

## LOG_ENTRY_STREAM_BUFFER_SIZE

- Name: `WOODPECKER_LOG_ENTRY_STREAM_BUFFER_SIZE`
- Default: `100`

Set how many log lines an agent can buffer before it blocks io.Pipe, expect logentries to reach 1 MB in worst case.
If used with local backend, tis can increase your performance in special cases significantly.

:::warning
If set to 0 we are always blocking.
:::

---

## ALIVE_FILE

- Name: `WOODPECKER_ALIVE_FILE`
- Default: none

A file the agent makes when it starts, if there is none, and touches every 30 seconds while it reaches its server or runs workflows. Something outside the agent, the machine's boot script say, can then end a machine whose agent has been of no use for long: its server gone, or never reached. An agent that restarts again and again, failing to connect, leaves the file as it is.

---

## LOG_SPOOL_DIR

- Name: `WOODPECKER_LOG_SPOOL_DIR`
- Default: the system's temporary directory

Directory the logs not sent to the server yet wait in while it is unreachable. The agent keeps a few MiB of them in memory and the rest here.

---

## LOG_SPOOL_MAX_SIZE

- Name: `WOODPECKER_LOG_SPOOL_MAX_SIZE`
- Default: `1024`

How many MiB of logs not sent yet the agent keeps on disk, at most `1048576`. Past that, the lines are dropped and the step's log gets a line that says how many are missing. `0` keeps none on disk, only a few MiB in memory. The agent checks at start that it can write to `WOODPECKER_LOG_SPOOL_DIR`, and stops if it cannot.

---

## OUTPUTS_DIR

- Name: `STRATIM_OUTPUTS_DIR`
- Default: the system's temporary directory

Directory the files of steps with [outputs](../../20-usage/71-outputs.md) are copied to, until the server or its blob store has them, and those of [inputs](../../20-usage/71-outputs.md#inputs), until all of a step are there. In a container it is best a volume on a disk with room, as the temporary directory of many images is in memory or in the container's own layer.

- With less than 2 GiB free on its disk nothing is kept.
- On a tmpfs the files take the memory of the agent.
- The files have no name there: `du` does not show them, `df` does. They are gone with the agent.

The log of the agent tells at start which directory it is, how much is free and how much of that the files may take, and warns of the first two. An agent that cannot write to a directory set here stops. If none is set and the temporary one cannot be written to, it runs on, and the outputs of its steps are `failed`, and it is given no workflow with a step that names inputs. An agent whose backend does not read files does not look.

If the blob store of the server gives links ([`BLOB_STORE_S3_LINKS`](./10-server.md#blob_store_s3_links)), the agent writes the files to it itself, and reads those of inputs: it has to reach [`BLOB_STORE_S3_LINKS_ENDPOINT`](./10-server.md#blob_store_s3_links_endpoint) and to trust its certificate. If it does not, the outputs are `failed` with the error, at once for a certificate, else after ten minutes, and the log of the agent warns of the first try.

---

## OUTPUTS_MAX_DISK_MIB

- Name: `STRATIM_OUTPUTS_MAX_DISK_MIB`
- Default: `20480`, a quarter of the disk at most

How many MiB of files not sent yet the agent keeps on disk, for all its workflows, at most `1048576`. An output there is no room for is not kept, and the log of its step says so. The same goes for one that would leave less than 2 GiB of the disk free. Files of inputs take of the same room: a step waits five minutes for it, and fails if its inputs are larger than all of it. `0` keeps no files, and the agent is given no workflow with a step that names inputs. A number set here is taken as it is, whatever the size of the disk.

---

### BACKEND

- Name: `WOODPECKER_BACKEND`
- Default: `auto-detect`

Configures the backend engine to run pipelines on. Possible values are `auto-detect`, `docker`, `local` or `kubernetes`.

### BACKEND_DOCKER\_\*

See [Docker backend configuration](./11-backends/10-docker.md#environment-variables)

---

### BACKEND_K8S\_\*

See [Kubernetes backend configuration](./11-backends/20-kubernetes.md#environment-variables)

---

### BACKEND_LOCAL\_\*

See [Local backend configuration](./11-backends/30-local.md#environment-variables)

### Advanced Settings

:::warning
Only change these If you know what you do.
:::

#### CONNECT_RETRY_COUNT

- Name: `WOODPECKER_CONNECT_RETRY_COUNT`
- Default: `5`

Configures number of times agent retries to connect to the server.

#### CONNECT_RETRY_DELAY

- Name: `WOODPECKER_CONNECT_RETRY_DELAY`
- Default: `2s`

Configures delay between agent connection retries to the server.
