package io.orvex.spring;

import com.fasterxml.jackson.databind.ObjectMapper;
import io.micrometer.core.instrument.binder.MeterBinder;
import org.springframework.beans.factory.config.ConfigurableListableBeanFactory;
import org.springframework.boot.autoconfigure.*;
import org.springframework.boot.autoconfigure.condition.*;
import org.springframework.boot.autoconfigure.jdbc.*;
import org.springframework.boot.context.properties.EnableConfigurationProperties;
import org.springframework.context.annotation.*;
import org.springframework.core.io.ResourceLoader;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.jdbc.datasource.DataSourceTransactionManager;
import org.springframework.transaction.support.TransactionTemplate;

@AutoConfiguration(after = JdbcTemplateAutoConfiguration.class)
@ConditionalOnProperty(prefix = "orvex", name = "enabled", havingValue = "true")
@EnableConfigurationProperties(OrvexProperties.class)
public class OrvexAutoConfiguration {
  @Bean
  @ConditionalOnMissingBean
  OrvexClient orvexClient(OrvexProperties p, ObjectMapper mapper) {
    return new OrvexClient(p, mapper);
  }

  @Bean
  OrvexOutbox orvexOutbox(JdbcTemplate db, OrvexClient client, OrvexProperties p) {
    return new OrvexOutbox(db, client, p);
  }

  @Bean
  @org.springframework.boot.sql.init.dependency.DependsOnDatabaseInitialization
  OrvexWorkers orvexWorkers(
      OrvexClient client,
      JdbcTemplate db,
      ConfigurableListableBeanFactory beans,
      OrvexProperties properties,
      OrvexOutbox outbox,
      ResourceLoader resources)
      throws java.io.IOException {
    for (String path : properties.deploy()) {
      if (!path.startsWith("classpath:"))
        throw new IllegalArgumentException("Use classpath resources for deployment");
      client.deploy(resources.getResource(path));
    }
    return new OrvexWorkers(
        client,
        db,
        new TransactionTemplate(new DataSourceTransactionManager(db.getDataSource())),
        beans,
        properties,
        outbox);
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
