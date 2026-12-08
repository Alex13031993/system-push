BEGIN;
ALTER TABLE product_applications ADD COLUMN grant_endpoint text NOT NULL DEFAULT '';
CREATE TABLE nb_projects (
 project_id text PRIMARY KEY REFERENCES projects(id), active boolean NOT NULL DEFAULT true,
 daily_quota integer NOT NULL DEFAULT 1000 CHECK(daily_quota BETWEEN 1 AND 10000),
 retained_quota integer NOT NULL DEFAULT 10000 CHECK(retained_quota BETWEEN 1 AND 100000),
 quota_day date NOT NULL DEFAULT CURRENT_DATE, used_today integer NOT NULL DEFAULT 0,
 rate_window timestamptz NOT NULL DEFAULT now(), rate_count integer NOT NULL DEFAULT 0
);
CREATE TABLE nb_credentials (
 id text PRIMARY KEY,project_id text NOT NULL REFERENCES projects(id),application_id text,
 token_sha256 text NOT NULL UNIQUE CHECK(token_sha256 ~ '^[a-f0-9]{64}$'),
 capabilities text[] NOT NULL,revoked boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT now(),rate_window timestamptz NOT NULL DEFAULT now(),rate_count integer NOT NULL DEFAULT 0,
 FOREIGN KEY(project_id,application_id) REFERENCES product_applications(project_id,id)
);
CREATE TABLE nb_operations (
 id text PRIMARY KEY,project_id text NOT NULL REFERENCES projects(id),scope text NOT NULL,
 idempotency_key text NOT NULL,request_hash text NOT NULL,capability text NOT NULL,response jsonb NOT NULL,http_status integer NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),UNIQUE(project_id,scope,idempotency_key)
);
CREATE TABLE nb_messages (
 id text PRIMARY KEY,project_id text NOT NULL REFERENCES projects(id),application_id text NOT NULL,
 installation_id text NOT NULL REFERENCES installations(id),input jsonb NOT NULL,
 accepted_at timestamptz NOT NULL,not_before timestamptz NOT NULL,expires_at timestamptz NOT NULL,
 enqueued_at timestamptz,preparation_observed_at timestamptz,
 state text NOT NULL CHECK(state IN('scheduled','enqueued','cancelled','expired','failed')),
 collapse_key text NOT NULL DEFAULT '',observed text NOT NULL DEFAULT '',retry_events integer NOT NULL DEFAULT 0,
 FOREIGN KEY(project_id,application_id) REFERENCES product_applications(project_id,id)
);
CREATE INDEX nb_messages_due ON nb_messages(not_before,id) WHERE state='scheduled';
CREATE INDEX nb_messages_project ON nb_messages(project_id,application_id,id);
CREATE TABLE nb_topics (
 id text PRIMARY KEY,project_id text NOT NULL,application_id text NOT NULL,name text NOT NULL,
 kind text NOT NULL CHECK(kind IN('topic','group')),active boolean NOT NULL DEFAULT true,
 FOREIGN KEY(project_id,application_id) REFERENCES product_applications(project_id,id),
 UNIQUE(project_id,application_id,kind,name)
);
CREATE TABLE nb_members (
 topic_id text NOT NULL REFERENCES nb_topics(id),installation_id text NOT NULL REFERENCES installations(id),
 PRIMARY KEY(topic_id,installation_id)
);
CREATE TABLE nb_webhooks (
 id text PRIMARY KEY,project_id text NOT NULL,application_id text NOT NULL,url text NOT NULL,
 secret_cipher bytea NOT NULL,version integer NOT NULL DEFAULT 1,active boolean NOT NULL DEFAULT true,
 created_at timestamptz NOT NULL DEFAULT now(),
 FOREIGN KEY(project_id,application_id) REFERENCES product_applications(project_id,id)
);
CREATE TABLE nb_events (
 id text PRIMARY KEY,project_id text NOT NULL,application_id text NOT NULL,message_id text NOT NULL REFERENCES nb_messages(id),
 event_key text NOT NULL,body jsonb NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),UNIQUE(message_id,event_key)
);
CREATE INDEX nb_events_project ON nb_events(project_id,application_id,id);
CREATE TABLE nb_webhook_tasks (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,webhook_id text NOT NULL REFERENCES nb_webhooks(id),event_id text NOT NULL REFERENCES nb_events(id),
 state text NOT NULL DEFAULT 'pending' CHECK(state IN('pending','delivered','failed','cancelled')),
 attempt_count integer NOT NULL DEFAULT 0,available_at timestamptz NOT NULL DEFAULT now(),
 lease_id text,lease_until timestamptz,created_at timestamptz NOT NULL DEFAULT now(),last_error text,
 UNIQUE(webhook_id,event_id)
);
CREATE INDEX nb_webhook_tasks_due ON nb_webhook_tasks(available_at,id) WHERE state='pending';
CREATE TABLE nb_audit (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,project_id text NOT NULL,actor text NOT NULL,
 action text NOT NULL,resource_id text NOT NULL,created_at timestamptz NOT NULL DEFAULT now()
);
COMMIT;
