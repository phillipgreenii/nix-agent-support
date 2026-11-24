// client.go: the HTTP transport to the standalone Alertmanager (v2 alerts API)
// and to Prometheus (instant query API) — this backend's own injectable seam:
// production dials for real, tests inject a fake. Neither needs a credential.
package internal

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// alertsPath is the Alertmanager v2 alerts endpoint.
const alertsPath = "/api/v2/alerts"

// queryPath is Prometheus' instant-query endpoint.
const queryPath = "/api/v1/query"

// maxResponseBytes bounds how much of a response body is read.
const maxResponseBytes = 64 << 20

// defaultTimeout is the HTTP client's per-request deadline.
const defaultTimeout = 15 * time.Second

// Transport fetches raw data from the two sources. Any error means the source
// is unreachable, answered an HTTP error, or answered malformed JSON, and the
// caller reports it as unavailable.
type Transport interface {
	// Alerts returns every alert instance, active AND suppressed (silenced or
	// inhibited), unfiltered.
	Alerts(ctx context.Context, baseURL string) ([]apiAlert, error)
	// Query runs ONE Prometheus instant query at time at and returns the
	// matrix (range-vector) result.
	Query(ctx context.Context, baseURL, query string, at time.Time) ([]apiSeries, error)
}

// apiAlert mirrors the subset of the Alertmanager v2 GettableAlert JSON this
// backend reads.
type apiAlert struct {
	Annotations  map[string]string `json:"annotations"`
	Labels       map[string]string `json:"labels"`
	Fingerprint  string            `json:"fingerprint"`
	StartsAt     string            `json:"startsAt"`
	GeneratorURL string            `json:"generatorURL"`
	Status       struct {
		State       string   `json:"state"`
		InhibitedBy []string `json:"inhibitedBy"`
		SilencedBy  []string `json:"silencedBy"`
	} `json:"status"`
}

// apiSeries is one series of a range-vector result: the labels (with
// __name__) and [unix-seconds, "value"] samples.
type apiSeries struct {
	Metric map[string]string    `json:"metric"`
	Values [][2]json.RawMessage `json:"values"`
}

// HTTPClient is the production Transport.
type HTTPClient struct {
	client *http.Client
}

// NewHTTPClient returns a Transport over a plain net/http client.
func NewHTTPClient() *HTTPClient {
	return &HTTPClient{client: &http.Client{Timeout: defaultTimeout}}
}

func (c *HTTPClient) get(ctx context.Context, baseURL, path string, q url.Values) ([]byte, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/") + path)
	if err != nil {
		return nil, fmt.Errorf("build %s URL: %w", path, err)
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("build %s request: %w", path, err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s unreachable: %w", u.Host, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("read %s response: %w", u.Host, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("%s answered HTTP %d", u.Host, resp.StatusCode)
	}
	return body, nil
}

// Alerts implements Transport.
func (c *HTTPClient) Alerts(ctx context.Context, baseURL string) ([]apiAlert, error) {
	q := url.Values{}
	q.Set("active", "true")
	q.Set("silenced", "true")
	q.Set("inhibited", "true")
	q.Set("unprocessed", "false")
	body, err := c.get(ctx, baseURL, alertsPath, q)
	if err != nil {
		return nil, err
	}
	var alerts []apiAlert
	if err := json.Unmarshal(body, &alerts); err != nil {
		return nil, fmt.Errorf("malformed alertmanager response: %w", err)
	}
	return alerts, nil
}

// Query implements Transport.
func (c *HTTPClient) Query(ctx context.Context, baseURL, query string, at time.Time) ([]apiSeries, error) {
	q := url.Values{}
	q.Set("query", query)
	q.Set("time", fmt.Sprintf("%d", at.Unix()))
	body, err := c.get(ctx, baseURL, queryPath, q)
	if err != nil {
		return nil, err
	}
	var env struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			ResultType string      `json:"resultType"`
			Result     []apiSeries `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("malformed prometheus response: %w", err)
	}
	if env.Status != "success" {
		return nil, fmt.Errorf("prometheus query failed: %s", env.Error)
	}
	if env.Data.ResultType != "matrix" {
		return nil, fmt.Errorf("prometheus returned result type %q, want matrix", env.Data.ResultType)
	}
	return env.Data.Result, nil
}
