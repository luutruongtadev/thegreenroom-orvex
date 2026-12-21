package io.orvex.spring;

import static org.assertj.core.api.Assertions.*;
import static org.mockito.Mockito.*;

import io.github.resilience4j.circuitbreaker.CircuitBreaker;
import io.opentelemetry.api.OpenTelemetry;
import java.net.*;
import java.net.http.*;
import java.time.Instant;
import liquibase.integration.spring.SpringLiquibase;
import org.flywaydb.core.Flyway;
import org.junit.jupiter.api.Test;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.jdbc.datasource.DriverManagerDataSource;
import org.springframework.security.oauth2.client.*;
import org.springframework.security.oauth2.core.*;
import org.testcontainers.containers.PostgreSQLContainer;

class IntegrationTest {
  @Test
  void rotatedTokensAndBreaker() {
    var manager = mock(OAuth2AuthorizedClientManager.class);
    var client = mock(OAuth2AuthorizedClient.class);
    when(manager.authorize(any())).thenReturn(client);
    var now = Instant.now();
    when(client.getAccessToken())
        .thenReturn(
            new OAuth2AccessToken(
                OAuth2AccessToken.TokenType.BEARER, "first", now, now.plusSeconds(60)),
            new OAuth2AccessToken(
                OAuth2AccessToken.TokenType.BEARER, "next", now, now.plusSeconds(60)));
    var breaker = CircuitBreaker.ofDefaults("orvex");
    var transport = new EnterpriseTransport(manager, "test", OpenTelemetry.noop(), breaker);
    var req = HttpRequest.newBuilder(URI.create("https://example.org"));
    for (String token : new String[] {"first", "next"}) {
      transport.send(
          req,
          () -> {
            assertThat(req.build().headers().firstValue("Authorization"))
                .contains("Bearer " + token);
            return null;
          });
    }
    breaker.transitionToOpenState();
    assertThatThrownBy(() -> transport.send(req, () -> null))
        .isInstanceOf(io.github.resilience4j.circuitbreaker.CallNotPermittedException.class);
    verify(manager, times(2)).authorize(any());
  }

  @Test
  void migrations() throws Exception {
    if (System.getenv("TEST_JDBC") != null) {
      migrate(
          System.getenv("TEST_JDBC"),
          "postgres",
          System.getenv().getOrDefault("TEST_PASSWORD", ""));
    } else {
      try (var db = new PostgreSQLContainer<>("postgres:17-alpine")) {
        db.start();
        migrate(db.getJdbcUrl(), db.getUsername(), db.getPassword());
      }
    }
  }

  void migrate(String url, String user, String password) throws Exception {
    var ds = new DriverManagerDataSource(url, user, password);
    var jdbc = new JdbcTemplate(ds);
    var flyway =
        Flyway.configure()
            .dataSource(ds)
            .locations("classpath:orvex/flyway")
            .defaultSchema("spring_flyway")
            .load();
    flyway.migrate();
    flyway.migrate();
    assertThat(jdbc.queryForObject("select count(*) from orvex.starts", Long.class))
        .isNotNegative();
    var lb = new SpringLiquibase();
    lb.setDataSource(ds);
    lb.setChangeLog("classpath:orvex/liquibase/master.yaml");
    lb.afterPropertiesSet();
    lb.afterPropertiesSet();
    assertThat(jdbc.queryForObject("select count(*) from orvex.inbox", Long.class)).isNotNegative();
  }
}
