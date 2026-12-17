-- Compare these fingerprints in quiescent source and restored databases.
SELECT 'definitions', count(*), md5(string_agg(md5(to_jsonb(t)::text), '' ORDER BY version)) FROM orvex_definitions t
UNION ALL SELECT 'instances', count(*), md5(string_agg(md5(to_jsonb(t)::text), '' ORDER BY tenant,id)) FROM orvex_instances t
UNION ALL SELECT 'history', count(*), md5(string_agg(md5(to_jsonb(t)::text), '' ORDER BY tenant,id,revision)) FROM orvex_history t
UNION ALL SELECT 'outbox', count(*), md5(string_agg(md5(to_jsonb(t)::text), '' ORDER BY event_id)) FROM orvex_outbox t
UNION ALL SELECT 'leases', count(*), md5(string_agg(md5(to_jsonb(t)::text), '' ORDER BY to_jsonb(t)::text)) FROM orvex_lease_audit t;
