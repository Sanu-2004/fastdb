//go:build linux

package httpapi

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func authConfig(t testing.TB) (Config, string) {
	t.Helper()
	raw := bytes.Repeat([]byte{0x3b}, 32)
	digest := sha256.Sum256(raw)
	return Config{DataRoot: privateRoot(t), ListenAddress: "127.0.0.1:0",
		BootstrapAdminKeySHA256: hex.EncodeToString(digest[:])}, base64.RawURLEncoding.EncodeToString(raw)
}

func authRequest(t *testing.T, client *http.Client, method, url, body, key string) *http.Response {
	t.Helper()
	request, err := http.NewRequest(method, url, strings.NewReader(body))
	check(t, err)
	if key != "" {
		request.Header.Set("Authorization", "Bearer "+key)
	}
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(request)
	check(t, err)
	return response
}

type accessKeyFixture struct{ ID, Name, Key string }

func TestNamedAPIKeysRevocationAndDatabaseRoles(t *testing.T) {
	config, admin := authConfig(t)
	s, err := Open(config)
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	client, base, done := startTestServer(t, s)
	const dbs = "/api/v1/databases"
	const keys = "/api/v1/auth/keys"
	op := func(method, path, body, key string) *http.Response {
		return authRequest(t, client, method, base+path, body, key)
	}
	target := readResponse[apiDatabaseFixture](t, op("POST", dbs, `{"name":"store","mode":"lsm"}`, admin), 201)
	readResponse[apiDatabaseFixture](t, op("POST", dbs, `{"name":"private","mode":"memory"}`, admin), 201)
	readResponse[apiCollectionFixture](t, op("POST", itemsRoute[:strings.LastIndex(itemsRoute, "/")], `{"name":"items"}`, admin), 201)
	reader := readResponse[accessKeyFixture](t, op("POST", keys, `{"name":"reader"}`, admin), 201)
	writer := readResponse[accessKeyFixture](t, op("POST", keys, `{"name":"writer"}`, admin), 201)
	manager := readResponse[accessKeyFixture](t, op("POST", keys, `{"name":"manager"}`, admin), 201)
	if reader.ID == "" || reader.Key == "" || writer.Key == reader.Key || reader.Name != "reader" {
		t.Fatal("issuance returned invalid key metadata")
	}
	assertHTTP(t, op("POST", keys, `{"name":"reader"}`, admin), 409, "conflict")
	type keyList struct{ Keys []map[string]json.RawMessage }
	listed := readResponse[keyList](t, op("GET", keys, "", admin), 200)
	if len(listed.Keys) != 3 {
		t.Fatalf("listed keys = %d", len(listed.Keys))
	}
	for _, entry := range listed.Keys {
		if len(entry) != 2 || entry["id"] == nil || entry["name"] == nil {
			t.Fatal("listing returned fields beyond public key metadata")
		}
	}
	assertHTTP(t, op("GET", dbs+"/store", "", reader.Key), 403, "forbidden")
	grants := fmt.Sprintf(`{"grants":{%q:"read",%q:"write",%q:"admin"}}`, reader.ID, writer.ID, manager.ID)
	assertHTTP(t, op("PUT", dbs+"/store/permissions", `{"grants":{"missing":"read"}}`, admin), 400, "invalid_argument")
	readResponse[struct{ Grants map[string]string }](t, op("PUT", dbs+"/store/permissions", grants, admin), 200)
	type databaseList struct{ Databases []apiDatabaseFixture }
	l := readResponse[databaseList](t, op("GET", dbs, "", reader.Key), 200)
	if len(l.Databases) != 1 || l.Databases[0].ID != target.ID {
		t.Fatal("database list disclosed ungranted registrations")
	}
	assertHTTP(t, op("GET", dbs+"/private/storage", "", reader.Key), 403, "forbidden")
	assertHTTP(t, op("GET", dbs+"/missing/stats", "", reader.Key), 403, "forbidden")
	assertHTTP(t, op("POST", dbs, `{"name":"extra","mode":"memory"}`, manager.Key), 403, "forbidden")
	assertHTTP(t, op("GET", keys, "", manager.Key), 403, "forbidden")
	assertHTTP(t, op("PUT", dbs+"/store/permissions", grants, manager.Key), 403, "forbidden")
	assertHTTP(t, op("DELETE", dbs+"/store", fmt.Sprintf(`{"confirm_id":%q}`, target.ID), manager.Key), 403, "forbidden")
	assertHTTP(t, op("POST", documentRoute, `{"_id":"mine"}`, reader.Key), 403, "forbidden")
	assertHTTP(t, op("POST", dbs+"/store/kv/batch", `{"operations":[]}`, reader.Key), 403, "forbidden")
	assertHTTP(t, op("POST", dbs+"/store/kv/compare-and-swap", `{}`, reader.Key), 403, "forbidden")
	readResponse[struct{ Records []any }](t, op("POST", dbs+"/store/kv/scan", `{}`, reader.Key), 200)
	assertHTTP(t, op("POST", itemsRoute+"/indexes", `{"name":"denied","fields":[{"field":"/n","direction":"asc"}]}`, writer.Key), 403, "forbidden")
	assertHTTP(t, op("PUT", itemsRoute+"/schema", `{"expected_version":"0","mode":"schemaless"}`, writer.Key), 403, "forbidden")
	readResponse[struct{ Mode string }](t, op("GET", itemsRoute+"/schema", "", reader.Key), 200)
	assertHTTP(t, op("POST", dbs+"/store/compact", "", writer.Key), 403, "forbidden")
	_, _ = readDocument(t, op("POST", documentRoute, `{"_id":"mine","n":7}`, writer.Key), 201)
	result := readResponse[indexedQueryFixture](t, op("POST", itemsRoute+"/query", `{"limit":2}`, reader.Key), 200)
	if len(result.Documents) != 1 {
		t.Fatal("read grant did not allow document query POST")
	}
	readResponse[indexedQueryFixture](t, op("POST", itemsRoute+"/query", `{}`, writer.Key), 200)
	readResponse[struct{ Strategy string }](t, op("POST", itemsRoute+"/query/explain", `{}`, reader.Key), 200)
	assertBytes(t, op("POST", dbs+"/store/flush", "", manager.Key), 204, nil)
	assertHTTP(t, op("DELETE", keys+"/"+reader.ID, "", writer.Key), 403, "forbidden")
	check(t, s.Shutdown(context.Background()))
	check(t, <-done)

	reopened, err := Open(config)
	check(t, err)
	t.Cleanup(func() { check(t, reopened.Shutdown(context.Background())) })
	client, base, _ = startTestServer(t, reopened)
	assertBytes(t, op("POST", dbs+"/store/open", "", manager.Key), 204, nil)
	_, _ = readDocument(t, op("GET", documentPath("mine"), "", reader.Key), 200)
	assertBytes(t, op("DELETE", keys+"/"+reader.ID, "", admin), 204, nil)
	assertHTTP(t, op("GET", documentPath("mine"), "", reader.Key), 401, "unauthorized")
	g := readResponse[struct{ Grants map[string]string }](t, op("GET", dbs+"/store/permissions", "", admin), 200)
	if len(g.Grants) != 2 || g.Grants[reader.ID] != "" {
		t.Fatalf("revoked key retained a database grant: %v", g.Grants)
	}
	newReader := readResponse[accessKeyFixture](t, op("POST", keys, `{"name":"reader"}`, admin), 201)
	if newReader.ID == reader.ID || newReader.Key == reader.Key {
		t.Fatal("name reuse resurrected a revoked identity")
	}
	assertHTTP(t, op("GET", documentPath("mine"), "", newReader.Key), 403, "forbidden")
	assertBytes(t, op("DELETE", dbs+"/store", fmt.Sprintf(`{"confirm_id":%q}`, target.ID), admin), 204, nil)
	readResponse[apiDatabaseFixture](t, op("POST", dbs, `{"name":"store","mode":"lsm"}`, admin), 201)
	assertHTTP(t, op("GET", dbs+"/store/stats", "", writer.Key), 403, "forbidden")
}

func tlsFixture(t *testing.T) (string, string, *x509.CertPool) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	check(t, err)
	now := time.Now()
	cert := x509.Certificate{
		SerialNumber: big.NewInt(1), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &cert, &cert, public, private)
	check(t, err)
	secret, err := x509.MarshalPKCS8PrivateKey(private)
	check(t, err)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: secret})
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	check(t, os.WriteFile(certPath, certPEM, 0600))
	check(t, os.WriteFile(keyPath, keyPEM, 0600))
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certPEM) {
		t.Fatal("could not load TLS fixture")
	}
	return certPath, keyPath, roots
}

func TestAuthenticatedTLSRequiresPairAndEnforcesOrigin(t *testing.T) {
	config, admin := authConfig(t)
	digest := config.BootstrapAdminKeySHA256
	config.ListenAddress = "0.0.0.0:0"
	_, err := ResolveConfig(config)
	status(t, err, fastdb.InvalidArgument)
	certPath, keyPath, roots := tlsFixture(t)
	config.TLSCertFile = certPath
	_, err = ResolveConfig(config)
	status(t, err, fastdb.InvalidArgument)
	config.TLSKeyFile = keyPath
	_, err = ResolveConfig(config)
	check(t, err)
	config.LocalDevelopment, config.BootstrapAdminKeySHA256 = true, ""
	_, err = ResolveConfig(config)
	status(t, err, fastdb.InvalidArgument)
	config.LocalDevelopment, config.BootstrapAdminKeySHA256 = false, digest
	config.ListenAddress = "127.0.0.1:0"
	s, err := Open(config)
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	client, base, _ := startTestServer(t, s)
	client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	base = "https" + strings.TrimPrefix(base, "http")
	path := base + "/api/v1/databases"
	assertHTTP(t, authRequest(t, client, "GET", path, "", ""), 401, "unauthorized")
	request, err := http.NewRequest("GET", path, nil)
	check(t, err)
	request.Header.Set("Authorization", "Bearer "+admin)
	request.Header.Set("Origin", base)
	got, err := client.Do(request)
	check(t, err)
	readResponse[struct{ Databases []apiDatabaseFixture }](t, got, 200)
	bad := request.Clone(context.Background())
	bad.Header.Set("Origin", "http"+strings.TrimPrefix(base, "https"))
	got, err = client.Do(bad)
	check(t, err)
	assertHTTP(t, got, 403, "forbidden")
}

func TestOriginAndAuthorityBeforeAuthenticatedMutations(t *testing.T) {
	config, admin := authConfig(t)
	s, err := Open(config)
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	const local = "127.0.0.1:8080"
	const foreign = "outside.invalid"
	const path = "/api/v1/databases"
	const body = `{"name":"origin-check","mode":"memory"}`
	cases := []struct {
		name, scheme, host string
		origins            []string
		bearerHeaders      int
		wantStatus         int
		wantError          string
	}{
		{"forwarded authority", "https", local, []string{"https://" + foreign}, 1, 403, "forbidden"},
		{"forwarded scheme", "http", local, []string{"https://" + local}, 1, 403, "forbidden"},
		{"non-loopback cleartext authority", "http", foreign, nil, 1, 403, "forbidden"},
		{"duplicate origin", "https", local, []string{"https://" + local, "https://" + local}, 1, 403, "forbidden"},
		{"opaque origin", "https", local, []string{"null"}, 1, 403, "forbidden"},
		{"matching origin without bearer", "https", local, []string{"https://" + local}, 0, 401, "unauthorized"},
		{"duplicate bearer", "https", local, []string{"https://" + local}, 2, 401, "unauthorized"},
	}
	request := func(scheme, host string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, scheme+"://"+host+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		return r
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			r := request(test.scheme, test.host)
			r.Header.Set("Forwarded", `for=127.0.0.1;proto=https;host=outside.invalid`)
			r.Header.Set("X-Forwarded-Host", foreign)
			r.Header.Set("X-Forwarded-Proto", "https")
			for _, origin := range test.origins {
				r.Header.Add("Origin", origin)
			}
			for i := 0; i < test.bearerHeaders; i++ {
				r.Header.Add("Authorization", "Bearer "+admin)
			}
			recorder := httptest.NewRecorder()
			s.http.Handler.ServeHTTP(recorder, r)
			if recorder.Header().Get("Access-Control-Allow-Origin") != "" || strings.Contains(recorder.Body.String(), admin) {
				t.Fatal("rejection exposed cross-origin access or a credential")
			}
			assertHTTP(t, recorder.Result(), test.wantStatus, test.wantError)
		})
	}

	// Reuse the same name to detect any side effect from a rejected request.
	r := request("https", local)
	r.Header.Set("Origin", "https://"+local)
	r.Header.Set("Authorization", "Bearer "+admin)
	recorder := httptest.NewRecorder()
	s.http.Handler.ServeHTTP(recorder, r)
	created := readResponse[apiDatabaseFixture](t, recorder.Result(), http.StatusCreated)
	if created.Name != "origin-check" {
		t.Fatalf("created database %q", created.Name)
	}
}
