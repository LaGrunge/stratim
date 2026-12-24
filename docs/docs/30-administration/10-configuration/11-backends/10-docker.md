---
toc_max_heading_level: 2
---

# Docker

This is the original backend used with Woodpecker. The docker backend executes each step inside a separate container started on the agent.

## Private registries

Woodpecker supports [Docker credentials](https://github.com/docker/docker-credential-helpers) to securely store registry credentials. Install your corresponding credential helper and configure it in your Docker config file passed via [`WOODPECKER_DOCKER_CONFIG`](../10-server.md#docker_config).

To add your credential helper to the Woodpecker server container you could use the following code to build a custom image:

```dockerfile
FROM woodpeckerci/woodpecker-server:latest-alpine

RUN apk add -U --no-cache docker-credential-ecr-login
```

## Step specific configuration

### Run user

By default the docker backend starts the step container without the `--user` flag. This means the step container will use the default user of the container. To change this behavior you can set the `user` backend option to the preferred user/group:

```yaml
steps:
  - name: example
    image: alpine
    commands:
      - whoami
    backend_options:
      docker:
        user: 65534:65534
```

The syntax is the same as the [docker run](https://docs.docker.com/engine/reference/run/#user) `--user` flag.

## Tips and tricks

### Image cleanup

The agent **will not** automatically remove images from the host. This task should be managed by the host system. For example, you can use a cron job to periodically do clean-up tasks for the CI runner.

:::danger
The following commands **are destructive** and **irreversible** it is highly recommended that you test these commands on your system before running them in production via a cron job or other automation.
:::

- Remove all unused images

  <!-- cspell:ignore trunc -->

  ```bash
  docker image rm $(docker images --filter "dangling=true" -q --no-trunc)
  ```

- Remove Woodpecker volumes, only while the agent is stopped: see [Volumes in use](#volumes-in-use)

  ```bash
  docker volume rm $(docker volume ls --filter name=^wp_* --filter dangling=true  -q)
  ```

### Volumes in use

Clean up no containers and no volumes on a machine while its agent works, not even during a step: neither by the command above nor by `docker container prune`, `docker volume prune` or `docker system prune`. Stop the agent first. What keeps the volumes of a workflow is often only a container that does not run: once that one is removed, the volumes count as unused, and the checkout and the files of a step at work are deleted with them.

### Image digests

The agent tells the server by which digest the registry has the image a step ran in, and [API v2](../../../20-usage/95-events-api.md) tells it as `image_digest`. It reads it from the Docker daemon while the step runs; the registry is not asked. No digest is told of:

- an image that was built, loaded or tagged for another repository on the machine and is in no registry as far as the daemon knows
- an image of another platform than that of the machine, unless Docker keeps its images in the containerd image store
- any image, if Docker uses the containerd image store and its API is older than 1.53, or if the daemon is not Docker's
- an image that is tagged for two ports of one registry host, if Docker uses the containerd image store

The Kubernetes and local backends tell no digest.

### Podman

There is no official support for Podman, but one can try to set the environment variable `DOCKER_HOST` to point to the Podman socket. It might work. See also the [Blog posts](https://woodpecker-ci.org/blog).

## Environment variables

### BACKEND_DOCKER_NETWORK

- Name: `WOODPECKER_BACKEND_DOCKER_NETWORK`
- Default: none

Set to the name of an existing network which will be attached to all your pipeline containers (steps). Please be careful as this allows the containers of different pipelines to access each other!

---

### BACKEND_DOCKER_ENABLE_IPV6

- Name: `WOODPECKER_BACKEND_DOCKER_ENABLE_IPV6`
- Default: `false`

Enable IPv6 for the networks used by pipeline containers (steps). Make sure you configured your docker daemon to support IPv6.

---

### BACKEND_DOCKER_VOLUMES

- Name: `WOODPECKER_BACKEND_DOCKER_VOLUMES`
- Default: none

List of default volumes separated by comma to be mounted to all pipeline containers (steps). For example to use custom CA
certificates installed on host and host timezone use `/etc/ssl/certs:/etc/ssl/certs:ro,/etc/timezone:/etc/timezone`.

---

### BACKEND_DOCKER_APPARMOR_PROFILE

- Name: `WOODPECKER_BACKEND_DOCKER_APPARMOR_PROFILE`
- Default: none

Set an AppArmor profile for pipeline containers (steps). If unset, Docker applies its default AppArmor behavior.

---

### BACKEND_DOCKER_LIMIT_MEM_SWAP

- Name: `WOODPECKER_BACKEND_DOCKER_LIMIT_MEM_SWAP`
- Default: `0`

The maximum amount of memory a single pipeline container is allowed to swap to disk, configured in bytes. There is no limit if `0`.

---

### BACKEND_DOCKER_LIMIT_MEM

- Name: `WOODPECKER_BACKEND_DOCKER_LIMIT_MEM`
- Default: `0`

The maximum amount of memory a single pipeline container can use, configured in bytes. There is no limit if `0`.

---

### BACKEND_DOCKER_LIMIT_SHM_SIZE

- Name: `WOODPECKER_BACKEND_DOCKER_LIMIT_SHM_SIZE`
- Default: `0`

The maximum amount of memory of `/dev/shm` allowed in bytes. There is no limit if `0`.

---

### BACKEND_DOCKER_LIMIT_CPU_QUOTA

- Name: `WOODPECKER_BACKEND_DOCKER_LIMIT_CPU_QUOTA`
- Default: `0`

The number of microseconds per CPU period that the container is limited to before throttled. There is no limit if `0`.

---

### BACKEND_DOCKER_LIMIT_CPU_SHARES

- Name: `WOODPECKER_BACKEND_DOCKER_LIMIT_CPU_SHARES`
- Default: `0`

The relative weight vs. other containers.

---

### BACKEND_DOCKER_LIMIT_CPU_SET

- Name: `WOODPECKER_BACKEND_DOCKER_LIMIT_CPU_SET`
- Default: none

Comma-separated list to limit the specific CPUs or cores a pipeline container can use.

Example: `WOODPECKER_BACKEND_DOCKER_LIMIT_CPU_SET=1,2`

---

### BACKEND_DOCKER_STOP_TIMEOUT

- Name: `WOODPECKER_BACKEND_DOCKER_STOP_TIMEOUT`
- Default: `20`

Seconds Woodpecker waits for a container to stop gracefully before it kills it.
