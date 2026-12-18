package io.orvex.spring;

import com.fasterxml.jackson.databind.JsonNode;
import java.lang.reflect.*;
import java.util.*;
import java.util.concurrent.*;
import java.util.concurrent.atomic.AtomicBoolean;
import org.slf4j.*;
import org.springframework.aop.support.AopUtils;
import org.springframework.beans.factory.SmartInitializingSingleton;
import org.springframework.beans.factory.config.ConfigurableListableBeanFactory;
import org.springframework.core.MethodIntrospector;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.transaction.support.TransactionTemplate;
import org.springframework.util.ReflectionUtils;

/** Registers synchronous Spring bean methods. Effects and the response commit together. */
public final class OrvexWorkers implements SmartInitializingSingleton, AutoCloseable {
  private static final Logger log = LoggerFactory.getLogger(OrvexWorkers.class);
  private final OrvexClient client;
  private final JdbcTemplate db;
  private final TransactionTemplate tx;
  private final ConfigurableListableBeanFactory beans;
  private final OrvexProperties properties;
  private final OrvexOutbox outbox;
  private final Map<String, Handler> handlers = new LinkedHashMap<>();
  private final ScheduledExecutorService scheduler = Executors.newScheduledThreadPool(2);
  private final ScheduledExecutorService heartbeat = Executors.newSingleThreadScheduledExecutor();

  record Handler(Object bean, Method method) {}

  OrvexWorkers(
      OrvexClient client,
      JdbcTemplate db,
      TransactionTemplate tx,
      ConfigurableListableBeanFactory beans,
      OrvexProperties properties,
      OrvexOutbox outbox) {
    this.client = client;
    this.db = db;
    this.tx = tx;
    this.beans = beans;
    this.properties = properties;
    this.outbox = outbox;
  }

  @Override
  public void afterSingletonsInstantiated() {
    for (String name : beans.getSingletonNames()) {
      Object bean = beans.getSingleton(name);
      if (bean == null) continue;
      var methods =
          MethodIntrospector.selectMethods(
              AopUtils.getTargetClass(bean),
              (ReflectionUtils.MethodFilter) m -> m.isAnnotationPresent(OrvexWorker.class));
      for (Method m : methods) {
        String type = m.getAnnotation(OrvexWorker.class).type();
        if (type.isBlank()
            || !Modifier.isPublic(m.getModifiers())
            || Modifier.isStatic(m.getModifiers())
            || handlers.containsKey(type))
          throw new IllegalArgumentException("Invalid or duplicate Orvex worker: " + type);
        Method method = AopUtils.selectInvocableMethod(m, bean.getClass());
        ReflectionUtils.makeAccessible(method);
        handlers.put(type, new Handler(bean, method));
      }
    }
    if (properties.publishing())
      schedule(
          () -> {
            for (int i = 0; i < 32 && !Thread.currentThread().isInterrupted(); i++)
              if (!outbox.publishOne()) break;
          });
    if (properties.workers() && !handlers.isEmpty())
      schedule(() -> handlers.keySet().forEach(this::poll));
  }

  private void schedule(Runnable action) {
    scheduler.scheduleWithFixedDelay(
        () -> {
          try {
            action.run();
          } catch (RuntimeException ex) {
            log.warn("Orvex poll failed ({})", ex.getClass().getSimpleName());
          }
        },
        0,
        properties.pollMillis(),
        TimeUnit.MILLISECONDS);
  }

  public boolean poll(String type) {
    if (org.springframework.transaction.support.TransactionSynchronizationManager
        .isActualTransactionActive()) throw new IllegalStateException("Poll outside a transaction");
    Handler handler = Objects.requireNonNull(handlers.get(type), "Unknown worker");
    JsonNode job = client.claim(type);
    if (job.isMissingNode()) return false;
    var lost = new AtomicBoolean();
    var renewal =
        heartbeat.scheduleWithFixedDelay(
            () -> {
              try {
                client.finish(job, "heartbeat", null);
              } catch (RuntimeException error) {
                lost.set(true);
              }
            },
            8,
            8,
            TimeUnit.SECONDS);
    try {
      JsonNode result;
      try {
        result =
            tx.execute(
                status -> {
                  JsonNode response = handle(job, handler);
                  if (lost.get()) throw new IllegalStateException("Lease renewal failed");
                  return response;
                });
      } catch (RuntimeException ex) {
        log.warn("Orvex worker {} failed ({})", type, ex.getClass().getSimpleName());
        if (!lost.get()) client.finish(job, "fail", null);
        return true;
      }
      // Never fail a committed handler if the completion response is lost.
      if (!lost.get()) client.finish(job, "complete", result);
      return true;
    } finally {
      renewal.cancel(false);
    }
  }

  private JsonNode handle(JsonNode job, Handler handler) {
    String tenant = properties.tenant();
    String key = job.required("IdempotencyKey").asText();
    if (db.update(
            "INSERT INTO orvex.inbox(tenant,job_key) VALUES(?,?) ON CONFLICT DO NOTHING",
            tenant,
            key)
        == 0) {
      String cached =
          db.queryForObject(
              "SELECT result FROM orvex.inbox WHERE tenant=? AND job_key=?",
              String.class,
              tenant,
              key);
      try {
        return client.json.readTree(cached);
      } catch (java.io.IOException ex) {
        throw new IllegalStateException(ex);
      }
    }
    var args =
        Arrays.stream(handler.method.getParameters()).map(p -> argument(p, job, key)).toArray();
    Object output = ReflectionUtils.invokeMethod(handler.method, handler.bean, args);
    JsonNode result =
        output == null ? client.json.createObjectNode() : client.json.valueToTree(output);
    if (!result.isObject()) throw new IllegalArgumentException("Worker output must be an object");
    db.update(
        "UPDATE orvex.inbox SET result=?::jsonb WHERE tenant=? AND job_key=?",
        result.toString(),
        tenant,
        key);
    return result;
  }

  private Object argument(Parameter p, JsonNode job, String key) {
    if (p.getType() == OrvexJob.class)
      return new OrvexJob(
          key,
          job.required("ID").asText(),
          job.required("BusinessKey").asText(),
          job.required("Step").asText());
    var annotation = p.getAnnotation(OrvexVariable.class);
    JsonNode input = job.required("Variables");
    if (annotation != null) input = input.required(annotation.value()).requireNonNull();
    return client.json.convertValue(input, client.json.constructType(p.getParameterizedType()));
  }

  @Override
  public void close() {
    scheduler.shutdownNow();
    heartbeat.shutdownNow();
  }
}
