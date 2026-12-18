package io.orvex.spring;

import com.fasterxml.jackson.databind.*;
import java.io.*;
import java.nio.file.*;
import java.util.*;
import java.util.concurrent.TimeUnit;
import org.junit.jupiter.api.Assertions;

/** Replays from the beginning with deterministic mocks on each assertion. No DB or worker. */
public final class OrvexScenario {
  private final ObjectMapper json = new ObjectMapper();
  private final Map<String, String> types = new LinkedHashMap<>();
  private final Map<String, Object> inputs = new LinkedHashMap<>(), mocks = new LinkedHashMap<>();
  private Path model;
  private String waiting;

  public OrvexScenario start(Path file) {
    model = file.toAbsolutePath();
    types.clear();
    inputs.clear();
    mocks.clear();
    waiting = null;
    return this;
  }

  public OrvexScenario type(String name, String type) {
    types.put(name, type);
    return this;
  }

  public OrvexScenario variable(String name, Object value) {
    if (!types.containsKey(name))
      type(
          name,
          value instanceof Boolean
              ? "bool"
              : value instanceof Number
                  ? "int"
                  : value instanceof String
                      ? "string"
                      : value instanceof List ? "array" : "object");
    inputs.put(name, value);
    return this;
  }

  public OrvexScenario mock(String name, Object output, long seconds) {
    mocks.put(name, Map.of("output", output, "seconds", seconds));
    return this;
  }

  public OrvexScenario assertWaitingAt(String step) {
    var trace = run(step);
    Assertions.assertEquals(step, trace.path("Waiting").path(0).asText(), trace::toString);
    waiting = step;
    return this;
  }

  public OrvexScenario complete(String step) {
    return complete(step, Map.of());
  }

  public OrvexScenario complete(String step, Object output) {
    Assertions.assertEquals(waiting, step, "assertWaitingAt first");
    waiting = null;
    return mock(step, output, 0);
  }

  public OrvexScenario assertCompleted() {
    Assertions.assertNull(waiting, "Complete the stopped task first");
    var trace = run(null);
    Assertions.assertTrue(
        trace.path("Waiting").isEmpty()
            && trace.path("Incident").asText("").isBlank()
            && java.util.stream.StreamSupport.stream(trace.path("Executions").spliterator(), false)
                .anyMatch(e -> e.path("Kind").asText().equals("endEvent")),
        trace::toString);
    return this;
  }

  public OrvexScenario assertVariable(String name, Object expected) {
    Assertions.assertEquals(json.valueToTree(expected), run(waiting).path("Variables").path(name));
    return this;
  }

  private JsonNode run(String stop) {
    Objects.requireNonNull(model, "start(model) first");
    var test = new LinkedHashMap<String, Object>();
    test.put("id", "scenario");
    test.put("variables", inputs);
    if (stop != null) test.put("stop", List.of(stop));
    try {
      var dir = Files.createTempDirectory("orvex-junit-");
      var suite = dir.resolve("suite.json");
      var out = dir.resolve("trace.json");
      var err = dir.resolve("error");
      try {
        json.writeValue(
            suite.toFile(), Map.of("types", types, "cases", List.of(test), "mocks", mocks));
        String binary =
            System.getProperty("orvex.cli", System.getenv().getOrDefault("ORVEX_CLI", "orvex"));
        var child =
            new ProcessBuilder(binary, "run", model.toString(), suite.toString())
                .redirectOutput(out.toFile())
                .redirectError(err.toFile())
                .start();
        try {
          if (!child.waitFor(30, TimeUnit.SECONDS)) throw new AssertionError("Orvex timeout");
          if (child.exitValue() != 0) throw new AssertionError(Files.readString(err));
          return json.readTree(out.toFile()).required("scenario");
        } finally {
          if (child.isAlive()) child.destroyForcibly();
        }
      } finally {
        for (var file : List.of(suite, out, err, dir)) Files.deleteIfExists(file);
      }
    } catch (InterruptedException e) {
      Thread.currentThread().interrupt();
      throw new AssertionError(e);
    } catch (IOException e) {
      throw new UncheckedIOException("Set ORVEX_CLI to the Orvex binary", e);
    }
  }
}
