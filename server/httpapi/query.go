//go:build linux

package httpapi

import (
	"net/http"

	"github.com/Sanu-2004/fastdb/server/documents"
)

type documentOrder struct {
	Field     string `json:"field"`
	Direction string `json:"direction"`
}

func orderDetails(fields []documents.QueryOrder) []documentOrder {
	order := make([]documentOrder, 0, len(fields))
	for _, field := range fields {
		order = append(order, documentOrder(field))
	}
	return order
}

type queryStats struct {
	Plan             string `json:"plan"`
	Index            string `json:"index,omitempty"`
	SnapshotRevision string `json:"snapshot_revision"`
	Pages            int    `json:"pages"`
	Examined         int    `json:"examined"`
	ScannedBytes     int    `json:"scanned_bytes"`
	ReturnedBytes    int    `json:"returned_bytes"`
}

func (s *Server) queryDocuments(w http.ResponseWriter, r *http.Request) {
	input, ok := s.readCollectionPost(w, r)
	if !ok {
		return
	}
	var result documents.QueryResult
	var incarnation string
	err := s.withDocuments(r, func(store *documents.Store, id string) error {
		incarnation = id
		var err error
		result, err = store.QueryWithSnapshotWait(r.Context(), r.PathValue("collection"), input)
		return err
	})
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	rows := make([]documentBatchResult, 0, len(result.Documents))
	for _, doc := range result.Documents {
		rows = append(rows, documentBatchResult{
			ID: doc.ID, ETag: documentETag(incarnation, doc.Revision), documentResponse: documentResult(doc),
		})
	}
	stats := result.Stats
	writeJSON(w, r, http.StatusOK, struct {
		Documents  []documentBatchResult `json:"documents"`
		More       bool                  `json:"more"`
		NextCursor string                `json:"next_cursor,omitempty"`
		Stats      queryStats            `json:"stats"`
	}{
		Documents: rows, More: result.HasMore, NextCursor: result.NextCursor,
		Stats: queryStats{
			Plan: stats.Plan, Index: stats.Index, SnapshotRevision: decimal(stats.SnapshotRevision),
			Pages: stats.Pages, Examined: stats.Examined,
			ScannedBytes: stats.ScannedBytes, ReturnedBytes: stats.ReturnedBytes,
		},
	})
}

func (s *Server) explainQuery(w http.ResponseWriter, r *http.Request) {
	input, ok := s.readCollectionPost(w, r)
	if !ok {
		return
	}
	var plan documents.QueryPlan
	err := s.withDocuments(r, func(store *documents.Store, _ string) error {
		var err error
		plan, err = store.ExplainQuery(r.Context(), r.PathValue("collection"), input)
		return err
	})
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, struct {
		Strategy       string          `json:"strategy"`
		Index          string          `json:"index,omitempty"`
		Order          []documentOrder `json:"order"`
		Limit          int             `json:"limit"`
		MaxScanned     int             `json:"max_scanned"`
		MaxScanBytes   int             `json:"max_scan_bytes"`
		MaxResultBytes int             `json:"max_result_bytes"`
		MaxSortBytes   int             `json:"max_sort_bytes"`
	}{
		Strategy: plan.Strategy, Index: plan.Index, Order: orderDetails(plan.Order), Limit: plan.Limit,
		MaxScanned: plan.MaxScanned, MaxScanBytes: plan.MaxScanBytes,
		MaxResultBytes: plan.MaxResultBytes, MaxSortBytes: plan.MaxSortBytes,
	})
}
