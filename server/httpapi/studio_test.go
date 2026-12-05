//go:build linux

package httpapi

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

const studioFixtureHTML = `<!doctype html><script type="module" src="/studio/assets/app-Ab12Cd34.js"></script>`
const studioFixtureJS = `document.title = "FastDB Studio";`

func studioFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	check(t, os.Mkdir(filepath.Join(root, "assets"), 0700))
	check(t, os.WriteFile(filepath.Join(root, "index.html"), []byte(studioFixtureHTML), 0600))
	check(t, os.WriteFile(filepath.Join(root, "assets", "app-Ab12Cd34.js"), []byte(studioFixtureJS), 0600))
	return root
}

func TestStudioProductionServingKeepsAPIAuthorization(t *testing.T) {
	cfg, admin := authConfig(t)
	cfg.StudioDir = studioFixture(t)
	check(t, os.WriteFile(filepath.Join(cfg.StudioDir, "assets", "private.txt"), []byte("unpublished"), 0600))
	s, err := Open(cfg)
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	client, base, _ := startTestServer(t, s)
	noRedirect := *client
	noRedirect.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }

	response := sendJSON(t, &noRedirect, "GET", base+"/studio", "")
	if response.StatusCode != http.StatusPermanentRedirect || response.Header.Get("Location") != "/studio/" {
		t.Fatalf("Studio redirect = %d %s", response.StatusCode, response.Header.Get("Location"))
	}
	check(t, response.Body.Close())

	response = sendJSON(t, client, "GET", base+"/studio/", "")
	if response.Header.Get("Content-Type") != "text/html; charset=utf-8" ||
		response.Header.Get("Cache-Control") != "no-store" ||
		!strings.Contains(response.Header.Get("Content-Security-Policy"), "connect-src 'self'") {
		t.Fatalf("unexpected Studio shell headers: %v", response.Header)
	}
	assertBytes(t, response, 200, []byte(studioFixtureHTML))
	assertBytes(t, sendJSON(t, client, "HEAD", base+"/studio/", ""), 200, nil)

	asset := base + "/studio/assets/app-Ab12Cd34.js"
	response = sendJSON(t, client, "GET", asset, "")
	if !strings.HasPrefix(response.Header.Get("Content-Type"), "text/javascript") ||
		response.Header.Get("X-Content-Type-Options") != "nosniff" ||
		response.Header.Get("ETag") == "" {
		t.Fatalf("unexpected Studio script headers: %v", response.Header)
	}
	etag := response.Header.Get("ETag")
	assertBytes(t, response, 200, []byte(studioFixtureJS))
	req, err := http.NewRequest("GET", asset, nil)
	check(t, err)
	req.Header.Set("If-None-Match", etag)
	response, err = client.Do(req)
	check(t, err)
	assertBytes(t, response, 304, nil)

	for _, path := range []string{"/studio/assets/", "/studio/assets/private.txt", "/studio/assets/missing.js", "/studio/settings"} {
		assertHTTP(t, sendJSON(t, client, "GET", base+path, ""), 404, "not_found")
	}
	assertHTTP(t, sendJSON(t, client, "POST", base+"/studio/", ""), 405, "method_not_allowed")
	assertHTTP(t, sendJSON(t, client, "GET", base+"/api/v1/databases", ""), 401, "unauthorized")
	readResponse[struct{ Databases []apiDatabaseFixture }](t, authRequest(t, client, "GET", base+"/api/v1/databases", "", admin), 200)
	assertHTTP(t, sendJSON(t, client, "GET", base+"/ready", ""), 200, "")
}

func TestStudioDisabledAndStartupValidation(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	assertHTTP(t, sendJSON(t, client, "GET", base+"/studio/", ""), 404, "not_found")

	for _, kind := range []string{"missing index", "unconfined asset", "oversized index"} {
		t.Run(kind, func(t *testing.T) {
			cfg, _ := authConfig(t)
			cfg.StudioDir = studioFixture(t)
			switch kind {
			case "missing index":
				check(t, os.Remove(filepath.Join(cfg.StudioDir, "index.html")))
			case "unconfined asset":
				other := filepath.Join(t.TempDir(), "elsewhere.js")
				check(t, os.WriteFile(other, []byte("private bytes"), 0600))
				check(t, os.Symlink(other, filepath.Join(cfg.StudioDir, "assets", "unlisted.js")))
			case "oversized index":
				check(t, os.Truncate(filepath.Join(cfg.StudioDir, "index.html"), 2<<20))
			}
			server, err := Open(cfg)
			if err == nil {
				check(t, server.Shutdown(context.Background()))
				t.Fatalf("accepted %s", kind)
			}
			if kind == "oversized index" {
				status(t, err, fastdb.LimitExceeded)
			}
		})
	}
}
