package io.orvex.spring;

import java.lang.annotation.*;
import org.junit.jupiter.api.extension.*;

/** Supply an independent OrvexScenario to each JUnit test method. */
@Retention(RetentionPolicy.RUNTIME)
@Target(ElementType.TYPE)
@ExtendWith(OrvexTest.Resolver.class)
public @interface OrvexTest {
  class Resolver implements ParameterResolver {
    public boolean supportsParameter(ParameterContext p, ExtensionContext c) {
      return p.getParameter().getType() == OrvexScenario.class;
    }

    public Object resolveParameter(ParameterContext p, ExtensionContext c) {
      return new OrvexScenario();
    }
  }
}
