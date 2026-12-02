package main

import (
	"net/http"
	"testing"
)

func TestBuildRequest_ComplianceHeaders(t *testing.T) {
	apiURL = "http://localhost:8000"
	nanosecondEpoch = "1700000000123456789"
	slaMode = true
	verboseEssence = true
	t.Cleanup(func() {
		nanosecondEpoch = ""
		slaMode = false
		verboseEssence = false
	})

	req, err := buildRequest(http.MethodPost, "/incidents", map[string]any{"subject": "ok"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := req.Header.Get("Accept"); got != requiredAcceptMediaType {
		t.Fatalf("Accept = %q, want %q", got, requiredAcceptMediaType)
	}
	if got := req.Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", got)
	}
	if got := req.Header.Get("X-Nanosecond-Epoch"); got != "1700000000123456789" {
		t.Fatalf("X-Nanosecond-Epoch = %q, want 1700000000123456789", got)
	}
	if got := req.Header.Get("X-SLA-Mode"); got != "100-percent" {
		t.Fatalf("X-SLA-Mode = %q, want 100-percent", got)
	}
	if got := req.Header.Get("X-Verbose-Essence"); got != "true" {
		t.Fatalf("X-Verbose-Essence = %q, want true", got)
	}

	getReq, err := buildRequest(http.MethodGet, "/incidents", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := getReq.Header.Get("Accept"); got != "" {
		t.Fatalf("GET Accept = %q, want empty", got)
	}
}

func TestBuildListPath(t *testing.T) {
	if got := buildListPath("", "", "", "", 0, 0); got != "/incidents" {
		t.Fatalf("empty buildListPath = %q, want /incidents", got)
	}
	got := buildListPath("jordan", "reported", "technical", "slow", 25, 50)
	want := "/incidents?category=technical&limit=25&offset=50&q=slow&reporter_id=jordan&status=reported"
	if got != want {
		t.Fatalf("buildListPath = %q, want %q", got, want)
	}
}

func TestBuildPatchPayload(t *testing.T) {
	p := buildPatchPayload("resolved", "fixed it", "", 3)
	if p["status"] != "resolved" || p["notes"] != "fixed it" || p["severity"] != 3 {
		t.Fatalf("unexpected patch payload: %#v", p)
	}
	if _, exists := p["category"]; exists {
		t.Fatalf("unexpected empty category in patch payload: %#v", p)
	}
}
