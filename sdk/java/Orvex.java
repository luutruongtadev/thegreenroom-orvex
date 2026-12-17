package orvex;

import java.io.IOException;
import java.net.URI;
import java.net.URLEncoder;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.function.Supplier;

/** Java 17+ transport. Use your application's JSON codec for request and response bodies. */
public final class Orvex {
    public enum Environment { dev, staging, production }
    private final String base;
    private final Supplier<String> token;
    private final HttpClient http = HttpClient.newBuilder()
        .connectTimeout(Duration.ofSeconds(5)).followRedirects(HttpClient.Redirect.NEVER).build();

    public Orvex(URI origin, String tenant, Supplier<String> token) {
        if (!("https".equals(origin.getScheme()) || "http".equals(origin.getScheme()))
                || origin.getHost() == null || origin.getUserInfo() != null
                || !origin.getRawPath().matches("/?") || origin.getQuery() != null
                || origin.getFragment() != null || !tenant.matches("[a-zA-Z0-9_-]{1,64}"))
            throw new IllegalArgumentException("Invalid origin or tenant");
        base = origin.resolve("/api/v1/tenants/" + tenant).toString();
        this.token = token;
    }
    private HttpResponse<String> call(String path, String json) throws IOException, InterruptedException {
        var b = HttpRequest.newBuilder(URI.create(base + path)).timeout(Duration.ofSeconds(20));
        String jwt = token.get();
        if (!jwt.isBlank()) b.header("Authorization", "Bearer " + jwt);
        if (json != null) b.header("Content-Type", "application/json")
            .POST(HttpRequest.BodyPublishers.ofString(json));
        return http.send(b.build(), HttpResponse.BodyHandlers.ofString(StandardCharsets.UTF_8));
    }
    public HttpResponse<String> deploy(String json) throws IOException, InterruptedException {
        return call("/definitions", json);
    }
    public HttpResponse<String> versions(String process) throws IOException, InterruptedException {
        return call("/definitions?process=" + URLEncoder.encode(process, StandardCharsets.UTF_8), null);
    }
    public HttpResponse<String> releases(String process) throws IOException, InterruptedException {
        return call("/releases?process=" + URLEncoder.encode(process, StandardCharsets.UTF_8), null);
    }
    public HttpResponse<String> publish(Environment env, String json) throws IOException, InterruptedException {
        return call("/releases/" + env, json);
    }
    public HttpResponse<String> start(Environment env, String json) throws IOException, InterruptedException {
        return call("/releases/" + env + "/start", json);
    }
    public HttpResponse<String> tasks() throws IOException, InterruptedException {
        return call("/tasks", null);
    }
    public HttpResponse<String> complete(String id, String json) throws IOException, InterruptedException {
        if (!id.matches("[a-zA-Z0-9_-]+")) throw new IllegalArgumentException("Invalid instance ID");
        return call("/instances/" + id + "/complete", json);
    }
}
