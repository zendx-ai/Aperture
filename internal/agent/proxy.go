package agent

import (
	"fmt"
	"strings"

	"aperture/internal/domain"
)

// Proxy credentials belong in the private provisioning channel. MCP deals
// with saved IDs and an operator-supplied address only.
type proxyToolInput struct {
	ExpectedProfile *domain.ExpectedProfile `json:"expectedProfile,omitempty"`
	Operation       string                  `json:"operation"`
	ProxyID         string                  `json:"proxyId,omitempty"`
	ProfileID       string                  `json:"profileId,omitempty"`
	ExpectedProxyIP string                  `json:"expectedProxyIp,omitempty"`
	ProxyGuard      *domain.ProxyEditGuard  `json:"proxyGuard,omitempty"`
	Cursor          string                  `json:"cursor,omitempty"`
	Limit           *int                    `json:"limit,omitempty"`
}

func proxyCommand(in proxyToolInput) (domain.Command, error) {
	var empty domain.Command
	if in.Operation != "list" && (in.Cursor != "" || in.Limit != nil) {
		return empty, fmt.Errorf("only list accepts cursor or limit")
	}
	if (in.ExpectedProfile != nil || in.ProxyGuard != nil) && in.Operation != "bind" && in.Operation != "unpin" {
		return empty, fmt.Errorf("expectedProfile and proxyGuard apply to bind and unpin only")
	}
	switch in.Operation {
	case "list":
		if in.ProxyID != "" || in.ProfileID != "" || in.ExpectedProxyIP != "" {
			return empty, fmt.Errorf("list accepts only cursor and limit")
		}
		return domain.Command{Type: "proxy.list", Cursor: in.Cursor, Limit: in.Limit}, nil
	case "check":
		if strings.TrimSpace(in.ProxyID) == "" || in.ProfileID != "" || in.ExpectedProxyIP != "" {
			return empty, fmt.Errorf("check requires only proxyId")
		}
		return domain.Command{Type: "proxy.check", ProxyID: in.ProxyID}, nil
	case "bind":
		if strings.TrimSpace(in.ProfileID) == "" || strings.TrimSpace(in.ProxyID) == "" || strings.TrimSpace(in.ExpectedProxyIP) == "" {
			return empty, fmt.Errorf("bind requires profileId, proxyId and expectedProxyIp")
		}
	case "unpin":
		if strings.TrimSpace(in.ProfileID) == "" || in.ProxyID != "" || in.ExpectedProxyIP != "" {
			return empty, fmt.Errorf("unpin requires only profileId")
		}
	default:
		return empty, fmt.Errorf("choose list, check, bind or unpin")
	}
	patch := map[string]any{"expectedProxyIp": nil}
	if in.Operation == "bind" {
		patch["proxyId"] = in.ProxyID
		patch["expectedProxyIp"] = in.ExpectedProxyIP
	}
	if in.ProxyGuard != nil {
		patch["proxyGuard"] = in.ProxyGuard
	}
	return domain.Command{Type: "profile.update", ExpectedProfile: in.ExpectedProfile, ProfileID: in.ProfileID, Input: jsonInput(patch)}, nil
}
