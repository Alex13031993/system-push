<!-- SPDX-License-Identifier: CC-BY-4.0 -->

# systemd deployment note

The bundled package intentionally makes Docker Compose the first concrete
deployment path because it can package PostgreSQL, NATS, Caddy, two gateways
and the worker consistently.

For a later systemd/on-prem package, install the same built binaries:

```text
/usr/local/bin/push-api
/usr/local/bin/push-outbox
```

and provide the exact same CURRENT environment variables documented in
`configuration.md`.

Do not add systemd units until the target filesystem layout, secret manager and
Linux distribution are fixed for the partner. Otherwise the units would only
look "production-ready" while embedding assumptions that are not part of the
current architecture.
