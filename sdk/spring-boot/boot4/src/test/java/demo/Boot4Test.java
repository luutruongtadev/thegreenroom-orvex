package demo;

import static org.assertj.core.api.Assertions.*;

import io.orvex.spring.*;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.autoconfigure.EnableAutoConfiguration;
import org.springframework.boot.test.context.SpringBootTest;
import org.springframework.context.annotation.*;

@SpringBootTest(
    classes = Boot4Test.App.class,
    properties = {
      "spring.datasource.url=${TEST_JDBC:jdbc:postgresql://127.0.0.1:55441/postgres}",
      "spring.datasource.username=postgres",
      "spring.datasource.password=${TEST_PASSWORD:}",
      "spring.sql.init.mode=always",
      "spring.sql.init.schema-locations=classpath:orvex.sql",
      "orvex.enabled=true",
      "orvex.url=http://127.0.0.1:18788",
      "orvex.tenant=boot4",
      "orvex.publishing=false",
      "orvex.workers=false"
    })
class Boot4Test {
  @Configuration
  @EnableAutoConfiguration
  static class App {
    @Bean
    com.fasterxml.jackson.databind.ObjectMapper mapper() {
      return new com.fasterxml.jackson.databind.ObjectMapper();
    }

    @Bean
    Service service() {
      return new Service();
    }
  }

  static class Service {
    @OrvexProcess(process = "Four", version = 1, businessKey = "#p0")
    public java.util.Map<String, Integer> save(String key) {
      return java.util.Map.of("amount", 5);
    }
  }

  @Autowired Service service;
  @Autowired OrvexOutbox outbox;

  @Test
  void start() {
    String key = java.util.UUID.randomUUID().toString();
    service.save(key);
    assertThat(outbox.status("Four/" + key).state()).isEqualTo("PENDING");
  }
}
