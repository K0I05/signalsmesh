// Package access decides whether a principal may act on a resource.
//
// The rule is simple: the owner workspace (and its ancestors) may do
// anything; everyone else needs a live grant that covers the resource,
// the permission, the stream and the point in time of the data.
package access

import (
	"errors"
	"fmt"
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
	ID             string      `json:"id"`
	OwnerWorkspace string      `json:"ownerWorkspace"`
	ResourceID     string      `json:"resourceId,omitempty"` // either a single resource...
	Selector       *Selector   `json:"selector,omitempty"`   // ...or a smart-group selector
	GranteeKind    GranteeKind `json:"granteeKind"`
	GranteeID      string      `json:"granteeId,omitempty"`
	// GranteeEmail names the user it is for, to the admins who gave it. A new
	// grant may give it in place of GranteeID.
	GranteeEmail string       `json:"granteeEmail,omitempty"`
	Permissions  []Permission `json:"permissions"`
	Streams      []string     `json:"streams,omitempty"` // empty means all streams
	DataFrom     *time.Time   `json:"dataFrom,omitempty"`
	ExpiresAt    *time.Time   `json:"expiresAt,omitempty"`
	RevokedAt    *time.Time   `json:"revokedAt,omitempty"`
	Reshare      bool         `json:"reshare"`
	// LinkToken opens a public grant without signing in. Only admins of the
	// workspace that shared it ever see it.
	LinkToken string `json:"linkToken,omitempty"`
	// ParentGrantID is set when a grantee passed a grant on; GrantedBy is
	// the workspace that made the grant (the owner, or that grantee).
	ParentGrantID string `json:"parentGrantId,omitempty"`
	GrantedBy     string `json:"grantedBy,omitempty"`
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
	// Editors are the workspaces where the user is at least an editor. What
	// a grant to a workspace lets its members change is only for them.
	Editors []string
	Teams   []string
	Public  bool
}

// changes are the permissions that change something, as opposed to reading.
var changes = []Permission{PermWriteAttributes, PermCommand, PermManage}

// Changes reports whether p changes something, so viewers may not use it.
func (p Permission) Changes() bool { return slices.Contains(changes, p) }

// mayUse reports whether the principal may use grant g for want. A viewer
// of a workspace only reads what is shared with it, as with its own devices.
func (p Principal) mayUse(g Grant, want Permission) bool {
	if g.GranteeKind == GranteeWorkspace && want.Changes() && !slices.Contains(p.Editors, g.GranteeID) {
		return false
	}
	return p.isGrantee(g)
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
	AllStreams bool      // whether a grant for only some streams is not enough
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
		if !g.Live(req.Now) || !g.Covers(req.Resource) || !p.mayUse(g, req.Permission) {
			continue
		}
		if !allows(g.Permissions, req.Permission) {
			continue
		}
		if req.Stream != "" && len(g.Streams) > 0 && !slices.Contains(g.Streams, req.Stream) {
			continue
		}
		if req.AllStreams && len(g.Streams) > 0 {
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

// CheckNarrower returns an error unless child gives no more than parent:
// the same or a narrower target, a subset of permissions and streams, no
// earlier data and no later expiry. It is used when a grantee re-shares.
func CheckNarrower(child, parent Grant, target func(id string) (model.Resource, bool)) error {
	if !parent.Reshare {
		return errors.New("this share does not allow passing it on")
	}
	if child.OwnerWorkspace != parent.OwnerWorkspace {
		return errors.New("a re-share must keep the original owner")
	}
	switch {
	case parent.ResourceID != "":
		if child.ResourceID != parent.ResourceID {
			return errors.New("a re-share can only cover the shared resource")
		}
	case child.ResourceID != "":
		r, ok := target(child.ResourceID)
		if !ok || !parent.Covers(r) {
			return errors.New("that resource is not covered by the share")
		}
	case child.Selector != nil && parent.Selector != nil:
		if parent.Selector.Kind != "" && child.Selector.Kind != parent.Selector.Kind {
			return errors.New("a re-share cannot widen the resource kind")
		}
		for k, v := range parent.Selector.Labels {
			if child.Selector.Labels[k] != v {
				return fmt.Errorf("a re-share must keep the label %s=%s", k, v)
			}
		}
	default:
		return errors.New("a re-share needs a resource or selector")
	}
	for _, p := range child.Permissions {
		if !allows(parent.Permissions, p) {
			return fmt.Errorf("permission %s is not in the share", p)
		}
	}
	if len(parent.Streams) > 0 {
		if len(child.Streams) == 0 {
			return errors.New("a re-share must list streams from the share")
		}
		for _, s := range child.Streams {
			if !slices.Contains(parent.Streams, s) {
				return fmt.Errorf("stream %s is not in the share", s)
			}
		}
	}
	if parent.DataFrom != nil && (child.DataFrom == nil || child.DataFrom.Before(*parent.DataFrom)) {
		return errors.New("a re-share cannot show earlier data than the share")
	}
	if parent.ExpiresAt != nil && (child.ExpiresAt == nil || child.ExpiresAt.After(*parent.ExpiresAt)) {
		return errors.New("a re-share cannot outlast the share")
	}
	return nil
}
