// A standard-library REST client. It does not require the FastDB C SDK.
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"time"
)

func main() {
	if err := roundTrip(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("Verified binary round trip")
}

func roundTrip() error {
	base, err := url.Parse(os.Getenv("FASTDB_URL"))
	if err != nil || base.Hostname() == "" || base.User != nil || base.RawQuery != "" ||
		base.ForceQuery || base.Fragment != "" || (base.Path != "" && base.Path != "/") ||
		(base.Scheme != "https" && (base.Scheme != "http" || !loopback(base.Hostname()))) {
		return fmt.Errorf("FASTDB_URL must be an HTTPS origin or a loopback HTTP origin")
	}
	database := os.Getenv("FASTDB_DATABASE")
	if !regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`).MatchString(database) {
		return fmt.Errorf("set FASTDB_DATABASE to an open database name")
	}
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	key := base64.RawURLEncoding.EncodeToString([]byte("go-" + hex.EncodeToString(random[:])))
	base.Path = "/api/v1/databases/" + database + "/kv/" + key
	client := &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	token := os.Getenv("FASTDB_TOKEN")
	call := func(method string, body io.Reader) (*http.Response, error) {
		request, err := http.NewRequest(method, base.String(), body)
		if err != nil {
			return nil, err
		}
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		if body != nil {
			request.Header.Set("Content-Type", "application/octet-stream")
		}
		return client.Do(request)
	}
	value := []byte{0, 255, 10}
	put, err := call(http.MethodPut, bytes.NewReader(value))
	if err != nil {
		return fmt.Errorf("PUT request failed")
	}
	put.Body.Close()
	if put.StatusCode != 204 {
		return fmt.Errorf("PUT returned HTTP %d", put.StatusCode)
	}
	get, err := call(http.MethodGet, nil)
	if err != nil {
		return fmt.Errorf("GET request failed")
	}
	defer get.Body.Close()
	data, err := io.ReadAll(io.LimitReader(get.Body, int64(len(value)+1)))
	if err != nil || get.StatusCode != 200 || !bytes.Equal(data, value) {
		return fmt.Errorf("GET returned HTTP %d or unexpected bytes", get.StatusCode)
	}
	return nil
}

func loopback(host string) bool { return host == "127.0.0.1" || host == "::1" || host == "localhost" }
