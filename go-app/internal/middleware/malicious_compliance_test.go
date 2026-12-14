package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStrictAccept(t *testing.T) {
	tests := []struct {
		name           string
		method         string
		path           string
		accept         string
		wantStatus     int
		wantAlternates bool
	}{
		{
			name:           "rejects wildcard accept on POST /incidents",
			method:         http.MethodPost,
			path:           "/incidents",
			accept:         "*/*",
			wantStatus:     http.StatusNotAcceptable,
			wantAlternates: true,
		},
		{
			name:           "rejects generic application/json on PATCH",
			method:         http.MethodPatch,
			path:           "/incidents/1",
			accept:         "application/json",
			wantStatus:     http.StatusNotAcceptable,
			wantAlternates: true,
		},
		{
			name:           "rejects missing accept on DELETE",
			method:         http.MethodDelete,
			path:           "/incidents/1",
			accept:         "",
			wantStatus:     http.StatusNotAcceptable,
			wantAlternates: true,
		},
		{
			name:           "rejects missing charset=utf-8",
			method:         http.MethodPost,
			path:           "/incidents",
			accept:         "application/vnd.ledger-grievance.v1+json",
			wantStatus:     http.StatusNotAcceptable,
			wantAlternates: true,
		},
		{
			name:       "allows exact vendor media type with charset",
			method:     http.MethodPost,
			path:       "/incidents",
			accept:     RequiredAcceptMediaType,
			wantStatus: http.StatusOK,
		},
		{
			name:       "exempts GET /incidents",
			method:     http.MethodGet,
			path:       "/incidents",
			accept:     "*/*",
			wantStatus: http.StatusOK,
		},
		{
			name:       "exempts non-incident routes",
			method:     http.MethodPost,
			path:       "/health",
			accept:     "application/json",
			wantStatus: http.StatusOK,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			}), StrictAccept())

			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.accept != "" {
				req.Header.Set("Accept", tc.accept)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)

			assert.Equal(t, tc.wantStatus, w.Code)
			if tc.wantAlternates {
				alt := w.Header().Get("Alternates")
				assert.NotEmpty(t, alt)
				assert.Equal(t, 12, len(strings.Split(alt, ", ")))
			}
		})
	}
}

func TestContentGatekeeper(t *testing.T) {
	tests := []struct {
		name       string
		subject    string
		desc       string
		wantStatus int
		wantLink   string
	}{
		{
			name:       "coffee triggers 418",
			subject:    "Need coffee",
			desc:       "The breakroom is out of beans",
			wantStatus: http.StatusTeapot,
		},
		{
			name:       "burnout triggers 418",
			subject:    "Sprint",
			desc:       "Experiencing severe burnout",
			wantStatus: http.StatusTeapot,
		},
		{
			name:       "NDA triggers 451 with Link header",
			subject:    "Vendor issue",
			desc:       "Blocked by NDA",
			wantStatus: http.StatusUnavailableForLegalReasons,
			wantLink:   `<https://example.com/nda>; rel="blocked-by"`,
		},
		{
			name:       "at-mention triggers 451",
			subject:    "Escalation",
			desc:       "Paging @bob about this",
			wantStatus: http.StatusUnavailableForLegalReasons,
			wantLink:   `<https://example.com/nda>; rel="blocked-by"`,
		},
		{
			name:       "clean payload passes through intact",
			subject:    "CI pipeline flaked",
			desc:       "Unit test timed out waiting on lock",
			wantStatus: http.StatusCreated,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("POST /incidents", func(w http.ResponseWriter, r *http.Request) {
				var got map[string]any
				require.NoError(t, json.NewDecoder(r.Body).Decode(&got))
				writeJSON(w, http.StatusCreated, got)
			})
			h := Chain(mux, ContentGatekeeper())

			body, err := json.Marshal(map[string]string{
				"subject":     tc.subject,
				"description": tc.desc,
			})
			require.NoError(t, err)

			req := httptest.NewRequest(http.MethodPost, "/incidents", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)

			assert.Equal(t, tc.wantStatus, w.Code)
			if tc.wantLink != "" {
				assert.Equal(t, tc.wantLink, w.Header().Get("Link"))
			}
		})
	}
}

func TestSubSecondPrecondition(t *testing.T) {
	recorded := time.Unix(1700000000, 123456789).UTC()

	lookup := func(_ context.Context, id uint64) (time.Time, error) {
		if id == 999 {
			return time.Time{}, domain.ErrNotFound
		}
		return recorded, nil
	}

	tests := []struct {
		name              string
		method            string
		path              string
		ifUnmodifiedSince string
		nanoEpoch         string
		wantStatus        int
	}{
		{
			name:              "rejects RFC 1123 If-Unmodified-Since",
			method:            http.MethodPatch,
			path:              "/incidents/1",
			ifUnmodifiedSince: recorded.Format(http.TimeFormat),
			nanoEpoch:         strconv.FormatInt(recorded.UnixNano(), 10),
			wantStatus:        http.StatusPreconditionFailed,
		},
		{
			name:       "rejects missing X-Nanosecond-Epoch",
			method:     http.MethodPatch,
			path:       "/incidents/1",
			wantStatus: http.StatusPreconditionFailed,
		},
		{
			name:       "rejects non-numeric X-Nanosecond-Epoch",
			method:     http.MethodDelete,
			path:       "/incidents/1",
			nanoEpoch:  "not-a-number",
			wantStatus: http.StatusPreconditionFailed,
		},
		{
			name:       "rejects off-by-one nanosecond",
			method:     http.MethodPatch,
			path:       "/incidents/1",
			nanoEpoch:  strconv.FormatInt(recorded.UnixNano()-1, 10),
			wantStatus: http.StatusPreconditionFailed,
		},
		{
			name:       "returns 404 when incident does not exist",
			method:     http.MethodDelete,
			path:       "/incidents/999",
			nanoEpoch:  strconv.FormatInt(recorded.UnixNano(), 10),
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "allows exact nanosecond match on PATCH",
			method:     http.MethodPatch,
			path:       "/incidents/1",
			nanoEpoch:  strconv.FormatInt(recorded.UnixNano(), 10),
			wantStatus: http.StatusOK,
		},
		{
			name:       "allows exact nanosecond match on DELETE",
			method:     http.MethodDelete,
			path:       "/incidents/1",
			nanoEpoch:  strconv.FormatInt(recorded.UnixNano(), 10),
			wantStatus: http.StatusOK,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("PATCH /incidents/{id}", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
			mux.HandleFunc("DELETE /incidents/{id}", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
			h := Chain(mux, SubSecondPrecondition(lookup))

			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.ifUnmodifiedSince != "" {
				req.Header.Set("If-Unmodified-Since", tc.ifUnmodifiedSince)
			}
			if tc.nanoEpoch != "" {
				req.Header.Set("X-Nanosecond-Epoch", tc.nanoEpoch)
			}

			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)

			assert.Equal(t, tc.wantStatus, w.Code)
		})
	}
}

func TestMaliciousCompliance_EdgePaths(t *testing.T) {
	t.Run("ContentGatekeeper passes non-POST, empty body, invalid JSON, and handles escaped keywords", func(t *testing.T) {
		h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusAccepted)
		}), ContentGatekeeper())

		// Non-POST bypass
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/incidents", nil))
		assert.Equal(t, http.StatusAccepted, w.Code)

		// Empty body bypass
		w = httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/incidents", bytes.NewReader(nil)))
		assert.Equal(t, http.StatusAccepted, w.Code)

		// Invalid JSON with backslash passes through to downstream handler
		w = httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/incidents", bytes.NewBufferString(`{"subject":"\broken`)))
		assert.Equal(t, http.StatusAccepted, w.Code)

		// Unicode-escaped coffee triggers 418
		w = httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/incidents", bytes.NewBufferString(`{"subject":"\u0063offee","description":"ok"}`)))
		assert.Equal(t, http.StatusTeapot, w.Code)
	})

	t.Run("SubSecondPrecondition subpaths, non-numeric id, nil lookup, and 500 lookup error", func(t *testing.T) {
		passHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})

		// Non-mutating method passes through
		hNil := Chain(passHandler, SubSecondPrecondition(nil))
		w := httptest.NewRecorder()
		hNil.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/incidents/1", nil))
		assert.Equal(t, http.StatusOK, w.Code)

		// Nil lookup passes through once header parses
		req := httptest.NewRequest(http.MethodPatch, "/incidents/1", nil)
		req.Header.Set("X-Nanosecond-Epoch", "12345")
		w = httptest.NewRecorder()
		hNil.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code)

		// Subpath (/incidents/1/vouch) and non-uint ID pass through
		for _, path := range []string{"/incidents/1/vouch", "/incidents/abc"} {
			r := httptest.NewRequest(http.MethodPatch, path, nil)
			r.Header.Set("X-Nanosecond-Epoch", "12345")
			rec := httptest.NewRecorder()
			hNil.ServeHTTP(rec, r)
			assert.Equal(t, http.StatusOK, rec.Code)
		}

		// Lookup generic error returns 500 with request_id
		hErr := Chain(passHandler, RequestID(), SubSecondPrecondition(func(_ context.Context, _ uint64) (time.Time, error) {
			return time.Time{}, assert.AnError
		}))
		reqErr := httptest.NewRequest(http.MethodPatch, "/incidents/1", nil)
		reqErr.Header.Set("X-Nanosecond-Epoch", "12345")
		reqErr.Header.Set("X-Request-ID", "req-500-test")
		wErr := httptest.NewRecorder()
		hErr.ServeHTTP(wErr, reqErr)
		assert.Equal(t, http.StatusInternalServerError, wErr.Code)
		assert.Contains(t, wErr.Body.String(), "req-500-test")
	})
}
