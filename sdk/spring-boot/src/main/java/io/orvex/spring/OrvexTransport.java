package io.orvex.spring;

import com.fasterxml.jackson.databind.JsonNode;
import java.net.http.HttpRequest;
import java.util.function.Supplier;

/** Wrap one HTTP attempt. Never replay non-idempotent requests. */
@FunctionalInterface
public interface OrvexTransport {
  JsonNode send(HttpRequest.Builder request, Supplier<JsonNode> attempt);
}
