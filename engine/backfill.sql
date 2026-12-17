-- Older nodes may still create legacy snapshots during rolling upgrades.
INSERT INTO orvex_tenants(id,name) SELECT DISTINCT tenant,tenant FROM orvex_definitions ON CONFLICT DO NOTHING;
INSERT INTO orvex_waits(tenant,id,step,revision,status,worker,due,lease,expires)
 SELECT tenant,id,snapshot->>'Step',revision,status,worker,due,lease,expires
 FROM orvex_instances WHERE status NOT IN ('completed','cancelled') AND NOT snapshot ? 'Waits'
 ON CONFLICT DO NOTHING;
