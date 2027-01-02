package lambe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Client reads Lambe's state API. It is read-only by construction: there is no refresh
// call, because POST /api/v1/refresh is a write path that needs an explicit owner decision.
type Client struct {
	base       string
	authHeader string
	http       *http.Client
}

// NewClient validates the descriptor host before the token is ever attached to a request.
// Auto-discovered descriptors stay loopback-only: a remote endpoint is accepted only through
// NewPeerClient, for peers explicitly configured in the 0600 peer file.
func NewClient(d Descriptor, timeout time.Duration) (*Client, error) {
	if !loopback(d.Addr) {
		return nil, errors.New("refusing descriptor: addr host is not 127.0.0.1")
	}
	return newStateClient(d.Addr, d.BearerToken, timeout), nil
}

// NewPeerClient builds a read-only state client for an explicitly configured peer. Its endpoint
// must already be accepted by peerEndpointAllowed (Tailscale or loopback); any other host is
// refused before the bearer token is attached to a request.
func NewPeerClient(p Peer, timeout time.Duration) (*Client, error) {
	if !peerEndpointAllowed(p.Addr) {
		return nil, errors.New("refusing peer: endpoint is not a Tailscale address or loopback")
	}
	if !validBearerToken(p.BearerToken) {
		return nil, errors.New("refusing peer: missing or invalid bearer token")
	}
	return newStateClient(p.Addr, p.BearerToken, timeout), nil
}

func newStateClient(addr, token string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &Client{
		base:       "http://" + addr,
		authHeader: "Bearer " + token,
		http: &http.Client{
			Timeout: timeout,
			// A redirect is an error, never a hop: the token must not follow it.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func readBoundedStateBody(r io.Reader, contentLength int64, maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		return []byte{}, nil
	}
	initCap := min(512, maxBytes)
	if contentLength > int64(initCap) {
		if contentLength > int64(maxBytes) {
			initCap = maxBytes
		} else {
			initCap = int(contentLength)
		}
	}
	buf := make([]byte, 0, initCap)
	for len(buf) < maxBytes {
		if len(buf) == cap(buf) {
			nextCap := cap(buf) * 2
			if nextCap > maxBytes {
				nextCap = maxBytes
			}
			grown := make([]byte, len(buf), nextCap)
			copy(grown, buf)
			buf = grown
		}
		n, err := r.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if err != nil {
			if errors.Is(err, io.EOF) {
				return buf, nil
			}
			return nil, err
		}
	}
	return buf, nil
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return errors.New("build request")
	}
	req.Header.Set("Authorization", c.authHeader)
	resp, err := c.http.Do(req)
	if err != nil {
		// Do's error embeds the URL, never the header; keep the message generic anyway.
		return fmt.Errorf("state API GET %s failed", path)
	}
	defer resp.Body.Close()
	body, err := readBoundedStateBody(resp.Body, resp.ContentLength, maxToolOut)
	if err != nil {
		return fmt.Errorf("state API GET %s: read body", path)
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return fmt.Errorf("state API GET %s: unexpected redirect (%d)", path, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		var e errorBody
		if json.Unmarshal(body, &e) == nil && e.Error != "" {
			return fmt.Errorf("state API GET %s: %d %s: %s", path, resp.StatusCode, core.Sanitize(e.Error), core.Sanitize(e.Message))
		}
		return fmt.Errorf("state API GET %s: status %d", path, resp.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("state API GET %s: malformed response", path)
	}
	return nil
}

// supportedSchema is the only schema_version of the state API this client reads.
const supportedSchema = 1

// checkSchema refuses a document of another version: its fields may mean something else.
func checkSchema(path string, v int) error {
	if v != supportedSchema {
		return fmt.Errorf("state API GET %s: unsupported schema_version %d (supported: %d)", path, v, supportedSchema)
	}
	return nil
}

func (c *Client) Snapshot(ctx context.Context) (Snapshot, error) {
	const path = "/api/v1/state"
	var s Snapshot
	if err := c.get(ctx, path, &s); err != nil {
		return Snapshot{}, err
	}
	if err := checkSchema(path, s.SchemaVersion); err != nil {
		return Snapshot{}, err
	}
	return s, nil
}

// LastGate reads GET /api/v1/{issue} for the whole of what its last gate said. The state document has
// only the first 72 characters of it.
func (c *Client) LastGate(ctx context.Context, issue string) (string, error) {
	path := "/api/v1/" + url.PathEscape(issue)
	var r struct {
		SchemaVersion int    `json:"schema_version"`
		LastGate      string `json:"last_gate"`
	}
	if err := c.get(ctx, path, &r); err != nil {
		return "", err
	}
	return r.LastGate, checkSchema(path, r.SchemaVersion)
}

func (c *Client) Queue(ctx context.Context) (Queue, error) {
	const path = "/api/v1/queue"
	var q Queue
	if err := c.get(ctx, path, &q); err != nil {
		return Queue{}, err
	}
	if err := checkSchema(path, q.SchemaVersion); err != nil {
		return Queue{}, err
	}
	return q, nil
}

func (c *Client) History(ctx context.Context) (History, error) {
	const path = "/api/v1/history"
	var h History
	if err := c.get(ctx, path, &h); err != nil {
		return History{}, err
	}
	if err := checkSchema(path, h.SchemaVersion); err != nil {
		return History{}, err
	}
	return h, nil
}

// Quota reads GET /api/v1/quota (with ?spend=1 when includeSpend is true).
func (c *Client) Quota(ctx context.Context, includeSpend bool) (QuotaResponse, error) {
	path := "/api/v1/quota"
	if includeSpend {
		path = "/api/v1/quota?spend=1"
	}
	var q QuotaResponse
	if err := c.get(ctx, path, &q); err != nil {
		return QuotaResponse{}, err
	}
	if err := checkSchema(path, q.SchemaVersion); err != nil {
		return QuotaResponse{}, err
	}
	return q, nil
}

// View reads the snapshot and queue the status and TUI surfaces show. A queue that cannot be read is
// QueueErr: the runs already read are still good.
func (c *Client) View(ctx context.Context) (View, error) {
	s, err := c.Snapshot(ctx)
	if err != nil {
		return View{}, err
	}
	q, err := c.Queue(ctx)
	if err != nil {
		return View{Snapshot: s, QueueErr: err.Error()}, nil
	}
	return View{Snapshot: s, Queue: q}, nil
}
