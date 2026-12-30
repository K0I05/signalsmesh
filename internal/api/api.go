// Package api serves the SignalsMesh REST API and the web app.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/K0I05/signalsmesh/internal/access"
	"github.com/K0I05/signalsmesh/internal/auth"
	"github.com/K0I05/signalsmesh/internal/engine"
	"github.com/K0I05/signalsmesh/internal/live"
	"github.com/K0I05/signalsmesh/internal/model"
	"github.com/K0I05/signalsmesh/internal/secrets"
	"github.com/K0I05/signalsmesh/internal/store"
	"github.com/K0I05/signalsmesh/internal/video"
)

// Version is set at build time.
var Version = "dev"

// Server holds what the handlers need.
type Server struct {
	db    *store.Store
	eng   *engine.Engine
	now   func() time.Time
	opts  Options
	sso   *ssoRegistry
	vault *secrets.Vault
	// handler is the whole API, so the assistant's tools can call it as
	// the person asking.
	handler http.Handler
	video   *video.Hub
	lookout lookout
	radar   *radarMaps
	alerts  alertCache
}

// Options are optional server settings.
type Options struct {
	Sealer     *auth.Sealer  // encrypts secrets at rest; nil or keyless refuses to store secrets
	SessionTTL time.Duration // how long a sign-in lasts, default 12h
	PublicURL  string        // the address users reach the server at, for SSO redirects and links
	SSO        []SSOProvider // OpenID Connect providers for single sign-on
	AIKey      string        // Anthropic API key for the assistant when a workspace has none
	AIModel    string        // Claude model for the assistant (default DefaultAssistantModel)
	AIBaseURL  string        // Anthropic API address override (tests, proxies)
	Live       *live.Hub     // change notices for GET /api/v1/live; nil turns live updates off
	Trackers   *TrackerInfo  // set when GPS trackers can connect
	MQTT       *MQTTInfo     // set when devices can connect over MQTT
	LoRaWAN    *LoRaWANInfo  // set when the LoRaWAN network server runs
	// MapTiles is the tile address for map tiles, like
	// https://tile.example.com/{z}/{x}/{y}.png; empty draws maps without a
	// background. MapAttribution is the credit shown on them, as HTML.
	MapTiles, MapAttribution string
	// LookEvery is for how long the map keeps what it knows, default 3 s;
	// negative reads it each time (tests).
	LookEvery time.Duration
	// FrameAncestors are the sites that may show the app inside a page of
	// theirs, separated by spaces; empty is none.
	FrameAncestors string
}

type ctxKey struct{}

// caller is the signed-in user plus their resolved workspaces.
type caller struct {
	user    store.User
	token   string
	roles   map[string]string // workspace ID -> role, direct memberships only
	parents map[string]string // workspace ID -> parent ID, whole install
	teams   []string
	who     *access.Principal // see principal
	link    *access.Grant     // set for a visitor on a public link, who has no user or roles
	board   *linkBoard        // set when that link shows a dashboard
}

// New returns the HTTP handler. web may be nil when the UI is not embedded.
func New(db *store.Store, eng *engine.Engine, web fs.FS) http.Handler {
	return NewWithOptions(db, eng, web, Options{})
}

// NewWithOptions is New with optional settings.
func NewWithOptions(db *store.Store, eng *engine.Engine, web fs.FS, opts Options) http.Handler {
	s := &Server{db: db, eng: eng, now: time.Now, opts: opts, sso: newSSORegistry(opts.SSO), video: video.NewHub(), radar: newRadarMaps()}
	s.vault = &secrets.Vault{DB: db, Sealer: opts.Sealer}
	if s.lookout.every = opts.LookEvery; s.lookout.every == 0 {
		s.lookout.every = lookEvery
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("POST /api/v1/ingest", s.ingestHTTP)
	mux.HandleFunc("POST /api/v1/auth/login", s.login)
	mux.HandleFunc("POST /api/v1/auth/login/verify", s.loginVerify)
	mux.HandleFunc("GET /api/v1/auth/providers", s.authProviders)
	mux.HandleFunc("GET /api/v1/auth/oidc/{provider}/start", s.ssoStart)
	mux.HandleFunc("GET /api/v1/auth/oidc/{provider}/callback", s.ssoCallback)
	mux.HandleFunc("POST /api/v1/auth/sso/exchange", s.ssoExchange)
	mux.HandleFunc("POST /api/v1/auth/signup", s.signup)
	mux.HandleFunc("POST /api/v1/auth/verify", s.verifyEmail)
	mux.HandleFunc("POST /api/v1/auth/verify/resend", s.resendVerification)
	mux.HandleFunc("GET /api/v1/branding", s.publicBranding)
	mux.HandleFunc("POST /api/v1/hooks/{token}", s.hook)
	if s.opts.LoRaWAN != nil && s.opts.LoRaWAN.Station != nil {
		mux.Handle("/lns/", s.opts.LoRaWAN.Station)
	}
	mux.HandleFunc("GET /api/v1/device/whoami", s.withDevice(s.deviceWhoami))
	mux.HandleFunc("GET /api/v1/device/commands", s.withDevice(s.deviceCommands))
	mux.HandleFunc("POST /api/v1/device/commands/{id}", s.withDevice(s.deviceCommandResult))
	mux.HandleFunc("GET /api/v1/device/firmware/{id}", s.withDevice(s.deviceFirmware))
	mux.HandleFunc("GET /api/v1/device/attributes", s.withDevice(s.deviceAttributes))
	mux.HandleFunc("POST /api/v1/device/attributes", s.withDevice(s.deviceReportAttributes))
	mux.HandleFunc("POST /api/v1/device/images", s.withCamera(s.deviceImage))
	mux.HandleFunc("PUT /api/v1/device/images", s.withCamera(s.deviceImage))
	mux.HandleFunc("POST /api/v1/device/signal-events", s.withDevice(s.deviceSignalEvents))
	mux.HandleFunc("POST /api/v1/device/failures", s.withDevice(s.deviceFailures))
	mux.HandleFunc("GET /api/v1/device/events", s.withDevice(s.deviceEvents))
	mux.HandleFunc("POST /api/v1/device/video", s.withDevice(s.deviceVideo))
	mux.HandleFunc("POST /api/v1/device/edge", s.withDevice(s.edgeSync))
	mux.HandleFunc("POST /api/v1/device/edge/jobs/{id}", s.withDevice(s.edgeJobResult))

	mux.HandleFunc("GET /api/v1/auth/invites/{token}", s.showInvite)
	mux.HandleFunc("POST /api/v1/auth/invites/{token}", s.acceptInvite)
	mux.HandleFunc("GET /api/v1/shared/{token}", s.withLink(s.sharedLink))
	mux.HandleFunc("GET /api/v1/shared/{token}/devices/{id}/streams/{stream}", s.withLink(s.points))
	mux.HandleFunc("GET /api/v1/shared/{token}/cameras", s.withLink(s.listCameras))
	mux.HandleFunc("GET /api/v1/shared/{token}/devices/{id}/images", s.withLink(s.listImages))
	mux.HandleFunc("GET /api/v1/shared/{token}/devices/{id}/images/{image}/file", s.withLink(s.imageFile))
	mux.HandleFunc("GET /api/v1/shared/{token}/devices/{id}/images/{image}/thumb", s.withLink(s.imageThumb))
	mux.HandleFunc("GET /api/v1/shared/{token}/latest", s.withLink(s.boardLatest))
	mux.HandleFunc("GET /api/v1/shared/{token}/alarms", s.withLink(s.boardAlarms))
	mux.HandleFunc("GET /api/v1/shared/{token}/weather-alerts/map", s.withLink(s.sharedWeatherMap))
	mux.HandleFunc("GET /api/v1/shared/{token}/radar", s.withLink(s.radarFrames))
	mux.HandleFunc("GET /api/v1/shared/{token}/radar/{picture}/{frame}/{z}/{x}/{y}", s.withLink(s.radarTile))
	auth := func(pattern string, h func(http.ResponseWriter, *http.Request, *caller)) {
		mux.HandleFunc(pattern, s.withCaller(h))
	}
	auth("GET /api/v1/me", s.me)
	auth("GET /api/v1/live", s.liveStream)
	auth("GET /api/v1/map", s.mapSettings)
	auth("GET /api/v1/workspaces/{id}/assistant", s.assistantStatus)
	auth("POST /api/v1/workspaces/{id}/assistant", s.assistant)
	auth("GET /api/v1/me/tokens", s.listMyTokens)
	auth("POST /api/v1/me/tokens", s.createMyToken)
	auth("DELETE /api/v1/me/tokens/{id}", s.revokeMyToken)
	auth("GET /api/v1/users", s.listUsers)
	auth("POST /api/v1/users", s.createUser)
	auth("POST /api/v1/users/{id}/password", s.adminSetPassword)
	auth("POST /api/v1/users/{id}/disabled", s.adminSetDisabled)
	auth("POST /api/v1/auth/logout", s.logout)
	auth("GET /api/v1/me/account", s.account)
	auth("POST /api/v1/me/password", s.changePassword)
	auth("POST /api/v1/me/totp/setup", s.totpSetup)
	auth("POST /api/v1/me/totp/enable", s.totpEnable)
	auth("POST /api/v1/me/totp/disable", s.totpDisable)
	auth("POST /api/v1/me/recovery-codes", s.recoveryCodes)
	auth("GET /api/v1/settings", s.getSettings)
	auth("PUT /api/v1/settings/signup", s.putSignup)
	auth("PUT /api/v1/settings/branding", s.putBranding)
	auth("GET /api/v1/workspaces/{id}/secrets", s.listSecrets)
	auth("PUT /api/v1/workspaces/{id}/secrets/{name}", s.putSecret)
	auth("DELETE /api/v1/workspaces/{id}/secrets/{name}", s.deleteSecret)
	auth("GET /api/v1/workspaces/{id}/integrations", s.listIntegrations)
	auth("POST /api/v1/workspaces/{id}/integrations", s.createIntegration)
	auth("GET /api/v1/integrations/{id}", s.getIntegration)
	auth("PUT /api/v1/integrations/{id}", s.updateIntegration)
	auth("DELETE /api/v1/integrations/{id}", s.deleteIntegration)
	auth("POST /api/v1/integrations/{id}/token", s.rotateIntegrationToken)
	auth("POST /api/v1/integrations/{id}/test", s.testIntegration)
	auth("GET /api/v1/workspaces/{id}/reports", s.listReports)
	auth("POST /api/v1/workspaces/{id}/reports", s.createReport)
	auth("GET /api/v1/reports/{id}", s.getReport)
	auth("PUT /api/v1/reports/{id}", s.updateReport)
	auth("DELETE /api/v1/reports/{id}", s.deleteReport)
	auth("GET /api/v1/reports/{id}/preview", s.previewReport)
	auth("GET /api/v1/reports/{id}/pdf", s.reportPDF)
	auth("GET /api/v1/reports/{id}/log", s.reportLog)
	auth("POST /api/v1/reports/{id}/send", s.sendReport)
	auth("GET /api/v1/packs", s.listPacks)
	auth("GET /api/v1/packs/{name}", s.getPack)
	auth("POST /api/v1/workspaces/{id}/packs/{name}", s.installPack)
	auth("GET /api/v1/workspaces/{id}/quota", s.getQuota)
	auth("PUT /api/v1/workspaces/{id}/quota", s.putQuota)

	auth("GET /api/v1/workspaces", s.listWorkspaces)
	auth("POST /api/v1/workspaces", s.createWorkspace)
	auth("GET /api/v1/workspaces/lookup", s.lookupWorkspace)
	auth("GET /api/v1/workspaces/{id}", s.getWorkspace)
	auth("GET /api/v1/workspaces/{id}/members", s.listMembers)
	auth("POST /api/v1/workspaces/{id}/members", s.setMember)
	auth("DELETE /api/v1/workspaces/{id}/members/{user}", s.removeMember)
	auth("GET /api/v1/workspaces/{id}/invites", s.listInvites)
	auth("POST /api/v1/workspaces/{id}/invites", s.createInvite)
	auth("DELETE /api/v1/workspaces/{id}/invites/{invite}", s.deleteInvite)
	auth("DELETE /api/v1/workspaces/{id}", s.deleteWorkspace)
	auth("GET /api/v1/workspaces/{id}/groups", s.listGroups)
	auth("POST /api/v1/workspaces/{id}/groups", s.createGroup)
	auth("GET /api/v1/workspaces/{id}/grants", s.listGrantsGiven)
	auth("GET /api/v1/workspaces/{id}/audit", s.auditLog)
	auth("GET /api/v1/workspaces/{id}/export", s.exportWorkspace)
	auth("POST /api/v1/workspaces/{id}/apply", s.applyBundle)

	auth("GET /api/v1/devices", s.listDevices)
	auth("POST /api/v1/devices", s.createDevice)
	auth("POST /api/v1/devices/bulk", s.bulkDevices)
	auth("POST /api/v1/devices/import", s.importDevices)
	auth("GET /api/v1/devices/{id}", s.getDevice)
	auth("PATCH /api/v1/devices/{id}", s.updateDevice)
	auth("DELETE /api/v1/devices/{id}", s.deleteDevice)
	auth("POST /api/v1/devices/{id}/move", s.moveDevice)
	auth("POST /api/v1/devices/{id}/token", s.rotateDeviceToken)
	auth("GET /api/v1/devices/{id}/latest", s.latest)
	auth("GET /api/v1/resources/{id}/attributes", s.listAttributes)
	auth("PUT /api/v1/resources/{id}/attributes/{scope}", s.putAttributes)
	auth("DELETE /api/v1/resources/{id}/attributes/{scope}/{key}", s.deleteAttribute)
	auth("GET /api/v1/devices/{id}/streams/{stream}", s.points)

	auth("GET /api/v1/cameras", s.listCameras)
	auth("GET /api/v1/devices/{id}/images", s.listImages)
	auth("POST /api/v1/devices/{id}/images", s.uploadImage)
	auth("POST /api/v1/devices/{id}/images/delete", s.deleteImages)
	auth("GET /api/v1/devices/{id}/images/settings", s.imageSettings)
	auth("PUT /api/v1/devices/{id}/images/settings", s.putImageSettings)
	auth("PATCH /api/v1/devices/{id}/images/{image}", s.updateImage)
	auth("GET /api/v1/devices/{id}/video", s.watchVideo)
	auth("GET /api/v1/devices/{id}/images/{image}/file", s.imageFile)
	auth("GET /api/v1/devices/{id}/images/{image}/thumb", s.imageThumb)

	auth("GET /api/v1/signals", s.listSignals)
	auth("POST /api/v1/devices/{id}/signal-events", s.uploadSignalEvents)
	auth("GET /api/v1/devices/{id}/signal-performance", s.signalPerformance)
	auth("GET /api/v1/devices/{id}/road-forecast", s.roadForecast)
	auth("PUT /api/v1/devices/{id}/weather-forecast", s.setWeatherForecast)
	auth("GET /api/v1/resources/{id}/radar", s.radarWatch)
	auth("GET /api/v1/resources/{id}/stretches", s.roadStretches)
	auth("GET /api/v1/stretches", s.listStretches)
	auth("POST /api/v1/workspaces/{id}/roads", s.importRoads)
	auth("GET /api/v1/devices/{id}/feed", s.deviceFeed)
	auth("GET /api/v1/feeds", s.feedSources)
	auth("GET /api/v1/feeds/{source}/stations", s.feedStations)
	auth("POST /api/v1/workspaces/{id}/feeds/{source}", s.addFeedStations)
	auth("GET /api/v1/radar", s.radarFrames)
	auth("GET /api/v1/radar/{picture}/{frame}/{z}/{x}/{y}", s.radarTile)

	auth("GET /api/v1/devices/{id}/commands", s.listCommands)
	auth("POST /api/v1/devices/{id}/commands", s.sendCommand)
	auth("GET /api/v1/lorawan", s.lorawanInfo)
	auth("GET /api/v1/devices/{id}/connection", s.deviceConnection)
	auth("GET /api/v1/devices/{id}/edge-nodes", s.nodesForDevice)
	auth("GET /api/v1/devices/{id}/lorawan", s.getLoRaDevice)
	auth("PUT /api/v1/devices/{id}/lorawan", s.putLoRaDevice)
	auth("DELETE /api/v1/devices/{id}/lorawan", s.deleteLoRaDevice)
	auth("POST /api/v1/devices/{id}/lorawan/rejoin", s.rejoinLoRaDevice)
	auth("GET /api/v1/workspaces/{id}/gateways", s.listGateways)
	auth("POST /api/v1/workspaces/{id}/gateways", s.createGateway)
	auth("DELETE /api/v1/gateways/{eui}", s.deleteGateway)
	auth("POST /api/v1/commands/{id}/cancel", s.cancelCommand)
	auth("GET /api/v1/workspaces/{id}/firmware", s.listFirmware)
	auth("POST /api/v1/workspaces/{id}/firmware", s.uploadFirmware)
	auth("DELETE /api/v1/firmware/{id}", s.deleteFirmware)
	auth("GET /api/v1/workspaces/{id}/rollouts", s.listRollouts)
	auth("POST /api/v1/workspaces/{id}/rollouts", s.createRollout)
	auth("GET /api/v1/rollouts/{id}", s.getRollout)
	auth("POST /api/v1/rollouts/{id}/{action}", s.rolloutAction)

	auth("GET /api/v1/groups/{id}/devices", s.groupDevices)
	auth("GET /api/v1/latest", s.latestMany)

	auth("GET /api/v1/dashboards", s.listDashboards)
	auth("POST /api/v1/dashboards", s.createDashboard)
	auth("GET /api/v1/dashboards/{id}", s.getDashboard)
	auth("PUT /api/v1/dashboards/{id}", s.updateDashboard)
	auth("DELETE /api/v1/dashboards/{id}", s.deleteDashboard)

	auth("GET /api/v1/workspaces/{id}/device-types", s.listDeviceTypes)
	auth("POST /api/v1/workspaces/{id}/device-types", s.createDeviceType)
	auth("GET /api/v1/device-types/{id}", s.getDeviceType)
	auth("PUT /api/v1/device-types/{id}", s.updateDeviceType)
	auth("DELETE /api/v1/device-types/{id}", s.deleteDeviceType)
	auth("POST /api/v1/device-types/{id}/apply", s.applyDeviceType)

	auth("GET /api/v1/assets", s.listAssets)
	auth("POST /api/v1/assets", s.createAsset)

	auth("GET /api/v1/workspaces/{id}/flows", s.listFlows)
	auth("POST /api/v1/workspaces/{id}/flows", s.createFlow)
	auth("POST /api/v1/workspaces/{id}/flows/preview", s.previewFlow)
	auth("GET /api/v1/flows/{id}", s.getFlow)
	auth("PUT /api/v1/flows/{id}", s.updateFlow)
	auth("DELETE /api/v1/flows/{id}", s.deleteFlow)
	auth("POST /api/v1/flows/{id}/backfill", s.backfillFlow)
	auth("POST /api/v1/flows/{id}/run", s.runFlow)

	s.calculations().routes(auth)
	s.automations().routes(auth)
	auth("POST /api/v1/calculations/{id}/backfill", s.backfillCalculation)
	auth("GET /api/v1/automations/{id}/runs", s.listRuns)
	auth("GET /api/v1/workspaces/{id}/processing", s.processingStatus)
	auth("GET /api/v1/workspaces/{id}/approvals", s.listApprovals)
	auth("GET /api/v1/approvals/{id}", s.getApproval)
	auth("POST /api/v1/approvals/{id}/approve", s.decideApproval(true))
	auth("POST /api/v1/approvals/{id}/reject", s.decideApproval(false))
	auth("POST /api/v1/approvals/{id}/override", s.overrideApproval)
	auth("GET /api/v1/workspaces/{id}/automatic", s.listAutomatic)
	auth("PUT /api/v1/automations/{id}/automatic", s.setAutomatic)
	auth("GET /api/v1/workspaces/{id}/holds", s.listHolds)
	auth("GET /api/v1/devices/{id}/hold", s.getHold)
	auth("PUT /api/v1/devices/{id}/hold", s.putHold)
	auth("DELETE /api/v1/devices/{id}/hold", s.deleteHold)

	s.incidentRoutes(auth)
	s.incidentShareRoutes(auth)
	s.overviewRoutes(auth)
	s.replayRoutes(auth)
	s.vehicleRoutes(auth)
	s.winterRoutes(auth)
	s.fieldRoutes(auth)
	s.buildingRoutes(auth)
	s.floodRoutes(auth)
	s.parkingRoutes(auth)
	s.wasteRoutes(auth)
	s.floorRoutes(auth)
	s.tenantRoutes(auth)
	s.relationRoutes(auth)
	s.systemRoutes(auth)
	s.workZoneRoutes(auth)
	s.weatherRoutes(auth)
	s.callRoutes(mux, auth)
	mux.HandleFunc("GET /api/v1/wzdx/{token}", s.publishedWorkZones)

	auth("GET /api/v1/workspaces/{id}/alarm-rules", s.listAlarmRules)
	auth("POST /api/v1/workspaces/{id}/alarm-rules", s.createAlarmRule)
	auth("POST /api/v1/workspaces/{id}/alarm-rules/preview", s.previewAlarmRule)
	auth("GET /api/v1/alarm-rules/{id}", s.getAlarmRule)
	auth("PUT /api/v1/alarm-rules/{id}", s.updateAlarmRule)
	auth("DELETE /api/v1/alarm-rules/{id}", s.deleteAlarmRule)
	auth("GET /api/v1/workspaces/{id}/alarms", s.listAlarms)
	s.operationRoutes(auth)
	s.qualityRoutes(auth)
	s.calibrationRoutes(auth)
	s.edgeRoutes(auth)

	auth("POST /api/v1/grants", s.createGrant)
	auth("GET /api/v1/grants/received", s.listGrantsReceived)
	auth("POST /api/v1/grants/{id}/revoke", s.revokeGrant)

	mux.HandleFunc("GET /manifest.webmanifest", s.manifest)
	if web != nil {
		mux.Handle("/", spa(web))
	}
	s.handler = mux
	return secureHeaders(mux, web, opts.MapTiles, opts.FrameAncestors)
}

// brandName is the product name shown to users, which install admins may change.
func (s *Server) brandName(r *http.Request) string {
	return s.branding(r.Context(), r.Host).Name
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	status, code := "ok", http.StatusOK
	if err := s.db.Ping(r.Context()); err != nil {
		status, code = "database unavailable", http.StatusServiceUnavailable
	}
	out := map[string]any{"status": status, "version": Version}
	if s.eng != nil {
		out["engine"], out["servers"] = s.eng.Working()
	}
	writeJSON(w, code, out)
}

// withCaller authenticates a Bearer API token and loads the caller.
func (s *Server) withCaller(h func(http.ResponseWriter, *http.Request, *caller)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || token == "" {
			writeError(w, http.StatusUnauthorized, "missing bearer token")
			return
		}
		ctx := r.Context()
		c, err := s.callerOf(ctx, token)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "invalid or revoked token")
			return
		} else if err != nil {
			s.fail(w, r, err)
			return
		}
		h(w, r.WithContext(context.WithValue(ctx, ctxKey{}, c)), c)
	}
}

// callerOf finds who a token belongs to and what they are part of.
func (s *Server) callerOf(ctx context.Context, token string) (*caller, error) {
	u, err := s.db.UserByToken(ctx, token)
	if err != nil {
		return nil, err
	}
	c := &caller{user: u, token: token, roles: map[string]string{}}
	ms, err := s.db.Memberships(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		c.roles[m.WorkspaceID] = m.Role
	}
	if c.parents, err = s.db.WorkspaceParents(ctx); err != nil {
		return nil, err
	}
	if c.teams, err = s.db.TeamIDs(ctx, u.ID); err != nil {
		return nil, err
	}
	p := c.principal()
	c.who = &p
	return c, nil
}

func (c *caller) parent(id string) (string, bool) { p, ok := c.parents[id]; return p, ok }

// chain returns ws and its ancestors.
func (c *caller) chain(ws string) []string { return access.Ancestors(ws, c.parent) }

var roleRank = map[string]int{"viewer": 1, "editor": 2, "admin": 3, "owner": 4}

// role is the caller's strongest role on ws, inherited from ancestors.
// Install admins are owners everywhere.
func (c *caller) role(ws string) string {
	if c.user.IsAdmin {
		return "owner"
	}
	best := ""
	for _, id := range c.chain(ws) {
		if r := c.roles[id]; roleRank[r] > roleRank[best] {
			best = r
		}
	}
	return best
}

func (c *caller) can(ws, minRole string) bool { return roleRank[c.role(ws)] >= roleRank[minRole] }

// visibleWorkspace reports whether the caller is a member of ws or an ancestor.
func (c *caller) visibleWorkspace(ws string) bool { return c.role(ws) != "" }

// principal is the caller as the access rules see them. What is shared with a
// workspace is also for the members of those it is inside of, like all else
// in it.
func (c *caller) principal() access.Principal {
	if c.who != nil {
		return *c.who
	}
	if c.link != nil {
		return access.Principal{Public: true}
	}
	p := access.Principal{UserID: c.user.ID, Teams: c.teams}
	add := func(ws string) {
		p.Workspaces = append(p.Workspaces, ws)
		if c.can(ws, "editor") {
			p.Editors = append(p.Editors, ws)
		}
	}
	for ws := range c.roles {
		add(ws)
	}
	if len(c.roles) == 0 || c.user.IsAdmin { // who may do all without a share
		return p
	}
	for ws := range c.parents {
		if _, direct := c.roles[ws]; !direct && c.visibleWorkspace(ws) {
			add(ws)
		}
	}
	return p
}

// grantsFor returns the live grants the caller can use, optionally limited to
// one owner workspace. A visitor on a public link has that one grant only.
func (s *Server) grantsFor(ctx context.Context, c *caller, ownerWorkspace string) ([]access.Grant, error) {
	if c.board != nil {
		return c.board.grants, nil
	}
	if c.link != nil {
		return []access.Grant{*c.link}, nil
	}
	return s.db.GrantsFor(ctx, c.principal(), ownerWorkspace, s.now())
}

// decide checks a permission on a resource for the caller.
func (s *Server) decide(ctx context.Context, c *caller, res model.Resource, perm access.Permission, stream string) (access.Decision, error) {
	if c.user.IsAdmin {
		return access.Decision{Allowed: true, Reason: "admin"}, nil
	}
	p := c.principal()
	grants, err := s.grantsFor(ctx, c, res.OwnerWorkspace)
	if err != nil {
		return access.Decision{}, err
	}
	d := access.Decide(p, access.Request{Resource: res, Permission: perm, Stream: stream, Now: s.now()}, c.chain(res.OwnerWorkspace), grants)
	if d.Allowed && d.Reason == "owner" && perm.Changes() && !c.can(res.OwnerWorkspace, "editor") {
		return access.Decision{Allowed: false, Reason: "viewers cannot change resources"}, nil
	}
	return d, nil
}

// loadResource fetches a resource and checks perm, writing the error response.
// A resource the caller cannot even view is reported as not found.
func (s *Server) loadResource(w http.ResponseWriter, r *http.Request, c *caller, perm access.Permission, stream string) (model.Resource, access.Decision, bool) {
	res, err := s.db.GetResource(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return res, access.Decision{}, false
	} else if err != nil {
		s.fail(w, r, err)
		return res, access.Decision{}, false
	}
	d, err := s.decide(r.Context(), c, res, perm, stream)
	if err != nil {
		s.fail(w, r, err)
		return res, d, false
	}
	if !d.Allowed {
		if v, _ := s.decide(r.Context(), c, res, access.PermView, ""); v.Allowed {
			writeError(w, http.StatusForbidden, "not allowed: "+d.Reason)
		} else {
			writeError(w, http.StatusNotFound, "not found")
		}
		return res, d, false
	}
	return res, d, true
}

func (s *Server) audit(r *http.Request, c *caller, ws, action, target string, grantID *string, detail any) {
	actor := ""
	if c != nil {
		actor = c.user.ID
	}
	if err := s.db.Audit(r.Context(), ws, actor, action, target, grantID, detail); err != nil {
		slog.Error("audit write failed", "action", action, "err", err)
	}
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if store.IsBlocked(err) {
		// Not a fault: a tag or an interlock says no, and the person is told.
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

// spa serves static files and falls back to index.html for client routes.
func spa(web fs.FS) http.Handler {
	files := http.FileServerFS(web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		switch {
		case strings.HasPrefix(p, "assets/"):
			// Built files have content hashes in their names.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		default:
			// index.html and sw.js must be checked each time so updates reach
			// installed apps.
			w.Header().Set("Cache-Control", "no-cache")
		}
		if p != "" {
			if _, err := fs.Stat(web, p); err != nil {
				r = r.Clone(r.Context())
				r.URL.Path = "/"
			}
		}
		files.ServeHTTP(w, r)
	})
}

// manifest describes the installable app, in the brand of the host.
func (s *Server) manifest(w http.ResponseWriter, r *http.Request) {
	b := s.branding(r.Context(), r.Host)
	name := b.Name
	if name == "" {
		name = "SignalsMesh"
	}
	color := b.PrimaryColor
	if color == "" {
		color = "#0a1118"
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"name": name, "short_name": name, "start_url": "/", "scope": "/", "display": "standalone",
		"background_color": "#0d151d", "theme_color": color,
		"icons": []map[string]string{
			{"src": "/icons/icon-192.png", "sizes": "192x192", "type": "image/png"},
			{"src": "/icons/icon-512.png", "sizes": "512x512", "type": "image/png"},
			{"src": "/icons/maskable-512.png", "sizes": "512x512", "type": "image/png", "purpose": "maskable"},
		},
		"shortcuts": []map[string]string{
			{"name": "Alarms", "url": "/alarms"}, {"name": "Dashboards", "url": "/dashboards"},
		},
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
