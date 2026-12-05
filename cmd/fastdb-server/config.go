//go:build linux

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/httpapi"
	"go.yaml.in/yaml/v4"
)

const maxConfigBytes = 32 << 10

type commandConfig struct {
	httpapi.Config
	shutdownTimeout time.Duration
}

var configFields = []string{
	"data_root", "studio_dir", "listen", "dev_local", "bootstrap_admin_key_sha256", "tls_cert_file", "tls_key_file",
	"max_requests", "max_request_bytes", "requests_per_second", "request_burst", "shutdown_timeout",
}

func loadConfiguration(args []string, lookupEnv func(string) (string, bool), output io.Writer) (commandConfig, error) {
	file, _ := lookupEnv("FASTDB_CONFIG")
	flags := flag.NewFlagSet("fastdb-server", flag.ContinueOnError)
	flags.SetOutput(output)
	flags.StringVar(&file, "config", file, "path to a YAML configuration file (default FASTDB_CONFIG)")
	flags.String("data-root", "", "existing private FastDB registry directory")
	flags.String("studio-dir", "", "built Studio directory to serve at /studio/")
	flags.String("listen", "127.0.0.1:8080", "numeric address and port (non-loopback requires TLS)")
	flags.Bool("dev-local", false, "enable loopback-only unauthenticated development mode")
	flags.String("bootstrap-admin-key-sha256", "", "SHA-256 hex digest of a random 32-byte administrator key")
	flags.String("tls-cert-file", "", "PEM certificate chain for HTTPS")
	flags.String("tls-key-file", "", "PEM private key for HTTPS")
	flags.Int("max-requests", 0, "concurrent HTTP request limit (0 uses the default)")
	flags.Int64("max-request-bytes", 0, "JSON request byte limit (0 uses the default)")
	flags.Int("requests-per-second", 0, "sustained versioned API request rate (0 disables limiting)")
	flags.Int("request-burst", 0, "versioned API burst (0 uses the configured request rate)")
	flags.Duration("shutdown-timeout", 15*time.Second, "deadline for draining active HTTP requests")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return commandConfig{}, err
		}
		return commandConfig{}, fastdb.InvalidArgument
	}
	if flags.NArg() != 0 {
		return commandConfig{}, fastdb.InvalidArgument
	}

	config := commandConfig{shutdownTimeout: 15 * time.Second}
	if file != "" {
		if err := config.readYAML(file); err != nil {
			return commandConfig{}, err
		}
	}
	for _, field := range configFields {
		key := "FASTDB_" + strings.ToUpper(field)
		if value, present := lookupEnv(key); present {
			if err := config.apply(field, value); err != nil {
				return commandConfig{}, fmt.Errorf("%s: %w", key, err)
			}
		}
	}
	var flagErr error
	flags.Visit(func(f *flag.Flag) {
		if f.Name != "config" && flagErr == nil {
			flagErr = config.apply(strings.ReplaceAll(f.Name, "-", "_"), f.Value.String())
		}
	})
	if flagErr != nil {
		return commandConfig{}, flagErr
	}
	if config.shutdownTimeout <= 0 || config.shutdownTimeout > 5*time.Minute {
		return commandConfig{}, fmt.Errorf("shutdown_timeout: %w", fastdb.InvalidArgument)
	}
	resolved, err := httpapi.ResolveConfig(config.Config)
	if err != nil {
		return commandConfig{}, err
	}
	config.Config = resolved
	return config, nil
}

func (config *commandConfig) readYAML(path string) error {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return fmt.Errorf("open YAML config: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("YAML config must be a regular file: %w", fastdb.InvalidArgument)
	}
	if info.Size() > maxConfigBytes {
		return fmt.Errorf("YAML config: %w", fastdb.LimitExceeded)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxConfigBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxConfigBytes {
		return fmt.Errorf("YAML config: %w", fastdb.LimitExceeded)
	}
	var root yaml.Node
	if err := yaml.Load(data, &root); err != nil {
		return fmt.Errorf("parse YAML config: %w: %v", fastdb.InvalidArgument, err)
	}
	if root.Kind == yaml.DocumentNode && len(root.Content) == 1 {
		root = *root.Content[0]
	}
	if root.Kind != yaml.MappingNode || root.Anchor != "" || root.ShortTag() != "!!map" {
		return fmt.Errorf("YAML config must be a mapping: %w", fastdb.InvalidArgument)
	}
	seen := make(map[string]bool, len(configFields))
	for i := 0; i < len(root.Content); i += 2 {
		key, value := root.Content[i], root.Content[i+1]
		if key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str" || key.Anchor != "" ||
			seen[key.Value] || value.Kind != yaml.ScalarNode || value.Anchor != "" ||
			value.ShortTag() != settingTag(key.Value) {
			return fmt.Errorf("invalid YAML config field at line %d: %w", key.Line, fastdb.InvalidArgument)
		}
		if err := config.apply(key.Value, value.Value); err != nil {
			return err
		}
		seen[key.Value] = true
	}
	return nil
}

func settingTag(field string) string {
	switch field {
	case "data_root", "studio_dir", "listen", "shutdown_timeout", "bootstrap_admin_key_sha256", "tls_cert_file", "tls_key_file":
		return "!!str"
	case "dev_local":
		return "!!bool"
	case "max_requests", "max_request_bytes", "requests_per_second", "request_burst":
		return "!!int"
	default:
		return ""
	}
}

func (config *commandConfig) apply(field, value string) error {
	var err error
	switch field {
	case "data_root":
		config.DataRoot = value
	case "studio_dir":
		config.StudioDir = value
	case "listen":
		config.ListenAddress = value
	case "dev_local":
		config.LocalDevelopment, err = strconv.ParseBool(value)
	case "bootstrap_admin_key_sha256":
		config.BootstrapAdminKeySHA256 = value
	case "tls_cert_file":
		config.TLSCertFile = value
	case "tls_key_file":
		config.TLSKeyFile = value
	case "max_requests":
		config.MaxConcurrentRequests, err = strconv.Atoi(value)
	case "max_request_bytes":
		config.MaxRequestBytes, err = strconv.ParseInt(value, 10, 64)
	case "requests_per_second":
		config.RequestsPerSecond, err = strconv.Atoi(value)
	case "request_burst":
		config.RequestBurst, err = strconv.Atoi(value)
	case "shutdown_timeout":
		config.shutdownTimeout, err = time.ParseDuration(value)
	default:
		return fmt.Errorf("unknown config field %q: %w", field, fastdb.InvalidArgument)
	}
	if err != nil {
		return fmt.Errorf("invalid %s: %w", field, fastdb.InvalidArgument)
	}
	return nil
}
