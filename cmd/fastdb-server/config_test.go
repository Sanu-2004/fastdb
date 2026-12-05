//go:build linux

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func fixtureConfig(t *testing.T, contents string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "fastdb.yml")
	if err := os.WriteFile(file, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func resolveTestConfig(args []string, environment map[string]string) (commandConfig, error) {
	return loadConfiguration(args, func(key string) (string, bool) {
		value, exists := environment[key]
		return value, exists
	}, io.Discard)
}

func TestServerConfigurationPrecedence(t *testing.T) {
	yaml := fixtureConfig(t, `data_root: /yaml/data
listen: "127.0.0.1:9000"
dev_local: false
max_requests: 7
max_request_bytes: 2048
shutdown_timeout: 4s
`)
	env := map[string]string{
		"FASTDB_CONFIG": yaml, "FASTDB_DATA_ROOT": "/env/data",
		"FASTDB_LISTEN": "127.0.0.1:9001", "FASTDB_DEV_LOCAL": "true",
		"FASTDB_MAX_REQUESTS": "8",
	}
	got, err := resolveTestConfig([]string{"-listen=127.0.0.1:9002", "-max-requests=0", "-shutdown-timeout=6s"}, env)
	if err != nil {
		t.Fatal(err)
	}
	if got.DataRoot != "/env/data" || got.ListenAddress != "127.0.0.1:9002" ||
		!got.LocalDevelopment || got.MaxConcurrentRequests != 32 || got.MaxRequestBytes != 2048 ||
		got.shutdownTimeout != 6*time.Second {
		t.Fatalf("wrong precedence: %+v", got)
	}

	override := fixtureConfig(t, "data_root: /cli-file/data\ndev_local: true\n")
	got, err = resolveTestConfig([]string{"-config=" + override}, map[string]string{"FASTDB_CONFIG": yaml})
	if err != nil {
		t.Fatal(err)
	}
	if got.DataRoot != "/cli-file/data" || got.ListenAddress != "127.0.0.1:8080" ||
		got.MaxConcurrentRequests != 32 || got.MaxRequestBytes != 2<<20 || got.shutdownTimeout != 15*time.Second {
		t.Fatalf("wrong config file selection or defaults: %+v", got)
	}
	_, err = resolveTestConfig([]string{"-dev-local=false"}, env)
	if !errors.Is(err, fastdb.InvalidArgument) {
		t.Fatalf("explicit false must override true: %v", err)
	}
}

func TestServerConfigurationRejectsInvalidSettings(t *testing.T) {
	for _, input := range []string{
		"extra: true\n",
		"listen: \"127.0.0.1:7\"\nlisten: \"127.0.0.1:8\"\n",
		"---\n{}\n---\n{}\n",
		"dev_local: yes\n",
		"max_requests: \"12\"\n",
		"data_root: null\n",
		"data_root: &path /root\nlisten: *path\n",
		"[data_root, /root]\n",
		strings.Repeat("#", 32<<10+1),
	} {
		file := fixtureConfig(t, input)
		_, err := resolveTestConfig([]string{"-config=" + file, "-dev-local", "-data-root=/test"}, nil)
		if !errors.Is(err, fastdb.InvalidArgument) && !errors.Is(err, fastdb.LimitExceeded) {
			t.Fatalf("invalid YAML accepted: %.45q, %v", input, err)
		}
	}
	for key, value := range map[string]string{
		"FASTDB_DEV_LOCAL": "yes", "FASTDB_LISTEN": "0.0.0.0:3",
		"FASTDB_MAX_REQUESTS": "257", "FASTDB_MAX_REQUEST_BYTES": "-1",
		"FASTDB_SHUTDOWN_TIMEOUT": "0s",
	} {
		env := map[string]string{"FASTDB_DEV_LOCAL": "true", "FASTDB_DATA_ROOT": "/test"}
		env[key] = value
		_, err := resolveTestConfig(nil, env)
		if !errors.Is(err, fastdb.InvalidArgument) {
			t.Fatalf("bad environment setting %s accepted: %v", key, err)
		}
	}
}

func TestBootstrapAdminConfigurationSources(t *testing.T) {
	yamlHash := strings.Repeat("a", 64)
	envHash := strings.Repeat("b", 64)
	flagHash := strings.Repeat("c", 64)
	file := fixtureConfig(t, "data_root: /test\nbootstrap_admin_key_sha256: "+yamlHash+"\n")
	env := map[string]string{"FASTDB_CONFIG": file}
	require := func(args []string, expected string) {
		t.Helper()
		config, err := resolveTestConfig(args, env)
		if err != nil || config.BootstrapAdminKeySHA256 != expected || config.LocalDevelopment {
			t.Fatalf("bootstrap settings not resolved as expected: %v", err)
		}
	}
	require(nil, yamlHash)
	env["FASTDB_BOOTSTRAP_ADMIN_KEY_SHA256"] = envHash
	require(nil, envHash)
	require([]string{"-bootstrap-admin-key-sha256=" + flagHash}, flagHash)
	_, err := resolveTestConfig([]string{"-dev-local"}, env)
	if !errors.Is(err, fastdb.InvalidArgument) {
		t.Fatalf("bootstrap credentials and development bypass must be mutually exclusive: %v", err)
	}
}

func TestTLSConfigurationSources(t *testing.T) {
	file := fixtureConfig(t, "data_root: /test\nbootstrap_admin_key_sha256: "+strings.Repeat("a", 64)+
		"\ntls_cert_file: /yaml/cert.pem\ntls_key_file: /yaml/key.pem\n")
	env := map[string]string{"FASTDB_CONFIG": file, "FASTDB_TLS_CERT_FILE": "/env/cert.pem"}
	got, err := resolveTestConfig([]string{"-tls-key-file=/cli/key.pem", "-listen=0.0.0.0:8443"}, env)
	if err != nil || got.TLSCertFile != "/env/cert.pem" || got.TLSKeyFile != "/cli/key.pem" {
		t.Fatalf("TLS paths were not resolved from the configured sources: %v", err)
	}
}

func TestRequestRateConfigPrecedence(t *testing.T) {
	file := fixtureConfig(t, "data_root: /test\ndev_local: true\nrequests_per_second: 5\nrequest_burst: 7\n")
	env := map[string]string{"FASTDB_CONFIG": file, "FASTDB_REQUESTS_PER_SECOND": "11"}
	got, err := resolveTestConfig([]string{"-request-burst=3"}, env)
	if err != nil || got.RequestsPerSecond != 11 || got.RequestBurst != 3 {
		t.Fatalf("rate overrides failed: %+v and %v", got, err)
	}
}

func TestStudioConfigurationPrecedence(t *testing.T) {
	file := fixtureConfig(t, "data_root: /test\ndev_local: true\nstudio_dir: /yaml/studio\n")
	env := map[string]string{"FASTDB_CONFIG": file}
	for _, tc := range []struct{ override, want string }{
		{"", "/yaml/studio"}, {"env", "/env/studio"}, {"flag", "/cli/studio"},
	} {
		if tc.override == "env" {
			env["FASTDB_STUDIO_DIR"] = tc.want
		}
		var args []string
		if tc.override == "flag" {
			args = []string{"-studio-dir=" + tc.want}
		}
		got, err := resolveTestConfig(args, env)
		if err != nil || got.StudioDir != tc.want {
			t.Fatalf("Studio directory from %q = %q, err %v", tc.override, got.StudioDir, err)
		}
	}
}
