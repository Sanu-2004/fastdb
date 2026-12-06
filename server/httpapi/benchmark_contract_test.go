//go:build linux

package httpapi

import (
	"net/http"
	"testing"
)

func TestAuthenticatedRESTBenchmarkContract(t *testing.T) {
	const pairs = 8
	for _, tc := range []struct {
		name, workload string
		staleStatus    int
	}{
		{"binary CAS", "kv", http.StatusConflict},
		{"document PATCH", "patch", http.StatusPreconditionFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newRESTBenchmark(t, restBenchmarkCase{"lsm", "sync", tc.workload})
			result := fixture.measure(t, pairs, nil, nil)
			if len(result.ReadNS) != pairs || len(result.WriteNS) != pairs || result.RevisionDelta != pairs ||
				result.WALSyncs != pairs || result.WALFrameBytes == 0 || result.FinalChecksum == "" {
				t.Fatalf("incomplete benchmark result: %+v", result)
			}
			if result.StaleStatus != tc.staleStatus || result.AnonymousStatus != http.StatusUnauthorized {
				t.Fatalf("benchmark did not verify the revision and authorization guards: %+v", result)
			}
		})
	}
}
