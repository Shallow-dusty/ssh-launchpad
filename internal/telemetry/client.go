package telemetry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Shallow-dusty/ssh-launchpad/internal/relay"
	"github.com/Shallow-dusty/ssh-launchpad/internal/ticket"
)

const MaxArtifactBytes = 32 << 20

var tailnetIPv4 = netip.MustParsePrefix("100.64.0.0/10")

type Client struct {
	base *url.URL
	http *http.Client
}

func NewClient(eventsURL string, overrides map[string]string, roots *x509.CertPool) (*Client, error) {
	events, err := url.Parse(eventsURL)
	if err != nil || events.Path != "/events" || events.RawPath != "" || events.RawQuery != "" || events.ForceQuery ||
		events.Fragment != "" || strings.Contains(eventsURL, "#") {
		return nil, errors.New("telemetry endpoint must be an HTTPS /events URL")
	}
	events.Path = ""
	base, err := ticket.ParseHubURL(events.String())
	if err != nil {
		return nil, err
	}
	httpClient, err := HTTPSClient(overrides, roots)
	if err != nil {
		return nil, err
	}
	return &Client{base: base, http: httpClient}, nil
}

// HTTPSClient is a per-client equivalent of curl --resolve. It substitutes
// only the TCP destination; net/http supplies SNI, certificate matching and
// the Host header from the original URL. It never alters system DNS and never
// passes private requests through a proxy or follows redirects.
func HTTPSClient(overrides map[string]string, roots *x509.CertPool) (*http.Client, error) {
	addresses := make(map[string]string, len(overrides))
	for name, raw := range overrides {
		key := dnsKey(name)
		ip, err := netip.ParseAddr(raw)
		if key == "" || strings.ContainsAny(key, "/?#:@% \t\r\n") || err != nil || ip.Zone() != "" {
			return nil, errors.New("invalid private telemetry IP mapping")
		}
		ip = ip.Unmap()
		if !ip.IsPrivate() && !tailnetIPv4.Contains(ip) && !ip.IsLoopback() {
			return nil, errors.New("telemetry IP mapping must use a private, loopback or Tailnet address")
		}
		if prior, ok := addresses[key]; ok && prior != ip.String() {
			return nil, errors.New("conflicting private telemetry IP mapping")
		}
		addresses[key] = ip.String()
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		MaxIdleConns:          8,
		IdleConnTimeout:       60 * time.Second,
		ForceAttemptHTTP2:     true,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if override := addresses[dnsKey(host)]; override != "" {
				address = net.JoinHostPort(override, port)
			}
			return dialer.DialContext(ctx, network, address)
		},
	}
	return &http.Client{
		Transport: tr, Timeout: 40 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

func dnsKey(name string) string { return strings.ToLower(strings.TrimSuffix(name, ".")) }

func (c *Client) SendEvent(ctx context.Context, event relay.Event) error {
	if !ticket.ValidSessionID(event.SessionID) || event.Sequence < 1 {
		return errors.New("invalid telemetry event session or sequence")
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return errors.New("encode telemetry event")
	}
	data, err := c.request(ctx, http.MethodPost, "/events", nil, "application/json", payload, 4<<10)
	if err != nil {
		return err
	}
	var ack relay.EventReceipt
	if json.Unmarshal(data, &ack) != nil || !ack.OK || ack.Received != event.Sequence {
		return errors.New("telemetry event acknowledgement mismatch")
	}
	return nil
}

func (c *Client) PutArtifact(ctx context.Context, id, name string, text []byte) (relay.ArtifactReceipt, error) {
	var ack relay.ArtifactReceipt
	path, err := artifactPath(id, name)
	if err != nil {
		return ack, err
	}
	if !utf8.Valid(text) || bytes.ContainsRune(text, '\x00') {
		return ack, errors.New("telemetry artifact must be UTF-8 text")
	}
	text = []byte(relay.ScrubCredentials(string(text)))
	if len(text) > MaxArtifactBytes {
		return ack, errors.New("telemetry artifact exceeds 32 MiB")
	}
	data, err := c.request(ctx, http.MethodPut, path, nil, "text/plain; charset=utf-8", text, 4<<10)
	if err != nil {
		return ack, err
	}
	digest := sha256.Sum256(text)
	if json.Unmarshal(data, &ack) != nil || !ack.OK || ack.Bytes != len(text) || ack.Name != name ||
		!strings.EqualFold(ack.SHA256, hex.EncodeToString(digest[:])) {
		return relay.ArtifactReceipt{}, errors.New("telemetry artifact SHA-256 acknowledgement mismatch")
	}
	return ack, nil
}

func (c *Client) GetArtifact(ctx context.Context, id, name string) ([]byte, error) {
	path, err := artifactPath(id, name)
	if err != nil {
		return nil, err
	}
	return c.request(ctx, http.MethodGet, path, nil, "", nil, MaxArtifactBytes)
}

func artifactPath(id, name string) (string, error) {
	if !ticket.ValidSessionID(id) || !relay.AllowedArtifact(name) {
		return "", errors.New("invalid telemetry session or artifact name")
	}
	return "/artifacts/" + id + "/" + name, nil
}

func (c *Client) Wait(ctx context.Context, id, after string, maxWait time.Duration) (relay.SessionStatus, error) {
	status := relay.SessionStatus{}
	if !ticket.ValidSessionID(id) {
		return status, errors.New("invalid telemetry session ID")
	}
	query := url.Values{"timeout": {strconv.Itoa(int(min(max(maxWait, 0), 20*time.Second) / time.Second))}}
	if after != "" {
		if revision, err := hex.DecodeString(after); err != nil || len(revision) != sha256.Size {
			return status, errors.New("invalid session revision")
		}
		query.Set("after", after)
	}
	data, err := c.request(ctx, http.MethodGet, "/api/v1/sessions/"+id+"/wait", query, "", nil, 2*ticket.MaxPayload)
	if err != nil {
		return status, err
	}
	if json.Unmarshal(data, &status) != nil || status.SessionID != id {
		return relay.SessionStatus{}, errors.New("invalid telemetry session response")
	}
	if revision, err := hex.DecodeString(status.Revision); err != nil || len(revision) != sha256.Size {
		return relay.SessionStatus{}, errors.New("invalid telemetry session revision")
	}
	return status, nil
}

func (c *Client) SessionLogs(ctx context.Context, id string) ([]byte, error) {
	if !ticket.ValidSessionID(id) {
		return nil, errors.New("invalid telemetry session ID")
	}
	return c.request(ctx, http.MethodGet, "/api/v1/sessions/"+id, nil, "", nil, 16<<20)
}

func (c *Client) request(ctx context.Context, method, route string, query url.Values, contentType string, body []byte, limit int64) ([]byte, error) {
	u := *c.base
	u.Path, u.RawQuery = route, query.Encode()
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("prepare private Hub request")
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("private Hub HTTPS request failed")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("private Hub returned HTTP %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errors.New("private Hub response unreadable or too large")
	}
	return data, nil
}
