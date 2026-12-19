package io.orvex.spring;

import java.lang.annotation.*;

/**
 * Start a pinned workflow in the local transaction. Expressions can read #result and #p0, #p1 ...
 */
@Retention(RetentionPolicy.RUNTIME)
@Target(ElementType.METHOD)
public @interface OrvexProcess {
  String process();

  long version() default 0;

  String businessKey() default "#result.id";

  String variables() default "#result";

  String requestKey() default "";
}
