# Autoscaler

If your would like dynamically scale your agents with the load, you can use [our autoscaler](https://github.com/woodpecker-ci/autoscaler).

Please note that the autoscaler is not feature-complete yet. You can follow the progress [here](https://github.com/woodpecker-ci/autoscaler#roadmap).

## Setup

### docker compose

If you are using docker compose you can add the following to your `docker-compose.yaml` file:

```yaml
services:
  woodpecker-server:
    image: woodpeckerci/woodpecker-server:next
    [...]

  woodpecker-autoscaler:
    image: woodpeckerci/autoscaler:next
    restart: always
    depends_on:
      - woodpecker-server
    environment:
      - WOODPECKER_SERVER=https://your-woodpecker-server.tld # the url of your woodpecker server / could also be a public url
      - WOODPECKER_TOKEN=${WOODPECKER_TOKEN} # the api token you can get from the UI https://your-woodpecker-server.tld/user
      - WOODPECKER_MIN_AGENTS=0
      - WOODPECKER_MAX_AGENTS=3
      - WOODPECKER_WORKFLOWS_PER_AGENT=2 # the number of workflows each agent can run at the same time
      - WOODPECKER_GRPC_ADDR=grpc.your-woodpecker-server.tld # the grpc address of your woodpecker server, publicly accessible from the agents. See https://woodpecker-ci.org/docs/administration/configuration/server#caddy for an example of how to expose it. Do not include "https://" in the value.
      - WOODPECKER_GRPC_SECURE=true
      - WOODPECKER_AGENT_ENV= # optional environment variables to pass to the agents
      - WOODPECKER_PROVIDER=hetznercloud # set the provider, you can find all the available ones down below
      - WOODPECKER_HETZNERCLOUD_API_TOKEN=${WOODPECKER_HETZNERCLOUD_API_TOKEN} # your api token for the Hetzner cloud
```

## Starting agents fast

The autoscaler reconciles its pool every `WOODPECKER_RECONCILIATION_INTERVAL`. It also follows the server's events (`/api/v2/events`, with its token) and reconciles as soon as a pipeline is made, a second after the reconciliation before at the earliest; the interval catches what the events miss, a server restart say. `WOODPECKER_QUEUE_EVENTS=false` turns that off.

| Option                           | Default | What it does                                                                                                                                                                 |
| -------------------------------- | ------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `WOODPECKER_QUEUE_EVENTS`        | `true`  | reconcile as soon as the server tells of a new pipeline                                                                                                                      |
| `WOODPECKER_WARM_AGENTS`         | `0`     | agents kept up while `WOODPECKER_WARM_HOURS` hold, with or without work; `WOODPECKER_MIN_AGENTS` if more                                                                     |
| `WOODPECKER_WARM_HOURS`          | always  | when the warm agents are kept up, as in `Mon-Fri 08:00-20:00`: days (a range or a comma list) and hours, the end not included                                                |
| `WOODPECKER_WARM_TIMEZONE`       | `UTC`   | the time zone of `WOODPECKER_WARM_HOURS`, as in `Europe/Berlin`                                                                                                              |
| `WOODPECKER_METRICS_SERVER_ADDR` | none    | address `/metrics` is served on, as `:9002`: reconciliations by trigger, their time, the pool's agents, its floor, and the agents only the provider or only the server knows |

### Machines whose server is gone

<!-- cspell:words runcmd nohup poweroff -->

An agent with `WOODPECKER_ALIVE_FILE` set (see the agent's configuration) touches that file while it reaches its server or runs workflows. The machine's boot script can then shut the machine down once the file is stale, so that a machine lives on neither when the autoscaler is gone nor when its agent never connects. The AWS provider starts machines that terminate when they shut themselves down. For example, with the agent's file on a host directory mounted into its container:

```yaml
runcmd:
  # stale from boot on, should the agent never start
  - mkdir -p /var/lib/stratim-agent && touch /var/lib/stratim-agent/alive
  - sh -xc "cd /root; docker compose up -d"
  - nohup sh -c 'f=/var/lib/stratim-agent/alive; while sleep 60; do [ -e "$f" ] && [ $(( $(date +%s) - $(stat -c %Y "$f") )) -gt 3600 ] && poweroff; done' >/dev/null 2>&1 &
```
