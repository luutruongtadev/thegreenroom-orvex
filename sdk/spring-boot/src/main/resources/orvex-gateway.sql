-- Optional. Install as a trusted owner after orvex.sql, outside Boot SQL initialization.
BEGIN;
CREATE TABLE IF NOT EXISTS orvex.producers (login name PRIMARY KEY, tenant text NOT NULL);
CREATE OR REPLACE FUNCTION orvex.enqueue_start(k text, p text, v bigint, b text, vars jsonb)
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $$
DECLARE t text;
BEGIN
 SELECT tenant INTO STRICT t FROM orvex.producers WHERE login=session_user;
 INSERT INTO orvex.starts(tenant,request_key,process,version,business_key,variables)
 VALUES(t,k,p,v,b,vars) ON CONFLICT DO NOTHING;
 IF NOT FOUND AND NOT EXISTS (SELECT FROM orvex.starts WHERE tenant=t AND request_key=k
    AND process=p AND version=v AND business_key=b AND variables=vars) THEN
   RAISE EXCEPTION 'conflicting request key' USING ERRCODE='23505';
 END IF;
END;
$$;
REVOKE ALL ON FUNCTION orvex.enqueue_start(text,text,bigint,text,jsonb) FROM PUBLIC;
COMMIT;
