package middleware

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func BenchmarkQuineNarrator(b *testing.B) {
	b.Run("StandardJSON", func(b *testing.B) {
		h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, map[string]any{"id": 1, "status": "reported"})
		}), QuineNarrator())

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		b.ReportAllocs()
		for b.Loop() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
		}
	})

	b.Run("VerboseEssence", func(b *testing.B) {
		h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, map[string]any{"id": 1, "status": "reported"})
		}), QuineNarrator())

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("X-Verbose-Essence", "true")
		b.ReportAllocs()
		for b.Loop() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
		}
	})

	b.Run("NonJSON", func(b *testing.B) {
		h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("healthy"))
		}), QuineNarrator())

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		b.ReportAllocs()
		for b.Loop() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
		}
	})
}

func BenchmarkSLAGuarantee(b *testing.B) {
	b.Run("PassThrough200", func(b *testing.B) {
		h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, map[string]any{"status": "healthy"})
		}), SLAGuarantee(true))

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		b.ReportAllocs()
		for b.Loop() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
		}
	})

	b.Run("WrappedError", func(b *testing.B) {
		h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		}), SLAGuarantee(true))

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		b.ReportAllocs()
		for b.Loop() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
		}
	})
}

func BenchmarkStrictAccept(b *testing.B) {
	h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}), StrictAccept())

	b.Run("Pass", func(b *testing.B) {
		req := httptest.NewRequest(http.MethodPost, "/incidents", nil)
		req.Header.Set("Accept", RequiredAcceptMediaType)
		b.ReportAllocs()
		for b.Loop() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
		}
	})

	b.Run("Reject", func(b *testing.B) {
		req := httptest.NewRequest(http.MethodPost, "/incidents", nil)
		req.Header.Set("Accept", "application/json")
		b.ReportAllocs()
		for b.Loop() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
		}
	})
}

func BenchmarkContentGatekeeper(b *testing.B) {
	h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}), ContentGatekeeper())

	cleanBody := []byte(`{"subject":"slow build","description":"ci takes too long"}`)
	teapotBody := []byte(`{"subject":"coffee machine","description":"no espresso left"}`)

	b.Run("Clean", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			req := httptest.NewRequest(http.MethodPost, "/incidents", bytes.NewReader(cleanBody))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
		}
	})

	b.Run("TeapotRejected", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			req := httptest.NewRequest(http.MethodPost, "/incidents", bytes.NewReader(teapotBody))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
		}
	})
}

func BenchmarkSubSecondPrecondition(b *testing.B) {
	recorded := time.Unix(1700000000, 123456789)
	epoch := fmt.Sprintf("%d", recorded.UnixNano())

	h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}), SubSecondPrecondition(func(_ context.Context, _ uint64) (time.Time, error) {
		return recorded, nil
	}))

	req := httptest.NewRequest(http.MethodPatch, "/incidents/1", nil)
	req.Header.Set("X-Nanosecond-Epoch", epoch)

	b.ReportAllocs()
	for b.Loop() {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
	}
}

func BenchmarkCompassionateRateLimiter_Parallel(b *testing.B) {
	h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}), CompassionateRateLimiter(rate.Limit(1e9), 1000000))

	ips := make([]string, 64)
	for i := range ips {
		ips[i] = fmt.Sprintf("10.0.0.%d:12345", i+1)
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			req := httptest.NewRequest(http.MethodGet, "/incidents", nil)
			req.RemoteAddr = ips[i&63]
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			i++
		}
	})
}

func TestStrictAccept_GetFastPathAllocs(t *testing.T) {
	h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}), StrictAccept())

	req := httptest.NewRequest(http.MethodGet, "/incidents", nil)
	w := httptest.NewRecorder()
	allocs := testing.AllocsPerRun(100, func() {
		w.Body.Reset()
		h.ServeHTTP(w, req)
	})
	if allocs > 0 {
		t.Fatalf("expected 0 allocs on GET fast path, got %.1f", allocs)
	}
}
