//go:build linux

package httpapi

import (
	"context"
	"errors"
	"net/http"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/registry"
)

type apiError struct {
	status  int
	code    string
	message string
}

func (e *apiError) Error() string { return e.message }

var nativeResponses = []struct {
	cause error
	apiError
}{
	{registry.ErrAccessDenied, apiError{403, "forbidden", "the key is not granted access to this operation"}},
	{fastdb.CommitUncertain, apiError{503, "commit_uncertain", "commit outcome is uncertain, reconcile before retrying"}},
	{fastdb.InvalidArgument, apiError{400, "invalid_argument", "request contains an invalid argument"}},
	{fastdb.NotFound, apiError{404, "not_found", "requested record or resource does not exist"}},
	{fastdb.Conflict, apiError{409, "conflict", "the request conflicts with current state"}},
	{fastdb.LimitExceeded, apiError{413, "limit_exceeded", "the request exceeds a configured limit"}},
	{fastdb.Unsupported, apiError{422, "unsupported", "the requested operation is unsupported"}},
	{fastdb.Busy, apiError{503, "busy", "the requested resource is busy"}},
	{fastdb.Closed, apiError{503, "closed", "the requested resource is closed"}},
	{fastdb.OutOfMemory, apiError{503, "out_of_memory", "the storage engine could not allocate resources"}},
	{fastdb.IOError, apiError{500, "io_error", "the storage engine encountered an I/O error"}},
	{fastdb.Corruption, apiError{500, "corruption", "the storage engine detected corrupt data"}},
	{context.Canceled, apiError{408, "request_canceled", "the request was canceled"}},
	{context.DeadlineExceeded, apiError{504, "deadline_exceeded", "the request deadline expired"}},
}

func writeAPIError(w http.ResponseWriter, r *http.Request, err error) {
	mapping := resolveAPIError(err)
	writeError(w, r, mapping.status, mapping.code, mapping.message)
}

func resolveAPIError(err error) apiError {
	var requestErr *apiError
	if errors.As(err, &requestErr) {
		return *requestErr
	}
	for _, mapping := range nativeResponses {
		if errors.Is(err, mapping.cause) {
			return mapping.apiError
		}
	}
	return apiError{http.StatusInternalServerError, "internal_error", "the request could not be completed"}
}
