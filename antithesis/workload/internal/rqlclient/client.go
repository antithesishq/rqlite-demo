// Package rqlclient provides a simple HTTP client for rqlite's REST API.
package rqlclient

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// AllNodes lists the rqlite nodes in the Antithesis topology.
var AllNodes = []string{
	"http://rqlite-1:4001",
	"http://rqlite-2:4001",
	"http://rqlite-3:4001",
}

// Client is an HTTP client for the rqlite API.
type Client struct {
	HTTP *http.Client
}

// New creates a new Client with default timeouts.
func New() *Client {
	return &Client{
		HTTP: &http.Client{Timeout: 30 * time.Second},
	}
}

// ExecuteResponse is the JSON response from /db/execute.
type ExecuteResponse struct {
	Results []ExecResult `json:"results"`
	Error   string       `json:"error,omitempty"`
}

// ExecResult is one result from an execute statement.
type ExecResult struct {
	LastInsertID int64   `json:"last_insert_id,omitempty"`
	RowsAffected int64   `json:"rows_affected,omitempty"`
	Error        string  `json:"error,omitempty"`
	Time         float64 `json:"time,omitempty"`
}

// QueryResponse is the JSON response from /db/query.
type QueryResponse struct {
	Results []QueryResult `json:"results"`
	Error   string        `json:"error,omitempty"`
}

// QueryResult is one result from a query statement.
type QueryResult struct {
	Columns []string        `json:"columns,omitempty"`
	Types   []string        `json:"types,omitempty"`
	Values  [][]interface{} `json:"values,omitempty"`
	Error   string          `json:"error,omitempty"`
	Time    float64         `json:"time,omitempty"`
}

// Status represents relevant parts of the /status response.
type Status struct {
	Store StoreStatus `json:"store"`
}

// StoreStatus is the store section of /status.
type StoreStatus struct {
	Leader struct {
		NodeID string `json:"node_id"`
		Addr   string `json:"addr"`
	} `json:"leader"`
	Raft struct {
		State string `json:"state"`
		Term  uint64 `json:"term"`
	} `json:"raft"`
	NodeID       string `json:"node_id"`
	FsmIndex     uint64 `json:"fsm_index"`
	DbAppliedIdx uint64 `json:"db_applied_index"`
}

// Execute sends SQL write statements to /db/execute on the given node.
func (c *Client) Execute(node string, stmts []string, queryParams ...string) (*ExecuteResponse, int, error) {
	body, err := json.Marshal(stmts)
	if err != nil {
		return nil, 0, err
	}
	url := node + "/db/execute?timings"
	if len(queryParams) > 0 {
		url += "&" + strings.Join(queryParams, "&")
	}
	resp, err := c.HTTP.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(data))
	}
	var r ExecuteResponse
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("unmarshal: %w: %s", err, string(data))
	}
	return &r, resp.StatusCode, nil
}

// Query sends SQL read statements to /db/query on the given node.
func (c *Client) Query(node string, stmts []string, queryParams ...string) (*QueryResponse, int, error) {
	body, err := json.Marshal(stmts)
	if err != nil {
		return nil, 0, err
	}
	url := node + "/db/query?timings"
	if len(queryParams) > 0 {
		url += "&" + strings.Join(queryParams, "&")
	}
	resp, err := c.HTTP.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(data))
	}
	var r QueryResponse
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("unmarshal: %w: %s", err, string(data))
	}
	return &r, resp.StatusCode, nil
}

// GetStatus fetches /status from a node.
func (c *Client) GetStatus(node string) (*Status, error) {
	resp, err := c.HTTP.Get(node + "/status")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(data))
	}
	var s Status
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// FindLeader returns the URL of a node that reports itself as Leader.
func (c *Client) FindLeader() (string, error) {
	for _, node := range AllNodes {
		s, err := c.GetStatus(node)
		if err != nil {
			continue
		}
		if s.Store.Raft.State == "Leader" {
			return node, nil
		}
	}
	return "", fmt.Errorf("no leader found")
}

// FindFollower returns the URL of a node that is not the leader.
func (c *Client) FindFollower() (string, error) {
	for _, node := range AllNodes {
		s, err := c.GetStatus(node)
		if err != nil {
			continue
		}
		if s.Store.Raft.State == "Follower" {
			return node, nil
		}
	}
	return "", fmt.Errorf("no follower found")
}

// ToInt converts a JSON-decoded value to int.
func ToInt(v interface{}) int {
	switch val := v.(type) {
	case float64:
		return int(val)
	case string:
		i, _ := strconv.Atoi(val)
		return i
	default:
		return 0
	}
}

// ToFloat64 converts a JSON-decoded value to float64.
func ToFloat64(v interface{}) float64 {
	switch val := v.(type) {
	case float64:
		return val
	case string:
		f, _ := strconv.ParseFloat(val, 64)
		return f
	default:
		return 0
	}
}

// ToString converts a JSON-decoded value to string.
func ToString(v interface{}) string {
	if v == nil {
		return ""
	}
	return fmt.Sprintf("%v", v)
}
