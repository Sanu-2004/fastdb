//go:build linux

package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestBootstrapAdminRequiresBearerKey(t *testing.T) {
	raw := bytes.Repeat([]byte{0x5a}, 32)
	key := base64.RawURLEncoding.EncodeToString(raw)
	digest := sha256.Sum256(raw)
	s, err := Open(Config{
		DataRoot: privateRoot(t), ListenAddress: "127.0.0.1:0",
		BootstrapAdminKeySHA256: hex.EncodeToString(digest[:]),
	})
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	client, base, _ := startTestServer(t, s)
	const databases = "/api/v1/databases"
	send := func(method, path, body, origin string, tokens ...string) *http.Response {
		t.Helper()
		request, err := http.NewRequest(method, base+path, strings.NewReader(body))
		check(t, err)
		if body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		for _, token := range tokens {
			request.Header.Add("Authorization", token)
		}
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		response, err := client.Do(request)
		check(t, err)
		return response
	}
	assertHTTP(t, send("GET", "/health", "", ""), 200, "")
	assertHTTP(t, send("GET", "/ready", "", ""), 200, "")
	for _, input := range [][]string{
		nil, {""}, {"Bearer "}, {"Basic " + key}, {"Bearer " + key + "="},
		{"Bearer " + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x5b}, 32))},
		{"Bearer " + key, "Bearer " + key},
	} {
		response := send("GET", databases, "", "", input...)
		if response.Header.Get("WWW-Authenticate") != `Bearer realm="fastdb"` {
			t.Fatalf("authentication challenge = %q", response.Header.Get("WWW-Authenticate"))
		}
		assertHTTP(t, response, 401, "unauthorized")
	}
	const body = `{"name":"store","mode":"memory"}`
	assertHTTP(t, send("POST", databases, body, ""), 401, "unauthorized")
	assertHTTP(t, send("POST", databases, body, "https://example.invalid", "Bearer "+key), 403, "forbidden")
	readResponse[apiDatabaseFixture](t, send("POST", databases, body, base, "bearer "+key), 201)
	assertHTTP(t, send("GET", databases+"/store/stats", "", ""), 401, "unauthorized")
	readResponse[struct{ Revision string }](t, send("GET", databases+"/store/stats", "", "", "Bearer "+key), 200)
	assertHTTP(t, send("POST", databases+"/store/collections/items/query", `{}`, ""), 401, "unauthorized")
}

func TestBootstrapAdminConfigurationFailsClosed(t *testing.T) {
	base := Config{DataRoot: privateRoot(t)}
	for _, hash := range []string{"short", strings.Repeat("A", 64), strings.Repeat("0", 64), strings.Repeat("g", 64)} {
		config := base
		config.BootstrapAdminKeySHA256 = hash
		_, err := ResolveConfig(config)
		status(t, err, fastdb.InvalidArgument)
	}
	_, err := ResolveConfig(base)
	status(t, err, fastdb.InvalidArgument)
	config := base
	config.BootstrapAdminKeySHA256 = strings.Repeat("a", 64)
	config.LocalDevelopment = true
	_, err = ResolveConfig(config)
	status(t, err, fastdb.InvalidArgument)
	config.LocalDevelopment = false
	config.ListenAddress = "0.0.0.0:8080"
	_, err = ResolveConfig(config)
	status(t, err, fastdb.InvalidArgument)
}
