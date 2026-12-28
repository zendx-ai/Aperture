package agent

import (
	"context"
	"errors"
	"strings"

	"aperture/internal/domain"
)

// The controller is fixed when a client starts. A tool call cannot change it.
func clientArguments(args []string, owner string) (string, []string, error) {
	if len(args) > 0 && args[0] == "--client" {
		if len(args) < 2 || strings.HasPrefix(args[1], "-") {
			return "", nil, errors.New("use --client NAME before the command")
		}
		owner, args = args[1], args[2:]
	}
	for _, arg := range args {
		if arg == "--client" || strings.HasPrefix(arg, "--client=") {
			return "", nil, errors.New("use --client NAME only once, before the command")
		}
	}
	if !validClientName(owner) {
		return "", nil, errors.New("use a simple --client name of 1 to 100 characters without surrounding spaces or the reserved run: prefix")
	}
	return owner, args, nil
}

func validClientName(owner string) bool {
	return ownerName.MatchString(owner) && owner == strings.TrimSpace(owner) && !strings.HasPrefix(owner, "run:")
}

type workspaceInput struct {
	View string `json:"view,omitempty" jsonschema:"all for a compact workspace, capacity for all reservations, or mine for this controller's running sessions"`
}

type sessionList struct {
	Client   string                  `json:"client"`
	Sessions []domain.CapacityHolder `json:"sessions"`
}

func (c *Client) sessions(ctx context.Context, mine bool) (sessionList, error) {
	capacity, err := c.Capacity(ctx)
	if err != nil {
		return sessionList{}, err
	}
	list := sessionList{Client: c.Owner, Sessions: []domain.CapacityHolder{}}
	for _, holder := range capacity.Holders {
		if !mine || holder.Mine {
			list.Sessions = append(list.Sessions, holder)
		}
	}
	return list, nil
}
