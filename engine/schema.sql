-- Applied transactionally under the startup advisory lock in Engine.Open.
CREATE TABLE IF NOT EXISTS orvex_definitions (
 tenant text NOT NULL, process text NOT NULL, version bigint GENERATED ALWAYS AS IDENTITY,
 definition jsonb NOT NULL, PRIMARY KEY(tenant,process,version)
);
CREATE TABLE IF NOT EXISTS orvex_instances (
 tenant text NOT NULL, id text NOT NULL, process text NOT NULL, version bigint NOT NULL,
 business_key text NOT NULL, revision bigint NOT NULL, status text NOT NULL,
 worker text NOT NULL, due timestamptz, snapshot jsonb NOT NULL,
 PRIMARY KEY(tenant,id), UNIQUE(tenant,process,business_key),
 FOREIGN KEY(tenant,process,version) REFERENCES orvex_definitions
);
CREATE INDEX IF NOT EXISTS orvex_timers ON orvex_instances(due) WHERE status='timer';
CREATE INDEX IF NOT EXISTS orvex_jobs ON orvex_instances(tenant,status,worker);
CREATE TABLE IF NOT EXISTS orvex_history (
 tenant text NOT NULL, id text NOT NULL, revision bigint NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(), snapshot jsonb NOT NULL,
 PRIMARY KEY(tenant,id,revision), FOREIGN KEY(tenant,id) REFERENCES orvex_instances
);
ALTER TABLE orvex_instances ADD COLUMN IF NOT EXISTS lease text,
 ADD COLUMN IF NOT EXISTS expires timestamptz;
CREATE INDEX IF NOT EXISTS orvex_expiry ON orvex_instances(expires) WHERE expires IS NOT NULL;
CREATE TABLE IF NOT EXISTS orvex_outbox (
 event_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 tenant text NOT NULL, id text NOT NULL, revision bigint NOT NULL,
 action text NOT NULL, status text NOT NULL, created timestamptz NOT NULL DEFAULT clock_timestamp(),
 delivered timestamptz, UNIQUE(tenant,id,revision),
 FOREIGN KEY(tenant,id,revision) REFERENCES orvex_history
);
CREATE INDEX IF NOT EXISTS orvex_pending_events ON orvex_outbox(tenant,event_id) WHERE delivered IS NULL;
CREATE TABLE IF NOT EXISTS orvex_lease_audit (
 tenant text NOT NULL, id text NOT NULL, revision bigint NOT NULL, action text NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(), expires timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS orvex_tenants (
 id text PRIMARY KEY, name text NOT NULL, locked boolean NOT NULL DEFAULT false,
 max_active integer NOT NULL DEFAULT 0 CHECK(max_active>=0),
 max_versions integer NOT NULL DEFAULT 0 CHECK(max_versions>=0)
);
CREATE TABLE IF NOT EXISTS orvex_members (
 tenant text REFERENCES orvex_tenants(id), subject text NOT NULL,
 roles text[] NOT NULL, disabled boolean NOT NULL, PRIMARY KEY(tenant,subject)
);
CREATE INDEX IF NOT EXISTS orvex_active ON orvex_instances(tenant) WHERE status NOT IN ('completed','cancelled');
CREATE INDEX IF NOT EXISTS orvex_version_status ON orvex_instances(tenant,version,status);
CREATE INDEX IF NOT EXISTS orvex_history_day ON orvex_history(tenant,recorded_at);

-- One claimable wait per active node in an acyclic instance. The revision
-- changes only when that wait changes, so sibling claims survive a commit.
CREATE TABLE IF NOT EXISTS orvex_waits (
 tenant text NOT NULL, id text NOT NULL, step text NOT NULL, revision bigint NOT NULL,
 status text NOT NULL, worker text NOT NULL, assignee text NOT NULL DEFAULT '',
 due timestamptz, lease text, expires timestamptz,
 PRIMARY KEY(tenant,id,step), FOREIGN KEY(tenant,id) REFERENCES orvex_instances
);
CREATE INDEX IF NOT EXISTS orvex_wait_jobs ON orvex_waits(tenant,status,worker);
CREATE INDEX IF NOT EXISTS orvex_wait_due ON orvex_waits(due) WHERE due IS NOT NULL;
CREATE INDEX IF NOT EXISTS orvex_wait_expiry ON orvex_waits(expires) WHERE expires IS NOT NULL;

-- Phase 5.11: candidate pools for user tasks. NULL groups use the token claim.
ALTER TABLE orvex_waits ADD COLUMN IF NOT EXISTS candidate_groups text[] NOT NULL DEFAULT '{}',
 ADD COLUMN IF NOT EXISTS candidate_users text[] NOT NULL DEFAULT '{}';
ALTER TABLE orvex_members ADD COLUMN IF NOT EXISTS groups text[];

-- Phase 5.12: message catch events wait with status message, the message name
-- in worker and the expected correlation key.
ALTER TABLE orvex_waits ADD COLUMN IF NOT EXISTS correlation text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS orvex_wait_messages ON orvex_waits(tenant,worker,correlation) WHERE status='message';

-- Phase 5.13: interrupting boundary timers on job and human waits.
ALTER TABLE orvex_waits ADD COLUMN IF NOT EXISTS deadline timestamptz;
CREATE INDEX IF NOT EXISTS orvex_wait_deadline ON orvex_waits(deadline) WHERE deadline IS NOT NULL;

-- Phase 5.15: messages published before any instance waits for them. A wait
-- that matches name and correlation consumes the oldest one in its
-- transaction. failure keeps a payload the wait rejected out of matching.
CREATE TABLE IF NOT EXISTS orvex_messages (
 tenant text NOT NULL, seq bigserial, name text NOT NULL, correlation text NOT NULL,
 message_id text NOT NULL DEFAULT '', variables jsonb NOT NULL DEFAULT '{}',
 published timestamptz NOT NULL DEFAULT now(), expires timestamptz NOT NULL,
 failure text NOT NULL DEFAULT '',
 PRIMARY KEY (tenant, seq));
CREATE INDEX IF NOT EXISTS orvex_message_match ON orvex_messages(tenant,name,correlation,seq) WHERE failure='';
CREATE UNIQUE INDEX IF NOT EXISTS orvex_message_id ON orvex_messages(tenant,message_id) WHERE message_id<>'';
CREATE INDEX IF NOT EXISTS orvex_message_expiry ON orvex_messages(expires);

-- Phase 5.18: workers choose the lease duration when they claim; heartbeats
-- renew by the same amount.
ALTER TABLE orvex_waits ADD COLUMN IF NOT EXISTS lease_seconds int NOT NULL DEFAULT 30;

-- Phase 5.18: tenant API keys for machine clients. Only a SHA-256 hash of
-- the secret is stored.
CREATE TABLE IF NOT EXISTS orvex_keys (
 tenant text NOT NULL, id text NOT NULL, name text NOT NULL, hash bytea NOT NULL,
 roles text[] NOT NULL, created timestamptz NOT NULL DEFAULT now(), last_used timestamptz,
 PRIMARY KEY (tenant, id), UNIQUE (id));

-- The most recent entry per environment is its active immutable version.
CREATE TABLE IF NOT EXISTS orvex_releases (
 tenant text NOT NULL, process text NOT NULL, environment text NOT NULL
 CHECK(environment IN ('dev','staging','production')),
 revision bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 version bigint NOT NULL, previous bigint NOT NULL,
 actor text NOT NULL, reason text NOT NULL, rollback boolean NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 FOREIGN KEY(tenant,process,version) REFERENCES orvex_definitions
);
CREATE INDEX IF NOT EXISTS orvex_release_head ON orvex_releases(tenant,process,environment,revision DESC);

-- Optional sandbox fixtures. Never expose raw handler output in task snapshots.
ALTER TABLE orvex_history ADD COLUMN IF NOT EXISTS debug_output jsonb;

-- A run freezes the complete suite and both models. Reviews are append-only.
CREATE TABLE IF NOT EXISTS orvex_verify_runs (
 tenant text NOT NULL, id text NOT NULL, name text NOT NULL, actor text NOT NULL,
 created timestamptz NOT NULL DEFAULT clock_timestamp(),
 baseline text, request jsonb NOT NULL, report jsonb NOT NULL,
 PRIMARY KEY (tenant,id), FOREIGN KEY (tenant,baseline) REFERENCES orvex_verify_runs(tenant,id)
);
CREATE INDEX IF NOT EXISTS orvex_verify_history ON orvex_verify_runs(tenant,created DESC);
CREATE TABLE IF NOT EXISTS orvex_verify_reviews (
 tenant text NOT NULL, id text NOT NULL, reviewer text NOT NULL,
 reviewed timestamptz NOT NULL DEFAULT clock_timestamp(),
 approved boolean NOT NULL, reason text NOT NULL,
 PRIMARY KEY (tenant,id), FOREIGN KEY (tenant,id) REFERENCES orvex_verify_runs(tenant,id)
);

-- What an agent worker did inside one job attempt: model calls, tools, files,
-- memory and subagents. Workers upsert by activity id while they hold the
-- lease. seq moves on every write so viewers can poll for changes.
CREATE SEQUENCE IF NOT EXISTS orvex_activity_seq;
CREATE TABLE IF NOT EXISTS orvex_activities (
 tenant text NOT NULL, id text NOT NULL, step text NOT NULL, revision bigint NOT NULL,
 activity text NOT NULL, parent text NOT NULL DEFAULT '',
 kind text NOT NULL, name text NOT NULL, status text NOT NULL,
 started timestamptz NOT NULL, finished timestamptz,
 input_tokens bigint NOT NULL DEFAULT 0, output_tokens bigint NOT NULL DEFAULT 0, cost_micros bigint NOT NULL DEFAULT 0,
 attributes jsonb NOT NULL DEFAULT '{}', error text NOT NULL DEFAULT '', content jsonb,
 seq bigint NOT NULL DEFAULT nextval('orvex_activity_seq'),
 PRIMARY KEY (tenant,id,step,revision,activity), FOREIGN KEY (tenant,id) REFERENCES orvex_instances
);
CREATE INDEX IF NOT EXISTS orvex_activity_changes ON orvex_activities(tenant,id,seq);

-- Actions an agent asked to take while holding a job, and their decision.
-- The key comes from the worker, so a retried attempt finds the decision
-- already made for the same tool and arguments.
CREATE TABLE IF NOT EXISTS orvex_actions (
 tenant text NOT NULL, id text NOT NULL, step text NOT NULL, key text NOT NULL,
 revision bigint NOT NULL, tool text NOT NULL, args jsonb NOT NULL, activity text NOT NULL DEFAULT '',
 rule integer NOT NULL, status text NOT NULL, reason text NOT NULL,
 candidate_groups text[] NOT NULL DEFAULT '{}', candidate_users text[] NOT NULL DEFAULT '{}',
 requested timestamptz NOT NULL DEFAULT clock_timestamp(), decided timestamptz,
 decider text NOT NULL DEFAULT '', note text NOT NULL DEFAULT '',
 PRIMARY KEY (tenant,id,step,key), FOREIGN KEY (tenant,id) REFERENCES orvex_instances
);
-- The process variables when the action was asked, so Verify can replay it.
ALTER TABLE orvex_actions ADD COLUMN IF NOT EXISTS vars jsonb;
CREATE INDEX IF NOT EXISTS orvex_pending_actions ON orvex_actions(tenant,requested) WHERE status='pending';

-- A timer the engine could not move halts as an incident instead of
-- failing every tick. Tick skips halted waits until an operator resolves.
ALTER TABLE orvex_waits ADD COLUMN IF NOT EXISTS halted boolean NOT NULL DEFAULT false;

-- Committed with the start transition. Never infer success from a business key.
CREATE TABLE IF NOT EXISTS orvex_start_receipts (
 tenant text NOT NULL, request_key text NOT NULL, digest text NOT NULL,
 instance_id text NOT NULL, PRIMARY KEY(tenant,request_key)
);

-- Call activities. parent is the instance whose call activity started this
-- one, empty for others. The caller's wait has status call, the called
-- process in worker and the called instance's ID in correlation.
ALTER TABLE orvex_instances ADD COLUMN IF NOT EXISTS parent text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS orvex_children ON orvex_instances(tenant,parent) WHERE parent<>'';
CREATE INDEX IF NOT EXISTS orvex_open_children ON orvex_instances(tenant,parent) WHERE parent<>'' AND status NOT IN ('completed','cancelled');
CREATE INDEX IF NOT EXISTS orvex_call_waits ON orvex_waits(tenant,id) WHERE status='call';

-- OpenTelemetry export: activities already sent to the trace backend.
ALTER TABLE orvex_activities ADD COLUMN IF NOT EXISTS exported boolean NOT NULL DEFAULT false;
CREATE INDEX IF NOT EXISTS orvex_activity_export ON orvex_activities(seq) WHERE NOT exported AND status<>'running';

-- Signals on their way to each wait that listened when they were sent.
-- failure keeps one the wait refused, for people to see.
CREATE TABLE IF NOT EXISTS orvex_signals (
 seq bigserial PRIMARY KEY, tenant text NOT NULL, id text NOT NULL, step text NOT NULL,
 name text NOT NULL, variables jsonb NOT NULL DEFAULT '{}',
 failure text NOT NULL DEFAULT '', sent timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX IF NOT EXISTS orvex_signal_open ON orvex_signals(seq) WHERE failure='';
CREATE INDEX IF NOT EXISTS orvex_signal_tenant ON orvex_signals(tenant,seq);
CREATE INDEX IF NOT EXISTS orvex_wait_signals ON orvex_waits(tenant,worker) WHERE status='signal';

-- Processes that start by themselves, see schedules.go.
CREATE TABLE IF NOT EXISTS orvex_schedules (
 tenant text NOT NULL, process text NOT NULL, version bigint NOT NULL, spec text NOT NULL,
 next timestamptz, remaining integer NOT NULL, last timestamptz, failure text NOT NULL DEFAULT '',
 PRIMARY KEY (tenant, process)
);
CREATE INDEX IF NOT EXISTS orvex_schedule_due ON orvex_schedules(next) WHERE next IS NOT NULL;
