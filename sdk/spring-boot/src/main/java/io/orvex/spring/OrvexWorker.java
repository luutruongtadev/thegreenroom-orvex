package io.orvex.spring;

import java.lang.annotation.*;

@Retention(RetentionPolicy.RUNTIME)
@Target(ElementType.METHOD)
public @interface OrvexWorker {
  String type();

  int concurrency() default 1;
}
