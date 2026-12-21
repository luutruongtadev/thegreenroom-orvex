package io.orvex.spring;

import org.aspectj.lang.ProceedingJoinPoint;
import org.aspectj.lang.annotation.*;
import org.aspectj.lang.reflect.MethodSignature;
import org.springframework.core.annotation.Order;
import org.springframework.expression.spel.standard.SpelExpressionParser;
import org.springframework.expression.spel.support.SimpleEvaluationContext;
import org.springframework.transaction.PlatformTransactionManager;
import org.springframework.transaction.annotation.*;
import org.springframework.transaction.support.DefaultTransactionDefinition;

@Aspect
@Order(-100)
final class ProcessAdvice {
  private final PlatformTransactionManager manager;
  private final OrvexOutbox outbox;
  private final OrvexProperties settings;
  private final SpelExpressionParser parser = new SpelExpressionParser();

  ProcessAdvice(PlatformTransactionManager manager, OrvexOutbox outbox, OrvexProperties settings) {
    this.manager = manager;
    this.outbox = outbox;
    this.settings = settings;
  }

  @Around("@annotation(process)")
  public Object enqueue(ProceedingJoinPoint call, OrvexProcess process) throws Throwable {
    long version =
        process.version() == 0
            ? settings.versions().getOrDefault(process.process(), 0L)
            : process.version();
    if (version <= 0) throw new IllegalArgumentException("Pin a version for " + process.process());
    var attrs =
        new AnnotationTransactionAttributeSource()
            .getTransactionAttribute(
                ((MethodSignature) call.getSignature()).getMethod(), call.getTarget().getClass());
    if (attrs != null
        && (attrs.getPropagationBehavior() != 0
            || attrs.isReadOnly()
            || attrs.getQualifier() != null && !attrs.getQualifier().isBlank()))
      throw new IllegalStateException(
          "OrvexProcess requires the default writable REQUIRED transaction");
    var status = manager.getTransaction(attrs == null ? new DefaultTransactionDefinition() : attrs);
    Object result;
    try {
      outbox.requireTransaction();
      result = call.proceed();
      var context = SimpleEvaluationContext.forReadOnlyDataBinding().build();
      context.setVariable("result", result);
      for (int i = 0; i < call.getArgs().length; i++)
        context.setVariable("p" + i, call.getArgs()[i]);
      String key = parser.parseExpression(process.businessKey()).getValue(context, String.class);
      if (key == null || key.isBlank()) throw new IllegalArgumentException("Missing business key");
      String request =
          process.requestKey().isBlank()
              ? process.process() + "/" + key
              : parser.parseExpression(process.requestKey()).getValue(context, String.class);
      Object vars = parser.parseExpression(process.variables()).getValue(context);
      outbox.enqueue(request, process.process(), version, key, vars);
    } catch (Throwable ex) {
      manager.rollback(status);
      throw ex;
    }
    manager.commit(status);
    return result;
  }
}
