package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/spf13/cobra"
)

const requiredAcceptMediaType = "application/vnd.ledger-grievance.v1+json; charset=utf-8"

var (
	apiURL          string
	nanosecondEpoch string
	slaMode         bool
	verboseEssence  bool

	httpClient = &http.Client{Timeout: 15 * time.Second}
)

func buildRequest(method, path string, payload any) (*http.Request, error) {
	var bodyReader io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewBuffer(data)
	}

	req, err := http.NewRequest(method, apiURL+path, bodyReader)
	if err != nil {
		return nil, err
	}
	if payload != nil || method == http.MethodPost || method == http.MethodPatch {
		req.Header.Set("Content-Type", "application/json")
	}
	if method == http.MethodPost || method == http.MethodPatch || method == http.MethodDelete {
		req.Header.Set("Accept", requiredAcceptMediaType)
	}
	if nanosecondEpoch != "" {
		req.Header.Set("X-Nanosecond-Epoch", nanosecondEpoch)
	}
	if slaMode {
		req.Header.Set("X-SLA-Mode", "100-percent")
	}
	if verboseEssence {
		req.Header.Set("X-Verbose-Essence", "true")
	}
	return req, nil
}

func buildListPath(reporter, status, category, query string, limit, offset int) string {
	v := url.Values{}
	if reporter != "" {
		v.Set("reporter_id", reporter)
	}
	if status != "" {
		v.Set("status", status)
	}
	if category != "" {
		v.Set("category", category)
	}
	if query != "" {
		v.Set("q", query)
	}
	if limit > 0 {
		v.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		v.Set("offset", strconv.Itoa(offset))
	}
	if encoded := v.Encode(); encoded != "" {
		return "/incidents?" + encoded
	}
	return "/incidents"
}

func buildPatchPayload(status, notes, category string, severity int) map[string]any {
	payload := make(map[string]any)
	if status != "" {
		payload["status"] = status
	}
	if notes != "" {
		payload["notes"] = notes
	}
	if category != "" {
		payload["category"] = category
	}
	if severity > 0 {
		payload["severity"] = severity
	}
	return payload
}

func request(method, path string, payload any) {
	req, err := buildRequest(method, path, payload)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(string(body))
	if resp.StatusCode >= http.StatusBadRequest {
		os.Exit(1)
	}
}

func main() {
	rootCmd := &cobra.Command{
		Use:   "ledger",
		Short: "Grievance Ledger CLI",
	}

	rootCmd.PersistentFlags().StringVar(&apiURL, "url", "http://localhost:8000", "API Base URL")
	rootCmd.PersistentFlags().StringVar(&nanosecondEpoch, "nanosecond-epoch", "", "X-Nanosecond-Epoch header for PATCH/DELETE")
	rootCmd.PersistentFlags().BoolVar(&slaMode, "sla-mode", false, "Send X-SLA-Mode: 100-percent")
	rootCmd.PersistentFlags().BoolVar(&verboseEssence, "verbose-essence", false, "Send X-Verbose-Essence: true")

	var listReporter, listStatus, listCategory, listQuery string
	var listLimit, listOffset int
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List incidents",
		Run: func(cmd *cobra.Command, args []string) {
			path := buildListPath(listReporter, listStatus, listCategory, listQuery, listLimit, listOffset)
			request(http.MethodGet, path, nil)
		},
	}
	listCmd.Flags().StringVar(&listReporter, "reporter", "", "Filter by reporter_id")
	listCmd.Flags().StringVar(&listStatus, "status", "", "Filter by status")
	listCmd.Flags().StringVar(&listCategory, "category", "", "Filter by category")
	listCmd.Flags().StringVar(&listQuery, "query", "", "Search subject, description, and notes")
	listCmd.Flags().IntVar(&listLimit, "limit", 0, "Maximum incidents to return")
	listCmd.Flags().IntVar(&listOffset, "offset", 0, "Pagination offset")

	getCmd := &cobra.Command{
		Use:   "get <incident_id>",
		Short: "Get an incident by ID",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			request(http.MethodGet, "/incidents/"+args[0], nil)
		},
	}

	createCmd := &cobra.Command{
		Use:   "create <reporter_id> <subject> <description>",
		Short: "Create a new incident",
		Args:  cobra.ExactArgs(3),
		Run: func(cmd *cobra.Command, args []string) {
			payload := map[string]any{
				"reporter_id":                     args[0],
				"subject":                         args[1],
				"description":                     args[2],
				"assumed_good_intentions":         true,
				"promised_to_be_kind_to_yourself": true,
				"requires_accommodation":          false,
			}
			request(http.MethodPost, "/incidents", payload)
		},
	}

	var patchStatus, patchNotes, patchCategory string
	var patchSeverity int
	patchCmd := &cobra.Command{
		Use:   "patch <incident_id>",
		Short: "Patch an existing incident",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			payload := buildPatchPayload(patchStatus, patchNotes, patchCategory, patchSeverity)
			request(http.MethodPatch, "/incidents/"+args[0], payload)
		},
	}
	patchCmd.Flags().StringVar(&patchStatus, "status", "", "Updated status")
	patchCmd.Flags().StringVar(&patchNotes, "notes", "", "Updated notes")
	patchCmd.Flags().StringVar(&patchCategory, "category", "", "Updated category")
	patchCmd.Flags().IntVar(&patchSeverity, "severity", 0, "Updated severity (1-5)")

	deleteCmd := &cobra.Command{
		Use:     "delete <incident_id>",
		Aliases: []string{"archive"},
		Short:   "Archive (GDPR tombstone) an incident",
		Args:    cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			request(http.MethodDelete, "/incidents/"+args[0], nil)
		},
	}

	complimentCmd := &cobra.Command{
		Use:   "compliment",
		Short: "Get a wholesome compliment",
		Run: func(cmd *cobra.Command, args []string) {
			request(http.MethodGet, "/compliments", nil)
		},
	}

	wisdomCmd := &cobra.Command{
		Use:   "wisdom",
		Short: "Get Gopher Wisdom",
		Run: func(cmd *cobra.Command, args []string) {
			request(http.MethodGet, "/wisdom", nil)
		},
	}

	bouquetCmd := &cobra.Command{
		Use:   "bouquet",
		Short: "Get a wholesome package bouquet",
		Run: func(cmd *cobra.Command, args []string) {
			request(http.MethodGet, "/bouquet", nil)
		},
	}

	vouchCmd := &cobra.Command{
		Use:   "vouch <incident_id>",
		Short: "Vouch for an incident",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			request(http.MethodPost, "/incidents/"+args[0]+"/vouch", nil)
		},
	}

	healthCmd := &cobra.Command{
		Use:   "health",
		Short: "Check system deep health",
		Run: func(cmd *cobra.Command, args []string) {
			request(http.MethodGet, "/health/deep", nil)
		},
	}

	rootCmd.AddCommand(listCmd, getCmd, createCmd, patchCmd, deleteCmd, complimentCmd, wisdomCmd, bouquetCmd, vouchCmd, healthCmd)

	if err := rootCmd.Execute(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}
