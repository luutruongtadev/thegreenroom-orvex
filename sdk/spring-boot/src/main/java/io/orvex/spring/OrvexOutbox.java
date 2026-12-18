package io.orvex.spring;

import java.util.UUID;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.transaction.support.TransactionSynchronizationManager;

/** PostgreSQL outbox, scoped to one tenant. Enqueue inside the business transaction. */
public final class OrvexOutbox {
  private final JdbcTemplate db;
  private final OrvexClient client;
  private final String tenant;
  private final int limit;

  OrvexOutbox(JdbcTemplate db, OrvexClient client, OrvexProperties p) {
    this.db = db;
    this.client = client;
    tenant = p.tenant();
    limit = p.maxAttempts();
  }

  void requireTransaction() {
    if (!TransactionSynchronizationManager.isActualTransactionActive()
        || !TransactionSynchronizationManager.hasResource(db.getDataSource()))
      throw new IllegalStateException("Business transaction required on the Orvex DataSource");
  }

  public void enqueue(
      String key, String process, long version, String businessKey, Object variables) {
    requireTransaction();
    String json = client.json.valueToTree(variables).toString();
    int n =
        db.update(
            """
INSERT INTO orvex.starts(tenant,request_key,process,version,business_key,variables)
VALUES(?,?,?,?,?,?::jsonb) ON CONFLICT(tenant,request_key) DO UPDATE SET request_key=excluded.request_key
WHERE (starts.process,starts.version,starts.business_key,starts.variables)=
(excluded.process,excluded.version,excluded.business_key,excluded.variables)
""",
            tenant,
            key,
            process,
            version,
            businessKey,
            json);
    if (n != 1) throw new IllegalArgumentException("Conflicting Orvex request key");
  }

  public boolean replay(String key) {
    return db.update(
            "UPDATE orvex.starts SET state='PENDING',available=now(),attempts=0,last_error=NULL"
                + " WHERE tenant=? AND request_key=? AND state='DEAD'",
            tenant,
            key)
        == 1;
  }

  public record Receipt(String state, int attempts, String instanceId, String lastError) {}

  public Receipt status(String key) {
    return db.queryForObject(
        "SELECT state,attempts,instance_id,last_error FROM orvex.starts WHERE tenant=? AND"
            + " request_key=?",
        (r, n) -> new Receipt(r.getString(1), r.getInt(2), r.getString(3), r.getString(4)),
        tenant,
        key);
  }

  record Entry(
      String key, String process, long version, String business, String variables, int attempts) {}

  /** Publish at most one command. A crashed owner can be replaced after 30 seconds. */
  public boolean publishOne() {
    if (TransactionSynchronizationManager.isActualTransactionActive())
      throw new IllegalStateException("Publish outside a transaction");
    UUID owner = UUID.randomUUID();
    var entries =
        db.query(
            """
UPDATE orvex.starts SET owner=?,state='PROCESSING',available=now()+interval '30 seconds',attempts=attempts+1
WHERE tenant=? AND request_key=(SELECT request_key FROM orvex.starts WHERE tenant=?
AND state IN ('PENDING','PROCESSING') AND available<=now() ORDER BY available,request_key LIMIT 1 FOR UPDATE SKIP LOCKED)
RETURNING request_key,process,version,business_key,variables,attempts
""",
            (r, n) ->
                new Entry(
                    r.getString(1),
                    r.getString(2),
                    r.getLong(3),
                    r.getString(4),
                    r.getString(5),
                    r.getInt(6)),
            owner,
            tenant,
            tenant);
    if (entries.isEmpty()) return false;
    var entry = entries.get(0);
    String id;
    try {
      id =
          client.start(
              entry.key,
              entry.process,
              entry.version,
              entry.business,
              client.json.readTree(entry.variables));
    } catch (Exception failure) {
      int code = failure instanceof OrvexClient.Rejected rejection ? rejection.status : 0;
      boolean dead =
          entry.attempts >= limit || (code >= 400 && code < 500 && code != 429 && code != 408);
      db.update(
          """
UPDATE orvex.starts SET owner=NULL,state=?,last_error=?,available=now()+?*interval '1 second'
WHERE tenant=? AND request_key=? AND owner=?
""",
          dead ? "DEAD" : "PENDING",
          code == 0 ? "transport or serialization" : "HTTP " + code,
          1 << Math.min(8, entry.attempts - 1),
          tenant,
          entry.key,
          owner);
      return true;
    }
    db.update(
        "UPDATE orvex.starts SET state='SENT',instance_id=?,owner=NULL,last_error=NULL WHERE"
            + " tenant=? AND request_key=? AND owner=?",
        id,
        tenant,
        entry.key,
        owner);
    return true;
  }
}
