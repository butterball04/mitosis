package client

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/butterball04/mitosis/internal/diff"
	"github.com/butterball04/mitosis/internal/verify"
)

type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

type APIError struct {
	Code    string
	Message string
	Status  int
	Hint    string
}

func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

type BranchInfo struct {
	Name                string  `json:"name"`
	Host                string  `json:"host"`
	Port                float64 `json:"port"`
	User                string  `json:"user"`
	Username            string  `json:"username,omitempty"`
	Password            string  `json:"password,omitempty"`
	Status              string  `json:"status"`
	DSN                 string  `json:"dsn,omitempty"`
	ConnectionString    string  `json:"connection_string"`
	Snapshot            string  `json:"snapshot"`
	SnapshotAgeSeconds  int64   `json:"snapshot_age_seconds,omitempty"`
	DiskUsageBytes      float64 `json:"disk_usage_bytes"`
	CreatedAt           string  `json:"created_at"`
	ExpiresAt           string  `json:"expires_at,omitempty"`
	TTLRemainingSeconds int64   `json:"ttl_remaining_seconds,omitempty"`
}

// ClientOption configures optional behavior on the Client.
type ClientOption func(*Client)

// WithCACert loads a PEM-encoded CA certificate file and adds it to the
// client's TLS root certificate pool for server verification.
func WithCACert(caCertFile string) ClientOption {
	return func(c *Client) {
		caCert, err := os.ReadFile(caCertFile)
		if err != nil {
			return // silently skip if file can't be read; will fail on connect
		}

		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM(caCert)

		transport := c.ensureTLSTransport()
		transport.TLSClientConfig.RootCAs = pool
	}
}

// WithInsecureSkipVerify disables TLS certificate verification.
// This is intended for local development only.
func WithInsecureSkipVerify() ClientOption {
	return func(c *Client) {
		transport := c.ensureTLSTransport()
		transport.TLSClientConfig.InsecureSkipVerify = true
	}
}

// ensureTLSTransport ensures the client's HTTP transport has a TLS config
// initialized and returns it for further configuration.
func (c *Client) ensureTLSTransport() *http.Transport {
	transport, ok := c.http.Transport.(*http.Transport)
	if !ok || transport == nil {
		transport = &http.Transport{
			TLSClientConfig: &tls.Config{},
		}
		c.http.Transport = transport
	}
	if transport.TLSClientConfig == nil {
		transport.TLSClientConfig = &tls.Config{}
	}
	return transport
}

// New creates a Client targeting the given baseURL with bearer token auth.
// Optional ClientOption values can configure TLS behavior.
func New(baseURL, token string, opts ...ClientOption) *Client {
	c := &Client{
		baseURL: baseURL,
		token:   token,
		http:    &http.Client{},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

func (c *Client) CreateBranch(name, fromSnapshot string, ttl ...string) (*BranchInfo, error) {
	options := CreateBranchOptions{}
	if len(ttl) > 0 {
		options.TTL = ttl[0]
	}
	return c.CreateBranchWithOptions(name, fromSnapshot, options)
}

type CreateBranchOptions struct {
	TTL        string
	AllowStale bool
}

func (c *Client) CreateBranchWithOptions(name, fromSnapshot string, options CreateBranchOptions) (*BranchInfo, error) {
	body := map[string]any{"name": name}
	if fromSnapshot != "" {
		body["from_snapshot"] = fromSnapshot
	}
	if options.TTL != "" {
		body["ttl"] = options.TTL
	}
	if options.AllowStale {
		body["allow_stale"] = true
	}
	var result BranchInfo
	if err := c.post("/api/v1/branches", body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *Client) ListBranches() ([]BranchInfo, error) {
	var result []BranchInfo
	if err := c.get("/api/v1/branches", &result); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *Client) GetBranch(name string) (*BranchInfo, error) {
	var result BranchInfo
	if err := c.get("/api/v1/branches/"+name, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

type DeleteResult struct {
	Name    string `json:"name"`
	Deleted bool   `json:"deleted"`
}

func (c *Client) DeleteBranch(name string) (*DeleteResult, error) {
	var result DeleteResult
	if err := c.del("/api/v1/branches/"+name, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *Client) SuspendBranch(name string) error {
	return c.post("/api/v1/branches/"+name+"/suspend", nil, nil)
}

func (c *Client) ResumeBranch(name string) (*BranchInfo, error) {
	var result BranchInfo
	if err := c.post("/api/v1/branches/"+name+"/resume", nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ConnectInfo holds the connection details returned by the connect endpoint.
type ConnectInfo struct {
	Name             string  `json:"name"`
	Host             string  `json:"host"`
	Port             float64 `json:"port"`
	Username         string  `json:"username"`
	Password         string  `json:"password"`
	DSN              string  `json:"dsn,omitempty"`
	ConnectionString string  `json:"connection_string"`
	Resumed          bool    `json:"resumed,omitempty"`
}

// ConnectBranch calls the connect endpoint to retrieve full connection credentials.
func (c *Client) ConnectBranch(name string) (*ConnectInfo, error) {
	var result ConnectInfo
	if err := c.post("/api/v1/branches/"+name+"/connect", nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *Client) DiffBranch(name string, tables []string, schemaOnly bool) (*diff.Result, error) {
	values := url.Values{}
	if len(tables) > 0 {
		values.Set("tables", strings.Join(tables, ","))
	}
	if schemaOnly {
		values.Set("schema_only", "true")
	}

	path := "/api/v1/branches/" + name + "/diff"
	if encoded := values.Encode(); encoded != "" {
		path += "?" + encoded
	}

	var result diff.Result
	if err := c.get(path, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *Client) VerifyMigration(req verify.MigrationRequest) (*verify.MigrationResult, error) {
	body := map[string]any{
		"sql":  req.SQL,
		"tool": req.Tool,
		"keep": req.Keep,
	}
	if req.File != "" {
		body["file"] = req.File
	}
	if req.TTL > 0 {
		body["ttl"] = req.TTL.String()
	}

	var result verify.MigrationResult
	if err := c.post("/api/v1/verify/migration", body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *Client) GetStatus() (map[string]any, error) {
	var result map[string]any
	if err := c.get("/api/v1/status", &result); err != nil {
		return nil, err
	}
	return result, nil
}

// --- Sync client methods ---

// SyncInit triggers a sync init. If force is true, a re-sync from scratch is performed.
// If background is true, the server should start the sync asynchronously.
func (c *Client) SyncInit(force bool, background bool) error {
	body := map[string]bool{"force": force, "background": background}
	return c.post("/api/v1/sync/init", body, nil)
}

// SyncStatusResponse holds the current sync state.
type SyncStatusResponse struct {
	Phase                     string  `json:"phase"`
	ErrorClass                string  `json:"error_class,omitempty"`
	ErrorDetail               string  `json:"error_detail,omitempty"`
	StartedAt                 string  `json:"started_at,omitempty"`
	CompletedAt               string  `json:"completed_at,omitempty"`
	TablesTotal               int     `json:"tables_total,omitempty"`
	TablesCompleted           int     `json:"tables_completed,omitempty"`
	BytesTotal                int64   `json:"bytes_total,omitempty"`
	BytesTransferred          int64   `json:"bytes_transferred,omitempty"`
	ThroughputBytesPerSec     float64 `json:"throughput_bytes_per_sec,omitempty"`
	EstimatedRemainingSeconds int64   `json:"estimated_remaining_seconds,omitempty"`
	LastSnapshotName          string  `json:"last_snapshot_name,omitempty"`
}

// SyncStatus returns the current sync state.
func (c *Client) SyncStatus() (*SyncStatusResponse, error) {
	var result SyncStatusResponse
	if err := c.get("/api/v1/sync/status", &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// SyncSnapshot triggers a snapshot of the base dataset.
func (c *Client) SyncSnapshot() error {
	return c.post("/api/v1/sync/snapshot", nil, nil)
}

// SyncRepair attempts to reconnect MySQL replication.
func (c *Client) SyncRepair() error {
	return c.post("/api/v1/sync/repair", nil, nil)
}

// SnapshotInfo holds information about a ZFS snapshot.
type SnapshotInfo struct {
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
	UsedBytes uint64 `json:"used_bytes"`
}

// ListSnapshots returns the list of available ZFS snapshots.
func (c *Client) ListSnapshots() ([]SnapshotInfo, error) {
	var result []SnapshotInfo
	if err := c.get("/api/v1/snapshots", &result); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *Client) do(method, path string, reqBody any) ([]byte, error) {
	var bodyReader io.Reader
	if reqBody != nil {
		data, err := json.Marshal(reqBody)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := http.NewRequest(method, c.baseURL+path, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode >= 400 {
		// Try structured error format first: {"error": {"code": "...", "message": "...", "status": N}, "hint": "..."}
		var structuredErr struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
				Status  int    `json:"status"`
			} `json:"error"`
			Hint string `json:"hint"`
		}
		if json.Unmarshal(respBody, &structuredErr) == nil && structuredErr.Error.Message != "" {
			return nil, &APIError{
				Code:    structuredErr.Error.Code,
				Message: structuredErr.Error.Message,
				Status:  structuredErr.Error.Status,
				Hint:    structuredErr.Hint,
			}
		}
		// Fall back to legacy format: {"error": "msg", "hint": "..."}
		var legacyErr map[string]string
		if json.Unmarshal(respBody, &legacyErr) == nil {
			if msg, ok := legacyErr["error"]; ok {
				return nil, &APIError{
					Message: msg,
					Status:  resp.StatusCode,
					Hint:    legacyErr["hint"],
				}
			}
		}
		return nil, fmt.Errorf("API error: %s", resp.Status)
	}

	return respBody, nil
}

func (c *Client) get(path string, result any) error {
	data, err := c.do("GET", path, nil)
	if err != nil {
		return err
	}
	if result != nil {
		return json.Unmarshal(data, result)
	}
	return nil
}

func (c *Client) post(path string, body any, result any) error {
	data, err := c.do("POST", path, body)
	if err != nil {
		return err
	}
	if result != nil {
		return json.Unmarshal(data, result)
	}
	return nil
}

func (c *Client) del(path string, result any) error {
	data, err := c.do("DELETE", path, nil)
	if err != nil {
		return err
	}
	if result != nil {
		return json.Unmarshal(data, result)
	}
	return nil
}
