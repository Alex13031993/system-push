BEGIN;

CREATE TABLE projects (
    id              text PRIMARY KEY,
    created_at      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE installations (
    id              text PRIMARY KEY,
    project_id      text NOT NULL REFERENCES projects(id),
    application_id  text NOT NULL,
    public_key      text NOT NULL,
    status          text NOT NULL CHECK (status IN ('active', 'revoked')),
    created_at      timestamptz NOT NULL,
    last_seen_at    timestamptz
);

CREATE TABLE messages (
    id                text PRIMARY KEY,
    project_id        text NOT NULL REFERENCES projects(id),
    installation_id   text NOT NULL REFERENCES installations(id),
    idempotency_key   text NOT NULL,
    notification      jsonb NOT NULL DEFAULT '{}'::jsonb,
    data              jsonb NOT NULL DEFAULT '{}'::jsonb,
    ttl_seconds       integer NOT NULL CHECK (ttl_seconds BETWEEN 1 AND 2419200),
    priority          text NOT NULL CHECK (priority IN ('normal', 'high')),
    collapse_key      text NOT NULL DEFAULT '',
    status            text NOT NULL,
    created_at        timestamptz NOT NULL,
    expires_at        timestamptz NOT NULL,
    UNIQUE (project_id, idempotency_key)
);

CREATE TABLE deliveries (
    message_id       text PRIMARY KEY REFERENCES messages(id),
    installation_id  text NOT NULL REFERENCES installations(id),
    sequence          bigint,
    status            text NOT NULL,
    attempt_count     integer NOT NULL DEFAULT 0,
    last_error        text,
    sent_at           timestamptz,
    acknowledged_at   timestamptz,
    displayed_at      timestamptz,
    opened_at         timestamptz,
    updated_at        timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE outbox (
    id              bigserial PRIMARY KEY,
    aggregate_type  text NOT NULL,
    aggregate_id    text NOT NULL,
    event_type      text NOT NULL,
    payload         jsonb NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    published_at    timestamptz
);

CREATE INDEX outbox_unpublished_idx ON outbox (id) WHERE published_at IS NULL;
CREATE INDEX messages_installation_created_idx ON messages (installation_id, created_at);
CREATE INDEX deliveries_pending_idx ON deliveries (installation_id, status, sequence);

COMMIT;
