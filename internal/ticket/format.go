package ticket

import (
	"crypto/rand"
	"encoding/base32"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
)

var alphabet = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)
var domainPart = regexp.MustCompile(`(?i)^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

const (
	idBytes   = 12
	seedBytes = 16
	Prefix    = "SLP1"
)

var ErrCode = errors.New("invalid SSH Launchpad access code")

type Code struct {
	ID   string
	seed [seedBytes]byte
	hub  string
}

func NewCode() (Code, error) {
	var c Code
	var id [idBytes]byte
	if _, err := rand.Read(id[:]); err != nil {
		return Code{}, err
	}
	if _, err := rand.Read(c.seed[:]); err != nil {
		return Code{}, err
	}
	c.ID = alphabet.EncodeToString(id[:])
	return c, nil
}

func ValidID(id string) bool {
	data, err := alphabet.DecodeString(id)
	return err == nil && len(data) == idBytes && alphabet.EncodeToString(data) == id
}

func ValidSessionID(id string) bool { return launchpad.ValidSessionID(id) }

func (c Code) Short() (string, error) {
	if !ValidID(c.ID) || c.seed == [seedBytes]byte{} {
		return "", ErrCode
	}
	return Prefix + "." + c.ID + "." + alphabet.EncodeToString(c.seed[:]), nil
}

func (c Code) URI(hub string) (string, error) {
	base, err := ParseHubURL(hub)
	if err != nil {
		return "", err
	}
	if _, err := c.Short(); err != nil {
		return "", err
	}
	u := url.URL{Scheme: "slp", Host: base.Host, Path: "/t/" + c.ID, Fragment: alphabet.EncodeToString(c.seed[:])}
	return u.String(), nil
}

func ParseCode(input string) (Code, error) {
	input = strings.TrimSpace(input)
	var hub, id, seed string
	if strings.HasPrefix(input, "slp://") {
		u, err := url.Parse(input)
		if err != nil || u.Scheme != "slp" || u.RawQuery != "" || u.ForceQuery || u.User != nil ||
			u.RawPath != "" || u.RawFragment != "" || !strings.HasPrefix(u.Path, "/t/") {
			return Code{}, ErrCode
		}
		id, seed = strings.TrimPrefix(u.Path, "/t/"), u.Fragment
		base, err := ParseHubURL("https://" + u.Host)
		if err != nil {
			return Code{}, ErrCode
		}
		hub = base.String()
	} else {
		parts := strings.Split(input, ".")
		if len(parts) != 3 || !strings.EqualFold(parts[0], Prefix) {
			return Code{}, ErrCode
		}
		id, seed = parts[1], parts[2]
	}
	id, seed = strings.ToUpper(id), strings.ToUpper(seed)
	data, err := alphabet.DecodeString(seed)
	if !ValidID(id) || err != nil || len(data) != seedBytes || alphabet.EncodeToString(data) != seed {
		return Code{}, ErrCode
	}
	c := Code{ID: id, hub: hub}
	copy(c.seed[:], data)
	if c.seed == [seedBytes]byte{} {
		return Code{}, ErrCode
	}
	return c, nil
}

func (c Code) HubURL() string { return c.hub }

// Call Short or URI explicitly at the operator handoff. Routine formatting
// should never put a redeem capability or seed into a log.
func (Code) String() string   { return "<SSH Launchpad access code>" }
func (Code) GoString() string { return "<SSH Launchpad access code>" }

func ParseHubURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") ||
		u.RawPath != "" || (u.Path != "" && u.Path != "/") || strings.Contains(u.Hostname(), "%") {
		return nil, errors.New("expected an HTTPS Hub origin without credentials, query or fragment")
	}
	if _, err := netip.ParseAddr(u.Hostname()); err != nil {
		for _, label := range strings.Split(strings.TrimSuffix(u.Hostname(), "."), ".") {
			if !domainPart.MatchString(label) {
				return nil, errors.New("invalid HTTPS Hub hostname")
			}
		}
	}
	if strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("invalid HTTPS Hub port")
	}
	if p := u.Port(); p != "" {
		if port, err := net.LookupPort("tcp", p); err != nil || port < 1 || port > 65535 {
			return nil, errors.New("invalid HTTPS Hub port")
		}
	}
	u.Path = ""
	return u, nil
}
