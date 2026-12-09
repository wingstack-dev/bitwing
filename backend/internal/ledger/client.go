package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/httpjson"
)

// PathPrefix is where a server mounts the operation surface. It sits beside
// /api/ledger, which reports the ledger's hold state to the dashboard.
const PathPrefix = "/api/operations"

// RoutedFromHeader names the machine an operation was forwarded from, so a
// server that itself routes away refuses the call instead of bouncing it.
const RoutedFromHeader = "X-Bitwing-Routed-From"

// Client performs every operation against a remote bitwing. Its methods are
// generated from Ledger; this file is the transport under them.
type Client struct {
	base  *url.URL
	token string
	from  string
	http  *http.Client
}

// NewClient targets the bitwing serving baseURL. token is sent as a bearer
// credential; from is this machine's name for the server's loop guard.
func NewClient(baseURL, token, from string) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("ledger url %q must be http(s)://host[:port]", baseURL)
	}
	// safety: no whole-request timeout, since an export streams for as long as
	// the ledger is large; the dial and first-byte bounds are what turn a
	// black-holed host into an error instead of a hang.
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		ResponseHeaderTimeout: 60 * time.Second,
	}
	return &Client{base: u, token: token, from: from, http: &http.Client{Transport: transport}}, nil
}

// Host names the remote, for messages.
func (c *Client) Host() string { return c.base.Host }

func (c *Client) Close() error { return nil }

// call posts req to the operation and decodes its response.
func call[Req, Resp any](ctx context.Context, c *Client, method string, req Req) (Resp, error) {
	var zero Resp
	var body bytes.Buffer
	if err := httpjson.Encode(&body, req); err != nil {
		return zero, Invalid(fmt.Errorf("%s: encode request: %w", method, err))
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base.JoinPath(PathPrefix, method).String(), &body)
	if err != nil {
		return zero, Invalid(err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	if c.token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.from != "" {
		httpReq.Header.Set(RoutedFromHeader, c.from)
	}
	resp, err := c.http.Do(httpReq)
	if err != nil {
		return zero, &Error{Kind: KindUnreachable, Message: fmt.Sprintf("%s: %v", c.base.Host, unwrapURLError(err)), cause: err}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return zero, c.decodeError(method, resp)
	}
	var out Resp
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return zero, &Error{Kind: KindInternal, Message: fmt.Sprintf("%s: %s answered with malformed JSON: %v", method, c.base.Host, err), cause: err}
	}
	return out, nil
}

func (c *Client) decodeError(method string, resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var wire Error
	if err := json.Unmarshal(raw, &wire); err == nil && wire.Message != "" {
		if wire.Kind == "" {
			wire.Kind = kindFromStatus(resp.StatusCode)
		}
		return fromWire(wire.Kind, wire.Message)
	}
	msg := strings.TrimSpace(string(raw))
	if msg == "" {
		msg = resp.Status
	}
	kind := kindFromStatus(resp.StatusCode)
	if kind == KindUnauthorized {
		msg = fmt.Sprintf("%s rejected the token (%s); set it with: bitwing remote set --url <url> --token <token>", c.base.Host, msg)
	}
	return &Error{Kind: kind, Message: fmt.Sprintf("%s: %s", method, msg)}
}

func kindFromStatus(status int) Kind {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return KindUnauthorized
	case http.StatusNotFound:
		return KindNotFound
	case http.StatusBadRequest:
		return KindInvalid
	case http.StatusConflict:
		return KindConflict
	case http.StatusMisdirectedRequest:
		return KindRoutingLoop
	default:
		return KindInternal
	}
}

// unwrapURLError drops the method and URL net/http prepends; the caller
// already names both.
func unwrapURLError(err error) error {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		return uerr.Err
	}
	return err
}
