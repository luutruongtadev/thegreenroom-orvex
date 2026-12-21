package io.orvex.spring;

import com.fasterxml.jackson.databind.*;
import com.fasterxml.jackson.databind.node.ObjectNode;
import java.io.*;
import java.net.URI;
import java.net.http.*;
import java.time.Duration;
import java.util.Map;
import org.springframework.core.io.Resource;

/** Synchronous tenant-scoped REST client. No automatic redirect or implicit retry. */
public final class OrvexClient {
  final ObjectMapper json;
  private final URI base;
  private final String token;
  private final OrvexTransport transport;
  private final HttpClient http =
      HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(3)).build();

  public OrvexClient(OrvexProperties p, ObjectMapper mapper) {
    this(p, mapper, (request, attempt) -> attempt.get());
  }

  public OrvexClient(OrvexProperties p, ObjectMapper mapper, OrvexTransport transport) {
    this.transport = transport;
    json = mapper.copy().enable(DeserializationFeature.USE_BIG_DECIMAL_FOR_FLOATS);
    base = p.url().resolve("/api/v1/tenants/" + p.tenant() + "/");
    token = p.token();
  }

  public static final class Rejected extends RuntimeException {
    public final int status;

    Rejected(int status) {
      super("Orvex HTTP " + status);
      this.status = status;
    }
  }

  JsonNode post(String route, Object body) {
    try {
      var request =
          HttpRequest.newBuilder(base.resolve(route))
              .timeout(Duration.ofSeconds(10))
              .header("Content-Type", "application/json")
              .POST(HttpRequest.BodyPublishers.ofByteArray(json.writeValueAsBytes(body)));
      if (!token.isBlank()) request.header("Authorization", "Bearer " + token);
      return transport.send(request, () -> send(request.build()));
    } catch (IOException e) {
      throw new UncheckedIOException(e);
    }
  }

  private JsonNode send(HttpRequest request) {
    try {
      var response = http.send(request, HttpResponse.BodyHandlers.ofByteArray());
      if (response.statusCode() != 200) throw new Rejected(response.statusCode());
      return json.readTree(response.body());
    } catch (IOException ex) {
      throw new UncheckedIOException(ex);
    } catch (InterruptedException ex) {
      Thread.currentThread().interrupt();
      throw new IllegalStateException(ex);
    }
  }

  public record Deployment(String process, long version) {}

  public Deployment deploy(Resource file) throws IOException {
    return deploy(file, Map.of());
  }

  public Deployment deploy(Resource file, Map<String, String> types) throws IOException {
    String name = file.getFilename();
    var result =
        post(
            "definitions",
            Map.of(
                "Types",
                types,
                "Format",
                name.substring(name.lastIndexOf('.')),
                "Source",
                file.getContentAsString(java.nio.charset.StandardCharsets.UTF_8)));
    return new Deployment(result.required("Process").asText(), result.required("Version").asLong());
  }

  public String start(
      String key, String process, long version, String businessKey, Object variables) {
    return post(
            "commands/start",
            Map.of(
                "IdempotencyKey",
                key,
                "Process",
                process,
                "Version",
                version,
                "BusinessKey",
                businessKey,
                "Variables",
                variables))
        .required("id")
        .asText();
  }

  JsonNode claim(String type) {
    return post("jobs/activate", Map.of("worker", type)).path(0);
  }

  void finish(JsonNode job, String action, JsonNode output) {
    String id = job.required("ID").asText();
    if (!id.matches("[0-9a-f]{32}")) throw new IllegalArgumentException("Invalid instance");
    ObjectNode body = json.createObjectNode();
    for (String k : new String[] {"Step", "Revision", "Lease"}) body.set(k, job.required(k));
    if (output != null) body.set("output", output);
    if (action.equals("error")) {
      body.remove("output");
      body.setAll((ObjectNode) output);
    }
    if (action.equals("fail")) body.put("reason", "Spring worker transaction failed");
    post("instances/" + id + "/" + action, body);
  }
}
