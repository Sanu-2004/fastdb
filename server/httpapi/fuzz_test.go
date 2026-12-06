//go:build linux

package httpapi

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func FuzzKVScanRequestJSON(f *testing.F) {
	corpus := []string{
		`{"limit":10,"prefix":"AP8"}`, `{"start":"AA","end":"_w"}`,
		`{"limit":18446744073709551616}`, `{"limit":1,"LIMIT":2}`,
		`{"limit":1,"limit":2}`, `{"unknown":true}`, `[]`, `{} {}`, `null`,
		`{"prefix":"` + strings.Repeat("A", 512) + `"}`,
	}
	random := rand.New(rand.NewPCG(0x5924c71f, 0xdf2230ae))
	for _, entry := range corpus {
		f.Add([]byte(entry))
		for i := 0; i < 12; i++ {
			mutated := []byte(entry)
			position := random.IntN(len(mutated))
			if i%3 == 0 {
				mutated = mutated[:position]
			} else {
				mutated[position] ^= 1 << random.IntN(8)
			}
			f.Add(mutated)
		}
	}
	f.Fuzz(func(t *testing.T, input []byte) {
		if len(input) > 4096 {
			return
		}
		const limit = 512
		server := Server{maxRequestBytes: limit}
		request := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(input))
		request.Header.Set("Content-Type", "application/json; charset=utf-8")
		var decoded kvScanRequest
		err := server.decodeJSON(httptest.NewRecorder(), request, &decoded)
		var api *apiError
		switch {
		case len(input) > limit:
			if !errors.As(err, &api) || api.status != http.StatusRequestEntityTooLarge {
				t.Fatalf("oversize request returned %v", err)
			}
		case err != nil:
			if !errors.As(err, &api) || api.status != http.StatusBadRequest {
				t.Fatalf("malformed request returned %v", err)
			}
		}
	})
}
