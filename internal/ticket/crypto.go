package ticket

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
)

const (
	Version             = 1
	DefaultTTL          = 30 * time.Minute
	MinTTL              = 5 * time.Minute
	MaxTTL              = 24 * time.Hour
	MaxPayload          = 64 << 10
	MaxPrejoinSummary   = 32 << 10
	nonceLength         = 12
	tagLength           = 16
	ticketContext       = "slp-ticket-v1"
	prejoinErrorContext = "slp-prejoin-error-v1"
)

var ErrExpired = errors.New("SSH Launchpad ticket expired")

type Payload struct {
	Version    int               `json:"version"`
	SessionID  string            `json:"sessionId"`
	CreatedAt  time.Time         `json:"createdAt"`
	ExpiresAt  time.Time         `json:"expiresAt"`
	Preset     string            `json:"preset"`
	Components []string          `json:"components"`
	Profile    launchpad.Profile `json:"profile"`
	Telemetry  Telemetry         `json:"telemetry"`
}

type Telemetry struct {
	LogEndpoints         []string          `json:"logEndpoints,omitempty"`
	LogEndpointAddresses map[string]string `json:"logEndpointAddresses,omitempty"`
	PrejoinUploadToken   string            `json:"prejoinUploadToken,omitempty"`
}

type Envelope struct {
	Ciphertext []byte `json:"ciphertext"`
	Nonce      []byte `json:"nonce"`
}

type CreateRequest struct {
	ID               string `json:"ticketId"`
	SessionID        string `json:"sessionId"`
	TTLSeconds       int    `json:"ttlSeconds"`
	PrejoinTokenHash string `json:"prejoinTokenHash,omitempty"`
	Envelope
}

type CreateResponse struct {
	ID        string    `json:"ticketId"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type PrejoinRequest struct {
	PrejoinToken string `json:"prejoinToken"`
	Envelope
}

func NewPrejoinToken() (string, error) {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(token[:]), nil
}

func TokenHash(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func ValidPrejoinToken(token string) bool {
	decoded, err := hex.DecodeString(token)
	return err == nil && len(decoded) == 16 && hex.EncodeToString(decoded) == token
}

func (p Payload) Validate(now time.Time) error {
	if p.Version != Version || !ValidSessionID(p.SessionID) {
		return errors.New("invalid ticket version or session ID")
	}
	if p.CreatedAt.IsZero() || p.CreatedAt.After(now.Add(time.Minute)) {
		return errors.New("invalid ticket creation time")
	}
	if !now.Before(p.ExpiresAt) {
		return ErrExpired
	}
	ttl := p.ExpiresAt.Sub(p.CreatedAt)
	if ttl < MinTTL || ttl > MaxTTL {
		return errors.New("ticket lifetime must be between 5 minutes and 24 hours")
	}
	if p.Preset != "assist" && p.Preset != "custom" {
		return errors.New("unsupported ticket preset")
	}
	if len(p.Components) == 0 || len(p.Components) > 16 {
		return errors.New("invalid ticket component list")
	}
	seen := map[string]bool{}
	for _, name := range p.Components {
		switch name {
		case "openssh", "tailscale", "ssh-hardening", "firewall", "telemetry":
		default:
			return errors.New("unsupported ticket component")
		}
		if seen[name] {
			return errors.New("duplicate ticket component")
		}
		seen[name] = true
	}
	if p.Profile.SSH.PasswordAuthentication {
		return errors.New("ticket SSH must use public-key authentication")
	}
	if err := p.Profile.Validate(); err != nil {
		// Profile errors can contain user-supplied field values.
		return errors.New("invalid ticket profile")
	}
	if p.Telemetry.PrejoinUploadToken != "" && !ValidPrejoinToken(p.Telemetry.PrejoinUploadToken) {
		return errors.New("invalid prejoin upload token")
	}
	if len(p.Telemetry.LogEndpoints) > 4 || len(p.Telemetry.LogEndpointAddresses) > 4 {
		return errors.New("too many ticket telemetry destinations")
	}
	return nil
}

func (e Envelope) Valid(limit int) bool {
	return len(e.Nonce) == nonceLength && len(e.Ciphertext) > tagLength && len(e.Ciphertext) <= limit+tagLength
}

func (c Code) key(purpose string) (cipher.AEAD, []byte, error) {
	if !ValidID(c.ID) || c.seed == [seedBytes]byte{} {
		return nil, nil, ErrCode
	}
	// Domain separation keeps a prejoin error distinct from a ticket even
	// if a nonce repeats across the two protocol messages.
	aad := []byte(purpose + ":" + c.ID)
	key, err := hkdf.Key(sha256.New, c.seed[:], nil, string(aad), 32)
	if err != nil {
		return nil, nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	aead, err := cipher.NewGCM(block)
	return aead, aad, err
}

func (c Code) seal(purpose string, plaintext []byte, limit int) (Envelope, error) {
	if len(plaintext) == 0 || len(plaintext) > limit {
		return Envelope{}, errors.New("ticket protocol payload size is out of range")
	}
	aead, aad, err := c.key(purpose)
	if err != nil {
		return Envelope{}, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return Envelope{}, err
	}
	return Envelope{Nonce: nonce, Ciphertext: aead.Seal(nil, nonce, plaintext, aad)}, nil
}

func (c Code) open(purpose string, e Envelope, limit int) ([]byte, error) {
	if !e.Valid(limit) {
		return nil, errors.New("invalid ticket ciphertext")
	}
	aead, aad, err := c.key(purpose)
	if err != nil {
		return nil, err
	}
	return aead.Open(nil, e.Nonce, e.Ciphertext, aad)
}

func (c Code) Encrypt(p Payload, now time.Time) (Envelope, error) {
	if err := p.Validate(now); err != nil {
		return Envelope{}, err
	}
	payload, err := json.Marshal(p)
	if err != nil {
		return Envelope{}, errors.New("encode ticket payload")
	}
	return c.seal(ticketContext, payload, MaxPayload)
}

func (c Code) Decrypt(e Envelope, now time.Time) (Payload, error) {
	data, err := c.open(ticketContext, e, MaxPayload)
	if err != nil {
		return Payload{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var p Payload
	if err = decoder.Decode(&p); err != nil || decoder.Decode(new(any)) != io.EOF {
		return Payload{}, errors.New("invalid encrypted ticket payload")
	}
	if err = p.Validate(now); err != nil {
		return Payload{}, err
	}
	return p, nil
}

func (c Code) EncryptPrejoinSummary(summary string) (Envelope, error) {
	if strings.TrimSpace(summary) == "" {
		return Envelope{}, errors.New("prejoin error summary is empty")
	}
	return c.seal(prejoinErrorContext, []byte(summary), MaxPrejoinSummary)
}

func (c Code) DecryptPrejoinSummary(e Envelope) (string, error) {
	data, err := c.open(prejoinErrorContext, e, MaxPrejoinSummary)
	return string(data), err
}
