package io.orvex.spring;

import java.net.URI;
import java.util.List;
import org.springframework.boot.context.properties.ConfigurationProperties;
import org.springframework.boot.context.properties.bind.DefaultValue;

@ConfigurationProperties("orvex")
public record OrvexProperties(
    URI url,
    String tenant,
    @DefaultValue("") String token,
    @DefaultValue("1000") long pollMillis,
    @DefaultValue("8") int maxAttempts,
    @DefaultValue("true") boolean publishing,
    @DefaultValue("true") boolean workers,
    @DefaultValue List<String> deploy,
    java.util.Map<String, String> types,
    java.util.Map<String, Long> versions,
    @DefaultValue("30") int shutdownSeconds) {
  public OrvexProperties {
    versions = versions == null ? java.util.Map.of() : java.util.Map.copyOf(versions);
    types = types == null ? java.util.Map.of() : java.util.Map.copyOf(types);
    if (url == null
        || url.getHost() == null
        || !List.of("http", "https").contains(url.getScheme())
        || url.getUserInfo() != null
        || url.getQuery() != null
        || url.getFragment() != null
        || !url.getPath().matches("/?")
        || tenant == null
        || !tenant.matches("[A-Za-z0-9_-]{1,64}")
        || shutdownSeconds < 0
        || pollMillis < 50
        || maxAttempts < 1)
      throw new IllegalArgumentException("Invalid Orvex origin, tenant or polling limits");
  }

  @Override
  public String toString() {
    return "OrvexProperties[tenant=" + tenant + "]";
  }
}
