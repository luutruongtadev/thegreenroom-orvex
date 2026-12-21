package io.orvex.spring;

import com.fasterxml.jackson.databind.JsonNode;
import io.github.resilience4j.circuitbreaker.CircuitBreaker;
import io.opentelemetry.api.OpenTelemetry;
import io.opentelemetry.api.trace.*;
import io.opentelemetry.context.Context;
import java.net.http.HttpRequest;
import java.util.function.Supplier;
import org.springframework.security.oauth2.client.*;

/** Register as an OrvexTransport bean with a service account and an application-owned breaker. */
public final class EnterpriseTransport implements OrvexTransport {
  private final OAuth2AuthorizedClientManager manager;
  private final String registration;
  private final OpenTelemetry otel;
  private final CircuitBreaker breaker;

  public EnterpriseTransport(
      OAuth2AuthorizedClientManager manager,
      String registration,
      OpenTelemetry otel,
      CircuitBreaker breaker) {
    this.manager = manager;
    this.registration = registration;
    this.otel = otel;
    this.breaker = breaker;
  }

  public JsonNode send(HttpRequest.Builder request, Supplier<JsonNode> attempt) {
    Span span =
        otel.getTracer("orvex.spring")
            .spanBuilder("orvex.request")
            .setSpanKind(SpanKind.CLIENT)
            .startSpan();
    try (var scope = span.makeCurrent()) {
      return breaker.executeSupplier(
          () -> {
            var client =
                manager.authorize(
                    OAuth2AuthorizeRequest.withClientRegistrationId(registration)
                        .principal("orvex-worker")
                        .build());
            if (client == null)
              throw new IllegalStateException("Orvex OAuth2 authorization unavailable");
            request.setHeader("Authorization", "Bearer " + client.getAccessToken().getTokenValue());
            otel.getPropagators()
                .getTextMapPropagator()
                .inject(
                    Context.current(),
                    request,
                    (builder, key, value) -> builder.setHeader(key, value));
            return attempt.get();
          });
    } catch (RuntimeException e) {
      span.setStatus(StatusCode.ERROR);
      throw e;
    } finally {
      span.end();
    }
  }
}
