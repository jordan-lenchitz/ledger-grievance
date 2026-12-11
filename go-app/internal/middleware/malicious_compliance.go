package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/telemetry"
)

// RequiredAcceptMediaType is the exact media type required for mutating incident requests.
const (
	RequiredAcceptMediaType = "application/vnd.ledger-grievance.v1+json; charset=utf-8"
	maxGatekeeperBodyBytes  = 1 << 20 // 1 MiB
)

var (
	refusedAlternates = strings.Join([]string{
		`{"application/json" 0.0}`,
		`{"*/*" 0.0}`,
		`{"application/xml" 0.0}`,
		`{"text/plain" 0.0}`,
		`{"text/html" 0.0}`,
		`{"text/csv" 0.0}`,
		`{"application/x-yaml" 0.0}`,
		`{"application/toml" 0.0}`,
		`{"application/cbor" 0.0}`,
		`{"application/msgpack" 0.0}`,
		`{"application/protobuf" 0.0}`,
		`{"application/octet-stream" 0.0}`,
	}, ", ")

	teapotKeywords = []string{"coffee", "espresso", "teapot", "caffeine", "burnout"}
	legalKeywords  = []string{"nda", "vendor", "subpoena", "litigation", "counsel", "@"}
)

// StrictAccept enforces literal Accept header negotiation on mutating /incidents endpoints.
func StrictAccept() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !isMutatingIncidentRequest(r.Method, r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}

			accept := strings.TrimSpace(r.Header.Get("Accept"))
			if !containsFoldASCII(accept, "application/vnd.ledger-grievance.v1+json") || !containsFoldASCII(accept, "charset=utf-8") {
				w.Header().Set("Alternates", refusedAlternates)
				writeJSON(w, http.StatusNotAcceptable, map[string]any{
					"error":           "not acceptable: explicit Accept: application/vnd.ledger-grievance.v1+json; charset=utf-8 is required; wildcards and generic application/json are refused",
					"received_accept": r.Header.Get("Accept"),
					"path":            r.URL.Path,
				})
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func isMutatingIncidentRequest(method, path string) bool {
	if !strings.HasPrefix(path, "/incidents") {
		return false
	}
	return method == http.MethodPost || method == http.MethodPatch || method == http.MethodDelete
}

// ContentGatekeeper enforces RFC 2324 (418) and RFC 9110 (451) content rules on POST /incidents.
func ContentGatekeeper() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/incidents" || r.Body == nil {
				next.ServeHTTP(w, r)
				return
			}

			buf := acquireBuffer()
			defer releaseBuffer(buf)
			if _, err := io.Copy(buf, io.LimitReader(r.Body, maxGatekeeperBodyBytes)); err != nil {
				next.ServeHTTP(w, r)
				return
			}
			body := buf.Bytes()
			r.Body = io.NopCloser(bytes.NewReader(body))
			if len(body) == 0 {
				next.ServeHTTP(w, r)
				return
			}

			// Fast path: skip JSON unmarshaling unless a restricted keyword or
			// JSON escape sequence (\uXXXX) appears anywhere in the raw body.
			if bytes.IndexByte(body, '\\') < 0 {
				possibleMatch := false
				for _, kw := range teapotKeywords {
					if containsFoldASCIIBytes(body, kw) {
						possibleMatch = true
						break
					}
				}
				if !possibleMatch {
					for _, kw := range legalKeywords {
						if containsFoldASCIIBytes(body, kw) {
							possibleMatch = true
							break
						}
					}
				}
				if !possibleMatch {
					next.ServeHTTP(w, r)
					return
				}
			}

			var payload struct {
				Subject     string `json:"subject"`
				Description string `json:"description"`
			}
			if err := json.Unmarshal(body, &payload); err != nil {
				next.ServeHTTP(w, r)
				return
			}

			for _, kw := range teapotKeywords {
				if containsFoldASCII(payload.Subject, kw) || containsFoldASCII(payload.Description, kw) {
					writeJSON(w, http.StatusTeapot, map[string]any{
						"error":   "RFC 2324 compliance: this server is a teapot and cannot brew coffee, espresso, or burnout grievances",
						"keyword": kw,
						"path":    r.URL.Path,
					})
					return
				}
			}

			for _, kw := range legalKeywords {
				if containsFoldASCII(payload.Subject, kw) || containsFoldASCII(payload.Description, kw) {
					w.Header().Set("Link", `<https://example.com/nda>; rel="blocked-by"`)
					writeJSON(w, http.StatusUnavailableForLegalReasons, map[string]any{
						"error":   "RFC 9110 / 451 compliance: grievance references restricted legal, vendor, or named party terms",
						"keyword": kw,
						"path":    r.URL.Path,
					})
					return
				}
			}

			next.ServeHTTP(w, r)
		})
	}
}

// RecordedAtLookup retrieves an incident's RecordedAt timestamp by ID.
type RecordedAtLookup func(ctx context.Context, id uint64) (time.Time, error)

// SubSecondPrecondition rejects RFC 1123 1-second If-Unmodified-Since headers and requires
// nanosecond-exact X-Nanosecond-Epoch matching on PATCH and DELETE /incidents/{id}.
func SubSecondPrecondition(lookup RecordedAtLookup) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if (r.Method != http.MethodPatch && r.Method != http.MethodDelete) || !strings.HasPrefix(r.URL.Path, "/incidents/") {
				next.ServeHTTP(w, r)
				return
			}

			if r.Header.Get("If-Unmodified-Since") != "" {
				writeJSON(w, http.StatusPreconditionFailed, map[string]any{
					"error": "RFC 9110 HTTP-date lacks nanosecond precision; supply X-Nanosecond-Epoch instead of If-Unmodified-Since",
					"path":  r.URL.Path,
				})
				return
			}

			rawEpoch := strings.TrimSpace(r.Header.Get("X-Nanosecond-Epoch"))
			if rawEpoch == "" {
				writeJSON(w, http.StatusPreconditionFailed, map[string]any{
					"error": "missing X-Nanosecond-Epoch header; sub-second proof of state is required before mutating history",
					"path":  r.URL.Path,
				})
				return
			}

			clientNano, err := strconv.ParseInt(rawEpoch, 10, 64)
			if err != nil {
				writeJSON(w, http.StatusPreconditionFailed, map[string]any{
					"error": "invalid X-Nanosecond-Epoch header: must be a base-10 int64 Unix nanosecond timestamp",
					"path":  r.URL.Path,
				})
				return
			}

			idStr := strings.TrimPrefix(r.URL.Path, "/incidents/")
			if strings.Contains(idStr, "/") {
				next.ServeHTTP(w, r)
				return
			}

			id, err := strconv.ParseUint(idStr, 10, 64)
			if err != nil {
				next.ServeHTTP(w, r)
				return
			}

			if lookup == nil {
				next.ServeHTTP(w, r)
				return
			}

			recordedAt, err := lookup(r.Context(), id)
			if err != nil {
				if errors.Is(err, domain.ErrNotFound) {
					writeJSON(w, http.StatusNotFound, map[string]any{
						"error": "Incident not found",
						"path":  r.URL.Path,
					})
					return
				}
				resp := map[string]any{
					"error": "An unexpected error occurred in the system.",
					"path":  r.URL.Path,
				}
				if reqID := telemetry.RequestIDFromContext(r.Context()); reqID != "" {
					resp["request_id"] = reqID
				}
				writeJSON(w, http.StatusInternalServerError, resp)
				return
			}

			if recordedAt.UnixNano() != clientNano {
				writeJSON(w, http.StatusPreconditionFailed, map[string]any{
					"error":                 "X-Nanosecond-Epoch mismatch: your perception of recorded_at is stale by at least one nanosecond",
					"expected_unix_nano_if": "check recorded_at",
					"path":                  r.URL.Path,
				})
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
