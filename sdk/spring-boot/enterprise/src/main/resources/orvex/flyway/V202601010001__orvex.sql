CREATE SCHEMA IF NOT EXISTS orvex;
CREATE TABLE IF NOT EXISTS orvex.starts (
 tenant text NOT NULL, request_key text NOT NULL CHECK(octet_length(request_key) BETWEEN 1 AND 256),
 process text NOT NULL CHECK(length(process)>0), version bigint NOT NULL CHECK(version>0),
 business_key text NOT NULL CHECK(length(business_key)>0), variables jsonb NOT NULL CHECK(jsonb_typeof(variables)='object'),
 state text NOT NULL DEFAULT 'PENDING' CHECK(state IN ('PENDING','PROCESSING','SENT','DEAD')),
 attempts integer NOT NULL DEFAULT 0, available timestamptz NOT NULL DEFAULT now(),
 owner uuid, instance_id text, last_error text, PRIMARY KEY(tenant,request_key)
);
CREATE INDEX IF NOT EXISTS starts_ready ON orvex.starts(tenant,available) WHERE state IN ('PENDING','PROCESSING');
CREATE TABLE IF NOT EXISTS orvex.inbox (
 tenant text NOT NULL, job_key text NOT NULL, result jsonb, created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant,job_key)
);
