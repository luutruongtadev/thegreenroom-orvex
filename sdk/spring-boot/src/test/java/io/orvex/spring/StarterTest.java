package io.orvex.spring;

import static org.assertj.core.api.Assertions.*;
import static org.mockito.Mockito.*;

import com.fasterxml.jackson.databind.ObjectMapper;
import javax.sql.DataSource;
import org.junit.jupiter.api.Test;
import org.springframework.boot.autoconfigure.AutoConfigurations;
import org.springframework.boot.test.context.runner.ApplicationContextRunner;
import org.springframework.jdbc.core.JdbcTemplate;

class StarterTest {
  private final ApplicationContextRunner context =
      new ApplicationContextRunner()
          .withConfiguration(AutoConfigurations.of(OrvexAutoConfiguration.class))
          .withBean(
              org.springframework.transaction.PlatformTransactionManager.class,
              () -> mock(org.springframework.transaction.PlatformTransactionManager.class))
          .withBean(ObjectMapper.class, () -> new ObjectMapper())
          .withBean(JdbcTemplate.class, () -> new JdbcTemplate(mock(DataSource.class)));

  @Test
  void disabledByDefault() {
    context.run(c -> assertThat(c).doesNotHaveBean(OrvexClient.class));
  }

  @Test
  void invalidTenant() {
    context
        .withPropertyValues(
            "orvex.enabled=true", "orvex.url=https://example.org", "orvex.tenant=../admin")
        .run(c -> assertThat(c).hasFailed());
  }

  @Test
  void configDoesNotExposeBearer() {
    context
        .withPropertyValues(
            "orvex.enabled=true",
            "orvex.url=https://example.org",
            "orvex.tenant=test",
            "orvex.token=privateValue",
            "orvex.publishing=false")
        .run(
            c -> {
              assertThat(c)
                  .hasSingleBean(OrvexClient.class)
                  .hasSingleBean(OrvexOutbox.class)
                  .hasSingleBean(OrvexWorkers.class);
              assertThat(c.getBean(OrvexProperties.class).toString())
                  .doesNotContain("privateValue");
            });
  }
}
