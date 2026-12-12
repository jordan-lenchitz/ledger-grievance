package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/spf13/cobra"
)

const requiredAcceptMediaType = "application/vnd.ledger-grievance.v1+json; charset=utf-8"

// Client talks to the ledger-grievance HTTP API.
type Client struct {
	BaseURL         string
	NanosecondEpoch string
	SLAMode         bool
	VerboseEssence  bool
	HTTPClient      *http.Client
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func (c *Client) BuildRequest(ctx context.Context, method, path string, payload any) (*http.Request, error) {
	var bodyReader io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, bodyReader)
	if err != nil {
		return nil, err
	}
	if payload != nil || method == http.MethodPost || method == http.MethodPatch {
		req.Header.Set("Content-Type", "application/json")
	}
	if method == http.MethodPost || method == http.MethodPatch || method == http.MethodDelete {
		req.Header.Set("Accept", requiredAcceptMediaType)
	}
	if c.NanosecondEpoch != "" {
		req.Header.Set("X-Nanosecond-Epoch", c.NanosecondEpoch)
	}
	if c.SLAMode {
		req.Header.Set("X-SLA-Mode", "100-percent")
	}
	if c.VerboseEssence {
		req.Header.Set("X-Verbose-Essence", "true")
	}
	return req, nil
}

func (c *Client) Do(ctx context.Context, method, path string, payload any, stdout io.Writer) error {
	req, err := c.BuildRequest(ctx, method, path, payload)
	if err != nil {
		return err
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintln(stdout, string(body))
	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("request %s %s failed with status %d", method, path, resp.StatusCode)
	}
	return nil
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

func newRootCmd(client *Client, stdout, stderr io.Writer) *cobra.Command {
	rootCmd := &cobra.Command{
		Use:           "ledger",
		Short:         "Grievance Ledger CLI",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	rootCmd.SetOut(stdout)
	rootCmd.SetErr(stderr)

	rootCmd.PersistentFlags().StringVar(&client.BaseURL, "url", "http://localhost:8000", "API Base URL")
	rootCmd.PersistentFlags().StringVar(&client.NanosecondEpoch, "nanosecond-epoch", "", "X-Nanosecond-Epoch header for PATCH/DELETE")
	rootCmd.PersistentFlags().BoolVar(&client.SLAMode, "sla-mode", false, "Send X-SLA-Mode: 100-percent")
	rootCmd.PersistentFlags().BoolVar(&client.VerboseEssence, "verbose-essence", false, "Send X-Verbose-Essence: true")

	var listReporter, listStatus, listCategory, listQuery string
	var listLimit, listOffset int
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List incidents",
		RunE: func(cmd *cobra.Command, args []string) error {
			path := buildListPath(listReporter, listStatus, listCategory, listQuery, listLimit, listOffset)
			return client.Do(cmd.Context(), http.MethodGet, path, nil, stdout)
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
		RunE: func(cmd *cobra.Command, args []string) error {
			return client.Do(cmd.Context(), http.MethodGet, "/incidents/"+args[0], nil, stdout)
		},
	}

	createCmd := &cobra.Command{
		Use:   "create <reporter_id> <subject> <description>",
		Short: "Create a new incident",
		Args:  cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			payload := map[string]any{
				"reporter_id":                     args[0],
				"subject":                         args[1],
				"description":                     args[2],
				"assumed_good_intentions":         true,
				"promised_to_be_kind_to_yourself": true,
				"requires_accommodation":          false,
			}
			return client.Do(cmd.Context(), http.MethodPost, "/incidents", payload, stdout)
		},
	}

	var patchStatus, patchNotes, patchCategory string
	var patchSeverity int
	patchCmd := &cobra.Command{
		Use:   "patch <incident_id>",
		Short: "Patch an existing incident",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			payload := buildPatchPayload(patchStatus, patchNotes, patchCategory, patchSeverity)
			return client.Do(cmd.Context(), http.MethodPatch, "/incidents/"+args[0], payload, stdout)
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
		RunE: func(cmd *cobra.Command, args []string) error {
			return client.Do(cmd.Context(), http.MethodDelete, "/incidents/"+args[0], nil, stdout)
		},
	}

	complimentCmd := &cobra.Command{
		Use:   "compliment",
		Short: "Get a wholesome compliment",
		RunE: func(cmd *cobra.Command, args []string) error {
			return client.Do(cmd.Context(), http.MethodGet, "/compliments", nil, stdout)
		},
	}

	wisdomCmd := &cobra.Command{
		Use:   "wisdom",
		Short: "Get Gopher Wisdom",
		RunE: func(cmd *cobra.Command, args []string) error {
			return client.Do(cmd.Context(), http.MethodGet, "/wisdom", nil, stdout)
		},
	}

	bouquetCmd := &cobra.Command{
		Use:   "bouquet",
		Short: "Get a wholesome package bouquet",
		RunE: func(cmd *cobra.Command, args []string) error {
			return client.Do(cmd.Context(), http.MethodGet, "/bouquet", nil, stdout)
		},
	}

	vouchCmd := &cobra.Command{
		Use:   "vouch <incident_id>",
		Short: "Vouch for an incident",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return client.Do(cmd.Context(), http.MethodPost, "/incidents/"+args[0]+"/vouch", nil, stdout)
		},
	}

	healthCmd := &cobra.Command{
		Use:   "health",
		Short: "Check system deep health",
		RunE: func(cmd *cobra.Command, args []string) error {
			return client.Do(cmd.Context(), http.MethodGet, "/health/deep", nil, stdout)
		},
	}

	rootCmd.AddCommand(listCmd, getCmd, createCmd, patchCmd, deleteCmd, complimentCmd, wisdomCmd, bouquetCmd, vouchCmd, healthCmd)
	return rootCmd
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, httpClient *http.Client) error {
	client := &Client{HTTPClient: httpClient}
	cmd := newRootCmd(client, stdout, stderr)
	cmd.SetArgs(args)
	return cmd.ExecuteContext(ctx)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)

	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr, nil); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		stop()
		os.Exit(1)
	}
	stop()
}
