package handler

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/service"
)

type IncidentHandler struct {
	svc service.IncidentService
}

func NewIncidentHandler(svc service.IncidentService) *IncidentHandler {
	return &IncidentHandler{svc: svc}
}

func (h *IncidentHandler) RegisterRoutes(r *gin.Engine) {
	r.POST("/incidents", h.CreateIncident)
	r.GET("/incidents", h.ListIncidents)
	r.GET("/incidents/:id", h.GetIncident)
	r.PATCH("/incidents/:id", h.PatchIncident)
	r.DELETE("/incidents/:id", h.ArchiveIncident)
	r.GET("/compliments", h.GetCompliment)
	r.GET("/wisdom", h.GetWisdom)
	r.GET("/bouquet", h.GetBouquet)
	r.POST("/incidents/:id/vouch", h.VouchIncident)
	r.GET("/health/deep", h.GetDeepHealth)
}

func parseIDParam(c *gin.Context) (uint64, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid ID format"})
		return 0, false
	}
	return id, true
}

func respondWithError(c *gin.Context, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Incident not found", "path": c.Request.URL.Path})
		return
	}
	_ = c.Error(err)
}

// CreateIncident
// @Summary Create a new incident
// @Description Files a new grievance incident with institutional kindness checks, pkg.go.dev support, and strict compliance headers.
// @Tags incidents
// @Accept json
// @Produce json
// @Param Accept header string true "Exact vendor media type required when STRICT_COMPLIANCE=true" default(application/vnd.ledger-grievance.v1+json; charset=utf-8)
// @Param X-SLA-Mode header string false "Set to '100-percent' to wrap non-200 responses into synthetic 200 OK"
// @Param X-Verbose-Essence header string false "Set to 'true' to include embedded quine source essence"
// @Param incident body domain.IncidentCreate true "Incident request"
// @Success 201 {object} domain.Incident
// @Failure 400 {object} map[string]any
// @Failure 406 {object} map[string]any
// @Failure 418 {object} map[string]any
// @Failure 429 {object} map[string]any
// @Failure 451 {object} map[string]any
// @Failure 500 {object} map[string]any
// @Router /incidents [post]
func (h *IncidentHandler) CreateIncident(c *gin.Context) {
	var payload domain.IncidentCreate
	if err := c.ShouldBindJSON(&payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "path": c.Request.URL.Path})
		return
	}

	incident, err := h.svc.CreateIncident(c.Request.Context(), payload)
	if err != nil {
		if errors.Is(err, service.ErrAssumeGoodIntentions) || errors.Is(err, service.ErrMustBeKind) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "path": c.Request.URL.Path})
			return
		}
		if errors.Is(err, service.ErrAccommodationLost) {
			c.JSON(http.StatusTeapot, gin.H{"error": err.Error(), "path": c.Request.URL.Path})
			return
		}
		_ = c.Error(err)
		return
	}

	c.JSON(http.StatusCreated, incident)
}

// ListIncidents
// @Summary List incidents
// @Tags incidents
// @Produce json
// @Param reporter_id query string false "Reporter ID"
// @Param status query string false "Status"
// @Param category query string false "Category"
// @Param q query string false "Search query"
// @Param limit query int false "Limit"
// @Param offset query int false "Offset"
// @Success 200 {object} domain.ListResult
// @Failure 500 {object} map[string]any
// @Router /incidents [get]
func (h *IncidentHandler) ListIncidents(c *gin.Context) {
	limitStr := c.DefaultQuery("limit", "50")
	limit, err := strconv.Atoi(limitStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid limit parameter", "path": c.Request.URL.Path})
		return
	}

	offsetStr := c.DefaultQuery("offset", "0")
	offset, err := strconv.Atoi(offsetStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid offset parameter", "path": c.Request.URL.Path})
		return
	}

	if limit < 1 {
		limit = 1
	} else if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}

	params := domain.ListParams{
		ReporterID: c.Query("reporter_id"),
		Status:     c.Query("status"),
		Category:   c.Query("category"),
		Query:      c.Query("q"),
		Limit:      limit,
		Offset:     offset,
	}

	result, err := h.svc.ListIncidents(c.Request.Context(), params)
	if err != nil {
		_ = c.Error(err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"data": result.Data,
		"meta": map[string]any{
			"total":  result.Total,
			"limit":  limit,
			"offset": offset,
			"count":  len(result.Data),
		},
	})
}

// GetIncident
// @Summary Get a specific incident
// @Description Retrieves an incident by numeric ID, including its recorded_at timestamp for sub-second preconditions.
// @Tags incidents
// @Produce json
// @Param id path int true "Incident ID"
// @Param X-SLA-Mode header string false "Set to '100-percent' to wrap non-200 responses into synthetic 200 OK"
// @Param X-Verbose-Essence header string false "Set to 'true' to include embedded quine source essence"
// @Success 200 {object} domain.Incident
// @Failure 400 {object} map[string]any
// @Failure 404 {object} map[string]any
// @Failure 500 {object} map[string]any
// @Router /incidents/{id} [get]
func (h *IncidentHandler) GetIncident(c *gin.Context) {
	id, ok := parseIDParam(c)
	if !ok {
		return
	}

	incident, err := h.svc.GetIncident(c.Request.Context(), id)
	if err != nil {
		respondWithError(c, err)
		return
	}

	c.JSON(http.StatusOK, incident)
}

// PatchIncident
// @Summary Patch an existing incident
// @Description Updates fields on an incident and appends a healing note. Requires strict Accept and nanosecond-exact X-Nanosecond-Epoch when STRICT_COMPLIANCE=true.
// @Tags incidents
// @Accept json
// @Produce json
// @Param id path int true "Incident ID"
// @Param Accept header string true "Exact vendor media type required when STRICT_COMPLIANCE=true" default(application/vnd.ledger-grievance.v1+json; charset=utf-8)
// @Param X-Nanosecond-Epoch header string true "Exact Unix nanosecond timestamp matching incident recorded_at"
// @Param X-SLA-Mode header string false "Set to '100-percent' to wrap non-200 responses into synthetic 200 OK"
// @Param patch body domain.IncidentPatch true "Incident patch fields"
// @Success 200 {object} domain.Incident
// @Failure 400 {object} map[string]any
// @Failure 404 {object} map[string]any
// @Failure 406 {object} map[string]any
// @Failure 412 {object} map[string]any
// @Failure 500 {object} map[string]any
// @Router /incidents/{id} [patch]
func (h *IncidentHandler) PatchIncident(c *gin.Context) {
	id, ok := parseIDParam(c)
	if !ok {
		return
	}

	var payload domain.IncidentPatch
	if err := c.ShouldBindJSON(&payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "path": c.Request.URL.Path})
		return
	}

	incident, err := h.svc.PatchIncident(c.Request.Context(), id, payload)
	if err != nil {
		respondWithError(c, err)
		return
	}

	c.JSON(http.StatusOK, incident)
}

// ArchiveIncident
// @Summary Archive and GDPR-tombstone an incident
// @Description Redacts subject and description, preserves was_forgotten and SHA-256 original_hash, and increments gdpr_erasures_total.
// @Tags incidents
// @Produce json
// @Param id path int true "Incident ID"
// @Param Accept header string true "Exact vendor media type required when STRICT_COMPLIANCE=true" default(application/vnd.ledger-grievance.v1+json; charset=utf-8)
// @Param X-Nanosecond-Epoch header string true "Exact Unix nanosecond timestamp matching incident recorded_at"
// @Param X-SLA-Mode header string false "Set to '100-percent' to wrap non-200 responses into synthetic 200 OK"
// @Success 200 {object} map[string]any
// @Failure 400 {object} map[string]any
// @Failure 404 {object} map[string]any
// @Failure 406 {object} map[string]any
// @Failure 412 {object} map[string]any
// @Failure 500 {object} map[string]any
// @Router /incidents/{id} [delete]
func (h *IncidentHandler) ArchiveIncident(c *gin.Context) {
	id, ok := parseIDParam(c)
	if !ok {
		return
	}

	if err := h.svc.ArchiveIncident(c.Request.Context(), id); err != nil {
		respondWithError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"id": id, "status": domain.StatusArchived})
}

// GetCompliment
// @Summary Receive a wholesome compliment
// @Description Generates a wholesome developer compliment backed by pkg.go.dev packages.
// @Tags wellness
// @Produce json
// @Success 200 {object} map[string]string
// @Failure 500 {object} map[string]any
// @Router /compliments [get]
func (h *IncidentHandler) GetCompliment(c *gin.Context) {
	compliment, err := h.svc.GetWholesomeCompliment(c.Request.Context())
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"compliment": compliment})
}

// GetWisdom
// @Summary Seek Gopher wisdom
// @Description Returns a wholesome Go proverb tip to brighten your day.
// @Tags wellness
// @Produce json
// @Success 200 {object} map[string]string
// @Failure 500 {object} map[string]any
// @Router /wisdom [get]
func (h *IncidentHandler) GetWisdom(c *gin.Context) {
	wisdom, err := h.svc.GetGopherWisdom(c.Request.Context())
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"wisdom": wisdom})
}

// GetBouquet
// @Summary Receive a wholesome package bouquet
// @Description Returns a curated bouquet of wholesome Go packages from pkg.go.dev.
// @Tags wellness
// @Produce json
// @Success 200 {object} domain.WholesomeBouquet
// @Failure 500 {object} map[string]any
// @Router /bouquet [get]
func (h *IncidentHandler) GetBouquet(c *gin.Context) {
	bouquet, err := h.svc.GetWholesomeBouquet(c.Request.Context())
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, bouquet)
}

// VouchIncident
// @Summary Vouch for an incident
// @Description Adds a community solidarity vouch note to an existing grievance.
// @Tags incidents
// @Produce json
// @Param id path int true "Incident ID"
// @Param Accept header string true "Exact vendor media type required when STRICT_COMPLIANCE=true" default(application/vnd.ledger-grievance.v1+json; charset=utf-8)
// @Success 200 {object} map[string]any
// @Failure 400 {object} map[string]any
// @Failure 404 {object} map[string]any
// @Failure 406 {object} map[string]any
// @Failure 500 {object} map[string]any
// @Router /incidents/{id}/vouch [post]
func (h *IncidentHandler) VouchIncident(c *gin.Context) {
	id, ok := parseIDParam(c)
	if !ok {
		return
	}

	if err := h.svc.VouchIncident(c.Request.Context(), id); err != nil {
		respondWithError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"id": id, "status": "vouched"})
}

// GetDeepHealth
// @Summary Deep health check
// @Description Verifies readiness of both MariaDB and the upstream pkg.go.dev API.
// @Tags health
// @Produce json
// @Success 200 {object} map[string]any
// @Failure 503 {object} map[string]any
// @Router /health/deep [get]
func (h *IncidentHandler) GetDeepHealth(c *gin.Context) {
	status := h.svc.CheckHealth(c.Request.Context())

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

	c.JSON(code, gin.H{
		"status":  status,
		"overall": isHealthy,
	})
}
