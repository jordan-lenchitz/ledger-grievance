package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSLAGuarantee(t *testing.T) {
	tests := []struct {
		name           string
		alwaysWrap     bool
		slaHeader      string
		handlerStatus  int
		handlerJSON    map[string]any
		handlerRaw     string
		wantWireStatus int
		wantRealHeader string
		wantBodyStatus int
	}{
		{
			name:           "disabled without alwaysWrap or header",
			alwaysWrap:     false,
			handlerStatus:  http.StatusNotFound,
			handlerJSON:    map[string]any{"error": "missing"},
			wantWireStatus: http.StatusNotFound,
		},
		{
			name:           "wraps 404 via header into 200 OK",
			alwaysWrap:     false,
			slaHeader:      "100-percent",
			handlerStatus:  http.StatusNotFound,
			handlerJSON:    map[string]any{"error": "missing"},
			wantWireStatus: http.StatusOK,
			wantRealHeader: "404",
			wantBodyStatus: http.StatusNotFound,
		},
		{
			name:           "wraps 418 via alwaysWrap into 200 OK",
			alwaysWrap:     true,
			handlerStatus:  http.StatusTeapot,
			handlerJSON:    map[string]any{"error": "teapot"},
			wantWireStatus: http.StatusOK,
			wantRealHeader: "418",
			wantBodyStatus: http.StatusTeapot,
		},
		{
			name:           "wraps non-JSON 503 into JSON 200 OK",
			alwaysWrap:     true,
			handlerStatus:  http.StatusServiceUnavailable,
			handlerRaw:     "upstream down",
			wantWireStatus: http.StatusOK,
			wantRealHeader: "503",
			wantBodyStatus: http.StatusServiceUnavailable,
		},
		{
			name:           "passes 200 OK through without X-Real-HTTP-Status",
			alwaysWrap:     true,
			handlerStatus:  http.StatusOK,
			handlerJSON:    map[string]any{"status": "healthy"},
			wantWireStatus: http.StatusOK,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.handlerRaw != "" {
					w.Header().Set("Content-Type", "text/plain; charset=utf-8")
					w.WriteHeader(tc.handlerStatus)
					_, _ = w.Write([]byte(tc.handlerRaw))
					return
				}
				writeJSON(w, tc.handlerStatus, tc.handlerJSON)
			}), SLAGuarantee(tc.alwaysWrap))

			req := httptest.NewRequest(http.MethodGet, "/test", nil)
			if tc.slaHeader != "" {
				req.Header.Set("X-SLA-Mode", tc.slaHeader)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)

			assert.Equal(t, tc.wantWireStatus, w.Code)
			assert.Equal(t, tc.wantRealHeader, w.Header().Get("X-Real-HTTP-Status"))

			if tc.wantBodyStatus != 0 {
				var body map[string]any
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
				assert.Equal(t, float64(tc.wantBodyStatus), body["actual_status_code"])
			}
		})
	}
}

func TestSLAGuarantee_WithQuineNarrator(t *testing.T) {
	h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "boom"})
	}), SLAGuarantee(true), QuineNarrator())

	req := httptest.NewRequest(http.MethodGet, "/fail?verbose_essence=true", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "500", w.Header().Get("X-Real-HTTP-Status"))

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, float64(500), body["actual_status_code"])
	assert.Contains(t, body, "narrative")
	assert.Contains(t, body, "essence")
}

func TestSLAGuarantee_LeadingWhitespaceAndExistingKey(t *testing.T) {
	t.Run("leading whitespace JSON object uses secondary splice buffer", func(t *testing.T) {
		h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("  {\"error\":\"bad\"}  "))
		}), SLAGuarantee(true))

		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ws", nil))
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, "400", w.Header().Get("X-Real-HTTP-Status"))

		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, float64(400), body["actual_status_code"])
	})

	t.Run("pre-existing actual_status_code falls back to map overwrite", func(t *testing.T) {
		h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusTeapot, map[string]any{"actual_status_code": 200, "msg": "override"})
		}), SLAGuarantee(true))

		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/dup", nil))
		assert.Equal(t, http.StatusOK, w.Code)

		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, float64(418), body["actual_status_code"])
	})
}
