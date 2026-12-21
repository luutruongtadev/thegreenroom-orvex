package io.orvex.spring;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;
import java.util.Map;

/**
 * A BPMN error: an outcome the model handles with an error event, such as a refused card. Throw it
 * from an {@link OrvexWorker} method to roll back its transaction and leave the step by that event.
 * Any other exception is a failure and is retried.
 */
public class OrvexError extends RuntimeException {
  private final String code;
  private final transient Map<String, ?> variables;

  public OrvexError(String code, String message) {
    this(code, message, Map.of());
  }

  /** The error event may keep the variables, which must be safe to store in the instance. */
  public OrvexError(String code, String message, Map<String, ?> variables) {
    super(message);
    if (code == null || code.isBlank()) throw new IllegalArgumentException("Error code required");
    this.code = code;
    this.variables = Map.copyOf(variables);
  }

  public String code() {
    return code;
  }

  ObjectNode body(ObjectMapper json) {
    ObjectNode body = json.createObjectNode();
    body.put("errorCode", code);
    body.put("errorMessage", getMessage() == null ? "" : getMessage());
    body.set("output", json.valueToTree(variables));
    return body;
  }
}
