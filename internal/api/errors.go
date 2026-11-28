package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/kernelv5/envpin/internal/auth"
	"github.com/kernelv5/envpin/internal/store"
	"github.com/kernelv5/envpin/internal/version"
	"github.com/kernelv5/envpin/internal/wire"
)

// Body limits (SPEC 3: values up to 1 MB; the item body is JSON, so it gets headroom).
const (
	maxItemBody = 8 << 20
	maxJSONBody = 64 << 10
)

// retryAfterSeconds is sent with every 429: the failed-auth window is one minute.
const retryAfterSeconds = "60"

func versionString() string { return version.Version }

// apiError is an error with a fixed HTTP status. Its message is safe to send to clients
// and must never contain a secret value.
type apiError struct {
	Status int
	Code   string
	Msg    string
}

func (e *apiError) Error() string { return e.Msg }

func errBad(format string, a ...any) *apiError {
	return &apiError{http.StatusBadRequest, wire.CodeBadRequest, fmt.Sprintf(format, a...)}
}
func errNotFound(msg string) *apiError {
	return &apiError{http.StatusNotFound, wire.CodeNotFound, msg}
}
func errConflict(msg string) *apiError {
	return &apiError{http.StatusConflict, wire.CodeConflict, msg}
}
func errForbidden(msg string) *apiError {
	return &apiError{http.StatusForbidden, wire.CodeForbidden, msg}
}

// mapStoreError converts an error from the store, auth or request decoding into an HTTP
// status, error code and a client-safe message. Anything unexpected becomes a generic 500.
func mapStoreError(err error) (status int, code, msg string) {
	var ae *apiError
	var mbe *http.MaxBytesError
	switch {
	case errors.As(err, &ae):
		return ae.Status, ae.Code, ae.Msg
	case errors.As(err, &mbe):
		return http.StatusRequestEntityTooLarge, wire.CodeTooLarge, "request body too large"
	case errors.Is(err, auth.ErrRateLimited):
		return http.StatusTooManyRequests, wire.CodeRateLimited, auth.ErrRateLimited.Error()
	case errors.Is(err, auth.ErrCSRF):
		return http.StatusForbidden, wire.CodeForbidden, auth.ErrCSRF.Error()
	case errors.Is(err, auth.ErrUnauthenticated):
		return http.StatusUnauthorized, wire.CodeUnauthorized, auth.ErrUnauthenticated.Error()
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound, wire.CodeNotFound, err.Error()
	case errors.Is(err, store.ErrExists), errors.Is(err, store.ErrNotEmpty):
		return http.StatusConflict, wire.CodeConflict, err.Error()
	case errors.Is(err, store.ErrInvalid):
		return http.StatusBadRequest, wire.CodeBadRequest, strings.TrimPrefix(err.Error(), store.ErrInvalid.Error()+": ")
	}
	return http.StatusInternalServerError, wire.CodeInternal, "internal server error"
}

// writeError writes {"error":{"code","message"}} with the given status.
func writeError(w http.ResponseWriter, status int, code, msg string) {
	if status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", retryAfterSeconds)
	}
	writeJSON(w, status, wire.ErrorBody{Error: wire.ErrorDetail{Code: code, Message: msg}})
}

// writeErr maps err and writes it. Internal errors are logged (without request data) and
// answered with a generic message.
func (a *API) writeErr(w http.ResponseWriter, err error) {
	status, code, msg := mapStoreError(err)
	if status == http.StatusInternalServerError {
		a.logf("internal error: %v", err)
	}
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="envpin"`)
	}
	writeError(w, status, code, msg)
}

// writeJSON writes v as JSON with the given status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		status = http.StatusInternalServerError
		b = []byte(`{"error":{"code":"internal","message":"internal server error"}}`)
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n'))
}

// decodeJSON reads one JSON document into v: unknown fields and trailing data are errors,
// and the body is capped at limit bytes (exceeding it maps to 413). Error messages never
// echo any part of the body.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	if r.Body == nil {
		return errBad("request body is required")
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		var ute *json.UnmarshalTypeError
		switch {
		case errors.As(err, &mbe):
			return err
		case errors.Is(err, io.EOF):
			return errBad("request body is required")
		case errors.As(err, &ute):
			return errBad("field %q has the wrong type", ute.Field)
		case strings.HasPrefix(err.Error(), "json: unknown field "):
			return errBad("%s", err.Error())
		}
		return errBad("request body is not valid JSON")
	}
	if _, err := dec.Token(); err != io.EOF {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return err
		}
		return errBad("unexpected data after the JSON body")
	}
	return nil
}

// boolParam reads an optional boolean query parameter.
func boolParam(r *http.Request, name string) (bool, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, errBad("query parameter %q must be true or false", name)
	}
	return b, nil
}
