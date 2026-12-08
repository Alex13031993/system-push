BEGIN;
CREATE TABLE product_service_state (singleton boolean PRIMARY KEY CHECK(singleton), generation text NOT NULL);
INSERT INTO product_service_state VALUES(true,gen_random_uuid()::text);
CREATE TABLE product_applications (
 project_id text NOT NULL REFERENCES projects(id),
 id text NOT NULL,
 package_name text NOT NULL,
 signing_cert_sha256 text NOT NULL CHECK (signing_cert_sha256 ~ '^[a-f0-9]{64}$'),
 provider_id text NOT NULL,
 status text NOT NULL CHECK(status IN ('active','revoked')),
 PRIMARY KEY(project_id,id)
);
CREATE TABLE product_grant_issuers (
 project_id text PRIMARY KEY REFERENCES projects(id),
 public_key text NOT NULL,
 status text NOT NULL CHECK(status IN ('active','revoked'))
);
CREATE TABLE product_registration_requests (
 id text PRIMARY KEY,
 project_id text NOT NULL,
 application_id text NOT NULL,
 grant_id text NOT NULL UNIQUE,
 descriptor_digest text NOT NULL,
 descriptor text NOT NULL,
 nonce text NOT NULL,
 expires_at timestamptz NOT NULL,
 status text NOT NULL CHECK(status IN ('pending','complete')),
 response jsonb,
 proof_digest text,
 FOREIGN KEY(project_id,application_id) REFERENCES product_applications(project_id,id)
);
CREATE TABLE product_installation_owners (
 project_id text NOT NULL,
 application_id text NOT NULL,
 instance_id text NOT NULL,
 device_id text NOT NULL REFERENCES devices(id),
 installation_id text NOT NULL UNIQUE REFERENCES installations(id),
 PRIMARY KEY(project_id,application_id,instance_id,device_id),
 FOREIGN KEY(project_id,application_id) REFERENCES product_applications(project_id,id)
);
CREATE TABLE product_service_credentials (
 token_sha256 text PRIMARY KEY,
 project_id text NOT NULL REFERENCES projects(id),
 capability text NOT NULL CHECK(capability IN ('message.send','message.read')),
 revoked boolean NOT NULL DEFAULT false
);
CREATE TABLE product_audit (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 created_at timestamptz NOT NULL DEFAULT now(),
 project_id text NOT NULL,
 action text NOT NULL,
 subject text NOT NULL
);
COMMIT;
