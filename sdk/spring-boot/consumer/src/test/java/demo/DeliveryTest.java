package demo;

import static org.assertj.core.api.Assertions.*;

import io.orvex.spring.*;
import java.util.*;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.autoconfigure.EnableAutoConfiguration;
import org.springframework.boot.test.context.SpringBootTest;
import org.springframework.context.annotation.Configuration;
import org.springframework.core.io.ClassPathResource;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.transaction.support.TransactionTemplate;

@org.springframework.test.annotation.DirtiesContext
@SpringBootTest(classes = DeliveryTest.App.class)
class DeliveryTest {
  @Configuration
  @EnableAutoConfiguration
  static class App {
    @Autowired JdbcTemplate db;

    record Charge(int amount) {}

    @OrvexWorker(type = "charge")
    public Map<String, Object> charge(
        Charge dto, @OrvexVariable("amount") int amount, OrvexJob job) {
      db.update("insert into charges values(?,?)", job.key(), amount);
      // Fault injection in the disposable engine DB only. Invalidate this lease at commit.
      if (amount == 43)
        db.update(
            "update orvex_waits set expires=now()-interval '1 second' where tenant='spring' and"
                + " id=?",
            job.instanceId());
      if (dto.amount() != amount) throw new IllegalStateException();
      return Map.of("paid", true);
    }
  }

  @Autowired OrvexClient client;
  @Autowired OrvexOutbox outbox;
  @Autowired OrvexWorkers workers;
  @Autowired JdbcTemplate db;
  @Autowired TransactionTemplate tx;

  @Test
  void delivery() throws Exception {
    db.execute("create table if not exists charges(job text, amount integer)");
    var d =
        client.deploy(new ClassPathResource("order.bpmn"), Map.of("amount", "int", "paid", "bool"));
    String k = UUID.randomUUID().toString();
    var input = Map.of("amount", 42);
    Runnable send = () -> outbox.enqueue(k, d.process(), d.version(), k, input);
    assertThatThrownBy(send::run).isInstanceOf(IllegalStateException.class);
    tx.executeWithoutResult(
        status -> {
          send.run();
          status.setRollbackOnly();
        });
    assertThat(
            db.queryForObject(
                "select count(*) from orvex.starts where request_key=?", Integer.class, k))
        .isZero();
    tx.executeWithoutResult(
        status -> {
          send.run();
          send.run();
        });
    // Simulate loss of the HTTP acknowledgement before the publisher persists SENT.
    String id = client.start(k, d.process(), d.version(), k, input);
    while (outbox.status(k).state().equals("PENDING")) assertThat(outbox.publishOne()).isTrue();
    assertThat(outbox.status(k).instanceId()).isEqualTo(id);
    assertThat(outbox.status(k).state()).isEqualTo("SENT");
    assertThatThrownBy(() -> client.start(k, d.process(), d.version(), k, Map.of("amount", 43)))
        .isInstanceOfSatisfying(
            OrvexClient.Rejected.class, e -> assertThat(e.status).isEqualTo(409));
    assertThat(workers.poll("charge")).isTrue();
    assertThat(
            db.queryForObject(
                "select status from orvex_instances where tenant='spring' and id=?",
                String.class,
                id))
        .isEqualTo("completed");
    assertThat(
            db.queryForObject(
                "select count(*) from charges where job=? and amount=42",
                Integer.class,
                "spring/" + id + "/Charge"))
        .isOne();
    String second =
        client.start(k + "again", d.process(), d.version(), k + "again", Map.of("amount", 43));
    assertThatThrownBy(() -> workers.poll("charge"))
        .isInstanceOfSatisfying(
            OrvexClient.Rejected.class, e -> assertThat(e.status).isEqualTo(409));
    org.awaitility.Awaitility.await()
        .atMost(java.time.Duration.ofSeconds(12))
        .until(() -> workers.poll("charge"));
    assertThat(
            db.queryForObject(
                "select status from orvex_instances where tenant='spring' and id=?",
                String.class,
                second))
        .isEqualTo("completed");
    assertThat(
            db.queryForObject(
                "select count(*) from charges where job=? and amount=43",
                Integer.class,
                "spring/" + second + "/Charge"))
        .isOne();
    tx.executeWithoutResult(s -> outbox.enqueue(k + "bad", d.process(), d.version(), k, input));
    assertThat(outbox.publishOne()).isTrue();
    assertThat(outbox.status(k + "bad").state()).isEqualTo("DEAD");
    assertThat(outbox.replay(k + "bad")).isTrue();
    assertThat(outbox.publishOne()).isTrue();
    assertThat(outbox.status(k + "bad").lastError()).isEqualTo("HTTP 409");
  }

  @Test
  void sqlGateway() throws Exception {
    db.execute(
        new ClassPathResource("orvex-gateway.sql")
            .getContentAsString(java.nio.charset.StandardCharsets.UTF_8));
    String key = UUID.randomUUID().toString();
    tx.executeWithoutResult(
        status -> {
          db.update("INSERT INTO orvex.producers VALUES(session_user,'producer')");
          for (int i = 0; i < 2; i++)
            db.queryForList("SELECT orvex.enqueue_start(?, 'Order', 1,'b','{}')", key);
          assertThat(
                  db.queryForObject(
                      "select tenant from orvex.starts where request_key=?", String.class, key))
              .isEqualTo("producer");
          status.setRollbackOnly();
        });
  }

  @Test
  void abandonedPublisher() {
    String key = UUID.randomUUID().toString();
    tx.executeWithoutResult(s -> outbox.enqueue(key, "Unavailable", 10, key, Map.of()));
    db.update(
        "update orvex.starts set state='PROCESSING',owner=?::uuid,available=now()+interval '1"
            + " minute' where request_key=?",
        key,
        key);
    assertThat(outbox.publishOne()).isFalse();
    db.update(
        "update orvex.starts set available=now()-interval '1 minute' where request_key=?", key);
    assertThat(outbox.publishOne()).isTrue();
    assertThat(outbox.status(key).state()).isEqualTo("DEAD");
  }
}
