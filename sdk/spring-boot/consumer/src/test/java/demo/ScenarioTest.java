package demo;

import static org.junit.jupiter.api.Assertions.*;

import io.orvex.spring.*;
import java.nio.file.Path;
import java.util.Map;
import org.junit.jupiter.api.Test;

@OrvexTest
class ScenarioTest {
  @Test
  void approval(OrvexScenario flow) {
    var file = Path.of("../../../examples/verify/camunda7/mapped.bpmn");
    flow.start(file)
        .variable("amount", 25000000)
        .assertWaitingAt("Manager")
        .complete("Manager")
        .assertCompleted();
    flow.start(Path.of("src/test/resources/order.bpmn"))
        .variable("amount", 42)
        .type("paid", "bool")
        .mock("charge", Map.of("paid", true), 2)
        .assertCompleted()
        .assertVariable("paid", true);
    assertThrows(
        AssertionError.class,
        () -> flow.start(file).variable("amount", 1).assertWaitingAt("Manager"));
  }
}
