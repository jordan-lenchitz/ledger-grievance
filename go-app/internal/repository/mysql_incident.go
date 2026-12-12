package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/domain"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
)

const incidentColumns = "id, reporter_id, occurred_at, recorded_at, subject, category, severity, description, evidence_uri, requires_accommodation, status, notes, was_forgotten, original_hash"

// MySQLIncidentRepository persists incidents in MySQL/MariaDB.
type MySQLIncidentRepository struct {
	db *sql.DB
}

// NewMySQLIncidentRepository returns a concrete MySQL-backed incident store.
func NewMySQLIncidentRepository(db *sql.DB) *MySQLIncidentRepository {
	return &MySQLIncidentRepository{db: db}
}

func (r *MySQLIncidentRepository) Create(ctx context.Context, inc *domain.Incident) (uint64, error) {
	ctx, span := telemetry.Tracer.Start(ctx, "MySQLIncidentRepository.Create")
	defer span.End()
	span.SetAttributes(attribute.String("reporter_id", inc.ReporterID))

	status := inc.Status
	if status == "" {
		status = domain.StatusReported
	}

	res, err := r.db.ExecContext(ctx, `
		INSERT INTO incidents 
		(reporter_id, occurred_at, subject, category, severity, description, evidence_uri, status, notes, requires_accommodation)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		inc.ReporterID, inc.OccurredAt, inc.Subject, inc.Category, inc.Severity, inc.Description, inc.EvidenceURI, status, inc.Notes, inc.RequiresAccommodation,
	)
	if err != nil {
		return 0, err
	}

	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}

	return uint64(id), nil
}

func (r *MySQLIncidentRepository) GetByID(ctx context.Context, id uint64) (*domain.Incident, error) {
	ctx, span := telemetry.Tracer.Start(ctx, "MySQLIncidentRepository.GetByID")
	defer span.End()
	span.SetAttributes(attribute.Int64("incident_id", int64(id)))

	var inc domain.Incident
	err := r.db.QueryRowContext(ctx, "SELECT "+incidentColumns+" FROM incidents WHERE id = ?", id).
		Scan(&inc.ID, &inc.ReporterID, &inc.OccurredAt, &inc.RecordedAt, &inc.Subject, &inc.Category, &inc.Severity, &inc.Description, &inc.EvidenceURI, &inc.RequiresAccommodation, &inc.Status, &inc.Notes, &inc.WasForgotten, &inc.OriginalHash)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	return &inc, nil
}

func (r *MySQLIncidentRepository) List(ctx context.Context, params domain.ListParams) (domain.ListResult, error) {
	ctx, span := telemetry.Tracer.Start(ctx, "MySQLIncidentRepository.List")
	defer span.End()
	span.SetAttributes(attribute.String("reporter_id", params.ReporterID))

	var clauses []string
	var args []any

	if params.ReporterID != "" {
		clauses = append(clauses, "reporter_id = ?")
		args = append(args, params.ReporterID)
	}
	if params.Status != "" {
		clauses = append(clauses, "status = ?")
		args = append(args, params.Status)
	}
	if params.Category != "" {
		clauses = append(clauses, "category = ?")
		args = append(args, params.Category)
	}
	if params.Query != "" {
		clauses = append(clauses, "(subject LIKE ? OR description LIKE ? OR notes LIKE ?)")
		like := "%" + params.Query + "%"
		args = append(args, like, like, like)
	}

	where := ""
	if len(clauses) > 0 {
		where = " WHERE " + strings.Join(clauses, " AND ")
	}

	countQuery := "SELECT COUNT(*) FROM incidents" + where
	var total int
	err := r.db.QueryRowContext(ctx, countQuery, args...).Scan(&total)
	if err != nil {
		return domain.ListResult{}, err
	}

	// Count-only fast path when caller only needs Total (e.g., milestone checks).
	if params.Limit <= 0 {
		return domain.ListResult{
			Data:  []domain.Incident{},
			Total: total,
		}, nil
	}

	query := fmt.Sprintf("SELECT %s FROM incidents %s ORDER BY recorded_at DESC, id DESC LIMIT ? OFFSET ?", incidentColumns, where)
	rows, err := r.db.QueryContext(ctx, query, append(args, params.Limit, params.Offset)...)
	if err != nil {
		return domain.ListResult{}, err
	}
	defer func() { _ = rows.Close() }()

	incidents := make([]domain.Incident, 0, params.Limit)
	for rows.Next() {
		var inc domain.Incident
		err := rows.Scan(&inc.ID, &inc.ReporterID, &inc.OccurredAt, &inc.RecordedAt, &inc.Subject, &inc.Category, &inc.Severity, &inc.Description, &inc.EvidenceURI, &inc.RequiresAccommodation, &inc.Status, &inc.Notes, &inc.WasForgotten, &inc.OriginalHash)
		if err != nil {
			return domain.ListResult{}, err
		}
		incidents = append(incidents, inc)
	}
	if err := rows.Err(); err != nil {
		return domain.ListResult{}, err
	}

	return domain.ListResult{
		Data:  incidents,
		Total: total,
	}, nil
}

func (r *MySQLIncidentRepository) Update(ctx context.Context, id uint64, patch domain.IncidentPatch) error {
	ctx, span := telemetry.Tracer.Start(ctx, "MySQLIncidentRepository.Update")
	defer span.End()
	span.SetAttributes(attribute.Int64("incident_id", int64(id)))

	var assignments []string
	var args []any

	if patch.Status != nil {
		assignments = append(assignments, "status = ?")
		args = append(args, *patch.Status)
	}
	if patch.Notes != nil {
		assignments = append(assignments, "notes = ?")
		args = append(args, *patch.Notes)
	}
	if patch.Category != nil {
		assignments = append(assignments, "category = ?")
		args = append(args, *patch.Category)
	}
	if patch.Severity != nil {
		assignments = append(assignments, "severity = ?")
		args = append(args, *patch.Severity)
	}
	if patch.EvidenceURI != nil {
		assignments = append(assignments, "evidence_uri = ?")
		args = append(args, *patch.EvidenceURI)
	}

	if len(assignments) == 0 {
		return nil
	}

	//nolint:gosec // assignments contains only static column names; values are parameterized
	query := fmt.Sprintf("UPDATE incidents SET %s WHERE id = ?", strings.Join(assignments, ", "))
	args = append(args, id)

	res, err := r.db.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return domain.ErrNotFound
	}

	return nil
}

func (r *MySQLIncidentRepository) Archive(ctx context.Context, id uint64) error {
	ctx, span := telemetry.Tracer.Start(ctx, "MySQLIncidentRepository.Archive")
	defer span.End()
	span.SetAttributes(attribute.Int64("incident_id", int64(id)))

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var subject, description string
	if err := tx.QueryRowContext(ctx, "SELECT subject, description FROM incidents WHERE id = ?", id).Scan(&subject, &description); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrNotFound
		}
		return err
	}

	sum := sha256.Sum256([]byte(subject + ":" + description))
	originalHash := hex.EncodeToString(sum[:])

	res, err := tx.ExecContext(
		ctx,
		"UPDATE incidents SET status = 'archived', subject = '[REDACTED BY REQUEST]', description = '[REDACTED BY REQUEST]', evidence_uri = NULL, notes = NULL, was_forgotten = TRUE, original_hash = ? WHERE id = ?",
		originalHash, id,
	)
	if err != nil {
		return err
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return domain.ErrNotFound
	}

	return tx.Commit()
}
