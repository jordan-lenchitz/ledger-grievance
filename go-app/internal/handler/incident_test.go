package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/middleware"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeIncidentService struct {
	createFn     func(ctx context.Context, req domain.IncidentCreate) (*domain.Incident, error)
	getFn        func(ctx context.Context, id uint64) (*domain.Incident, error)
	listFn       func(ctx context.Context, params domain.ListParams) (domain.ListResult, error)
	patchFn      func(ctx context.Context, id uint64, patch domain.IncidentPatch) (*domain.Incident, error)
	archiveFn    func(ctx context.Context, id uint64) error
	complimentFn func(ctx context.Context) (string, error)
	wisdomFn     func(ctx context.Context) (string, error)
	bouquetFn    func(ctx context.Context) (*domain.WholesomeBouquet, error)
	vouchFn      func(ctx context.Context, id uint64) error
	healthFn     func(ctx context.Context) map[string]string
}

func (f *fakeIncidentService) CreateIncident(ctx context.Context, req domain.IncidentCreate) (*domain.Incident, error) {
	if f.createFn != nil {
		return f.createFn(ctx, req)
	}
	return &domain.Incident{ID: 1}, nil
}

func (f *fakeIncidentService) GetIncident(ctx context.Context, id uint64) (*domain.Incident, error) {
	if f.getFn != nil {
		return f.getFn(ctx, id)
	}
	return &domain.Incident{ID: id}, nil
}

func (f *fakeIncidentService) ListIncidents(ctx context.Context, params domain.ListParams) (domain.ListResult, error) {
	if f.listFn != nil {
		return f.listFn(ctx, params)
	}
	return domain.ListResult{Data: []domain.Incident{}}, nil
}

func (f *fakeIncidentService) PatchIncident(ctx context.Context, id uint64, patch domain.IncidentPatch) (*domain.Incident, error) {
	if f.patchFn != nil {
		return f.patchFn(ctx, id, patch)
	}
	return &domain.Incident{ID: id}, nil
}

func (f *fakeIncidentService) ArchiveIncident(ctx context.Context, id uint64) error {
	if f.archiveFn != nil {
		return f.archiveFn(ctx, id)
	}
	return nil
}

func (f *fakeIncidentService) GetWholesomeCompliment(ctx context.Context) (string, error) {
	if f.complimentFn != nil {
		return f.complimentFn(ctx)
	}
	return "", nil
}

func (f *fakeIncidentService) GetGopherWisdom(ctx context.Context) (string, error) {
	if f.wisdomFn != nil {
		return f.wisdomFn(ctx)
	}
	return "", nil
}

func (f *fakeIncidentService) GetWholesomeBouquet(ctx context.Context) (*domain.WholesomeBouquet, error) {
	if f.bouquetFn != nil {
		return f.bouquetFn(ctx)
	}
	return &domain.WholesomeBouquet{}, nil
}

func (f *fakeIncidentService) VouchIncident(ctx context.Context, id uint64) error {
	if f.vouchFn != nil {
		return f.vouchFn(ctx, id)
	}
	return nil
}

func (f *fakeIncidentService) CheckHealth(ctx context.Context) map[string]string {
	if f.healthFn != nil {
		return f.healthFn(ctx)
	}
	return map[string]string{"database": "healthy"}
}

func newTestMux(svc IncidentService) http.Handler {
	mux := http.NewServeMux()
	NewIncidentHandler(svc).RegisterRoutes(mux)
	return middleware.Chain(mux, middleware.RequestID())
}

func TestCreateIncident_Handler(t *testing.T) {
	r := newTestMux(&fakeIncidentService{
		createFn: func(_ context.Context, req domain.IncidentCreate) (*domain.Incident, error) {
			return &domain.Incident{ID: 1, ReporterID: req.ReporterID}, nil
		},
	})

	payload := domain.IncidentCreate{
		ReporterID:                 "jordan",
		Subject:                    "test",
		Description:                "test desc",
		Severity:                   1,
		Category:                   "technical",
		AssumedGoodIntentions:      true,
		PromisedToBeKindToYourself: true,
	}
	body, err := json.Marshal(payload)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/incidents", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusCreated, w.Code)
}

func TestCreateIncident_InvalidJSON(t *testing.T) {
	r := newTestMux(&fakeIncidentService{})

	req := httptest.NewRequest(http.MethodPost, "/incidents", bytes.NewBufferString("{invalid"))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestCreateIncident_ServiceError(t *testing.T) {
	r := newTestMux(&fakeIncidentService{
		createFn: func(_ context.Context, _ domain.IncidentCreate) (*domain.Incident, error) {
			return nil, assert.AnError
		},
	})

	payload := domain.IncidentCreate{
		ReporterID:                 "jordan",
		Subject:                    "test",
		Description:                "test desc",
		Severity:                   1,
		Category:                   "technical",
		AssumedGoodIntentions:      true,
		PromisedToBeKindToYourself: true,
	}
	body, err := json.Marshal(payload)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/incidents", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", "req-err-42")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "req-err-42")
}

func TestGetIncident_NotFound(t *testing.T) {
	r := newTestMux(&fakeIncidentService{
		getFn: func(_ context.Context, _ uint64) (*domain.Incident, error) {
			return nil, domain.ErrNotFound
		},
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/incidents/404", nil))
	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestGetCompliment_Handler(t *testing.T) {
	r := newTestMux(&fakeIncidentService{
		complimentFn: func(_ context.Context) (string, error) {
			return "you are great", nil
		},
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/compliments", nil))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "you are great")
}

func TestGetWisdom_Handler(t *testing.T) {
	r := newTestMux(&fakeIncidentService{
		wisdomFn: func(_ context.Context) (string, error) {
			return "composition over inheritance", nil
		},
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/wisdom", nil))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "composition over inheritance")
}

func TestGetBouquet_Handler(t *testing.T) {
	r := newTestMux(&fakeIncidentService{
		bouquetFn: func(_ context.Context) (*domain.WholesomeBouquet, error) {
			return &domain.WholesomeBouquet{Message: "bouquet"}, nil
		},
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/bouquet", nil))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "bouquet")
}

func TestVouchIncident_Handler(t *testing.T) {
	var gotID uint64
	r := newTestMux(&fakeIncidentService{
		vouchFn: func(_ context.Context, id uint64) error {
			gotID = id
			return nil
		},
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/incidents/1/vouch", nil))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, uint64(1), gotID)
	assert.Contains(t, w.Body.String(), "vouched")
}

func TestCreateIncident_AccommodationLost_Returns418(t *testing.T) {
	r := newTestMux(&fakeIncidentService{
		createFn: func(_ context.Context, _ domain.IncidentCreate) (*domain.Incident, error) {
			return nil, service.ErrAccommodationLost
		},
	})

	payload := domain.IncidentCreate{
		ReporterID:                 "jordan",
		Subject:                    "ergonomics",
		Description:                "need desk support",
		Severity:                   2,
		Category:                   "workspace",
		RequiresAccommodation:      true,
		AssumedGoodIntentions:      true,
		PromisedToBeKindToYourself: true,
	}
	body, err := json.Marshal(payload)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/incidents", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusTeapot, w.Code)
	assert.Contains(t, w.Body.String(), "chamomile tea")
}

func TestListIncidents_ClampsNegativeOffset(t *testing.T) {
	var gotParams domain.ListParams
	r := newTestMux(&fakeIncidentService{
		listFn: func(_ context.Context, params domain.ListParams) (domain.ListResult, error) {
			gotParams = params
			return domain.ListResult{Data: []domain.Incident{}, Total: 0}, nil
		},
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/incidents?limit=10&offset=-42", nil))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, domain.ListParams{Limit: 10, Offset: 0}, gotParams)
}
