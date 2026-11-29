package ticket

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

type Client struct {
	base *url.URL
	http http.Client
}

type HTTPError struct{ Status int }

func (e *HTTPError) Error() string { return fmt.Sprintf("Hub returned HTTP %d", e.Status) }

func NewClient(baseURL string, client *http.Client) (*Client, error) {
	base, err := ParseHubURL(baseURL)
	if err != nil {
		return nil, err
	}
	var config http.Client
	if client != nil {
		config = *client
	}
	if config.Timeout <= 0 {
		config.Timeout = 35 * time.Second
	}
	// Never forward even a ciphertext or upload token to a different route.
	config.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{base: base, http: config}, nil
}

func (c *Client) Create(ctx context.Context, code Code, payload Payload, now time.Time) (CreateResponse, error) {
	var result CreateResponse
	ciphertext, err := code.Encrypt(payload, now)
	if err != nil {
		return result, err
	}
	ttl := payload.ExpiresAt.Sub(now)
	if ttl < MinTTL || ttl > MaxTTL {
		return result, errors.New("ticket creation requires between 5 minutes and 24 hours remaining")
	}
	input := CreateRequest{ID: code.ID, SessionID: payload.SessionID, TTLSeconds: int(ttl.Seconds()), Envelope: ciphertext}
	if token := payload.Telemetry.PrejoinUploadToken; token != "" {
		input.PrejoinTokenHash = TokenHash(token)
	}
	if err := c.request(ctx, http.MethodPost, "/api/v1/tickets", input, http.StatusCreated, &result); err != nil {
		return CreateResponse{}, err
	}
	if result.ID != code.ID || !result.ExpiresAt.After(now) || result.ExpiresAt.Sub(now) > MaxTTL+time.Minute {
		return CreateResponse{}, errors.New("invalid ticket creation receipt")
	}
	return result, nil
}

func (c *Client) Redeem(ctx context.Context, code Code, now time.Time) (Payload, error) {
	if !ValidID(code.ID) || (code.HubURL() != "" && code.HubURL() != c.base.String()) {
		return Payload{}, ErrCode
	}
	var encrypted Envelope
	if err := c.request(ctx, http.MethodPost, "/t/"+code.ID+"/redeem", nil, http.StatusOK, &encrypted); err != nil {
		return Payload{}, err
	}
	return code.Decrypt(encrypted, now)
}

func (c *Client) Delete(ctx context.Context, id string) error {
	if !ValidID(id) {
		return ErrCode
	}
	return c.request(ctx, http.MethodDelete, "/api/v1/tickets/"+id, nil, http.StatusNoContent, nil)
}

func (c *Client) SendPrejoinError(ctx context.Context, code Code, token, summary string) error {
	if !ValidID(code.ID) || !ValidPrejoinToken(token) || (code.HubURL() != "" && code.HubURL() != c.base.String()) {
		return ErrCode
	}
	encrypted, err := code.EncryptPrejoinSummary(summary)
	if err != nil {
		return err
	}
	return c.request(ctx, http.MethodPost, "/t/"+code.ID+"/prejoin-error", PrejoinRequest{token, encrypted}, http.StatusNoContent, nil)
}

func (c *Client) request(ctx context.Context, method, route string, input any, expected int, output any) error {
	u := *c.base
	u.Path = route
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return errors.New("encode Hub request")
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return errors.New("prepare Hub request")
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// The URL contains a redeem capability; keep it out of error logs.
		return errors.New("HTTPS request to Hub failed")
	}
	defer response.Body.Close()
	if response.StatusCode != expected {
		return &HTTPError{Status: response.StatusCode}
	}
	if output == nil {
		return nil
	}
	const maxResponseBytes = 2 * MaxPayload
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil || len(data) > maxResponseBytes {
		return errors.New("invalid or oversized Hub response")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(output) != nil || decoder.Decode(new(any)) != io.EOF {
		return errors.New("invalid Hub protocol response")
	}
	return nil
}
