package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// FetchSessionPeers forwards a discovery query to the verified loopback daemon.
// Hosted MCP servers call WorkspacePeers directly, avoiding endpoint file I/O.
func FetchSessionPeers(ctx context.Context, client *http.Client, dir, replyID string, providers ...EndpointProvider) ([]SessionPeer, error) {
	if client == nil {
		client = defaultMetaClient
	}
	ep, err := verifiedMetaEndpoint(ctx, client, dir, providers...)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpointURL(ep, SessionPeersPath)+"?requester="+url.QueryEscape(replyID), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("workspace peers: status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var rows []SessionPeer
	err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&rows)
	return rows, err
}
