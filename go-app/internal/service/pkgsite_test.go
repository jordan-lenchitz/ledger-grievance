package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPkgsiteClient_GetPackage(t *testing.T) {
	tests := []struct {
		name           string
		path           string
		serverResponse any
		status         int
		expectedPkg    *domain.Package
		wantNotFound   bool
		wantStatusCode int
	}{
		{
			name: "Success - Standard Library",
			path: "fmt",
			serverResponse: domain.Package{
				Path:              "fmt",
				IsStandardLibrary: true,
				Synopsis:          "Package fmt implements formatted I/O.",
			},
			status: http.StatusOK,
			expectedPkg: &domain.Package{
				Path:              "fmt",
				IsStandardLibrary: true,
				Synopsis:          "Package fmt implements formatted I/O.",
			},
		},
		{
			name:         "Error - Not Found",
			path:         "nonexistent",
			status:       http.StatusNotFound,
			wantNotFound: true,
		},
		{
			name:           "Error - Internal Server Error",
			path:           "broken",
			status:         http.StatusInternalServerError,
			wantStatusCode: http.StatusInternalServerError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				if tt.serverResponse != nil {
					_ = json.NewEncoder(w).Encode(tt.serverResponse)
				}
			}))
			defer server.Close()

			client := NewPkgsiteClient(WithBaseURL(server.URL))
			pkg, err := client.GetPackage(t.Context(), tt.path)

			switch {
			case tt.wantNotFound:
				assert.ErrorIs(t, err, ErrPackageNotFound)
			case tt.wantStatusCode != 0:
				var upErr *UpstreamStatusError
				require.ErrorAs(t, err, &upErr)
				assert.Equal(t, tt.wantStatusCode, upErr.StatusCode)
			default:
				require.NoError(t, err)
				assert.Equal(t, tt.expectedPkg, pkg)
			}
		})
	}
}

func TestPkgsiteClient_Search(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/search", r.URL.Path)
		assert.Equal(t, "query", r.URL.Query().Get("q"))

		resp := domain.PaginatedResponse[domain.SearchResult]{
			Items: []domain.SearchResult{
				{PackagePath: "github.com/test/pkg", Synopsis: "a test package"},
			},
			Total: 1,
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	client := NewPkgsiteClient(WithBaseURL(server.URL))
	res, err := client.Search(t.Context(), "query")

	require.NoError(t, err)
	assert.Equal(t, 1, res.Total)
	assert.Equal(t, "github.com/test/pkg", res.Items[0].PackagePath)
}

func TestPkgsiteClient_SingleflightCoalescesConcurrentRequests(t *testing.T) {
	var hits atomic.Int32
	gate := make(chan struct{})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		<-gate
		_ = json.NewEncoder(w).Encode(domain.Package{Path: "fmt", IsStandardLibrary: true})
	}))
	defer server.Close()

	client := NewPkgsiteClient(WithBaseURL(server.URL))

	const callers = 8
	var wg sync.WaitGroup
	errs := make([]error, callers)
	for i := range callers {
		wg.Go(func() {
			_, errs[i] = client.GetPackage(t.Context(), "fmt")
		})
	}

	// Wait until the single upstream request reaches the server, then release all waiters.
	require.Eventually(t, func() bool { return hits.Load() == 1 }, time.Second, 5*time.Millisecond)
	close(gate)
	wg.Wait()

	for i, err := range errs {
		require.NoError(t, err, "caller %d failed", i)
	}
	assert.Equal(t, int32(1), hits.Load(), "singleflight should collapse concurrent misses into one upstream call")
}

func TestPkgsiteCache_TTLExpiryWithSynctest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := newPkgsiteCache(30*time.Second, 16)
		cache.set("/package/fmt", domain.Package{Path: "fmt"})

		got, ok := cache.get("/package/fmt")
		require.True(t, ok)
		assert.Equal(t, domain.Package{Path: "fmt"}, got)

		// Advance fake clock past TTL with zero wall-clock sleep.
		time.Sleep(31 * time.Second)
		_, ok = cache.get("/package/fmt")
		assert.False(t, ok, "entry must expire once fake clock passes TTL")
	})
}

func TestPkgsiteCache_Eviction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := newPkgsiteCache(10*time.Second, 2)
		cache.set("k1", "v1")
		cache.set("k2", "v2")
		// Inserting a 3rd entry while none are expired evicts one entry to stay bounded.
		cache.set("k3", "v3")
		assert.LessOrEqual(t, len(cache.entries), 2)

		// Advance past TTL and insert again to exercise expired-entry sweep.
		time.Sleep(11 * time.Second)
		cache.set("k4", "v4")
		v, ok := cache.get("k4")
		require.True(t, ok)
		assert.Equal(t, "v4", v)
	})
}

func TestPkgsiteClient_EndpointsOptionsAndErrors(t *testing.T) {
	var headHits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodHead && r.URL.Path == "/package/fmt":
			headHits.Add(1)
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/module/std":
			_ = json.NewEncoder(w).Encode(domain.Module{Path: "std"})
		case r.URL.Path == "/versions/std":
			_ = json.NewEncoder(w).Encode(domain.PaginatedResponse[domain.ModuleVersion]{
				Items: []domain.ModuleVersion{{Version: "v1.0.0"}},
				Total: 1,
			})
		case r.URL.Path == "/symbols/fmt":
			var sym domain.PackageSymbols
			sym.Symbols.Items = []domain.Symbol{{Name: "Println"}}
			_ = json.NewEncoder(w).Encode(sym)
		case r.URL.Path == "/imported-by/fmt":
			_ = json.NewEncoder(w).Encode(domain.PackageImportedBy{Total: 999})
		case r.URL.Path == "/vulns/fmt":
			_ = json.NewEncoder(w).Encode(domain.PaginatedResponse[domain.Vulnerability]{Total: 0})
		case r.URL.Path == "/package/badjson":
			_, _ = w.Write([]byte("{not-json"))
		default:
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer server.Close()

	client := NewPkgsiteClient(
		WithBaseURL(server.URL),
		WithHTTPClient(server.Client()),
		WithCacheTTL(time.Minute),
		WithHealthTTL(time.Minute),
	)

	mod, err := client.GetModule(t.Context(), "std")
	require.NoError(t, err)
	assert.Equal(t, "std", mod.Path)

	// Second call hits cache.
	mod2, err := client.GetModule(t.Context(), "std")
	require.NoError(t, err)
	assert.Equal(t, "std", mod2.Path)

	vers, err := client.GetVersions(t.Context(), "std")
	require.NoError(t, err)
	assert.Equal(t, 1, vers.Total)

	syms, err := client.GetSymbols(t.Context(), "fmt")
	require.NoError(t, err)
	assert.Len(t, syms.Symbols.Items, 1)

	imp, err := client.GetImportedBy(t.Context(), "fmt")
	require.NoError(t, err)
	assert.Equal(t, 999, imp.Total)

	vulns, err := client.GetVulns(t.Context(), "fmt")
	require.NoError(t, err)
	assert.Equal(t, 0, vulns.Total)

	// Invalid JSON decode error.
	_, err = client.GetPackage(t.Context(), "badjson")
	require.Error(t, err)

	// UpstreamStatusError.Error() formatting.
	_, err = client.GetPackage(t.Context(), "gateway-err")
	var upErr *UpstreamStatusError
	require.ErrorAs(t, err, &upErr)
	assert.Contains(t, upErr.Error(), "status 502")

	// CheckHealth caches result across calls.
	require.NoError(t, client.CheckHealth(t.Context()))
	require.NoError(t, client.CheckHealth(t.Context()))
	assert.Equal(t, int32(1), headHits.Load())
}

func TestPkgsiteClient_CheckHealth_UnhealthyAndCanceled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client := NewPkgsiteClient(WithBaseURL(server.URL), WithHealthTTL(time.Millisecond))
	err := client.CheckHealth(t.Context())
	var upErr *UpstreamStatusError
	require.ErrorAs(t, err, &upErr)
	assert.Equal(t, http.StatusServiceUnavailable, upErr.StatusCode)

	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	blocked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer blocked.Close()

	blockedClient := NewPkgsiteClient(WithBaseURL(blocked.URL), WithHTTPClient(&http.Client{Timeout: 50 * time.Millisecond}))
	_, err = blockedClient.GetPackage(canceledCtx, "slow")
	assert.ErrorIs(t, err, context.Canceled)
	err = blockedClient.CheckHealth(canceledCtx)
	assert.ErrorIs(t, err, context.Canceled)
}
