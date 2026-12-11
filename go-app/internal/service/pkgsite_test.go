package service

import (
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
