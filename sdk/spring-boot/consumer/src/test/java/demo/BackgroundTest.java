package demo;

import static org.assertj.core.api.Assertions.*;
import static org.awaitility.Awaitility.await;

import io.orvex.spring.*;
import java.time.Duration;
import java.util.*;
import java.util.concurrent.atomic.AtomicInteger;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.autoconfigure.EnableAutoConfiguration;
import org.springframework.boot.test.context.SpringBootTest;
import org.springframework.context.annotation.Configuration;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.transaction.support.TransactionTemplate;

@org.springframework.test.annotation.DirtiesContext
@SpringBootTest(
    classes = BackgroundTest.App.class,
    properties = {
      "orvex.workers=true",
      "orvex.publishing=true",
      "orvex.poll-millis=150",
      "orvex.deploy[0]=classpath:order.bpmn",
      "orvex.types.amount=int",
      "orvex.types.paid=bool"
    })
class BackgroundTest {
  @Configuration
  @EnableAutoConfiguration
  static class App {
    @Autowired JdbcTemplate db;
    final AtomicInteger calls = new AtomicInteger();

    @OrvexWorker(type = "charge")
    public Map<String, Boolean> charge(OrvexJob job) {
      db.update("insert into effects values(?)", job.businessKey());
      if (calls.incrementAndGet() == 1) throw new IllegalStateException("fail once and roll back");
      await()
          .atMost(Duration.ofSeconds(20))
          .until(
              () ->
                  db.queryForObject(
                          "select count(*) from orvex_lease_audit where tenant='spring' and id=?"
                              + " and action='heartbeat'",
                          Integer.class,
                          job.instanceId())
                      > 0);
      return Map.of("paid", true);
    }
  }

  @Autowired JdbcTemplate db;
  @Autowired TransactionTemplate tx;
  @Autowired OrvexOutbox outbox;
  @Autowired App app;

  @Test
  void background() {
    db.execute("create table if not exists effects(order_key text)");
    long version =
        db.queryForObject(
            "select max(version) from orvex_definitions where tenant='spring' and process='Order'",
            Long.class);
    String key = UUID.randomUUID().toString();
    tx.executeWithoutResult(s -> outbox.enqueue(key, "Order", version, key, Map.of("amount", 44)));
    await()
        .atMost(Duration.ofSeconds(40))
        .until(
            () ->
                db.queryForObject(
                        "select count(*) from orvex_instances where tenant='spring' and"
                            + " business_key=? and status='completed'",
                        Integer.class,
                        key)
                    == 1);
    assertThat(outbox.status(key).state()).isEqualTo("SENT");
    assertThat(app.calls.get()).isEqualTo(2);
    assertThat(
            db.queryForObject("select count(*) from effects where order_key=?", Integer.class, key))
        .isOne();
  }
}
