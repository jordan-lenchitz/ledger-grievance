package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"

	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/service"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/telemetry"
)

const (
	maxRequestBodyBytes = 1 << 20 // 1 MiB
	maxPooledDecodeCap  = 64 << 10
)

var decodeBufPool = sync.Pool{
	New: func() any {
		return bytes.NewBuffer(make([]byte, 0, 512))
	},
}

// IncidentService is the consumer-defined service contract required by IncidentHandler.
type IncidentService interface {
	CreateIncident(ctx context.Context, req domain.IncidentCreate) (*domain.Incident, error)
	GetIncident(ctx context.Context, id uint64) (*domain.Incident, error)
	ListIncidents(ctx context.Context, params domain.ListParams) (domain.ListResult, error)
	PatchIncident(ctx context.Context, id uint64, patch domain.IncidentPatch) (*domain.Incident, error)
	ArchiveIncident(ctx context.Context, id uint64) error
	GetWholesomeCompliment(ctx context.Context) (string, error)
	GetGopherWisdom(ctx context.Context) (string, error)
	GetWholesomeBouquet(ctx context.Context) (*domain.WholesomeBouquet, error)
	VouchIncident(ctx context.Context, id uint64) error
	CheckHealth(ctx context.Context) map[string]string
}

type IncidentHandler struct {
	svc IncidentService
}

func NewIncidentHandler(svc IncidentService) *IncidentHandler {
	return &IncidentHandler{svc: svc}
}

// RegisterRoutes mounts all incident and wellness endpoints onto a stdlib ServeMux.
func (h *IncidentHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /incidents", h.CreateIncident)
	mux.HandleFunc("GET /incidents", h.ListIncidents)
	mux.HandleFunc("GET /incidents/{id}", h.GetIncident)
	mux.HandleFunc("PATCH /incidents/{id}", h.PatchIncident)
	mux.HandleFunc("DELETE /incidents/{id}", h.ArchiveIncident)
	mux.HandleFunc("POST /incidents/{id}/vouch", h.VouchIncident)
	mux.HandleFunc("GET /compliments", h.GetCompliment)
	mux.HandleFunc("GET /wisdom", h.GetWisdom)
	mux.HandleFunc("GET /bouquet", h.GetBouquet)
	mux.HandleFunc("GET /health/deep", h.GetDeepHealth)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"failed to encode response"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body == nil {
		return &domain.ValidationError{Field: "body", Message: "request body is required"}
	}
	buf := decodeBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer func() {
		if buf.Cap() <= maxPooledDecodeCap {
			buf.Reset()
			decodeBufPool.Put(buf)
		}
	}()

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	if _, err := io.Copy(buf, r.Body); err != nil {
		return err
	}
	return json.Unmarshal(buf.Bytes(), dst)
}

type errorResponse struct {
	Error     string `json:"error"`
	Path      string `json:"path"`
	RequestID string `json:"request_id,omitempty"`
}

type listMeta struct {
	Total  int `json:"total"`
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
	Count  int `json:"count"`
}

type listResponse struct {
	Data []domain.Incident `json:"data"`
	Meta listMeta          `json:"meta"`
}

type incidentStatusResponse struct {
	ID     uint64 `json:"id"`
	Status any    `json:"status"`
}

type complimentResponse struct {
	Compliment string `json:"compliment"`
}

type wisdomResponse struct {
	Wisdom string `json:"wisdom"`
}

type deepHealthResponse struct {
	Status  map[string]string `json:"status"`
	Overall bool              `json:"overall"`
}

func parseIDParam(w http.ResponseWriter, r *http.Request) (uint64, bool) {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{
			Error: "Invalid ID format",
			Path:  r.URL.Path,
		})
		return 0, false
	}
	return id, true
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		writeJSON(w, http.StatusNotFound, errorResponse{
			Error: "Incident not found",
			Path:  r.URL.Path,
		})
	case errors.Is(err, domain.ErrInvalidInput),
		errors.Is(err, service.ErrAssumeGoodIntentions),
		errors.Is(err, service.ErrMustBeKind):
		writeJSON(w, http.StatusBadRequest, errorResponse{
			Error: err.Error(),
			Path:  r.URL.Path,
		})
	case errors.Is(err, service.ErrAccommodationLost):
		writeJSON(w, http.StatusTeapot, errorResponse{
			Error: err.Error(),
			Path:  r.URL.Path,
		})
	default:
		writeJSON(w, http.StatusInternalServerError, errorResponse{
			Error:     "An unexpected error occurred in the system.",
			Path:      r.URL.Path,
			RequestID: telemetry.RequestIDFromContext(r.Context()),
		})
	}
}

func (h *IncidentHandler) CreateIncident(w http.ResponseWriter, r *http.Request) {
	var payload domain.IncidentCreate
	if err := decodeJSON(w, r, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": err.Error(),
			"path":  r.URL.Path,
		})
		return
	}
	if err := payload.Validate(); err != nil {
		writeError(w, r, err)
		return
	}

	incident, err := h.svc.CreateIncident(r.Context(), payload)
	if err != nil {
		writeError(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, incident)
}

func (h *IncidentHandler) ListIncidents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	limit := 50
	if rawLimit := q.Get("limit"); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": "Invalid limit parameter",
				"path":  r.URL.Path,
			})
			return
		}
		limit = parsed
	}

	offset := 0
	if rawOffset := q.Get("offset"); rawOffset != "" {
		parsed, err := strconv.Atoi(rawOffset)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": "Invalid offset parameter",
				"path":  r.URL.Path,
			})
			return
		}
		offset = parsed
	}

	limit = min(max(limit, 1), 200)
	offset = max(offset, 0)

	params := domain.ListParams{
		ReporterID: q.Get("reporter_id"),
		Status:     q.Get("status"),
		Category:   q.Get("category"),
		Query:      q.Get("q"),
		Limit:      limit,
		Offset:     offset,
	}

	result, err := h.svc.ListIncidents(r.Context(), params)
	if err != nil {
		writeError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, listResponse{
		Data: result.Data,
		Meta: listMeta{
			Total:  result.Total,
			Limit:  limit,
			Offset: offset,
			Count:  len(result.Data),
		},
	})
}

func (h *IncidentHandler) GetIncident(w http.ResponseWriter, r *http.Request) {
	id, ok := parseIDParam(w, r)
	if !ok {
		return
	}

	incident, err := h.svc.GetIncident(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, incident)
}

func (h *IncidentHandler) PatchIncident(w http.ResponseWriter, r *http.Request) {
	id, ok := parseIDParam(w, r)
	if !ok {
		return
	}

	var payload domain.IncidentPatch
	if err := decodeJSON(w, r, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": err.Error(),
			"path":  r.URL.Path,
		})
		return
	}
	if err := payload.Validate(); err != nil {
		writeError(w, r, err)
		return
	}

	incident, err := h.svc.PatchIncident(r.Context(), id, payload)
	if err != nil {
		writeError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, incident)
}

func (h *IncidentHandler) ArchiveIncident(w http.ResponseWriter, r *http.Request) {
	id, ok := parseIDParam(w, r)
	if !ok {
		return
	}

	if err := h.svc.ArchiveIncident(r.Context(), id); err != nil {
		writeError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, incidentStatusResponse{
		ID:     id,
		Status: domain.StatusArchived,
	})
}

func (h *IncidentHandler) GetCompliment(w http.ResponseWriter, r *http.Request) {
	compliment, err := h.svc.GetWholesomeCompliment(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, complimentResponse{Compliment: compliment})
}

func (h *IncidentHandler) GetWisdom(w http.ResponseWriter, r *http.Request) {
	wisdom, err := h.svc.GetGopherWisdom(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, wisdomResponse{Wisdom: wisdom})
}

func (h *IncidentHandler) GetBouquet(w http.ResponseWriter, r *http.Request) {
	bouquet, err := h.svc.GetWholesomeBouquet(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, bouquet)
}

func (h *IncidentHandler) VouchIncident(w http.ResponseWriter, r *http.Request) {
	id, ok := parseIDParam(w, r)
	if !ok {
		return
	}

	if err := h.svc.VouchIncident(r.Context(), id); err != nil {
		writeError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, incidentStatusResponse{
		ID:     id,
		Status: "vouched",
	})
}

func (h *IncidentHandler) GetDeepHealth(w http.ResponseWriter, r *http.Request) {
	status := h.svc.CheckHealth(r.Context())

	isHealthy := true
	for _, v := range status {
		if v != "healthy" {
			isHealthy = false
			break
		}
	}

	code := http.StatusOK
	if !isHealthy {
		code = http.StatusServiceUnavailable
	}

	writeJSON(w, code, deepHealthResponse{
		Status:  status,
		Overall: isHealthy,
	})
}
