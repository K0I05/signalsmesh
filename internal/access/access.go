// Package access decides whether a principal may act on a resource.
//
// The rule is simple: the owner workspace (and its ancestors) may do
// anything; everyone else needs a live grant that covers the resource,
// the permission, the stream and the point in time of the data.
package access

import (
	"slices"
	"time"

	"github.com/K0I05/signalsmesh/internal/model"
)

// Permission is one action a grant can allow.
type Permission string

const (
	PermView            Permission = "view"             // see the resource and its metadata
	PermReadData        Permission = "read_data"        // read stream data
	PermWriteAttributes Permission = "write_attributes" // change shared attributes
	PermCommand         Permission = "command"          // send commands (RPC) to a device
	PermManage          Permission = "manage"           // edit, relabel, delete
)

// GranteeKind says who a grant is for.
type GranteeKind string

const (
	GranteeWorkspace GranteeKind = "workspace"
	GranteeTeam      GranteeKind = "team"
	GranteeUser      GranteeKind = "user"
	GranteePublic    GranteeKind = "public"
)

// Selector matches resources by kind and labels. An empty selector matches
// nothing, so a grant can never silently cover a whole workspace.
type Selector struct {
	Kind   model.Kind        `json:"kind,omitempty"`
	Labels map[string]string `json:"labels"`
}

// Matches reports whether r satisfies every condition of the selector.
func (s Selector) Matches(r model.Resource) bool {
	if len(s.Labels) == 0 && s.Kind == "" {
		return false
	}
	if s.Kind != "" && s.Kind != r.Kind {
		return false
	}
	for k, v := range s.Labels {
		if r.Labels[k] != v {
			return false
		}
	}
	return true
}

// Grant gives a grantee scoped, revocable access to resources the owner holds.
type Grant struct {
	ID             string       `json:"id"`
	OwnerWorkspace string       `json:"ownerWorkspace"`
	ResourceID     string       `json:"resourceId,omitempty"` // either a single resource...
	Selector       *Selector    `json:"selector,omitempty"`   // ...or a smart-group selector
	GranteeKind    GranteeKind  `json:"granteeKind"`
	GranteeID      string       `json:"granteeId,omitempty"`
	Permissions    []Permission `json:"permissions"`
	Streams        []string     `json:"streams,omitempty"` // empty means all streams
	DataFrom       *time.Time   `json:"dataFrom,omitempty"`
	ExpiresAt      *time.Time   `json:"expiresAt,omitempty"`
	RevokedAt      *time.Time   `json:"revokedAt,omitempty"`
	Reshare        bool         `json:"reshare"`
}

// Live reports whether the grant is in force at time now.
func (g Grant) Live(now time.Time) bool {
	if g.RevokedAt != nil && !now.Before(*g.RevokedAt) {
		return false
	}
	if g.ExpiresAt != nil && !now.Before(*g.ExpiresAt) {
		return false
	}
	return true
}

// Covers reports whether the grant targets resource r.
func (g Grant) Covers(r model.Resource) bool {
	if g.OwnerWorkspace != r.OwnerWorkspace {
		return false // a workspace can only grant what it owns
	}
	if g.ResourceID != "" {
		return g.ResourceID == r.ID
	}
	return g.Selector != nil && g.Selector.Matches(r)
}

// Principal is the caller: a user acting from a workspace, or a public link.
type Principal struct {
	UserID string
	// Workspaces the user belongs to, each with its ancestors already expanded.
	Workspaces []string
	Teams      []string
	Public     bool
}

func (p Principal) isGrantee(g Grant) bool {
	switch g.GranteeKind {
	case GranteePublic:
		return true
	case GranteeUser:
		return !p.Public && p.UserID == g.GranteeID
	case GranteeTeam:
		return !p.Public && slices.Contains(p.Teams, g.GranteeID)
	case GranteeWorkspace:
		return !p.Public && slices.Contains(p.Workspaces, g.GranteeID)
	}
	return false
}

// Request is one access check.
type Request struct {
	Resource   model.Resource
	Permission Permission
	Stream     string    // optional: the stream being read or written
	Now        time.Time // when the request is made
}

// Decision is the answer to a Request.
type Decision struct {
	Allowed bool
	Reason  string
	GrantID string // the grant that allowed it, if any
	// DataFrom is the earliest data timestamp the caller may see. Zero means
	// no limit. Queries must clamp their time range to it.
	DataFrom time.Time
}

// Ancestors returns the workspace IDs that own or contain ws, ws first,
// given a parent lookup.
func Ancestors(ws string, parent func(string) (string, bool)) []string {
	out := []string{ws}
	seen := map[string]bool{ws: true}
	for cur := ws; ; {
		p, ok := parent(cur)
		if !ok || seen[p] {
			return out
		}
		out = append(out, p)
		seen[p] = true
		cur = p
	}
}

// Decide checks req for principal p against the given grants. ownerChain is
// the resource owner's workspace and its ancestors (see Ancestors).
func Decide(p Principal, req Request, ownerChain []string, grants []Grant) Decision {
	if !p.Public {
		for _, ws := range ownerChain {
			if slices.Contains(p.Workspaces, ws) {
				return Decision{Allowed: true, Reason: "owner"}
			}
		}
	}
	var best *Decision
	for _, g := range grants {
		if !g.Live(req.Now) || !g.Covers(req.Resource) || !p.isGrantee(g) {
			continue
		}
		if !allows(g.Permissions, req.Permission) {
			continue
		}
		if req.Stream != "" && len(g.Streams) > 0 && !slices.Contains(g.Streams, req.Stream) {
			continue
		}
		d := Decision{Allowed: true, Reason: "grant", GrantID: g.ID}
		if g.DataFrom != nil {
			d.DataFrom = *g.DataFrom
		}
		// Prefer the grant that shows the most history.
		if best == nil || (!best.DataFrom.IsZero() && (d.DataFrom.IsZero() || d.DataFrom.Before(best.DataFrom))) {
			best = &d
		}
	}
	if best != nil {
		return *best
	}
	return Decision{Allowed: false, Reason: "no matching grant"}
}

// allows reports whether have includes want. Every permission implies view.
func allows(have []Permission, want Permission) bool {
	if want == PermView && len(have) > 0 {
		return true
	}
	return slices.Contains(have, want)
}
