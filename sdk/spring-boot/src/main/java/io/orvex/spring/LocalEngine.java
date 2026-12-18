package io.orvex.spring;

import java.io.IOException;
import java.net.http.*;
import java.nio.file.Path;
import java.time.Duration;
import java.util.concurrent.TimeUnit;

/** Optional development process. Never starts implicitly, downloads code or invokes a shell. */
final class LocalEngine implements AutoCloseable {
  private final Process process;

  LocalEngine(OrvexProperties settings, Path binary) throws IOException, InterruptedException {
    var url = settings.url();
    if (!binary.isAbsolute()
        || !"http".equals(url.getScheme())
        || !"127.0.0.1".equals(url.getHost())
        || url.getPort() < 1
        || !settings.token().isBlank())
      throw new IllegalArgumentException(
          "Local engine requires an absolute binary path and http://127.0.0.1:port without token");
    String db = System.getenv("DATABASE_URL");
    if (db == null || db.isBlank())
      throw new IllegalArgumentException("Set DATABASE_URL to a disposable development DB");
    var builder = new ProcessBuilder(binary.toString(), "engine").inheritIO();
    var env = builder.environment();
    env.clear();
    env.put("DATABASE_URL", db);
    env.put("ORVEX_DEV", "1");
    env.put("ORVEX_NO_DEMO", "1");
    env.put("ORVEX_DEV_TENANT", settings.tenant());
    env.put("ORVEX_ADDR", url.getAuthority());
    env.put("ORVEX_GRPC_ADDR", "off");
    env.put("GIN_MODE", "release");
    var http = HttpClient.newBuilder().connectTimeout(Duration.ofMillis(300)).build();
    var probe =
        HttpRequest.newBuilder(url.resolve("/api/v1/tenants/" + settings.tenant() + "/definitions"))
            .timeout(Duration.ofSeconds(1))
            .build();
    try {
      http.send(probe, HttpResponse.BodyHandlers.discarding());
      throw new IllegalStateException("Local engine port already serves HTTP");
    } catch (java.net.ConnectException unused) {
      /* Port is available. */
    }
    process = builder.start();
    try {
      long deadline = System.nanoTime() + TimeUnit.SECONDS.toNanos(20);
      while (process.isAlive() && System.nanoTime() < deadline) {
        try {
          if (http.send(probe, HttpResponse.BodyHandlers.discarding()).statusCode() == 200) return;
        } catch (IOException pending) {
          /* Startup pending. */
        }
        Thread.sleep(150);
      }
      throw new IOException("Local engine failed readiness");
    } catch (Exception e) {
      close();
      throw e;
    }
  }

  @Override
  public void close() {
    process.destroy();
    try {
      if (!process.waitFor(3, TimeUnit.SECONDS)) process.destroyForcibly();
    } catch (InterruptedException e) {
      process.destroyForcibly();
      Thread.currentThread().interrupt();
    }
  }
}
