package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
	"github.com/sony/gobreaker"
	"github.com/stretchr/testify/assert"
)

func TestPkgsiteCircuitBreaker(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := NewPkgsiteClient(WithBaseURL(server.URL))
	ctx := t.Context()

	for range 5 {
		_, err := client.GetPackage(ctx, "fmt")
		assert.Error(t, err)
		assert.NotErrorIs(t, err, gobreaker.ErrOpenState)
	}

	_, err := client.GetPackage(ctx, "fmt")
	assert.ErrorIs(t, err, gobreaker.ErrOpenState)
}

func TestCheckHealth(t *testing.T) {
	store := &fakeIncidentStore{
		listFn: func(_ context.Context, _ domain.ListParams) (domain.ListResult, error) {
			return domain.ListResult{}, nil
		},
	}
	pkgsite := &fakePackageAdvisor{
		checkHealthFn: func(_ context.Context) error { return nil },
	}
	svc := NewIncidentService(store, pkgsite)

	status := svc.CheckHealth(t.Context())
	assert.Equal(t, "healthy", status["database"])
	assert.Equal(t, "healthy", status["pkgsite"])

	store.listFn = func(_ context.Context, _ domain.ListParams) (domain.ListResult, error) {
		return domain.ListResult{}, errors.New("db down")
	}
	pkgsite.checkHealthFn = func(_ context.Context) error {
		return errors.New("api down")
	}

	status = svc.CheckHealth(t.Context())
	assert.Equal(t, "unhealthy: db down", status["database"])
	assert.Equal(t, "unhealthy: api down", status["pkgsite"])
}
