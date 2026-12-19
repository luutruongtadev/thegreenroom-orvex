package io.orvex.spring;

/** Use key as the idempotency key when calling external services. */
public record OrvexJob(String key, String instanceId, String businessKey, String step) {}
