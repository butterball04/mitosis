package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

type BranchInfo struct {
	Name             string  `json:"name"`
	Host             string  `json:"host"`
	Port             float64 `json:"port"`
	User             string  `json:"user"`
	Status           string  `json:"status"`
	ConnectionString string  `json:"connection_string"`
	Snapshot         string  `json:"snapshot"`
	DiskUsageBytes   float64 `json:"disk_usage_bytes"`
	CreatedAt        string  `json:"created_at"`
}

func New(baseURL, token string) *Client {
	return &Client{
		baseURL: baseURL,
		token:   token,
		http:    &http.Client{},
	}
}

func (c *Client) CreateBranch(name, fromSnapshot string) (*BranchInfo, error) {
	body := map[string]string{"name": name}
	if fromSnapshot != "" {
		body["from_snapshot"] = fromSnapshot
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

func (c *Client) DeleteBranch(name string) error {
	return c.del("/api/v1/branches/" + name)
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

func (c *Client) GetStatus() (map[string]any, error) {
	var result map[string]any
	if err := c.get("/api/v1/status", &result); err != nil {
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
		var errResp map[string]string
		if json.Unmarshal(respBody, &errResp) == nil {
			if msg, ok := errResp["error"]; ok {
				return nil, fmt.Errorf("%s", msg)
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

func (c *Client) del(path string) error {
	_, err := c.do("DELETE", path, nil)
	return err
}
