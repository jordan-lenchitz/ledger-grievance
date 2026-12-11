package handler

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/middleware"
)

func FuzzListIncidentsQuery(f *testing.F) {
	f.Add("limit=10&offset=0")
	f.Add("limit=999&offset=-5")
	f.Add("q=wholesome&status=reported")
	f.Add("limit=abc&offset=def")
	f.Add("limit=0&offset=0")
	f.Add("limit=200&offset=999999999999999999999")

	h := NewIncidentHandler(&fakeIncidentService{
		listFn: func(_ context.Context, _ domain.ListParams) (domain.ListResult, error) {
			return domain.ListResult{}, nil
		},
	})

	f.Fuzz(func(t *testing.T, query string) {
		req, err := http.NewRequest(http.MethodGet, "/incidents?"+query, nil)
		if err != nil {
			return
		}
		w := httptest.NewRecorder()
		h.ListIncidents(w, req)
	})
}

func FuzzMaliciousComplianceMiddleware(f *testing.F) {
	f.Add("POST", "/incidents", "application/json", "", "", `{"subject":"coffee","description":"burnout"}`)
	f.Add("POST", "/incidents", middleware.RequiredAcceptMediaType, "", "", `{"subject":"ok","description":"fine"}`)
	f.Add("PATCH", "/incidents/1", middleware.RequiredAcceptMediaType, "Mon, 02 Jan 2006 15:04:05 GMT", "1700000000000000000", `{}`)
	f.Add("DELETE", "/incidents/1", "*/*", "", "not-a-num", ``)

	h := middleware.Chain(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		}),
		middleware.SLAGuarantee(false),
		middleware.StrictAccept(),
		middleware.ContentGatekeeper(),
		middleware.SubSecondPrecondition(func(_ context.Context, _ uint64) (time.Time, error) {
			return time.Unix(1700000000, 0), nil
		}),
	)

	f.Fuzz(func(t *testing.T, method, path, accept, ifUnmod, nanoEpoch, body string) {
		if method != http.MethodPost && method != http.MethodPatch && method != http.MethodDelete && method != http.MethodGet {
			return
		}
		req, err := http.NewRequest(method, path, bytes.NewBufferString(body))
		if err != nil {
			return
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		if ifUnmod != "" {
			req.Header.Set("If-Unmodified-Since", ifUnmod)
		}
		if nanoEpoch != "" {
			req.Header.Set("X-Nanosecond-Epoch", nanoEpoch)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
	})
}
