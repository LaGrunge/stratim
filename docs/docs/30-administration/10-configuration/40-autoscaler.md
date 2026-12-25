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

| Option                           | Default | What it does                                                                                                                                                                                                                    |
| -------------------------------- | ------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `WOODPECKER_QUEUE_EVENTS`        | `true`  | reconcile as soon as the server tells of a new pipeline                                                                                                                                                                         |
| `WOODPECKER_WARM_AGENTS`         | `0`     | agents kept up while `WOODPECKER_WARM_HOURS` hold, with or without work; `WOODPECKER_MIN_AGENTS` if more                                                                                                                        |
| `WOODPECKER_WARM_HOURS`          | always  | when the warm agents are kept up, as in `Mon-Fri 08:00-20:00`: days (a range or a comma list) and hours of the wall clock, the end not included, `24:00` for the end of the day; set only with warm agents                      |
| `WOODPECKER_WARM_TIMEZONE`       | `UTC`   | the time zone of `WOODPECKER_WARM_HOURS`, as in `Europe/Berlin`                                                                                                                                                                 |
| `WOODPECKER_METRICS_SERVER_ADDR` | none    | address `/metrics` is served on, as `:9002`: reconciliations by trigger, their time, the pool's agents, its floor, and the agents only the provider or only the server knows; no authentication: keep it on an internal network |

### After an update of the server

The server gives no work to an agent that speaks another version of their protocol. The autoscaler does not count such an agent as a free machine and does not wake it. Work that waits gets a new machine at once, or, if the pool has `WOODPECKER_MAX_AGENTS`, as soon as an old one is gone. The old machine is turned off at the first look and removed at the next, once the server took back the workflows it ran.

New machines run the image of `WOODPECKER_AGENT_IMAGE`: set it to the release of the server with each update. If it is of a release that speaks another version, the agent is refused as it starts and never connects. Its machine counts as starting until `WOODPECKER_AGENT_CREATION_TIMEOUT` is over, 10 minutes by default. Then it is removed and the next one is started, which fares no better: work waits, and machines are paid for, until the image is right. The log of the autoscaler asks then "is its image of the server's release?", and that of the server names the agents it refuses.

### Machines that still send files

An agent may send the files of [outputs](../../20-usage/71-outputs.md) for up to an hour after their workflow ended. It counts as at work until then, so its machine is not removed for being idle. With hourly billing no idle time is waited for: files still being sent when the paid hour of a machine without workflows ends are not kept.

### Machines whose server is gone

<!-- cspell:words runcmd poweroff oneshot -->

An agent with `WOODPECKER_ALIVE_FILE` set (see the agent's configuration) touches that file while it reaches its server or runs workflows. The file goes stale when the server is unreachable for long, or when the agent never registers; the machine can then shut itself down. A machine whose autoscaler is gone while its server is up stays up: watch the autoscaler, by the rate of `stratim_autoscaler_reconciliations_total` say. The AWS provider starts machines that terminate when they shut themselves down.

The agent must write the file the machine watches: mount the host directory into its container, and set the variable. A watcher without them shuts the machine down an hour after boot, builds and all. For example, in the cloud-init template:

```yaml
write_files:
  - path: /root/docker-compose.yml
    content: |
      services:
        woodpecker-agent:
          image: {{ .Image }}
          restart: always
          volumes:
            - /var/run/docker.sock:/var/run/docker.sock
            - /var/lib/stratim-agent:/var/lib/stratim-agent
          environment:
            - WOODPECKER_ALIVE_FILE=/var/lib/stratim-agent/alive
            {{- range $key, $value := .Environment }}
            - {{ $key }}={{ $value }}
            {{- end }}
  # shut the machine down once the agent has been of no use for an hour
  - path: /etc/systemd/system/agent-alive.service
    content: |
      [Service]
      Type=oneshot
      ExecStart=/bin/sh -c 'f=/var/lib/stratim-agent/alive; [ $(( $(date +%%s) - $(stat -c %%Y "$f") )) -gt 3600 ] && systemctl poweroff || true'
  - path: /etc/systemd/system/agent-alive.timer
    content: |
      [Timer]
      OnBootSec=5min
      OnUnitActiveSec=1min
      [Install]
      WantedBy=timers.target

runcmd:
  # stale from boot on, should the agent never start; watched before it starts, and after a reboot
  - mkdir -p /var/lib/stratim-agent && touch /var/lib/stratim-agent/alive
  - systemctl daemon-reload && systemctl enable --now agent-alive.timer
  - sh -xc "cd /root; docker compose up -d"
```
