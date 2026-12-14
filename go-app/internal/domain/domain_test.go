package domain

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIncidentJSONRoundTrip(t *testing.T) {
	notes := "investigating"
	orig := Incident{
		ID:          1,
		ReporterID:  "jordan",
		Subject:     "test",
		Category:    "technical",
		Severity:    3,
		Description: "details",
		Status:      StatusReported,
		Notes:       &notes,
	}

	raw, err := json.Marshal(orig)
	require.NoError(t, err)

	var decoded Incident
	require.NoError(t, json.Unmarshal(raw, &decoded))

	assert.Equal(t, orig.ID, decoded.ID)
	assert.Equal(t, orig.ReporterID, decoded.ReporterID)
	assert.Equal(t, orig.Status, decoded.Status)
	require.NotNil(t, decoded.Notes)
	assert.Equal(t, notes, *decoded.Notes)
}

func TestIncidentCreate_Validate(t *testing.T) {
	tests := []struct {
		name    string
		req     IncidentCreate
		wantErr string
	}{
		{
			name: "valid minimal payload",
			req: IncidentCreate{
				ReporterID:  "jordan",
				Subject:     "slow builds",
				Description: "waiting on compile",
			},
		},
		{
			name: "missing reporter_id",
			req: IncidentCreate{
				Subject:     "slow builds",
				Description: "waiting on compile",
			},
			wantErr: "reporter_id",
		},
		{
			name: "subject too long",
			req: IncidentCreate{
				ReporterID:  "jordan",
				Subject:     strings.Repeat("a", 256),
				Description: "waiting on compile",
			},
			wantErr: "subject",
		},
		{
			name: "empty description",
			req: IncidentCreate{
				ReporterID: "jordan",
				Subject:    "slow builds",
			},
			wantErr: "description",
		},
		{
			name: "category too long",
			req: IncidentCreate{
				ReporterID:  "jordan",
				Subject:     "slow builds",
				Description: "details",
				Category:    strings.Repeat("c", 129),
			},
			wantErr: "category",
		},
		{
			name: "severity out of range",
			req: IncidentCreate{
				ReporterID:  "jordan",
				Subject:     "slow builds",
				Description: "details",
				Severity:    6,
			},
			wantErr: "severity",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.req.Validate()
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
			assert.True(t, errors.Is(err, ErrInvalidInput))
			var valErr *ValidationError
			require.ErrorAs(t, err, &valErr)
			assert.Equal(t, tc.wantErr, valErr.Field)
		})
	}
}

func TestIncidentPatch_Validate(t *testing.T) {
	badSeverity := uint8(9)
	emptyCat := "   "
	goodSeverity := uint8(3)

	require.NoError(t, IncidentPatch{Severity: &goodSeverity}.Validate())
	require.ErrorIs(t, IncidentPatch{Severity: &badSeverity}.Validate(), ErrInvalidInput)
	require.ErrorIs(t, IncidentPatch{Category: &emptyCat}.Validate(), ErrInvalidInput)
}
