package tailscaleapi

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
)

var deviceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var tailnet4 = netip.MustParsePrefix("100.64.0.0/10")
var tailnet6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")

func IsTailnetIP(value string) bool {
	p, err := netip.ParseAddr(value)
	return err == nil && p.Zone() == "" && (tailnet4.Contains(p.Unmap()) || tailnet6.Contains(p))
}

type Device struct {
	ID        string   `json:"id"`
	NodeID    string   `json:"nodeId"`
	Addresses []string `json:"addresses"`
	Tags      []string `json:"tags"`
}

func (o *OAuth) DeleteDevice(ctx context.Context, nodeID, ip string) error {
	if !deviceID.MatchString(nodeID) || !IsTailnetIP(ip) {
		return errors.New("device cleanup requires a recorded Tailscale node ID and address")
	}
	token, err := o.accessToken(ctx)
	if err != nil {
		return err
	}
	var result struct {
		Devices []Device `json:"devices"`
	}
	if err := o.request(ctx, http.MethodGet, "/api/v2/tailnet/"+o.config.Tailnet+"/devices", "", token, nil, http.StatusOK, &result); err != nil {
		return err
	}
	var match string
	for _, device := range result.Devices {
		if device.NodeID != nodeID || !slices.Contains(device.Addresses, ip) || !slices.Contains(device.Tags, o.config.Tag) {
			continue
		}
		if match != "" || !deviceID.MatchString(device.ID) {
			return errors.New("ambiguous or invalid Tailscale device cleanup match")
		}
		match = device.ID
	}
	if match == "" {
		return errors.New("no device matched the session node ID, Tailnet address and OAuth tag")
	}
	return o.request(ctx, http.MethodDelete, "/api/v2/device/"+match, "", token, nil, http.StatusOK, nil)
}
