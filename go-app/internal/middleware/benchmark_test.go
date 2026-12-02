package middleware

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"
)

func init() {
	gin.SetMode(gin.ReleaseMode)
}

func BenchmarkQuineNarrator(b *testing.B) {
	b.Run("StandardJSON", func(b *testing.B) {
		r := gin.New()
		r.Use(QuineNarrator())
		r.GET("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"id": 1, "status": "reported"})
		})

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
		}
	})

	b.Run("VerboseEssence", func(b *testing.B) {
		r := gin.New()
		r.Use(QuineNarrator())
		r.GET("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"id": 1, "status": "reported"})
		})

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("X-Verbose-Essence", "true")
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
		}
	})

	b.Run("NonJSON", func(b *testing.B) {
		r := gin.New()
		r.Use(QuineNarrator())
		r.GET("/test", func(c *gin.Context) {
			c.String(http.StatusOK, "healthy")
		})

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
		}
	})
}

func BenchmarkSLAGuarantee(b *testing.B) {
	b.Run("PassThrough200", func(b *testing.B) {
		r := gin.New()
		r.Use(SLAGuarantee(true))
		r.GET("/test", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "healthy"})
		})

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
		}
	})

	b.Run("WrappedError", func(b *testing.B) {
		r := gin.New()
		r.Use(SLAGuarantee(true))
		r.GET("/test", func(c *gin.Context) {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		})

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
		}
	})
}

func BenchmarkStrictAccept(b *testing.B) {
	r := gin.New()
	r.Use(StrictAccept())
	r.POST("/incidents", func(c *gin.Context) {
		c.Status(http.StatusCreated)
	})

	b.Run("Pass", func(b *testing.B) {
		req := httptest.NewRequest(http.MethodPost, "/incidents", nil)
		req.Header.Set("Accept", RequiredAcceptMediaType)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
		}
	})

	b.Run("Reject", func(b *testing.B) {
		req := httptest.NewRequest(http.MethodPost, "/incidents", nil)
		req.Header.Set("Accept", "application/json")
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
		}
	})
}

func BenchmarkContentGatekeeper(b *testing.B) {
	r := gin.New()
	r.Use(ContentGatekeeper())
	r.POST("/incidents", func(c *gin.Context) {
		c.Status(http.StatusCreated)
	})

	cleanBody := []byte(`{"subject":"slow build","description":"ci takes too long"}`)
	teapotBody := []byte(`{"subject":"coffee machine","description":"no espresso left"}`)

	b.Run("Clean", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			req := httptest.NewRequest(http.MethodPost, "/incidents", bytes.NewReader(cleanBody))
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
		}
	})

	b.Run("TeapotRejected", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			req := httptest.NewRequest(http.MethodPost, "/incidents", bytes.NewReader(teapotBody))
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
		}
	})
}

func BenchmarkSubSecondPrecondition(b *testing.B) {
	recorded := time.Unix(1700000000, 123456789)
	epoch := fmt.Sprintf("%d", recorded.UnixNano())

	r := gin.New()
	r.Use(SubSecondPrecondition(func(_ context.Context, _ uint64) (time.Time, error) {
		return recorded, nil
	}))
	r.PATCH("/incidents/:id", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodPatch, "/incidents/1", nil)
	req.Header.Set("X-Nanosecond-Epoch", epoch)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
	}
}

func BenchmarkCompassionateRateLimiter_Parallel(b *testing.B) {
	r := gin.New()
	r.Use(CompassionateRateLimiter(rate.Limit(1e9), 1000000))
	r.GET("/incidents", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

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
			r.ServeHTTP(w, req)
			i++
		}
	})
}

func TestStrictAccept_GetFastPathAllocs(t *testing.T) {
	r := gin.New()
	r.Use(StrictAccept())
	r.GET("/incidents", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/incidents", nil)
	w := httptest.NewRecorder()
	allocs := testing.AllocsPerRun(100, func() {
		w.Body.Reset()
		r.ServeHTTP(w, req)
	})
	if allocs > 4 {
		t.Fatalf("expected <= 4 allocs on GET fast path, got %.1f", allocs)
	}
}
