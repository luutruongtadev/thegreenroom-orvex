package demo;

import static org.assertj.core.api.Assertions.*;

import io.orvex.spring.*;
import java.util.*;
import java.util.concurrent.*;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.autoconfigure.EnableAutoConfiguration;
import org.springframework.boot.test.context.SpringBootTest;
import org.springframework.context.annotation.Configuration;
import org.springframework.core.io.ClassPathResource;
import org.springframework.jdbc.core.JdbcTemplate;

@org.springframework.test.annotation.DirtiesContext
@SpringBootTest(
    classes = DrainTest.App.class,
    properties = {"orvex.workers=true", "orvex.poll-millis=100"})
class DrainTest {
  @Configuration
  @EnableAutoConfiguration
  static class App {
    final CountDownLatch started = new CountDownLatch(2), release = new CountDownLatch(1);

    @OrvexWorker(type = "charge", concurrency = 2)
    public void consume() throws InterruptedException {
      started.countDown();
      if (!release.await(15, TimeUnit.SECONDS)) throw new IllegalStateException("Timed out");
    }
  }

  @Autowired OrvexClient client;
  @Autowired OrvexWorkers workers;
  @Autowired JdbcTemplate db;
  @Autowired App app;

  @Test
  void drain() throws Exception {
    var dep = client.deploy(new ClassPathResource("order.bpmn"));
    var ids = new ArrayList<String>();
    for (int n = 0; n < 2; n++) {
      String k = UUID.randomUUID().toString();
      ids.add(client.start(k, dep.process(), dep.version(), k, Map.of()));
    }
    try {
      assertThat(app.started.await(10, TimeUnit.SECONDS)).isTrue();
      var stop = CompletableFuture.runAsync(workers::close);
      assertThatThrownBy(() -> stop.get(200, TimeUnit.MILLISECONDS))
          .isInstanceOf(TimeoutException.class);
      app.release.countDown();
      stop.get(10, TimeUnit.SECONDS);
      assertThat(workers.poll("charge")).isFalse();
      for (var id : ids)
        assertThat(
                db.queryForObject(
                    "select status from orvex_instances where tenant='spring' and id=?",
                    String.class,
                    id))
            .isEqualTo("completed");
    } finally {
      app.release.countDown();
    }
  }
}
