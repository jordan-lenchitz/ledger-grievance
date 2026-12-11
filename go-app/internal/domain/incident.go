package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Sentinel errors returned across domain and storage boundaries.
var (
	ErrNotFound     = errors.New("incident not found")
	ErrInvalidInput = errors.New("invalid input")
)

// ValidationError describes a field-level validation failure.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("invalid %s: %s", e.Field, e.Message)
}

func (e *ValidationError) Unwrap() error {
	return ErrInvalidInput
}

type Status string

const (
	StatusReported   Status = "reported"
	StatusReviewing  Status = "reviewing"
	StatusResolved   Status = "resolved"
	StatusDismissed  Status = "dismissed"
	StatusArchived   Status = "archived"
	StatusCelebrated Status = "celebrated"
)

type Incident struct {
	ID                    uint64     `json:"id"`
	ReporterID            string     `json:"reporter_id"`
	OccurredAt            *time.Time `json:"occurred_at"`
	RecordedAt            time.Time  `json:"recorded_at"`
	Subject               string     `json:"subject"`
	Category              string     `json:"category"`
	Severity              uint8      `json:"severity"`
	Description           string     `json:"description"`
	EvidenceURI           *string    `json:"evidence_uri"`
	RequiresAccommodation bool       `json:"requires_accommodation"`
	Status                Status     `json:"status"`
	Notes                 *string    `json:"notes"`
	WasForgotten          bool       `json:"was_forgotten"`
	OriginalHash          *string    `json:"original_hash,omitempty"`
}

type IncidentCreate struct {
	ReporterID                 string     `json:"reporter_id"`
	OccurredAt                 *time.Time `json:"occurred_at"`
	Subject                    string     `json:"subject"`
	Category                   string     `json:"category"`
	Severity                   uint8      `json:"severity"`
	Description                string     `json:"description"`
	EvidenceURI                *string    `json:"evidence_uri"`
	Notes                      *string    `json:"notes"`
	RequiresAccommodation      bool       `json:"requires_accommodation"`
	AssumedGoodIntentions      bool       `json:"assumed_good_intentions"`
	PromisedToBeKindToYourself bool       `json:"promised_to_be_kind_to_yourself"`
}

// Validate checks structural constraints on an incoming incident creation payload.
func (r IncidentCreate) Validate() error {
	if strings.TrimSpace(r.ReporterID) == "" || len(r.ReporterID) > 128 {
		return &ValidationError{Field: "reporter_id", Message: "must be between 1 and 128 characters"}
	}
	if strings.TrimSpace(r.Subject) == "" || len(r.Subject) > 255 {
		return &ValidationError{Field: "subject", Message: "must be between 1 and 255 characters"}
	}
	if strings.TrimSpace(r.Description) == "" {
		return &ValidationError{Field: "description", Message: "must not be empty"}
	}
	if len(r.Category) > 128 {
		return &ValidationError{Field: "category", Message: "must be at most 128 characters"}
	}
	if r.Severity > 5 {
		return &ValidationError{Field: "severity", Message: "must be between 1 and 5"}
	}
	return nil
}

type IncidentPatch struct {
	Status      *Status `json:"status"`
	Notes       *string `json:"notes"`
	Category    *string `json:"category"`
	Severity    *uint8  `json:"severity"`
	EvidenceURI *string `json:"evidence_uri"`
}

// Validate checks structural constraints on an incident patch payload.
func (p IncidentPatch) Validate() error {
	if p.Category != nil && (strings.TrimSpace(*p.Category) == "" || len(*p.Category) > 128) {
		return &ValidationError{Field: "category", Message: "must be between 1 and 128 characters"}
	}
	if p.Severity != nil && (*p.Severity < 1 || *p.Severity > 5) {
		return &ValidationError{Field: "severity", Message: "must be between 1 and 5"}
	}
	return nil
}

type ListParams struct {
	ReporterID string
	Status     string
	Category   string
	Query      string
	Limit      int
	Offset     int
}

type ListResult struct {
	Data  []Incident
	Total int
}
