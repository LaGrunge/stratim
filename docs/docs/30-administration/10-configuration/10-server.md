---
toc_max_heading_level: 3
---

# Server

## Forge and User configuration

Woodpecker does not have its own user registration. Users are provided by your [forge](./12-forges/11-overview.md) (using OAuth2). The registration is closed by default (`WOODPECKER_OPEN=false`). If the registration is open, any user with an account can log in to Woodpecker with the configured forge.

You can also restrict the registration:

- closed registration and manually managing users with the CLI `woodpecker-cli user`
- open registration and allowing certain admin users with the setting `WOODPECKER_ADMIN`

  ```ini
  WOODPECKER_OPEN=false
  WOODPECKER_ADMIN=john.smith,jane_doe
  ```

- open registration and filtering by organizational affiliation with the setting `WOODPECKER_ORGS`. For GitLab forges group names have to exact match, so members of group `group` are not permitted access if you set `WOODPECKER_ORGS=group/subgroup`.

  ```ini
  WOODPECKER_OPEN=true
  WOODPECKER_ORGS=dolores,dog-patch
  ```

Administrators should also be explicitly set in your configuration.

```ini
WOODPECKER_ADMIN=john.smith,jane_doe
```

## Repository configuration

Woodpecker works with the user's OAuth permissions on the forge. By default Woodpecker will synchronize all repositories the user has access to. Use the variable `WOODPECKER_REPO_OWNERS` to filter which repos should only be synchronized by GitHub users. Normally you should enter the GitHub name of your company here.

```ini
WOODPECKER_REPO_OWNERS=my_company,my_company_oss_github_user
```

## Canceled workflows

A canceled workflow may still run its [finalizers](../../20-usage/20-workflow-syntax.md#on_finish) on its agent. One that no agent ends any more, as after a server restart, the server ends `killed` itself, at startup and then every minute, once the longest finalizers' time and the queue's graces (about an hour and 25 minutes) passed since the cancel. A pass ends at most 100 such workflows, each sending its forge status and an event to the UI, so a backlog is ended over several minutes.

The first passes after an upgrade to this release also end the workflows left running in pipelines canceled before it, which nothing ended. To find those workflows quickly, the server adds an index on the `state` column of the `workflows` table at startup. MySQL/MariaDB build it online, without blocking writes to the table; PostgreSQL blocks writes to it while building it, which on a large table takes a while.

## Databases

The default database engine of Woodpecker is an embedded SQLite database which requires zero installation or configuration. But you can replace it with a MySQL/MariaDB or PostgreSQL database. There are also some fundamentals to keep in mind:

- Woodpecker does not create your database automatically. If you are using the MySQL or Postgres driver you will need to manually create your database using `CREATE DATABASE`.

- Woodpecker does not perform data archival; it considered out-of-scope for the project. Woodpecker is rather conservative with the amount of data it stores, however, you should expect the database logs to grow the size of your database considerably.

- Woodpecker automatically handles database migration, including the initial creation of tables and indexes. New versions of Woodpecker will automatically upgrade the database unless otherwise specified in the release notes.

- Woodpecker does not perform database backups. This should be handled by separate third party tools provided by your database vendor of choice.

### SQLite

By default Woodpecker uses a SQLite database stored under `/var/lib/woodpecker/`. If using containers, you can mount a [data volume](https://docs.docker.com/storage/volumes/#create-and-manage-volumes) to persist the SQLite database.

```diff title="docker-compose.yaml"
 services:
   woodpecker-server:
     [...]
+    volumes:
+      - woodpecker-server-data:/var/lib/woodpecker/
```

### MySQL/MariaDB

The below example demonstrates MySQL database configuration. See the official driver [documentation](https://github.com/go-sql-driver/mysql#dsn-data-source-name) for configuration options and examples.
The minimum version of MySQL/MariaDB required is determined by the `go-sql-driver/mysql` - see [it's README](https://github.com/go-sql-driver/mysql#requirements) for more information.

```ini
WOODPECKER_DATABASE_DRIVER=mysql
WOODPECKER_DATABASE_DATASOURCE=root:password@tcp(1.2.3.4:3306)/woodpecker?parseTime=true
```

### PostgreSQL

The below example demonstrates Postgres database configuration. See the official driver [documentation](https://www.postgresql.org/docs/current/static/libpq-connect.html#LIBPQ-CONNSTRING) for configuration options and examples.
Please use Postgres versions equal or higher than **11**.

```ini
WOODPECKER_DATABASE_DRIVER=postgres
WOODPECKER_DATABASE_DATASOURCE=postgres://root:password@1.2.3.4:5432/postgres?sslmode=disable
```

## TLS

Woodpecker supports SSL configuration by mounting certificates into your container.

```ini
WOODPECKER_SERVER_CERT=/etc/certs/woodpecker.example.com/server.crt
WOODPECKER_SERVER_KEY=/etc/certs/woodpecker.example.com/server.key
```

TLS support is provided using the [ListenAndServeTLS](https://golang.org/pkg/net/http/#ListenAndServeTLS) function from the Go standard library.

### Container configuration

In addition to the ports shown in the [docker-compose](../05-installation/10-docker-compose.md) installation, port `443` must be exposed:

```diff title="docker-compose.yaml"
 services:
   woodpecker-server:
     [...]
     ports:
+      - 80:80
+      - 443:443
       - 9000:9000
```

Additionally, the certificate and key must be mounted and referenced:

```diff title="docker-compose.yaml"
 services:
   woodpecker-server:
     [...]
     environment:
+      - WOODPECKER_SERVER_CERT=/etc/certs/woodpecker.example.com/server.crt
+      - WOODPECKER_SERVER_KEY=/etc/certs/woodpecker.example.com/server.key
     volumes:
+      - /etc/certs/woodpecker.example.com/server.crt:/etc/certs/woodpecker.example.com/server.crt
+      - /etc/certs/woodpecker.example.com/server.key:/etc/certs/woodpecker.example.com/server.key
```

## Reverse Proxy

### Apache

This guide provides a brief overview for installing Woodpecker server behind the Apache2 web-server. This is an example configuration:

<!-- cspell:ignore apacheconf -->

```apacheconf
ProxyPreserveHost On

RequestHeader set X-Forwarded-Proto "https"

ProxyPass / http://127.0.0.1:8000/
ProxyPassReverse / http://127.0.0.1:8000/
```

You must have these Apache modules installed:

- `proxy`
- `proxy_http`

You must configure Apache to set `X-Forwarded-Proto` when using https.

```diff
 ProxyPreserveHost On

+RequestHeader set X-Forwarded-Proto "https"

 ProxyPass / http://127.0.0.1:8000/
 ProxyPassReverse / http://127.0.0.1:8000/
```

### Nginx

This guide provides a basic overview for installing Woodpecker server behind the Nginx web-server. For more advanced configuration options please consult the official Nginx [documentation](https://docs.nginx.com/nginx/admin-guide).

Example configuration:

```nginx
server {
    listen 80;
    server_name woodpecker.example.com;

    location / {
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Host $http_host;

        proxy_pass http://127.0.0.1:8000;
        proxy_redirect off;
        proxy_http_version 1.1;
        proxy_buffering off;

        chunked_transfer_encoding off;
    }
}
```

You must configure the proxy to set `X-Forwarded` proxy headers:

```diff
 server {
     listen 80;
     server_name woodpecker.example.com;

     location / {
+        proxy_set_header X-Forwarded-For $remote_addr;
+        proxy_set_header X-Forwarded-Proto $scheme;

         proxy_pass http://127.0.0.1:8000;
         proxy_redirect off;
         proxy_http_version 1.1;
         proxy_buffering off;

         chunked_transfer_encoding off;
     }
 }
```

### Long polls and streams

`/api/v2/pipelines/{pipeline_id}/wait` and `/api/v2/wait` answer once a condition of a pipeline, or of the pipelines of a commit, is met, after up to 25 minutes, and `/api/v2/events` is a stream that stays open, sending a ping every 15 seconds. A proxy that gives up on a response after a minute, as nginx does by default, ends them with 504. Let the requests under `/api/v2/` take 26 minutes, and do not buffer their responses.

With nginx, add a location for them next to the one above:

```nginx
    location /api/v2/ {
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Host $http_host;

        proxy_pass http://127.0.0.1:8000;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_read_timeout 1560s;
        proxy_send_timeout 1560s;
    }
```

With Apache, give them their own timeout, before the `ProxyPass /` line:

<!-- cspell:ignore flushpackets -->

```apacheconf
ProxyPass /api/v2/ http://127.0.0.1:8000/api/v2/ timeout=1560 flushpackets=on
ProxyPassReverse /api/v2/ http://127.0.0.1:8000/api/v2/
```

[Bot tokens](../../20-usage/96-bot-tokens.md#behind-a-proxy) come in the `X-Stratim-Token` header: a proxy passes it unchanged on the requests under `/api/v2/`.

### Large files over gRPC

With a blob store without links, as `file`, agents send the outputs of steps through the gRPC port, each file in one request of up to [`STRATIM_OUTPUTS_MAX_FILE_MIB`](#outputs_max_file_mib). It takes as long as the connection of the agent needs: the server allows a minute and what 512 KiB a second need, 6 hours at most. A proxy before the port must not end it sooner, nor limit its size. Files sent at once take memory if the store is `s3` without links: six of 1 GiB took about 450 MiB, of the server and the agents together.

Traefik ends a request whose body takes more than 60 seconds. Turn that off for the entrypoint of the gRPC router, in the static configuration:

```yaml
entryPoints:
  web-secure:
    address: ':443'
    transport:
      respondingTimeouts:
        readTimeout: 0
```

nginx takes bodies of up to 1 MiB and gives up after 60 seconds without one. Give the gRPC port a server of its own:

```nginx
server {
    listen 443 ssl;
    http2 on;
    server_name woodpecker-grpc.example.com;

    client_max_body_size 0;
    client_body_timeout 90s;

    location / {
        grpc_pass grpc://127.0.0.1:9000;
        grpc_read_timeout 6h;
        grpc_send_timeout 6h;
    }
}
```

Caddy needs nothing for this.

### Trusted proxies

The server takes the client's address, which the audit of [bot tokens](../../20-usage/96-bot-tokens.md#audit) records, from the connection. Behind a proxy, list the proxy's addresses or networks in `STRATIM_TRUSTED_PROXIES`, separated by commas, for example `STRATIM_TRUSTED_PROXIES=127.0.0.1,10.0.0.0/8`; each is an IP address or a CIDR network, blanks around it are ignored, and the server does not start with one that is neither: the address then comes from the `X-Forwarded-For` header the proxy sets. A request that does not come from one of them keeps the address of its connection, whatever its `X-Forwarded-For` says. The proxy sets the header, as `proxy_set_header X-Forwarded-For $remote_addr` does in the nginx example above.

When the server stops, it ends the waits and streams first: a wait answers 204, as when its timeout passed, and a stream ends, to be reconnected. While the server restarts, the proxy answers 502 or 503; clients ask again after a backoff.

### Caddy

This guide provides a brief overview for installing Woodpecker server behind the [Caddy web-server](https://caddyserver.com/). This is an example caddyfile proxy configuration:

```caddy
# expose WebUI and API
woodpecker.example.com {
  reverse_proxy woodpecker-server:8000
}

# expose gRPC
woodpecker-agent.example.com {
  reverse_proxy h2c://woodpecker-server:9000
}
```

### Tunnelmole

[Tunnelmole](https://github.com/robbie-cahill/tunnelmole-client) is an open source tunneling tool.

Start by [installing tunnelmole](https://github.com/robbie-cahill/tunnelmole-client#installation).

After the installation, run the following command to start tunnelmole:

```bash
tmole 8000
```

It will start a tunnel and will give a response like this:

```bash
➜  ~ tmole 8000
http://bvdo5f-ip-49-183-170-144.tunnelmole.net is forwarding to localhost:8000
https://bvdo5f-ip-49-183-170-144.tunnelmole.net is forwarding to localhost:8000
```

Set `WOODPECKER_HOST` to the Tunnelmole URL (`xxx.tunnelmole.net`) and start the server.

### Ngrok

[Ngrok](https://ngrok.com/) is a popular closed source tunnelling tool. After installing ngrok, open a new console and run the following command:

```bash
ngrok http 8000
```

Set `WOODPECKER_HOST` to the ngrok URL (usually xxx.ngrok.io) and start the server.

### Traefik

To install the Woodpecker server behind a [Traefik](https://traefik.io/) load balancer, you must expose both the `http` and the `gRPC` ports. Here is a comprehensive example, considering you are running Traefik with docker swarm and want to do TLS termination and automatic redirection from http to https.

<!-- cspell:words redirectscheme certresolver  -->

```yaml
services:
  server:
    image: woodpeckerci/woodpecker-server:latest
    environment:
      - WOODPECKER_OPEN=true
      - WOODPECKER_ADMIN=your_admin_user
      # other settings ...

    networks:
      - dmz # externally defined network, so that traefik can connect to the server
    volumes:
      - woodpecker-server-data:/var/lib/woodpecker/

    deploy:
      labels:
        - traefik.enable=true

        # web server
        - traefik.http.services.woodpecker-service.loadbalancer.server.port=8000

        - traefik.http.routers.woodpecker-secure.rule=Host(`ci.example.com`)
        - traefik.http.routers.woodpecker-secure.tls=true
        - traefik.http.routers.woodpecker-secure.tls.certresolver=letsencrypt
        - traefik.http.routers.woodpecker-secure.entrypoints=web-secure
        - traefik.http.routers.woodpecker-secure.service=woodpecker-service

        - traefik.http.routers.woodpecker.rule=Host(`ci.example.com`)
        - traefik.http.routers.woodpecker.entrypoints=web
        - traefik.http.routers.woodpecker.service=woodpecker-service

        - traefik.http.middlewares.woodpecker-redirect.redirectscheme.scheme=https
        - traefik.http.middlewares.woodpecker-redirect.redirectscheme.permanent=true
        - traefik.http.routers.woodpecker.middlewares=woodpecker-redirect@docker

        #  gRPC service
        - traefik.http.services.woodpecker-grpc.loadbalancer.server.port=9000
        - traefik.http.services.woodpecker-grpc.loadbalancer.server.scheme=h2c

        - traefik.http.routers.woodpecker-grpc-secure.rule=Host(`woodpecker-grpc.example.com`)
        - traefik.http.routers.woodpecker-grpc-secure.tls=true
        - traefik.http.routers.woodpecker-grpc-secure.tls.certresolver=letsencrypt
        - traefik.http.routers.woodpecker-grpc-secure.entrypoints=web-secure
        - traefik.http.routers.woodpecker-grpc-secure.service=woodpecker-grpc

        - traefik.http.routers.woodpecker-grpc.rule=Host(`woodpecker-grpc.example.com`)
        - traefik.http.routers.woodpecker-grpc.entrypoints=web
        - traefik.http.routers.woodpecker-grpc.service=woodpecker-grpc

        - traefik.http.middlewares.woodpecker-grpc-redirect.redirectscheme.scheme=https
        - traefik.http.middlewares.woodpecker-grpc-redirect.redirectscheme.permanent=true
        - traefik.http.routers.woodpecker-grpc.middlewares=woodpecker-grpc-redirect@docker

volumes:
  woodpecker-server-data:
    driver: local

networks:
  dmz:
    external: true
```

## Metrics

### Endpoint

Woodpecker is compatible with Prometheus and exposes a `/metrics` endpoint if the environment variable `WOODPECKER_PROMETHEUS_AUTH_TOKEN` is set. Please note that access to the metrics endpoint is restricted and requires the authorization token from the environment variable mentioned above.

```yaml
global:
  scrape_interval: 60s

scrape_configs:
  - job_name: 'woodpecker'
    bearer_token: dummyToken...

    static_configs:
      - targets: ['woodpecker.domain.com']
```

### Authorization

An administrator will need to generate a user API token and configure in the Prometheus configuration file as a bearer token. Please see the following example:

```diff
 global:
   scrape_interval: 60s

 scrape_configs:
   - job_name: 'woodpecker'
+    bearer_token: dummyToken...

     static_configs:
        - targets: ['woodpecker.domain.com']
```

As an alternative, the token can also be read from a file:

```diff
 global:
   scrape_interval: 60s

 scrape_configs:
   - job_name: 'woodpecker'
+    bearer_token_file: /etc/secrets/woodpecker-monitoring-token

     static_configs:
        - targets: ['woodpecker.domain.com']
```

### Reference

List of Prometheus metrics specific to Woodpecker:

```yaml
# HELP woodpecker_pipeline_count Pipeline count.
# TYPE woodpecker_pipeline_count counter
woodpecker_pipeline_count{branch="main",pipeline="total",repo="woodpecker-ci/woodpecker",status="success"} 3
woodpecker_pipeline_count{branch="dev",pipeline="total",repo="woodpecker-ci/woodpecker",status="success"} 3
# HELP woodpecker_pipeline_time Build time.
# TYPE woodpecker_pipeline_time gauge
woodpecker_pipeline_time{branch="main",pipeline="total",repo="woodpecker-ci/woodpecker",status="success"} 116
woodpecker_pipeline_time{branch="dev",pipeline="total",repo="woodpecker-ci/woodpecker",status="success"} 155
# HELP woodpecker_pipeline_total_count Total number of builds.
# TYPE woodpecker_pipeline_total_count gauge
woodpecker_pipeline_total_count 1025
# HELP woodpecker_pending_steps Total number of pending pipeline steps.
# TYPE woodpecker_pending_steps gauge
woodpecker_pending_steps 0
# HELP woodpecker_pull_histories_behind Active repos whose pull requests that ended lately are not all known, with who took part in them.
# TYPE woodpecker_pull_histories_behind gauge
woodpecker_pull_histories_behind 0
# HELP woodpecker_pull_history_overdue_seconds How long the read of the pull requests that ended is overdue, of the repo that waits the longest for its turn.
# TYPE woodpecker_pull_history_overdue_seconds gauge
woodpecker_pull_history_overdue_seconds 0
# HELP woodpecker_pull_history_reads_total Reads of the pull requests of a repo that ended from its forge, by what was read, list or reviews, and outcome: ok, waiting (for the limit of the forge's calls), limited or failed.
# TYPE woodpecker_pull_history_reads_total counter
woodpecker_pull_history_reads_total{of="list",outcome="ok"} 14
woodpecker_pull_history_reads_total{of="reviews",outcome="ok"} 103
woodpecker_pull_history_reads_total{of="reviews",outcome="waiting"} 2
# HELP woodpecker_pull_orphans Open pull requests of active repos nobody will ever move, by why: no_author, bot_author, no_main_owner, no_reviewer or parked.
# TYPE woodpecker_pull_orphans gauge
woodpecker_pull_orphans{reason="bot_author"} 1
woodpecker_pull_orphans{reason="no_author"} 0
woodpecker_pull_orphans{reason="no_main_owner"} 0
woodpecker_pull_orphans{reason="no_reviewer"} 0
woodpecker_pull_orphans{reason="parked"} 0
# HELP woodpecker_repo_count Total number of repos.
# TYPE woodpecker_repo_count gauge
woodpecker_repo_count 9
# HELP woodpecker_running_steps Total number of running pipeline steps.
# TYPE woodpecker_running_steps gauge
woodpecker_running_steps 0
# HELP woodpecker_user_count Total number of users.
# TYPE woodpecker_user_count gauge
woodpecker_user_count 1
# HELP woodpecker_waiting_steps Total number of pipeline waiting on deps.
# TYPE woodpecker_waiting_steps gauge
woodpecker_waiting_steps 0
# HELP woodpecker_worker_count Total number of workers.
# TYPE woodpecker_worker_count gauge
woodpecker_worker_count 4
# HELP woodpecker_step_failures_total Total number of pipeline step failures.
# TYPE woodpecker_step_failures_total counter
woodpecker_step_failures_total{repo="woodpecker-ci/woodpecker",step="deploy",workflow="woodpecker"} 1
# HELP woodpecker_step_duration_seconds Step duration in seconds.
# TYPE woodpecker_step_duration_seconds histogram
woodpecker_step_duration_seconds_bucket{repo="woodpecker-ci/woodpecker",step="deploy",workflow="woodpecker",le="1"} 0
woodpecker_step_duration_seconds_bucket{repo="woodpecker-ci/woodpecker",step="deploy",workflow="woodpecker",le="5"} 0
woodpecker_step_duration_seconds_bucket{repo="woodpecker-ci/woodpecker",step="deploy",workflow="woodpecker",le="10"} 0
woodpecker_step_duration_seconds_bucket{repo="woodpecker-ci/woodpecker",step="deploy",workflow="woodpecker",le="30"} 1
woodpecker_step_duration_seconds_bucket{repo="woodpecker-ci/woodpecker",step="deploy",workflow="woodpecker",le="60"} 1
woodpecker_step_duration_seconds_bucket{repo="woodpecker-ci/woodpecker",step="deploy",workflow="woodpecker",le="300"} 1
woodpecker_step_duration_seconds_bucket{repo="woodpecker-ci/woodpecker",step="deploy",workflow="woodpecker",le="600"} 1
woodpecker_step_duration_seconds_bucket{repo="woodpecker-ci/woodpecker",step="deploy",workflow="woodpecker",le="1800"} 1
woodpecker_step_duration_seconds_bucket{repo="woodpecker-ci/woodpecker",step="deploy",workflow="woodpecker",le="3600"} 1
woodpecker_step_duration_seconds_bucket{repo="woodpecker-ci/woodpecker",step="deploy",workflow="woodpecker",le="+Inf"} 1
woodpecker_step_duration_seconds_sum{repo="woodpecker-ci/woodpecker",step="deploy",workflow="woodpecker"} 12
woodpecker_step_duration_seconds_count{repo="woodpecker-ci/woodpecker",step="deploy",workflow="woodpecker"} 1
```

`woodpecker_pipeline_count` and `woodpecker_pipeline_time` count the pipelines that ended `success`, `failure` or `timeout`. Before the `timeout` status, a pipeline a step's timeout ended counted as `failure`, and one its workflow's timeout ended (then `killed`) did not count at all. A timed out step counts in `woodpecker_step_failures_total`, as before.

Step-level metrics are exported as long as `WOODPECKER_STEP_LEVEL_METRICS` is not disabled.

#### Example response structure

```json
{
  "configs": [
    {
      "name": "central-override",
      "data": "steps:\n  - name: backend\n    image: alpine\n    commands:\n      - echo \"Hello there from ConfigAPI\"\n"
    }
  ]
}
```

## UI customization

Woodpecker supports custom JS and CSS files. These files must be present in the server's filesystem.
They can be backed in a Docker image or mounted from a ConfigMap inside a Kubernetes environment.
The configuration variables are independent of each other, which means it can be just one file present, or both.

```ini
WOODPECKER_CUSTOM_CSS_FILE=/usr/local/www/woodpecker.css
WOODPECKER_CUSTOM_JS_FILE=/usr/local/www/woodpecker.js
```

The examples below show how to place a banner message in the top navigation bar of Woodpecker.

```css title="woodpecker.css"
.banner-message {
  position: absolute;
  width: 280px;
  height: 40px;
  margin-left: 240px;
  margin-top: 5px;
  padding-top: 5px;
  font-weight: bold;
  background: red no-repeat;
  text-align: center;
}
```

```javascript title="woodpecker.js"
// place/copy a minified version of your preferred lightweight JavaScript library here ...
!(function () {
  'use strict';
  function e() {} /*...*/
})();

$().ready(function () {
  $('.app nav img').first().htmlAfter("<div class='banner-message'>This is a demo banner message :)</div>");
});
```

## Environment variables

### LOG_LEVEL

- Name: `WOODPECKER_LOG_LEVEL`
- Default: `info`

Configures the logging level. Possible values are `trace`, `debug`, `info`, `warn`, `error`, `fatal`, `panic`, `disabled` and empty.

---

### LOG_FILE

- Name: `WOODPECKER_LOG_FILE`
- Default: `stderr`

Output destination for logs.
'stdout' and 'stderr' can be used as special keywords.

---

### DATABASE_LOG

- Name: `WOODPECKER_DATABASE_LOG`
- Default: `false`

Enable logging in database engine (currently xorm).

---

### DATABASE_LOG_SQL

- Name: `WOODPECKER_DATABASE_LOG_SQL`
- Default: `false`

Enable logging of sql commands.

---

### DATABASE_MAX_CONNECTIONS

- Name: `WOODPECKER_DATABASE_MAX_CONNECTIONS`
- Default: `100`

Max database connections xorm is allowed create.

---

### DATABASE_IDLE_CONNECTIONS

- Name: `WOODPECKER_DATABASE_IDLE_CONNECTIONS`
- Default: `20`

Amount of database connections xorm will hold open.

---

### DATABASE_CONNECTION_TIMEOUT

- Name: `WOODPECKER_DATABASE_CONNECTION_TIMEOUT`
- Default: `30 Minutes`

Time an active database connection is allowed to stay open.

---

### DATABASE_SLOW_QUERY

- Name: `WOODPECKER_DATABASE_SLOW_QUERY`
- Default: `250ms`

A database query that takes at least this long is logged as a warning: the statement, without its arguments, how long it took, and the state of the connection pool. At most ten are logged a second; the log counts the ones skipped. `0` logs none. Every query is timed in the `stratim_db_query_duration_seconds` metric anyway.

A query is timed from asking the pool for a connection, so a wait for one counts (the pool's state in the log tells it from slow SQL), to its result, or for a read to its first rows, not to all of them.

---

### DATABASE_MAX_RETRIES

- Name: `WOODPECKER_DATABASE_MAX_RETRIES`
- Default: `10`

Maximum number of retries for the initial connection to the database.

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

### HOST

- Name: `WOODPECKER_HOST`
- Default: none

Server fully qualified URL of the user-facing hostname, port (if not default for HTTP/HTTPS) and path prefix.

Examples:

- `WOODPECKER_HOST=http://woodpecker.example.org`
- `WOODPECKER_HOST=http://example.org/woodpecker`
- `WOODPECKER_HOST=http://example.org:1234/woodpecker`

---

### SERVER_ADDR

- Name: `WOODPECKER_SERVER_ADDR`
- Default: `:8000`

Configures the HTTP listener, supports unix socket via unix:// prefix".

---

### UNIX_SOCKET_PERMISSION

- Name: `WOODPECKER_UNIX_SOCKET_PERMISSION`
- Default: none

File mode for the HTTP unix socket when `WOODPECKER_SERVER_ADDR` uses the `unix://` prefix, for example `660` or `666`.

---

### SERVER_ADDR_TLS

- Name: `WOODPECKER_SERVER_ADDR_TLS`
- Default: `:443`

Configures the HTTPS listener port when SSL is enabled.

---

### SERVER_CERT

- Name: `WOODPECKER_SERVER_CERT`
- Default: none

Path to an SSL certificate used by the server to accept HTTPS requests.

Example: `WOODPECKER_SERVER_CERT=/path/to/cert.pem`

---

### SERVER_KEY

- Name: `WOODPECKER_SERVER_KEY`
- Default: none

Path to an SSL certificate key used by the server to accept HTTPS requests.

Example: `WOODPECKER_SERVER_KEY=/path/to/key.pem`

---

### CUSTOM_CSS_FILE

- Name: `WOODPECKER_CUSTOM_CSS_FILE`
- Default: none

File path for the server to serve a custom .CSS file, used for customizing the UI.
Can be used for showing banner messages, logos, or environment-specific hints (a.k.a. white-labeling).
The file must be UTF-8 encoded, to ensure all special characters are preserved.

Example: `WOODPECKER_CUSTOM_CSS_FILE=/usr/local/www/woodpecker.css`

---

### CUSTOM_JS_FILE

- Name: `WOODPECKER_CUSTOM_JS_FILE`
- Default: none

File path for the server to serve a custom .JS file, used for customizing the UI.
Can be used for showing banner messages, logos, or environment-specific hints (a.k.a. white-labeling).
The file must be UTF-8 encoded, to ensure all special characters are preserved.

Example: `WOODPECKER_CUSTOM_JS_FILE=/usr/local/www/woodpecker.js`

---

### GRPC_ADDR

- Name: `WOODPECKER_GRPC_ADDR`
- Default: `:9000`

Configures the gRPC listener. Use `localhost:9000` or any IP address to bind it to a specific interface.
If you want an unix socket use `unix://` prefix, for example `unix:///run/woodpecker-grcp.sock`.

---

### GRPC_SECRET

- Name: `WOODPECKER_GRPC_SECRET`
- Default: none

Configures the secret used to sign JWTs for gRPC connections.

If this setting is empty, the server generates a secure temporary secret and logs a warning. The generated secret is not persisted and changes each time the server starts. Configure and persist a secret to keep it stable across restarts. Setting this explicitly is important for high availability (HA) setups with multiple server replicas: each replica would otherwise generate its own secret and reject the gRPC tokens issued by the other replicas. Generate a secure secret with:

```shell
openssl rand -hex 32
```

Store the generated value securely and provide it through `WOODPECKER_GRPC_SECRET` or `WOODPECKER_GRPC_SECRET_FILE`.

After this secret is rotated, connected agents reauthenticate when the server rejects their old token. Agents do not need to be restarted as long as `WOODPECKER_AGENT_SECRET` remains unchanged.

---

### GRPC_SECRET_FILE

- Name: `WOODPECKER_GRPC_SECRET_FILE`
- Default: none

Read the value for `WOODPECKER_GRPC_SECRET` from the specified filepath. The file should be stored persistently and only be readable by the Woodpecker server.

---

### METRICS_SERVER_ADDR

- Name: `WOODPECKER_METRICS_SERVER_ADDR`
- Default: none

Configures an unprotected metrics endpoint. An empty value disables the metrics endpoint completely.

Example: `:9001`

---

### Service level indicators

Besides the counts and gauges, the metrics hold histograms of how fast the server does what its users wait for:

| Metric                                                     | What it times                                                                                                                                                          |
| ---------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `stratim_webhook_ack_seconds`                              | a webhook arriving to its answer                                                                                                                                       |
| `stratim_webhook_to_pipeline_seconds`                      | a webhook arriving to its pipeline made and queued                                                                                                                     |
| `stratim_pipeline_start_seconds{agent}`                    | a pipeline made, or approved if it waited for that, to its first workflow started; `agent` is `cold` if the agent was made since (by the autoscaler, say), else `warm` |
| `stratim_queue_wait_seconds{reason}`                       | a workflow waiting in the queue, by `reason`: `deps`, `concurrency`, `agent`, `paused`                                                                                 |
| `stratim_agent_boot_seconds`                               | an agent made to its first registration with the server, within an hour                                                                                                |
| `stratim_state_to_event_seconds`                           | a pipeline's state change to its event written to a subscriber of `/api/v2/events` or `/api/v2/pipelines/{id}/wait`                                                    |
| `stratim_event_to_forge_status_seconds`                    | a workflow's state change to the forge taking its status                                                                                                               |
| `stratim_log_lag_seconds`                                  | an agent taking a log line to the server storing it, the request's way over the network left out (agents of this release on)                                           |
| `stratim_http_request_duration_seconds{method,route,code}` | HTTP requests, but streams and long polls                                                                                                                              |
| `stratim_rpc_duration_seconds{method,code}`                | agent RPCs, but the long polls `Next` and `Wait`                                                                                                                       |
| `stratim_db_query_duration_seconds{op}`                    | database queries, by statement: `select`, `insert`, `update`, `delete`, `begin`, `commit`, `rollback`, `other`; to a read's first rows                                 |
| `stratim_mcp_verdict_lag_seconds`                          | a pipeline's end, on the server's clock, to the final answer of a `ci_wait` call that started before it ([how agents fare](../../20-usage/97-mcp.md#how-agents-fare))  |
| `stratim_mcp_tool_answer_bytes{tool}`                      | the bytes of the answers of the MCP tools                                                                                                                              |

Counters of the MCP tools go with them: `stratim_mcp_tool_calls_total{tool,result}`, the calls by result (`ok`, the code of the error, or `canceled` when the client went away; `tool` is `unknown` for a call refused before a tool ran); `stratim_mcp_wait_no_verdict_total`, the chains of waits of `ci_wait` still answered `WAIT` 10 minutes after their first call; and `stratim_mcp_missed_end_total`, the answers `WAIT` about a pipeline that had ended 100 ms or more before the wait read it, which should stay 0. The ends these and `stratim_mcp_verdict_lag_seconds` take, on the server's clock, are kept in memory, each server process its own, for an hour, of the newest 16384 ends: a pipeline that ended before a restart counts in neither.

`stratim_rpc_panics_total{method}` counts the calls of agents that hit a bug of the server, which should stay 0: the server log has the stack, and the agent makes the call again for about a minute.

`GET /api/v2/health/slo` tells how the server's objectives fared in the last hour (up to a minute more), from these histograms, and under `counters` how much the counters of agents grew in the same window; the counters do not make its status. Answers of `/api/v2` carry a `Server-Timing` header with the time the server took to start them.

---

### STEP_LEVEL_METRICS

- Name: `WOODPECKER_STEP_LEVEL_METRICS`
- Default: `true`

Enable step-level metrics, including failed step counters and step duration histograms.

---

### ADMIN

- Name: `WOODPECKER_ADMIN`
- Default: none

Comma-separated list of users who become server admins when they sign in.
The list is read at server start.
With [multiple forges](./12-forges/11-overview.md#known-limitations), a user with a listed login on any connected forge becomes admin.

Example: `WOODPECKER_ADMIN=user1,user2`

:::warning
The list only grants admin access, it never revokes it.
To revoke a listed user, revoke admin access in the admin settings or with the users API and also remove them from the list.
Otherwise they are admin again at their first sign in after the next server restart.
:::

---

### ORGS

- Name: `WOODPECKER_ORGS`
- Default: none

Comma-separated list of approved organizations. For GitLab forges this is the `full_path` [attribute](https://docs.gitlab.com/api/groups/).

Example: `org1,org2`

This setting applies to all [forges](./12-forges/11-overview.md). A forge can allow further organizations in addition, configured in the admin UI (`Settings` -> `Forges` -> `Advanced options`). As organization names are only unique within a single forge, someone could create an organization with a name from this setting on another connected forge to gain access.
If you connected more than one forge, you should therefore leave this setting empty and configure the allowed organizations per forge. See [restricting who can log in](./12-forges/11-overview.md#restricting-who-can-log-in) for details.

---

### REPO_OWNERS

- Name: `WOODPECKER_REPO_OWNERS`
- Default: none

Repositories by those owners will be allowed to be used in woodpecker.

Example: `user1,user2`

---

### OPEN

- Name: `WOODPECKER_OPEN`
- Default: `false`

Enable to allow user registration.

---

### AUTHENTICATE_PUBLIC_REPOS

- Name: `WOODPECKER_AUTHENTICATE_PUBLIC_REPOS`
- Default: `false`

Always use authentication to clone repositories even if they are public. Needed if the forge requires to always authenticate as used by many companies.

---

### ASYNC_REPOSITORY_UPDATE

- Name: `WOODPECKER_ASYNC_REPOSITORY_UPDATE`
- Default: `false`

Enable asynchronous fetching user permissions for repositories. Will drastically improve login speed for user login if the organisation has many git repositories.

When disabled (default) users will have to wait for all repository access information before being redirected to the Woodpecker homepage. Choose this for strong consistency.

When enabled users will immediately be redirected to the Woodpecker homepage, but might see outdated information if repository access changed or new repositories were added. Choose this for eventual consistency.

---

### DEFAULT_ALLOW_PULL_REQUESTS

- Name: `WOODPECKER_DEFAULT_ALLOW_PULL_REQUESTS`
- Default: `true`

Whether pull requests start pipelines, for the repositories that do not set it, themselves or by their organization. A change holds for all of them at once.

---

### DEFAULT_APPROVAL_MODE

- Name: `WOODPECKER_DEFAULT_APPROVAL_MODE`
- Default: `forks`

Whose pipelines wait for an approval, for the repositories that do not set it, themselves or by their organization. A change holds for all of them at once. Possible values: `none`, `forks`, `pull_requests` or `all_events`.

Also see [security boundaries](../../20-usage/17-security-boundaries.md#approval-of-pipelines).

---

### DEFAULT_CANCEL_PREVIOUS_PIPELINE_EVENTS

- Name: `WOODPECKER_DEFAULT_CANCEL_PREVIOUS_PIPELINE_EVENTS`
- Default: `pull_request, push`

List of event names that will be canceled when a new pipeline for the same context (tag, branch) is created, for the repositories that do not set it, themselves or by their organization. A change holds for all of them at once. `push` cancels none of the default branch, unless [the repository asks for it](../../20-usage/75-project-settings.md#cancel-previous-pipelines).

---

### DEFAULT_CLONE_PLUGIN

- Name: `WOODPECKER_DEFAULT_CLONE_PLUGIN`
- Default: `docker.io/woodpeckerci/plugin-git`

The default docker image to be used when cloning the repo.

It is also added to the trusted clone plugin list.

### DEFAULT_WORKFLOW_LABELS

- Name: `WOODPECKER_DEFAULT_WORKFLOW_LABELS`
- Default: none

You can specify default label/platform conditions that will be used for agent selection for workflows that does not have labels conditions set.

Example: `platform=linux/amd64,backend=docker`

### DEFAULT_PIPELINE_TIMEOUT

- Name: `WOODPECKER_DEFAULT_PIPELINE_TIMEOUT`
- Default: 60

The time in minutes before a pipeline times out, for the repositories that do not set it, themselves or by their organization. A change holds for all of them at once.

### MAX_PIPELINE_TIMEOUT

- Name: `WOODPECKER_MAX_PIPELINE_TIMEOUT`
- Default: 120

The maximum time in minutes you can set in the repo settings before a pipeline times out

---

### MAX_PIPELINE_LOG_LINE_COUNT

- Name: `WOODPECKER_MAX_PIPELINE_LOG_LINE_COUNT`
- Default: `5000`

Maximum number of lines to show in a pipeline log.

---

### WEBHOOK_RECONCILE_INTERVAL

- Name: `WOODPECKER_WEBHOOK_RECONCILE_INTERVAL`
- Default: `5m`

How often the server asks the forges that keep webhook deliveries (GitHub) to deliver again the ones that never reached it, for example while it was restarting. It also does so 10 seconds after it starts. Each time costs one or two API calls per active repository, made with the token of the repository's owner; an owner whose calls the forge limits is skipped until the next time. `0` turns it off.

Once an hour the server also compares each active repository with the forge (GitHub), in two more calls. It takes over a new name or owner of the repository, and puts its webhook right when that is missing, turned off, has a wrong token or does not send all events; not more than once a day for a repository. What it changed is in the journal of the repository's settings, under `forge`.

When it stops, the server waits up to 20 seconds for the webhooks it is turning into pipelines; give it a stop timeout longer than that (for example `stop_grace_period: 30s` with Docker Compose).

---

### SESSION_EXPIRES

- Name: `WOODPECKER_SESSION_EXPIRES`
- Default: `72h`

Configures the session expiration time.
Context: when someone does log into Woodpecker, a temporary session token is created.
As long as the session is valid (until it expires or log-out),
a user can log into Woodpecker, without re-authentication.

### PLUGINS_PRIVILEGED

- Name: `WOODPECKER_PLUGINS_PRIVILEGED`
- Default: none

Docker images to run in privileged mode. Only change if you are sure what you do!

You should specify the tag of your images too, as this enforces exact matches.

Also see [security boundaries](../../20-usage/17-security-boundaries.md#plugins).

### PLUGINS_TRUSTED_CLONE

- Name: `WOODPECKER_PLUGINS_TRUSTED_CLONE`
- Default: `docker.io/woodpeckerci/plugin-git,docker.io/woodpeckerci/plugin-git,quay.io/woodpeckerci/plugin-git`

Plugins which are trusted to handle the Git credential info in clone steps.
If a clone step use an image not in this list, Git credentials will not be injected and users have to use other methods (e.g. secrets) to clone non-public repos.

You should specify the tag of your images too, as this enforces exact matches.

Also see [security boundaries](../../20-usage/17-security-boundaries.md#git-credentials).

<!-- ---

### `VOLUME`

- Name: `WOODPECKER_VOLUME`
- Default: none

Comma-separated list of Docker volumes that are mounted into every pipeline step.

Example: `WOODPECKER_VOLUME=/path/on/host:/path/in/container:rw`| -->

---

### DOCKER_CONFIG

- Name: `WOODPECKER_DOCKER_CONFIG`
- Default: none

Configures a specific private registry config for all pipelines.

Example: `WOODPECKER_DOCKER_CONFIG=/home/user/.docker/config.json`

---

### ENVIRONMENT

- Name: `WOODPECKER_ENVIRONMENT`
- Default: none

If you want specific environment variables to be available in all of your pipelines use the `WOODPECKER_ENVIRONMENT` setting on the Woodpecker server. Note that these can't overwrite any existing, built-in variables.

Example: `WOODPECKER_ENVIRONMENT=first_var:value1,second_var:value2`

<!-- ---

### NETWORK

- Name: `WOODPECKER_NETWORK`
- Default: none

Comma-separated list of Docker networks that are attached to every pipeline step.

Example: `WOODPECKER_NETWORK=network1,network2` -->

---

### AGENT_SECRET

- Name: `WOODPECKER_AGENT_SECRET`
- Default: none

A shared secret used by server and agents to authenticate communication. A secret can be generated by `openssl rand -hex 32`.

---

### AGENT_SECRET_FILE

- Name: `WOODPECKER_AGENT_SECRET_FILE`
- Default: none

Read the value for `WOODPECKER_AGENT_SECRET` from the specified filepath

---

### DISABLE_USER_AGENT_REGISTRATION

- Name: `WOODPECKER_DISABLE_USER_AGENT_REGISTRATION`
- Default: false

By default, users can create new agents for their repos they have admin access to.
If an instance admin doesn't want this feature enabled, they can disable the API and hide the Web UI elements.

:::note
You should set this option if you have, for example,
global secrets and don't trust your users to create a rogue agent and pipeline for secret extraction.
:::

Also see [security boundaries](../../20-usage/17-security-boundaries.md#agents-and-backends).

---

### KEEPALIVE_MIN_TIME

- Name: `WOODPECKER_KEEPALIVE_MIN_TIME`
- Default: none

Server-side enforcement policy on the minimum amount of time a client should wait before sending a keepalive ping.

Example: `WOODPECKER_KEEPALIVE_MIN_TIME=10s`

---

### DATABASE_DRIVER

- Name: `WOODPECKER_DATABASE_DRIVER`
- Default: `sqlite3`

The database driver name. Possible values are `sqlite3`, `mysql` or `postgres`.

---

### DATABASE_DATASOURCE

- Name: `WOODPECKER_DATABASE_DATASOURCE`
- Default: `woodpecker.sqlite` if not running inside a container, `/var/lib/woodpecker/woodpecker.sqlite` if running inside a container

The database connection string. The default value is the path of the embedded SQLite database file.

Example:

```bash
# MySQL
# https://github.com/go-sql-driver/mysql#dsn-data-source-name
WOODPECKER_DATABASE_DATASOURCE=root:password@tcp(1.2.3.4:3306)/woodpecker?parseTime=true

# PostgreSQL
# https://www.postgresql.org/docs/current/static/libpq-connect.html#LIBPQ-CONNSTRING
WOODPECKER_DATABASE_DATASOURCE=postgres://root:password@1.2.3.4:5432/woodpecker?sslmode=disable
```

---

### DATABASE_DATASOURCE_FILE

- Name: `WOODPECKER_DATABASE_DATASOURCE_FILE`
- Default: none

Read the value for `WOODPECKER_DATABASE_DATASOURCE` from the specified filepath

---

### PROMETHEUS_AUTH_TOKEN

- Name: `WOODPECKER_PROMETHEUS_AUTH_TOKEN`
- Default: none

Token to secure the Prometheus metrics endpoint.
Must be set to enable the endpoint.

---

### PPROF

- Name: `WOODPECKER_PPROF`
- Default: `false`

Serves the Go profiles under `/api/debug/pprof/` to admins at any log level; without it, only at log level `debug`.

---

### PROFILE_MUTEX_FRACTION

- Name: `WOODPECKER_PROFILE_MUTEX_FRACTION`
- Default: `100`

On average one in this many mutex contention events is recorded in the `mutex` profile, where the profiles are served (see `WOODPECKER_PPROF`). `0` turns the profile off.

---

### PROFILE_BLOCK_RATE

- Name: `WOODPECKER_PROFILE_BLOCK_RATE`
- Default: `10ms`

On average one blocking event per this much time spent blocked is recorded in the `block` profile, where the profiles are served (see `WOODPECKER_PPROF`). `0` turns the profile off.

---

### PROMETHEUS_AUTH_TOKEN_FILE

- Name: `WOODPECKER_PROMETHEUS_AUTH_TOKEN_FILE`
- Default: none

Read the value for `WOODPECKER_PROMETHEUS_AUTH_TOKEN` from the specified filepath

---

### STATUS_CONTEXT

- Name: `WOODPECKER_STATUS_CONTEXT`
- Default: `ci/woodpecker`

Context prefix Woodpecker will use to publish status messages to SCM. You probably will only need to change it if you run multiple Woodpecker instances for a single repository.

---

### STATUS_CONTEXT_FORMAT

- Name: `WOODPECKER_STATUS_CONTEXT_FORMAT`
- Default: `{{ .context }}/{{ .event }}/{{ .workflow }}{{if not (eq .axis_id 0)}}/{{.axis_id}}{{end}}`

Template for the status messages published to forges, uses [Go templates](https://pkg.go.dev/text/template) as template language.
Supported variables:

- `context`: Woodpecker's context (see `WOODPECKER_STATUS_CONTEXT`)
- `event`: the event which started the pipeline
- `workflow`: the workflow's name
- `owner`: the repo's owner
- `repo`: the repo's name

---

### CONFIG_EXTENSION_ENDPOINT

- Name: `WOODPECKER_CONFIG_EXTENSION_ENDPOINT`
- Default: none

Specify a configuration extension endpoint, see [Configuration Extension](../../20-usage/72-extensions/40-configuration-extension.md)

---

### DEFAULT_PIPELINE_CONFIGS

- Name: `WOODPECKER_DEFAULT_PIPELINE_CONFIGS`
- Default: `.woodpecker/`, `.woodpecker.yaml`, `.woodpecker.yml`

Specify the default pipeline config paths.

---

### DEFAULT_PIPELINE_CONFIG_EXTENSIONS

- Name: `WOODPECKER_DEFAULT_PIPELINE_CONFIG_EXTENSIONS`
- Default: `.yaml`, `.yml`

Specify the default pipeline config extensions when scanning a pipeline config directory.

---

### CONFIG_EXTENSION_EXCLUSIVE

- Name: `WOODPECKER_CONFIG_EXTENSION_EXCLUSIVE`
- Default: false

Whether the forge request should be skipped for the global configuration endpoint.

:::warning
If you enable this, all repos will exclusively use the global config service endpoint. There is no possibility to directly define pipelines in the forge, except the extension handles this case itself as well.
:::

---

### CONFIG_EXTENSION_NETRC

- Name: `WOODPECKER_CONFIG_EXTENSION_NETRC`
- Default: false

Send `netrc` to the config extension endpoint.

:::warning
The `netrc` data is pretty powerful as it contains credentials to access the repository. You can use this to clone the repository or even use the forge API to get more information about the repository.
:::

---

### SECRET_EXTENSION_ENDPOINT

- Name: `WOODPECKER_SECRET_EXTENSION_ENDPOINT`
- Default: none

Specify a secret extension endpoint, see [Secret Extension](../../20-usage/72-extensions/55-secret-extension.md)

---

### SECRET_EXTENSION_NETRC

- Name: `WOODPECKER_SECRET_EXTENSION_NETRC`
- Default: false

Send `netrc` to the secret extension endpoint.

:::warning
The `netrc` data is pretty powerful as it contains credentials to access the repository. You can use this to clone the repository or even use the forge API to get more information about the repository.
:::

---

### REGISTRY_EXTENSION_ENDPOINT

- Name: `WOODPECKER_REGISTRY_EXTENSION_ENDPOINT`
- Default: none

Specify a registry extension endpoint, see [Registry Extension](../../20-usage/72-extensions/50-registry-extension.md)

---

### REGISTRY_EXTENSION_NETRC

- Name: `WOODPECKER_REGISTRY_EXTENSION_NETRC`
- Default: false

Send `netrc` to the registry extension endpoint.

:::warning
The `netrc` data is pretty powerful as it contains credentials to access the repository. You can use this to clone the repository or even use the forge API to get more information about the repository.
:::

---

### EXTENSIONS_ALLOWED_HOSTS

- Name: `WOODPECKER_EXTENSIONS_ALLOWED_HOSTS`
- Default: `external`

Comma-separated list of hosts that are allowed to be contacted by extensions. Possible values are `loopback`, `private`, `external`, `*` or CIDR list.

Also see [security boundaries](../../20-usage/17-security-boundaries.md#extensions).

---

### FORGE_TIMEOUT

- Name: `WOODPECKER_FORGE_TIMEOUT`
- Default: 30s

Specify timeout when fetching the Woodpecker configuration from forge. See <https://pkg.go.dev/time#ParseDuration> for syntax reference.

---

### FORGE_RETRY

- Name: `WOODPECKER_FORGE_RETRY`
- Default: 3

Specify how many retries of fetching the Woodpecker configuration from a forge are done before we fail.

---

### FORGE_STATUS_RESEND_SINCE

- Name: `WOODPECKER_FORGE_STATUS_RESEND_SINCE`
- Default: 72h

On start, the server sends again the commit statuses the forges have not taken: those not through when it stopped, or given up on after the forge failed for 10 minutes (a fixed retry window, with no option). This bounds them to the pipelines created this long ago at most, 30 days at most: statuses from before the server began recording them are taken as delivered. They are sent in the background, newest first, a request a second at most, retries included, after the statuses of the moment. A status given up on is tried again on every start, until the forge takes or refuses it, while its pipeline is within this bound; so is one refused for the credentials of its user (401, 403), as a login renews them. Once they are through, one log line sums up what became of them; it is left out if the server stops first. `0` sends none. See <https://pkg.go.dev/time#ParseDuration> for syntax reference.

---

### FORGE_STATUS_RESEND_MAX

- Name: `WOODPECKER_FORGE_STATUS_RESEND_MAX`
- Default: 5000

The most commit statuses sent again on start, see [`FORGE_STATUS_RESEND_SINCE`](#forge_status_resend_since). `0` sends none.

---

### ENABLE_SWAGGER

- Name: `WOODPECKER_ENABLE_SWAGGER`
- Default: true

Enable the Swagger UI for API documentation.

---

### DISABLE_VERSION_CHECK

- Name: `WOODPECKER_DISABLE_VERSION_CHECK`
- Default: false

Disable version check in admin web UI.

---

### LOG_STORE

- Name: `WOODPECKER_LOG_STORE`
- Default: `database`

Where to store logs. Possible values:

- `database`: stores the logs in the database
- `file`: stores logs in JSON files on the files system
- `addon`: uses an [addon](./100-addons.md#log) to store logs

---

### LOG_STORE_FILE_PATH

- Name: `WOODPECKER_LOG_STORE_FILE_PATH`
- Default: none

If [`WOODPECKER_LOG_STORE`](#log_store) is:

- `file`: Directory to store logs in
- `addon`: The path to the addon executable

---

### LOG_SEAL

- Name: `STRATIM_LOG_SEAL`
- Default: `false`

Move the logs of steps that ended from the [log store](#log_store) to the [blob store](#blob_store), each as one compressed object. They are read as before, but only while the blob store can be reached. You have to configure the blob store: set [`WOODPECKER_BLOB_STORE`](#blob_store) or [`WOODPECKER_BLOB_STORE_FILE_PATH`](#blob_store_file_path), or the server does not start.

A log is deleted in the log store only after its object was read back and compared with it. If anything is wrong with a log, it stays in the log store. A log store of the kind `addon` keeps its logs as well, and so does the kind `file` on Windows. With the kind `file`, run one server only: each server reads the files of its own directory. If the file system has no locks (`flock`), as some network file systems, logs are not deleted there either.

If a move fails, it is tried again for about 12 hours. Every hour the server looks for logs that were left, of pipelines that ended in the last 7 days, and tries them again. After that a log stays in the log store, and the server logs a warning.

If you turn it off again, the logs moved are still read from the blob store.

Prometheus gets the metrics `stratim_log_seals_total`, `stratim_log_sealed_bytes_total`, `stratim_log_objects_deleted_total` and `stratim_log_objects_unknown`. The first one has these outcomes, of which one run may count two:

- `sealed`: the log was moved
- `dropped`: the log was deleted meanwhile
- `retry`, `timeout`: the run failed or took longer than 15 minutes, and is tried again
- `given_up`: the last try failed. The hourly search tries the log again
- `later`: the log got more lines meanwhile. It is moved with them later
- `gap`: lines are missing that the agent may still send. The log is moved once it cannot, 5 minutes after the end of the pipeline
- `left`: the log could not be moved for 7 days. It stays in the log store
- `partial`: the first lines are missing. The log stays in the log store
- `unreadable`: the log cannot be read. It stays in the log store
- `mismatch`: the object did not read back as the log, three times. The log stays in the log store
- `unerased`: the log was moved, but cannot be deleted safely in the log store. It stays there as well

`stratim_log_objects_unknown` is how many objects in the blob store are not used, but may have lines that the log lacks. This can only be so after you restored a database from a backup. The server logs an error with the name of each, once per start, and keeps it. Compare the object, which is compressed with zstd, with the log that the server shows. If the log has all you need, delete the object. The server forgets it within a day.

---

### LOG_SEAL_WORKERS

- Name: `STRATIM_LOG_SEAL_WORKERS`
- Default: `0`

How many logs are moved at once. `0` is half of the processors, at least one. It is never more than 3, so that other background jobs of the server have room.

---

### LOG_SEAL_SWEEP

- Name: `STRATIM_LOG_SEAL_SWEEP`
- Default: `true`

Delete the logs in the blob store that are not used any more, also if [`STRATIM_LOG_SEAL`](#log_seal) is off. Set it to `false` before you start the server with a database restored from a backup: the database may not know the latest logs in the blob store. The names of the objects tell whose logs they are: `logs/<step ID>.<attempt>.<random>`. While it is off, no log is deleted by its age either.

---

### LOG_SEAL_KEEP

- Name: `STRATIM_LOG_SEAL_KEEP`
- Default: `2160h` (90 days)

How long logs are kept, from the end of the step. This is also for the logs that were to be moved but stayed in the log store as something is wrong with them. `0` keeps them for ever. Then a log is deleted as if somebody deleted it: with the lines of it that the server keeps to explain why the step failed. The step and its results stay. A job looks every 10 minutes for what is to be deleted, also if [`STRATIM_LOG_SEAL`](#log_seal) is off. If there are very many, it goes on the next time. In place of the log, the UI and the API tell when it was deleted, and its download answers with status 410. Logs that were never to be moved are not deleted.

Do not delete these objects by a lifecycle rule of the bucket: the server would still look for them. Prometheus gets the metric `stratim_logs_expired_total`.

---

### BLOB_STORE

- Name: `WOODPECKER_BLOB_STORE`
- Default: `file`

Where to keep the files of the server. Possible values:

- `file`: in a directory, see [`WOODPECKER_BLOB_STORE_FILE_PATH`](#blob_store_file_path)
- `s3`: in a bucket of AWS S3 or a service compatible with it, see [`WOODPECKER_BLOB_STORE_S3_BUCKET`](#blob_store_s3_bucket)

The server tries the store out when it starts: it writes, reads, lists and deletes a small object. That takes 10 seconds at most. If a store you configured is wrong, the server does not start. If it is only away or full, or if you configured none and the default directory cannot be used, the server logs an error and starts. The logs of steps are kept here only with [`STRATIM_LOG_SEAL`](#log_seal), see also [`WOODPECKER_LOG_STORE`](#log_store).

Prometheus gets the metrics `woodpecker_blob_operations_total`, `woodpecker_blob_operation_duration_seconds` and `woodpecker_blob_bytes_total`.

---

### BLOB_STORE_FILE_PATH

- Name: `WOODPECKER_BLOB_STORE_FILE_PATH`
- Default: `/var/lib/woodpecker/blobs` in a container, `woodpecker-blobs` in the working directory outside of one

The directory of the `file` store, made if there is none. In a container it must be on a volume, or the files are gone with the container. Its file system must have hard links.

---

### BLOB_STORE_S3_BUCKET

- Name: `WOODPECKER_BLOB_STORE_S3_BUCKET`
- Default: none

The bucket of the `s3` store. It must exist.

There is no setting for the credentials: they are found as every AWS tool finds them, in `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`, in the file `AWS_SHARED_CREDENTIALS_FILE` names, or in the role of the machine or container. They need `s3:ListBucket` and `s3:ListBucketMultipartUploads` on the bucket, and `s3:GetObject`, `s3:PutObject`, `s3:DeleteObject` and `s3:AbortMultipartUpload` on its objects.

The service must support conditional writes (`If-None-Match`), as AWS S3 does; the server checks that when it starts.

---

### BLOB_STORE_S3_PREFIX

- Name: `WOODPECKER_BLOB_STORE_S3_PREFIX`
- Default: none

What the names of all objects start with, with a slash after it, for a bucket that has more than the files of the server. After it comes `objects/`; the server touches nothing else in the bucket. A lifecycle rule of the bucket that deletes objects must leave out this prefix: the server deletes its own.

---

### BLOB_STORE_S3_REGION

- Name: `WOODPECKER_BLOB_STORE_S3_REGION`
- Default: that of the AWS configuration, as `AWS_REGION`; `us-east-1` if only [`WOODPECKER_BLOB_STORE_S3_ENDPOINT`](#blob_store_s3_endpoint) is set

The region of the bucket.

---

### BLOB_STORE_S3_ENDPOINT

- Name: `WOODPECKER_BLOB_STORE_S3_ENDPOINT`
- Default: none

The URL of a service compatible with S3, for one other than AWS. Format: `<scheme>://<host>[:<port>]`.

---

### BLOB_STORE_S3_LINKS_ENDPOINT

- Name: `WOODPECKER_BLOB_STORE_S3_LINKS_ENDPOINT`
- Default: that of the server

The URL browsers and agents reach the service at, if it is not the one the server uses, as when that is the name of a container.

---

### BLOB_STORE_S3_LINKS

- Name: `WOODPECKER_BLOB_STORE_S3_LINKS`
- Default: `true`

Have browsers and agents read and write objects by links that work for a while. With `false` the server moves the bytes itself, for a service nobody else reaches.

---

### BLOB_STORE_S3_PATH_STYLE

- Name: `WOODPECKER_BLOB_STORE_S3_PATH_STYLE`
- Default: `false`

Have the bucket in the path of the URLs, `<endpoint>/<bucket>`, not in the host name. Most services other than AWS need it.

---

### OUTPUTS_KEEP

- Name: `STRATIM_OUTPUTS_KEEP`
- Default: `336h` (14 days)

How long the outputs of a step are kept: the files it leaves, which the server keeps in the [blob store](#blob_store). An output may set its own time, 365 days at most. A job looks every 10 minutes for what is to be deleted.

With another blob store, as after a change from `file` to `s3`, the files kept before are not there: they are answered with 404, unless you copy the objects with it, and new ones are written anew. The object `store-id` tells the server which store it has. The server deletes only from the store it has: files of the old one that expire are deleted if it is set again, else what is left in it is yours to delete.

Prometheus gets the metrics `woodpecker_outputs_bytes`, `woodpecker_outputs_pending_bytes`, `woodpecker_outputs_limit_bytes`, `woodpecker_outputs_refused_total`, by `reason`: `total`, `disk` or `store`, and `woodpecker_outputs_published_total`, what agents told of the outputs of steps, by `state`: `kept`, `empty`, `skipped` or `failed`. The log of an agent has a warning with the reason of each that failed.

---

### OUTPUTS_MAX_STEP_MIB

- Name: `STRATIM_OUTPUTS_MAX_STEP_MIB`
- Default: `5120`

How much the outputs of one step may have, in MiB, also of what it only announced. The same content counts once, whatever files have it. An agent has to have as much disk space free for a while.

---

### OUTPUTS_MAX_FILE_MIB

- Name: `STRATIM_OUTPUTS_MAX_FILE_MIB`
- Default: `5120`

How large one file of an output may be, in MiB. A larger one than 5 GiB goes through the server also with the `s3` store, whose links take no more.

---

### OUTPUTS_MAX_FILES

- Name: `STRATIM_OUTPUTS_MAX_FILES`
- Default: `2000`

How many files the outputs of one step may have, 15000 at most. Each is an object of the blob store: put a directory of many small files into an archive.

---

### OUTPUTS_MAX_TOTAL_MIB

- Name: `STRATIM_OUTPUTS_MAX_TOTAL_MIB`
- Default: `204800` (200 GiB)

How much all outputs may take in the blob store, in MiB; `0` is no limit. Beyond it new ones are not kept until others expire, which the outputs of the step and the log of the server tell. What steps announced counts before it is written. The same content is kept once.

---

### OUTPUTS_MIN_FREE_MIB

- Name: `STRATIM_OUTPUTS_MIN_FREE_MIB`
- Default: `10240` (10 GiB)

How much the disk of the `file` blob store has to have left for new outputs to be kept, in MiB, after all that steps announced is written; `0` is no limit. The `s3` store has none.

---

### OUTPUTS_READ_TIMEOUT

- Name: `STRATIM_OUTPUTS_READ_TIMEOUT`
- Default: `2m`

How long an agent may take to read the files of a step once it ended.

---

### OUTPUTS_PUBLIC

- Name: `STRATIM_OUTPUTS_PUBLIC`
- Default: `false`

Have the outputs of the steps of public repositories read by anybody. By default a login or a token is needed for them too.

---

### EXPERT_WEBHOOK_HOST

- Name: `WOODPECKER_EXPERT_WEBHOOK_HOST`
- Default: none

:::warning
This option is not required in most cases and should only be used if you know what you're doing.
:::

Fully qualified Woodpecker server URL, called by the webhooks of the forge. Format: `<scheme>://<host>[/<prefix path>]`.

---

### EXPERT_FORGE_OAUTH_HOST

- Name: `WOODPECKER_EXPERT_FORGE_OAUTH_HOST`
- Default: none

:::warning
This option is not required in most cases and should only be used if you know what you're doing.
:::

Fully qualified public forge URL, used if forge url is not a public URL. Format: `<scheme>://<host>[/<prefix path>]`.

---

### FORCE_IGNORE_SERVICE_FAILURE

- Name: `WOODPECKER_FORCE_IGNORE_SERVICE_FAILURE`
- Default: true

:::warning
Since v3.14.0, Woodpecker can report the status of services and detached steps.
Because these can now fail, until v4.0.0 is released, service failures are ignored by default to preserve backward compatibility.
We encourage you to disable this option and update your pipeline configuration.
:::

---

### GITHUB\_\*

See [GitHub configuration](./12-forges/20-github.md#configuration)

---

### GITEA\_\*

See [Gitea configuration](./12-forges/30-gitea.md#configuration)

---

### BITBUCKET\_\*

See [Bitbucket configuration](./12-forges/50-bitbucket.md#configuration)

---

### GITLAB\_\*

See [GitLab configuration](./12-forges/40-gitlab.md#configuration)
