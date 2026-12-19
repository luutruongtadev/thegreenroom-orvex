package io.orvex.spring;

import com.fasterxml.jackson.databind.ObjectMapper;
import io.micrometer.core.instrument.binder.MeterBinder;
import org.springframework.beans.factory.config.ConfigurableListableBeanFactory;
import org.springframework.boot.autoconfigure.*;
import org.springframework.boot.autoconfigure.condition.*;
import org.springframework.boot.context.properties.EnableConfigurationProperties;
import org.springframework.context.annotation.*;
import org.springframework.core.io.ResourceLoader;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.transaction.PlatformTransactionManager;
import org.springframework.transaction.support.TransactionTemplate;

@AutoConfiguration(
    afterName = {
      "org.springframework.boot.autoconfigure.jdbc.JdbcTemplateAutoConfiguration",
      "org.springframework.boot.jdbc.autoconfigure.JdbcTemplateAutoConfiguration"
    })
@ConditionalOnProperty(prefix = "orvex", name = "enabled", havingValue = "true")
@EnableConfigurationProperties(OrvexProperties.class)
public class OrvexAutoConfiguration {
  @Bean
  @ConditionalOnProperty(prefix = "orvex", name = "local-binary")
  LocalEngine localEngine(
      OrvexProperties p,
      @org.springframework.beans.factory.annotation.Value("${orvex.local-binary}")
          java.nio.file.Path file)
      throws Exception {
    return new LocalEngine(p, file);
  }

  @Bean
  @ConditionalOnMissingBean
  OrvexClient orvexClient(
      OrvexProperties p,
      ObjectMapper mapper,
      java.util.Optional<LocalEngine> local,
      java.util.Optional<OrvexTransport> transport) {
    return new OrvexClient(p, mapper, transport.orElse((request, attempt) -> attempt.get()));
  }

  @Bean
  OrvexOutbox orvexOutbox(JdbcTemplate db, OrvexClient client, OrvexProperties p) {
    return new OrvexOutbox(db, client, p);
  }

  @Bean
  ProcessAdvice orvexProcessAdvice(
      PlatformTransactionManager manager, OrvexOutbox outbox, OrvexProperties p) {
    return new ProcessAdvice(manager, outbox, p);
  }

  @Bean
  @org.springframework.boot.sql.init.dependency.DependsOnDatabaseInitialization
  OrvexWorkers orvexWorkers(
      OrvexClient client,
      JdbcTemplate db,
      ConfigurableListableBeanFactory beans,
      OrvexProperties properties,
      OrvexOutbox outbox,
      PlatformTransactionManager manager,
      ResourceLoader resources)
      throws java.io.IOException {
    for (String path : properties.deploy()) {
      if (!path.startsWith("classpath:"))
        throw new IllegalArgumentException("Use classpath resources for deployment");
      client.deploy(resources.getResource(path), properties.types());
    }
    return new OrvexWorkers(
        client, db, new TransactionTemplate(manager), beans, properties, outbox);
  }

  @Configuration(proxyBeanMethods = false)
  @ConditionalOnClass(org.springframework.boot.actuate.health.HealthIndicator.class)
  static class Health {
    @Bean
    org.springframework.boot.actuate.health.HealthIndicator orvexOutboxHealthIndicator(
        JdbcTemplate db, OrvexProperties p) {
      return () -> {
        var dead =
            db.queryForObject(
                "SELECT count(*) FROM orvex.starts WHERE tenant=? AND state='DEAD'",
                Long.class,
                p.tenant());
        return (dead > 0
                ? org.springframework.boot.actuate.health.Health.down()
                : org.springframework.boot.actuate.health.Health.up())
            .withDetail("dead", dead)
            .build();
      };
    }
  }

  @Configuration(proxyBeanMethods = false)
  @ConditionalOnClass(MeterBinder.class)
  static class Metrics {
    @Bean
    MeterBinder orvexMeters(JdbcTemplate db, OrvexProperties p) {
      return registry -> {
        for (String state : new String[] {"PENDING", "PROCESSING", "DEAD", "SENT"})
          io.micrometer.core.instrument.Gauge.builder(
                  "orvex.outbox",
                  db,
                  j ->
                      j.queryForObject(
                          "SELECT count(*) FROM orvex.starts WHERE tenant=? AND state=?",
                          Long.class,
                          p.tenant(),
                          state))
              .tag("state", state)
              .register(registry);
      };
    }
  }
}
