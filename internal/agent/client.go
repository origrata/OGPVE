// Package agent adalah client HTTP ogpve-api -> ogpve-agent pada satu node.
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"ogpve/internal/nodeinfo"
)

// Client memanggil endpoint agent di satu node.
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

// NewClient membuat client dengan timeout total per-request.
func NewClient(baseURL string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		HTTP:    &http.Client{Timeout: 10 * time.Second},
	}
}

// FetchNodeInfo mengambil snapshot info node dari GET /v1/node/info agent.
func (c *Client) FetchNodeInfo(ctx context.Context) (nodeinfo.Info, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/v1/node/info", nil)
	if err != nil {
		return nodeinfo.Info{}, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nodeinfo.Info{}, fmt.Errorf("hubungi agent %s: %w", c.BaseURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nodeinfo.Info{}, fmt.Errorf("agent membalas %s", resp.Status)
	}
	var info nodeinfo.Info
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nodeinfo.Info{}, fmt.Errorf("decode info %s: %w", c.BaseURL, err)
	}
	return info, nil
}

// FetchNetworks mengambil snapshot jaringan host read-only dari GET /v1/networks agent.
func (c *Client) FetchNetworks(ctx context.Context) (nodeinfo.NetworksInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/v1/networks", nil)
	if err != nil {
		return nodeinfo.NetworksInfo{}, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nodeinfo.NetworksInfo{}, fmt.Errorf("hubungi agent %s: %w", c.BaseURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nodeinfo.NetworksInfo{}, fmt.Errorf("agent membalas %s", resp.Status)
	}
	var info nodeinfo.NetworksInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nodeinfo.NetworksInfo{}, fmt.Errorf("decode networks %s: %w", c.BaseURL, err)
	}
	return info, nil
}
