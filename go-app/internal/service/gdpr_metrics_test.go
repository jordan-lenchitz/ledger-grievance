package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/telemetry"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
)

func TestArchiveIncident_RecordsGDPRErasureMetric(t *testing.T) {
	ctx := t.Context()
	shutdown, err := telemetry.SetupOTEL(ctx)
	require.NoError(t, err)
	defer func() {
		_ = shutdown(ctx)
	}()

	var archivedID uint64
	store := &fakeIncidentStore{
		archiveFn: func(_ context.Context, id uint64) error {
			archivedID = id
			return nil
		},
	}

	svc := NewIncidentService(store, nil, WithMeter(otel.Meter("ledger-grievance-test")))
	require.NoError(t, svc.ArchiveIncident(ctx, 42))
	assert.Equal(t, uint64(42), archivedID)

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	w := httptest.NewRecorder()
	promhttp.Handler().ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "gdpr_erasures_total")
}
