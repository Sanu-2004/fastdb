import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.Arrays;
import java.util.Base64;
import java.util.Locale;
import java.util.UUID;

public class RawKV {
    public static void main(String[] args) {
        try {
            roundTrip();
            System.out.println("Verified binary round trip");
        } catch (IllegalArgumentException error) {
            System.err.println(error.getMessage());
            System.exit(1);
        } catch (Exception error) {
            System.err.println("FastDB request failed");
            System.exit(1);
        }
    }

    private static void roundTrip() throws Exception {
        String rawOrigin = System.getenv().getOrDefault("FASTDB_URL", "");
        URI origin;
        try {
            origin = URI.create(rawOrigin);
        } catch (IllegalArgumentException error) {
            throw new IllegalArgumentException("FASTDB_URL is not a valid origin");
        }
        String host = origin.getHost();
        String scheme = origin.getScheme() == null ? "" : origin.getScheme().toLowerCase(Locale.ROOT);
        boolean loopback = "127.0.0.1".equals(host) || "[::1]".equals(host) || "localhost".equalsIgnoreCase(host);
        if (host == null || origin.getUserInfo() != null || origin.getQuery() != null || origin.getFragment() != null
                || !(origin.getPath().isEmpty() || origin.getPath().equals("/"))
                || !(scheme.equals("https") || (scheme.equals("http") && loopback))) {
            throw new IllegalArgumentException("FASTDB_URL must be an HTTPS origin or a loopback HTTP origin");
        }
        String database = System.getenv().getOrDefault("FASTDB_DATABASE", "");
        if (!database.matches("[a-z0-9][a-z0-9_-]{0,62}")) {
            throw new IllegalArgumentException("set FASTDB_DATABASE to an open database name");
        }
        String key = Base64.getUrlEncoder().withoutPadding()
                .encodeToString(("java-" + UUID.randomUUID()).getBytes(StandardCharsets.UTF_8));
        URI endpoint = origin.resolve("/api/v1/databases/" + database + "/kv/" + key);
        var client = HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(10))
                .followRedirects(HttpClient.Redirect.NEVER).build();
        byte[] value = {0, (byte) 255, 10};
        HttpResponse<Void> put = client.send(request(endpoint)
                .header("Content-Type", "application/octet-stream")
                .PUT(HttpRequest.BodyPublishers.ofByteArray(value)).build(), HttpResponse.BodyHandlers.discarding());
        if (put.statusCode() != 204) {
            throw new IllegalArgumentException("PUT returned HTTP " + put.statusCode());
        }
        var get = client.send(request(endpoint).GET().build(), HttpResponse.BodyHandlers.ofInputStream());
        try (var input = get.body()) {
            if (get.statusCode() != 200 || !Arrays.equals(input.readNBytes(value.length + 1), value)) {
                throw new IllegalArgumentException("GET returned HTTP " + get.statusCode() + " or unexpected bytes");
            }
        }
    }

    private static HttpRequest.Builder request(URI endpoint) {
        var builder = HttpRequest.newBuilder(endpoint).timeout(Duration.ofSeconds(10));
        String token = System.getenv("FASTDB_TOKEN");
        return token == null || token.isEmpty() ? builder : builder.header("Authorization", "Bearer " + token);
    }
}
