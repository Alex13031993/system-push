<!-- SPDX-License-Identifier: CC-BY-4.0 -->

# Deployment

Only an isolated development deployment is covered by this candidate. No existing deployment is a current source-to-runtime qualification baseline.

Root `compose.yaml` starts PostgreSQL17, NATS2.12 JetStream, API and worker, with loopback host bindings and public development credentials. Run `docker compose config` before `docker compose up --build -d`. Inspect `docker compose ps` and `/healthz`. Avoid `down -v` if data must be preserved. Fresh volumes initialize migrations in lexical order; existing databases need an operator-reviewed migration/backup plan.

`deployment/server/compose.yaml` supplies the extended two-gateway topology with Caddy and requires POSTGRES_PASSWORD and DATABASE_URL. Create private environment files outside this repository; generate fresh credentials locally. `PUSH_SITE_ADDRESS`, host port bindings, TLS, NATS authentication/network isolation and backup retention must be reviewed for the target. Templates are not production security qualification.

Ansible remains the official management approach; Compose expresses topology. `deployment/ansible` contains fail-closed preflight/deploy/verify/finalize and immutable image/archive checks. Copy `vars.example.yml` and inventory outside Git, replace every REQUIRED value after independent target inspection, and provide pinned image IDs plus private archives. `prepare-release.py --help` describes local source/image packaging; it expects already built images and a Git commit. Run `ansible-playbook --syntax-check` before any separately authorized deployment. Ansible is not required for runtime operation.

Do not execute the original archived physical/VPS recovery procedures: they are deliberately excluded. Product registration needs fresh service generation, administrative and issuer credentials and application policy. `go run ./cmd/pushctl reference-init --out /absolute/new/private-directory` generates private demo inputs; never export them. See [integration](INTEGRATION.md). Local Compose alone does not provision physical Android.

A local container smoke and host-client flow do not qualify restore consistency, security, scale, Android firmware or devices. See STATUS and the separate owner verification report for actual execution outcomes.
