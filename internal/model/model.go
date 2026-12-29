// Package model holds the core SignalsMesh domain types.
package model

import "time"

// Kind is the type of a resource.
type Kind string

const (
	KindDevice    Kind = "device"
	KindAsset     Kind = "asset"
	KindDashboard Kind = "dashboard"
	KindFlow      Kind = "flow"
	KindAlarmRule Kind = "alarm_rule"
	KindSystem    Kind = "system"    // devices and assets that do one job together
	KindTemplate  Kind = "template"  // what systems of one sort have in common
	KindWorkZone  Kind = "work_zone" // where people work on the road
)

// Workspace is the unit of ownership and isolation. Workspaces may nest:
// a parent workspace can see everything its descendants own.
type Workspace struct {
	ID        string    `json:"id"`
	ParentID  *string   `json:"parentId,omitempty"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	CreatedAt time.Time `json:"createdAt"`
}

// Resource is anything a workspace owns: a device, dashboard, flow, and so on.
// Every resource has exactly one owner; others reach it through grants.
type Resource struct {
	ID             string            `json:"id"`
	Kind           Kind              `json:"kind"`
	OwnerWorkspace string            `json:"ownerWorkspace"`
	Name           string            `json:"name"`
	Labels         map[string]string `json:"labels"`
	DeviceTypeID   *string           `json:"deviceTypeId,omitempty"`
	CreatedAt      time.Time         `json:"createdAt"`
}
