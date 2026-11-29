package tailscaleapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/ticket"
)

const APIOrigin = "https://api.tailscale.com"
const DefaultTag = "tag:remote-assist"

var tagPattern = regexp.MustCompile(`^tag:[a-z][a-z0-9-]{0,62}$`)
var tailnetPattern = regexp.MustCompile(`^(?:-|[A-Za-z0-9][A-Za-z0-9._@-]{0,127})$`)

type OAuthConfig struct {
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	Tailnet      string `json:"tailnet"`
	Tag          string `json:"tag,omitempty"`
}

type OAuth struct {
	config OAuthConfig
	base   *url.URL
	client http.Client
	mu     sync.Mutex
	token  string
	expiry time.Time
}

func NewOAuth(config OAuthConfig, origin string, client *http.Client) (*OAuth, error) {
	if origin == "" {
		origin = APIOrigin
	}
	base, err := ticket.ParseHubURL(origin)
	if err != nil || strings.TrimSpace(config.ClientID) == "" || strings.TrimSpace(config.ClientSecret) == "" ||
		len(config.ClientID) > 4096 || len(config.ClientSecret) > 4096 || !tailnetPattern.MatchString(config.Tailnet) {
		return nil, errors.New("invalid Tailscale OAuth client settings")
	}
	if config.Tag == "" {
		config.Tag = DefaultTag
	}
	if !tagPattern.MatchString(config.Tag) {
		return nil, errors.New("invalid Tailscale OAuth device tag")
	}
	var configClient http.Client
	if client != nil {
		configClient = *client
	}
	if configClient.Timeout <= 0 {
		configClient.Timeout = 20 * time.Second
	}
	configClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &OAuth{config: config, base: base, client: configClient}, nil
}

func (o *OAuth) Tag() string { return o.config.Tag }

func (o *OAuth) accessToken(ctx context.Context) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.token != "" && time.Now().Add(30*time.Second).Before(o.expiry) {
		return o.token, nil
	}
	fields := url.Values{"grant_type": {"client_credentials"}, "client_id": {o.config.ClientID}, "client_secret": {o.config.ClientSecret}}
	var reply struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := o.request(ctx, http.MethodPost, "/api/v2/oauth/token", "application/x-www-form-urlencoded", "", []byte(fields.Encode()), http.StatusOK, &reply); err != nil {
		return "", err
	}
	if reply.AccessToken == "" || len(reply.AccessToken) > 8192 || strings.ContainsAny(reply.AccessToken, " \t\r\n\x00") ||
		reply.ExpiresIn <= 0 || (reply.TokenType != "" && !strings.EqualFold(reply.TokenType, "Bearer")) {
		return "", errors.New("invalid Tailscale OAuth token response")
	}
	o.token, o.expiry = reply.AccessToken, time.Now().Add(time.Duration(min(reply.ExpiresIn, 3600))*time.Second)
	return o.token, nil
}

func (o *OAuth) Issue(ctx context.Context, session string, ttl time.Duration) (string, error) {
	if !ticket.ValidSessionID(session) || ttl < ticket.MinTTL || ttl > ticket.MaxTTL {
		return "", errors.New("invalid session or Tailscale auth key TTL")
	}
	token, err := o.accessToken(ctx)
	if err != nil {
		return "", err
	}
	input := map[string]any{
		"capabilities": map[string]any{"devices": map[string]any{"create": map[string]any{
			"reusable": false, "ephemeral": true, "preauthorized": true, "tags": []string{o.config.Tag},
		}}},
		"expirySeconds": int(ttl.Seconds()), "description": "ssh-launchpad session " + session,
	}
	body, err := json.Marshal(input)
	if err != nil {
		return "", err
	}
	var reply struct {
		Key string `json:"key"`
	}
	err = o.request(ctx, http.MethodPost, "/api/v2/tailnet/"+o.config.Tailnet+"/keys", "application/json", token, body, http.StatusOK, &reply)
	if err != nil {
		return "", err
	}
	return validateAuthKey(reply.Key)
}

type APIError struct{ Status int }

func (e *APIError) Error() string { return fmt.Sprintf("Tailscale API returned HTTP %d", e.Status) }

func (o *OAuth) request(ctx context.Context, method, path, media, token string, body []byte, expected int, output any) error {
	u := *o.base
	u.Path = path
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return errors.New("cannot prepare Tailscale API request")
	}
	if media != "" {
		req.Header.Set("Content-Type", media)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := o.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("HTTPS request to the Tailscale API failed")
	}
	defer res.Body.Close()
	if res.StatusCode != expected && !(method == http.MethodDelete && res.StatusCode == http.StatusNoContent) {
		return &APIError{Status: res.StatusCode}
	}
	if output == nil {
		return nil
	}
	const maxAPIBytes = 2 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, maxAPIBytes+1))
	if err != nil || len(data) > maxAPIBytes || json.Unmarshal(data, output) != nil {
		return errors.New("invalid or oversized Tailscale API response")
	}
	return nil
}
