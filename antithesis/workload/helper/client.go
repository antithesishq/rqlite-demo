// Package helper provides shared utilities for rqlite Antithesis test commands.
package helper

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

var NodeAddrs = []string{
	"http://rqlite-node-0:4001",
	"http://rqlite-node-1:4001",
	"http://rqlite-node-2:4001",
}

var HTTPClient = &http.Client{Timeout: 10 * time.Second}

// ExecuteResult represents a single statement result from /db/execute.
type ExecuteResult struct {
	LastInsertID int64  `json:"last_insert_id"`
	RowsAffected int64  `json:"rows_affected"`
	Error        string `json:"error,omitempty"`
}

// ExecuteResponse is the response from /db/execute.
type ExecuteResponse struct {
	Results []ExecuteResult `json:"results"`
}

// QueryResult represents the result of a /db/query call.
type QueryResult struct {
	Columns []string        `json:"columns"`
	Types   []string        `json:"types"`
	Values  [][]interface{} `json:"values"`
	Error   string          `json:"error,omitempty"`
}

// QueryResponse is the response from /db/query.
type QueryResponse struct {
	Results []QueryResult `json:"results"`
}

// StatusResponse holds fields from /status relevant to testing.
type StatusResponse struct {
	Store struct {
		Raft struct {
			State            string `json:"state"`
			AppliedIndex     uint64 `json:"applied_index"`
			CommitIndex      uint64 `json:"commit_index"`
			FsmIndex         uint64 `json:"fsm_index"`
			Term             uint64 `json:"term,omitempty"`
			LastLogTerm      uint64 `json:"last_log_term,omitempty"`
		} `json:"raft"`
		Leader struct {
			NodeID string `json:"node_id"`
			Addr   string `json:"addr"`
		} `json:"leader"`
		Ready bool `json:"ready"`
	} `json:"store"`
}

// Execute runs one or more SQL statements against a node.
func Execute(addr string, stmts []string, params string) (*ExecuteResponse, error) {
	body, _ := json.Marshal(stmts)
	url := fmt.Sprintf("%s/db/execute?timings", addr)
	if params != "" {
		url += "&" + params
	}
	resp, err := HTTPClient.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("execute request to %s: %w", addr, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("execute %s returned %d: %s", addr, resp.StatusCode, string(b))
	}
	var result ExecuteResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode execute response: %w", err)
	}
	return &result, nil
}

// Query runs a SELECT against a node with the given consistency level.
func Query(addr string, stmt string, level string) (*QueryResponse, error) {
	body, _ := json.Marshal([]string{stmt})
	url := fmt.Sprintf("%s/db/query?timings&level=%s", addr, level)
	resp, err := HTTPClient.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("query request to %s: %w", addr, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("query %s returned %d: %s", addr, resp.StatusCode, string(b))
	}
	var result QueryResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode query response: %w", err)
	}
	return &result, nil
}

// QueuedExecute sends writes with ?queue parameter.
func QueuedExecute(addr string, stmts []string, wait bool) error {
	body, _ := json.Marshal(stmts)
	url := fmt.Sprintf("%s/db/execute?queue", addr)
	if wait {
		url += "&wait"
	}
	resp, err := HTTPClient.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("queued execute to %s: %w", addr, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("queued execute %s returned %d: %s", addr, resp.StatusCode, string(b))
	}
	return nil
}

// Backup downloads a backup from the node and returns the raw bytes.
func Backup(addr string) ([]byte, error) {
	resp, err := HTTPClient.Get(fmt.Sprintf("%s/db/backup", addr))
	if err != nil {
		return nil, fmt.Errorf("backup request to %s: %w", addr, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("backup %s returned %d: %s", addr, resp.StatusCode, string(b))
	}
	return io.ReadAll(resp.Body)
}

// Status fetches the /status endpoint from a node.
func Status(addr string) (*StatusResponse, error) {
	resp, err := HTTPClient.Get(fmt.Sprintf("%s/status", addr))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %s returned %d", addr, resp.StatusCode)
	}
	var result StatusResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	return &result, nil
}

// FindLeader returns the address of the current leader, or "" if none found.
func FindLeader() string {
	for _, addr := range NodeAddrs {
		st, err := Status(addr)
		if err != nil {
			continue
		}
		if st.Store.Raft.State == "Leader" {
			return addr
		}
	}
	return ""
}

// IsReady checks if a node is ready via /readyz.
func IsReady(addr string) bool {
	resp, err := HTTPClient.Get(fmt.Sprintf("%s/readyz", addr))
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}
