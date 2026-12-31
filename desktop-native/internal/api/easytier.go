package api

import (
	"context"
	"net/http"
)

type EasyTierPeer struct {
	ID          string `json:"id"`
	Hostname    string `json:"hostname"`
	IPv4        string `json:"ipv4"`
	CIDR        string `json:"cidr"`
	Cost        string `json:"cost"`
	LatMS       string `json:"lat_ms"`
	LossRate    string `json:"loss_rate"`
	TunnelProto string `json:"tunnel_proto"`
	NATType     string `json:"nat_type"`
	Version     string `json:"version"`
}

type EasyTierRoute struct {
	Hostname        string `json:"hostname"`
	IPv4            string `json:"ipv4"`
	ProxyCIDRs      string `json:"proxy_cidrs"`
	NextHopHostname string `json:"next_hop_hostname"`
	Version         string `json:"version"`
}

type EasyTierNode struct {
	PeerID   uint64 `json:"peer_id"`
	IPv4Addr string `json:"ipv4_addr"`
	Hostname string `json:"hostname"`
	Version  string `json:"version"`
}

type EasyTierStatus struct {
	Enabled      bool            `json:"enabled"`
	Running      bool            `json:"running"`
	PID          int             `json:"pid"`
	StartedAt    string          `json:"startedAt"`
	RestartCount int             `json:"restartCount"`
	LastError    string          `json:"lastError"`
	ConfigPath   string          `json:"configPath"`
	RPCPortal    string          `json:"rpcPortal"`
	CoreBin      string          `json:"coreBin"`
	CLIError     string          `json:"cliError"`
	Node         *EasyTierNode   `json:"node"`
	Peers        []EasyTierPeer  `json:"peers"`
	Routes       []EasyTierRoute `json:"routes"`
}

func (c *Client) EasyTierStatus(ctx context.Context) (*EasyTierStatus, error) {
	var out EasyTierStatus
	if err := c.do(ctx, http.MethodGet, "/api/easytier/status", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) EasyTierRestart(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/api/easytier/restart", nil, nil)
}
