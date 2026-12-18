package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"easy42/internal/config"
	"easy42/internal/crypto"
	"easy42/internal/engine"
	"easy42/internal/version"

	"github.com/go-chi/chi/v5"
)

// Version Handler

func (s *Server) handleGetVersion(w http.ResponseWriter, r *http.Request) {
	info := version.GetInfo()
	authed := false
	if s.mgr != nil && s.mgr.Store() != nil {
		if cfg := s.mgr.Store().Get(); cfg != nil {
			var tok string
			if cookie, err := r.Cookie("easy42_session"); err == nil && cookie.Value != "" {
				tok = cookie.Value
			} else if authHeader := r.Header.Get("Authorization"); strings.HasPrefix(authHeader, "Bearer ") {
				tok = strings.TrimPrefix(authHeader, "Bearer ")
			}
			if tok != "" && crypto.VerifySessionToken(tok, cfg.SessionSecret, cfg.PasswordHash) {
				authed = true
			}
		}
	}
	if authed {
		if s.listen != "" {
			info.ListenAddress = s.listen
		}
		if s.mgr != nil && s.mgr.Store() != nil {
			info.DataDir = s.mgr.Store().DataDir()
			info.ConfigFile = s.mgr.Store().ConfigFile()
		}
	}
	writeJSON(w, http.StatusOK, info)
}

// Auth Handlers

func isRequestSecure(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

type loginRequest struct {
	Password string `json:"password"`
}

type authStatusResponse struct {
	Authenticated bool   `json:"authenticated"`
	Unlocked      bool   `json:"unlocked"`
	HasConfig     bool   `json:"has_config"`
	Version       string `json:"version"`
	NetworkName   string `json:"network_name,omitempty"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !loginRateLimiter.allow("login:" + clientIPFromRequest(r)) {
		writeError(w, http.StatusTooManyRequests, "Too many login attempts. Please wait a few minutes and try again.")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 8*1024)
	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	cfg := s.mgr.Store().Get()
	if cfg == nil {
		var err error
		cfg, err = s.mgr.Store().Load()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Config not initialized")
			return
		}
	}

	valid, err := func() (bool, error) {
		acquireArgon2Slot()
		defer releaseArgon2Slot()
		return crypto.VerifyPassword(req.Password, cfg.PasswordHash)
	}()
	if err != nil || !valid {
		writeError(w, http.StatusUnauthorized, "Invalid password")
		return
	}

	// Unlock in-memory key vault. Do not hand out a session if the DEK cannot
	// be loaded; otherwise the UI would report success while every secret
	// operation fails with "vault is locked" until a manual unlock.
	if err := s.mgr.Unlock(req.Password); err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to unlock the key vault")
		return
	}

	// Create session token (valid for 30 days)
	token := crypto.CreateSessionToken(cfg.SessionSecret, cfg.PasswordHash, 30*24*time.Hour)

	http.SetCookie(w, &http.Cookie{
		Name:     "easy42_session",
		Value:    token,
		Path:     "/",
		Expires:  time.Now().Add(30 * 24 * time.Hour),
		HttpOnly: true,
		Secure:   isRequestSecure(r),
		SameSite: http.SameSiteLaxMode,
	})

	netName := "Easy42"
	if cfg != nil {
		netName = cfg.NetworkSettings.GetName()
	}

	writeJSON(w, http.StatusOK, authStatusResponse{
		Authenticated: true,
		Unlocked:      s.mgr.IsUnlocked(),
		HasConfig:     true,
		Version:       version.Version,
		NetworkName:   netName,
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	hasConfig := s.mgr.Store().Exists()
	if !hasConfig {
		writeJSON(w, http.StatusOK, authStatusResponse{
			Authenticated: false,
			Unlocked:      false,
			HasConfig:     false,
			Version:       version.Version,
			NetworkName:   "Easy42",
		})
		return
	}

	cfg := s.mgr.Store().Get()
	if cfg == nil {
		var err error
		cfg, err = s.mgr.Store().Load()
		if err != nil {
			writeJSON(w, http.StatusOK, authStatusResponse{
				Authenticated: false,
				Unlocked:      false,
				HasConfig:     false,
				Version:       version.Version,
				NetworkName:   "Easy42",
			})
			return
		}
	}

	cookie, err := r.Cookie("easy42_session")
	authed := false
	if err == nil && cookie.Value != "" {
		authed = crypto.VerifySessionToken(cookie.Value, cfg.SessionSecret, cfg.PasswordHash)
	}

	netName := "Easy42"
	if cfg != nil {
		netName = cfg.NetworkSettings.GetName()
	}

	writeJSON(w, http.StatusOK, authStatusResponse{
		Authenticated: authed,
		Unlocked:      s.mgr.IsUnlocked(),
		HasConfig:     true,
		Version:       version.Version,
		NetworkName:   netName,
	})
}

func (s *Server) handleUnlock(w http.ResponseWriter, r *http.Request) {
	if !loginRateLimiter.allow("unlock:" + clientIPFromRequest(r)) {
		writeError(w, http.StatusTooManyRequests, "Too many unlock attempts. Please wait a few minutes and try again.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8*1024)
	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	err := func() error {
		acquireArgon2Slot()
		defer releaseArgon2Slot()
		return s.mgr.Unlock(req.Password)
	}()
	if err != nil {
		writeError(w, http.StatusUnauthorized, "Invalid password")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"unlocked": true,
	})
}

func (s *Server) handleLock(w http.ResponseWriter, r *http.Request) {
	s.mgr.Lock()
	writeJSON(w, http.StatusOK, map[string]any{
		"unlocked": false,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	// Logging out only clears the browser session. The key vault is a global,
	// shared resource, so it must not be locked as a side effect of one client
	// logging out (or of an unauthenticated/cross-site request hitting this
	// public endpoint). Use POST /api/auth/lock or /api/auth/logout-all for an
	// explicit vault lock.
	http.SetCookie(w, &http.Cookie{
		Name:     "easy42_session",
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		Secure:   isRequestSecure(r),
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"logged_out": true})
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	OldPassword     string `json:"old_password"`
	NewPassword     string `json:"new_password"`
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	if !loginRateLimiter.allow("change_password:" + clientIPFromRequest(r)) {
		writeError(w, http.StatusTooManyRequests, "Too many password change attempts. Please wait a few minutes and try again.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8*1024)
	var req changePasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	oldPass := req.CurrentPassword
	if oldPass == "" {
		oldPass = req.OldPassword
	}
	if oldPass == "" || req.NewPassword == "" {
		writeError(w, http.StatusBadRequest, "Current password and new password are both required")
		return
	}

	err := func() error {
		acquireArgon2Slot()
		defer releaseArgon2Slot()
		return s.mgr.ChangePassword(oldPass, req.NewPassword)
	}()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Disconnect existing WebSocket sessions after password change
	if s.wsHub != nil {
		s.wsHub.DisconnectAll()
	}

	// Update session cookie for current user with new password hash
	cfg := s.mgr.Store().Get()
	token := crypto.CreateSessionToken(cfg.SessionSecret, cfg.PasswordHash, 30*24*time.Hour)
	http.SetCookie(w, &http.Cookie{
		Name:     "easy42_session",
		Value:    token,
		Path:     "/",
		Expires:  time.Now().Add(30 * 24 * time.Hour),
		HttpOnly: true,
		Secure:   isRequestSecure(r),
		SameSite: http.SameSiteLaxMode,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": "Password changed successfully",
	})
}

func (s *Server) handleLogoutAll(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.ResetSessionSecret(); err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to reset session secret: "+err.Error())
		return
	}

	if s.wsHub != nil {
		s.wsHub.DisconnectAll()
	}

	// Clear session cookie
	http.SetCookie(w, &http.Cookie{
		Name:     "easy42_session",
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		Secure:   isRequestSecure(r),
		MaxAge:   -1,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"logged_out": true,
		"message":    "All sessions have been terminated",
	})
}

// Node Handlers

func (s *Server) handleGetNodes(w http.ResponseWriter, r *http.Request) {
	nodes := s.mgr.GetNodes()
	writeJSON(w, http.StatusOK, nodes)
}

func (s *Server) handleAddNode(w http.ResponseWriter, r *http.Request) {
	var node config.Node
	if err := json.NewDecoder(r.Body).Decode(&node); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid node payload")
		return
	}

	if err := s.mgr.AddNode(node); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if saved := s.mgr.FindNode(node.Name); saved != nil {
		writeJSON(w, http.StatusCreated, saved)
		return
	}
	writeJSON(w, http.StatusCreated, node)
}

func (s *Server) handleUpdateNode(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	var node config.Node
	expectedUpdatedAt, err := decodeJSONWithCAS(r, &node)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid node payload")
		return
	}

	if err := s.mgr.UpdateNode(name, node, expectedUpdatedAt); err != nil {
		if writeConflictIfMatch(w, err) {
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	targetName := node.Name
	if strings.TrimSpace(targetName) == "" {
		targetName = name
	}
	if saved := s.mgr.FindNode(targetName); saved != nil {
		writeJSON(w, http.StatusOK, saved)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

type renameNodeRequest struct {
	NewName string `json:"new_name"`
	Name    string `json:"name"`
}

func (s *Server) handleRenameNode(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	var req renameNodeRequest
	expectedUpdatedAt, err := decodeJSONWithCAS(r, &req)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid rename payload")
		return
	}

	newName := strings.TrimSpace(req.NewName)
	if newName == "" {
		newName = strings.TrimSpace(req.Name)
	}
	if newName == "" {
		writeError(w, http.StatusBadRequest, "New node name is required")
		return
	}

	node, err := s.mgr.RenameNode(name, newName, expectedUpdatedAt)
	if err != nil {
		if writeConflictIfMatch(w, err) {
			return
		}
		if errors.Is(err, engine.ErrNodeNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, node)
}

type updateNodePositionRequest struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

func (s *Server) handleUpdateNodePosition(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	var req updateNodePositionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid position payload")
		return
	}

	if err := s.mgr.UpdateNodePosition(name, req.X, req.Y); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	resp := map[string]any{
		"success": true,
		"name":    name,
		"x":       req.X,
		"y":       req.Y,
	}
	if saved := s.mgr.FindNode(name); saved != nil && !saved.ModifiedAt.IsZero() {
		resp["modified_at"] = saved.ModifiedAt
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if err := s.mgr.DeleteNode(name); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

type probeRequest struct {
	Host     string `json:"host"`
	NodeName string `json:"node_name,omitempty"`
}

func (s *Server) handleProbeNode(w http.ResponseWriter, r *http.Request) {
	var req probeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Host == "" {
		writeError(w, http.StatusBadRequest, "Host parameter required")
		return
	}

	res, err := s.mgr.ProbeHost(req.Host, req.NodeName)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetNodeStatuses(w http.ResponseWriter, r *http.Request) {
	statuses := s.mgr.GetNodeStatuses()
	writeJSON(w, http.StatusOK, statuses)
}

func (s *Server) handleRefreshNodeStatus(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	status, err := s.mgr.RefreshNodeStatus(name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleGetNodeBirdConfig(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	birdConfig, err := s.mgr.GenerateBirdConfig(name)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}

	if r.URL.Query().Get("raw") == "true" || r.Header.Get("Accept") == "text/plain" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(birdConfig))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"node":   name,
		"config": birdConfig,
	})
}

func (s *Server) handleGetNodeNftablesConfig(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	nftConfig, err := s.mgr.GenerateNftablesConfig(name)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}

	if r.URL.Query().Get("raw") == "true" || r.Header.Get("Accept") == "text/plain" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(nftConfig))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"node":   name,
		"config": nftConfig,
	})
}

func (s *Server) handleGetClientNodeWgConfig(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	wgConfig, err := s.mgr.GenerateClientWgConfig(name)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, engine.ErrNodeNotFound) {
			status = http.StatusNotFound
		} else if errors.Is(err, crypto.ErrVaultLocked) {
			status = http.StatusForbidden
		}
		writeError(w, status, err.Error())
		return
	}

	filename := "wg.conf"
	if n := s.mgr.FindNode(name); n != nil {
		filename = fmt.Sprintf("wgc-%s.conf", n.Name)
	}

	if r.URL.Query().Get("download") == "true" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
		_, _ = w.Write([]byte(wgConfig))
		return
	}

	if r.URL.Query().Get("raw") == "true" || r.Header.Get("Accept") == "text/plain" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(wgConfig))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"node":     name,
		"filename": filename,
		"config":   wgConfig,
	})
}

func (s *Server) handleResetClientNodeIPv6(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	link, err := s.mgr.ResetClientNodeIPv6(name)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, engine.ErrNodeNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, link)
}

func (s *Server) handleRestartNodeWg(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	out, err := s.mgr.RestartNodeWireGuardInterfaces(name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": fmt.Sprintf("WireGuard interfaces on node %s restarted successfully", name),
		"output":  out,
	})
}

func (s *Server) handleRestartNodeBird(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	out, err := s.mgr.RestartNodeBird(name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": fmt.Sprintf("BIRD routing service on node %s restarted successfully", name),
		"output":  out,
	})
}

func (s *Server) handleRestartNodeInterface(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	iface := chi.URLParam(r, "iface")
	if iface == "" {
		writeError(w, http.StatusBadRequest, "Interface name parameter required")
		return
	}
	if !config.IsValidInterfaceName(iface) {
		writeError(w, http.StatusBadRequest, "Invalid interface name")
		return
	}
	out, err := s.mgr.RestartNodeInterface(name, iface)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success":   true,
		"node":      name,
		"interface": iface,
		"message":   fmt.Sprintf("WireGuard interface %s on node %s restarted successfully", iface, name),
		"output":    out,
	})
}

// Link Handlers

func (s *Server) handleGetLinks(w http.ResponseWriter, r *http.Request) {
	links := s.mgr.GetLinks()
	writeJSON(w, http.StatusOK, links)
}

type addLinkRequest struct {
	Type              string          `json:"type,omitempty"`
	FromNode          string          `json:"from_node"`
	ToNode            string          `json:"to_node"`
	FromPort          int             `json:"from_port,omitempty"`
	ToPort            int             `json:"to_port,omitempty"`
	FromMTU           int             `json:"from_mtu,omitempty"`
	ToMTU             int             `json:"to_mtu,omitempty"`
	FromUseIP         *bool           `json:"from_use_ip,omitempty"`
	ToUseIP           *bool           `json:"to_use_ip,omitempty"`
	FromPolicy        string          `json:"from_policy,omitempty"`
	ToPolicy          string          `json:"to_policy,omitempty"`
	FromCost          *int            `json:"from_cost,omitempty"`
	ToCost            *int            `json:"to_cost,omitempty"`
	FromFwmark        *string         `json:"from_fwmark,omitempty"`
	ToFwmark          *string         `json:"to_fwmark,omitempty"`
	FromPreference    *int            `json:"from_preference,omitempty"`
	ToPreference      *int            `json:"to_preference,omitempty"`
	FromMark          *string         `json:"from_mark,omitempty"`
	ToMark            *string         `json:"to_mark,omitempty"`
	FromRoutingPolicy string          `json:"from_routing_policy,omitempty"`
	ToRoutingPolicy   string          `json:"to_routing_policy,omitempty"`
	FromAddPaths      string          `json:"from_add_paths,omitempty"`
	ToAddPaths        string          `json:"to_add_paths,omitempty"`
	FromNote          *string         `json:"from_note,omitempty"`
	ToNote            *string         `json:"to_note,omitempty"`
	FromTag           *string         `json:"from_tag,omitempty"`
	ToTag             *string         `json:"to_tag,omitempty"`
	Note              *string         `json:"note,omitempty"`
	MTU               int             `json:"mtu,omitempty"`
	Tags              []string        `json:"tags,omitempty"`
	AssignIPv4        *bool           `json:"assign_ipv4,omitempty"`
	Psk               *string         `json:"psk,omitempty"`
	DisableBFD        *bool           `json:"disable_bfd,omitempty"`
	Disabled          *bool           `json:"disabled,omitempty"`
	From              *config.LinkEnd `json:"from,omitempty"`
	To                *config.LinkEnd `json:"to,omitempty"`
}

func (s *Server) handleAddLink(w http.ResponseWriter, r *http.Request) {
	var req addLinkRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid link payload")
		return
	}

	fromNode := req.FromNode
	toNode := req.ToNode
	if req.Type != "" {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.From.Type = req.Type
		req.To.Type = req.Type
	}
	if req.Psk != nil {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		val := strings.TrimSpace(*req.Psk)
		if val == "" {
			val = "__NONE__"
		}
		req.From.Psk = val
		req.To.Psk = val
	}
	if fromNode == "" && req.From != nil {
		fromNode = req.From.Name
	}
	if toNode == "" && req.To != nil {
		toNode = req.To.Name
	}

	fromMTU := req.FromMTU
	toMTU := req.ToMTU
	if req.MTU > 0 {
		if fromMTU <= 0 {
			fromMTU = req.MTU
		}
		if toMTU <= 0 {
			toMTU = req.MTU
		}
	}

	if req.FromUseIP != nil {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		req.From.UseIp = *req.FromUseIP
	}
	if req.ToUseIP != nil {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.To.UseIp = *req.ToUseIP
	}
	if req.FromPolicy != "" {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		req.From.Policy = req.FromPolicy
	}
	if req.ToPolicy != "" {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.To.Policy = req.ToPolicy
	}
	if req.FromCost != nil {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		req.From.Cost = *req.FromCost
	}
	if req.ToCost != nil {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.To.Cost = *req.ToCost
	}
	if req.FromFwmark != nil {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		req.From.Fwmark = strings.TrimSpace(*req.FromFwmark)
	}
	if req.ToFwmark != nil {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.To.Fwmark = strings.TrimSpace(*req.ToFwmark)
	}
	if req.FromPreference != nil {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		req.From.Preference = req.FromPreference
	}
	if req.ToPreference != nil {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.To.Preference = req.ToPreference
	}
	if req.FromMark != nil {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		req.From.Mark = strings.TrimSpace(*req.FromMark)
	}
	if req.ToMark != nil {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.To.Mark = strings.TrimSpace(*req.ToMark)
	}
	if req.FromRoutingPolicy != "" {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		req.From.RoutingPolicy = req.FromRoutingPolicy
	}
	if req.ToRoutingPolicy != "" {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.To.RoutingPolicy = req.ToRoutingPolicy
	}
	if req.FromAddPaths != "" {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		req.From.AddPaths = req.FromAddPaths
	}
	if req.ToAddPaths != "" {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.To.AddPaths = req.ToAddPaths
	}
	if req.FromTag != nil {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		if strings.TrimSpace(*req.FromTag) == "" {
			req.From.Tag = "__CLEAR__"
		} else {
			req.From.Tag = strings.TrimSpace(*req.FromTag)
		}
	}
	if req.ToTag != nil {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		if strings.TrimSpace(*req.ToTag) == "" {
			req.To.Tag = "__CLEAR__"
		} else {
			req.To.Tag = strings.TrimSpace(*req.ToTag)
		}
	}

	if req.FromNote != nil {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		req.From.Note = *req.FromNote
	}
	if req.ToNote != nil {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.To.Note = *req.ToNote
	}

	assignIPv4 := false
	if req.AssignIPv4 != nil {
		assignIPv4 = *req.AssignIPv4
	}
	disableBFD := false
	if req.DisableBFD != nil {
		disableBFD = *req.DisableBFD
	}
	disabled := false
	if req.Disabled != nil {
		disabled = *req.Disabled
	}

	linkNote := ""
	if req.Note != nil {
		linkNote = *req.Note
	}

	var link *config.Link
	var err error
	if req.From != nil || req.To != nil || assignIPv4 || disableBFD || linkNote != "" || disabled {
		if req.FromPort > 0 {
			if req.From == nil {
				req.From = &config.LinkEnd{}
			}
			if req.From.ListenPort == 0 {
				req.From.ListenPort = req.FromPort
			}
		}
		if req.ToPort > 0 {
			if req.To == nil {
				req.To = &config.LinkEnd{}
			}
			if req.To.ListenPort == 0 {
				req.To.ListenPort = req.ToPort
			}
		}
		link, err = s.mgr.AddLinkWithAllOptionsAndNote(fromNode, toNode, req.From, req.To, req.Tags, assignIPv4, disableBFD, linkNote, fromMTU, toMTU)
		if err == nil && link != nil && disabled {
			fromCopy := link.From
			toCopy := link.To
			link, _ = s.mgr.UpdateLinkWithAllOptions(link.From.Name, link.To.Name, &fromCopy, &toCopy, req.Tags, req.AssignIPv4, req.DisableBFD, req.Note, &disabled)
		}
	} else {
		link, err = s.mgr.AddLink(fromNode, toNode, req.FromPort, req.ToPort, req.Tags, fromMTU, toMTU)
	}

	if err != nil {
		if err == crypto.ErrVaultLocked {
			writeError(w, http.StatusLocked, "Vault is locked. Unlock with password first.")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusCreated, link)
}

type createMeshRequest struct {
	Nodes []string `json:"nodes,omitempty"`
}

func (s *Server) handleCreateMeshLinks(w http.ResponseWriter, r *http.Request) {
	var req createMeshRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err != io.EOF {
		writeError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}

	links, err := s.mgr.CreateFullMesh(req.Nodes)
	if err != nil {
		if err == crypto.ErrVaultLocked {
			writeError(w, http.StatusLocked, "Vault is locked. Unlock with password first.")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if links == nil {
		links = []*config.Link{}
	}

	writeJSON(w, http.StatusCreated, links)
}

type updateLinkRequest struct {
	Type              string          `json:"type,omitempty"`
	FromNode          string          `json:"from_node"`
	ToNode            string          `json:"to_node"`
	FromPort          int             `json:"from_port,omitempty"`
	ToPort            int             `json:"to_port,omitempty"`
	FromMTU           int             `json:"from_mtu,omitempty"`
	ToMTU             int             `json:"to_mtu,omitempty"`
	FromUseIP         *bool           `json:"from_use_ip,omitempty"`
	ToUseIP           *bool           `json:"to_use_ip,omitempty"`
	FromPolicy        string          `json:"from_policy,omitempty"`
	ToPolicy          string          `json:"to_policy,omitempty"`
	FromCost          *int            `json:"from_cost,omitempty"`
	ToCost            *int            `json:"to_cost,omitempty"`
	FromFwmark        *string         `json:"from_fwmark,omitempty"`
	ToFwmark          *string         `json:"to_fwmark,omitempty"`
	FromPreference    *int            `json:"from_preference,omitempty"`
	ToPreference      *int            `json:"to_preference,omitempty"`
	FromMark          *string         `json:"from_mark,omitempty"`
	ToMark            *string         `json:"to_mark,omitempty"`
	FromRoutingPolicy string          `json:"from_routing_policy,omitempty"`
	ToRoutingPolicy   string          `json:"to_routing_policy,omitempty"`
	FromAddPaths      string          `json:"from_add_paths,omitempty"`
	ToAddPaths        string          `json:"to_add_paths,omitempty"`
	FromNote          *string         `json:"from_note,omitempty"`
	ToNote            *string         `json:"to_note,omitempty"`
	FromTag           *string         `json:"from_tag,omitempty"`
	ToTag             *string         `json:"to_tag,omitempty"`
	Note              *string         `json:"note,omitempty"`
	MTU               int             `json:"mtu,omitempty"`
	Tags              []string        `json:"tags,omitempty"`
	AssignIPv4        *bool           `json:"assign_ipv4,omitempty"`
	Psk               *string         `json:"psk,omitempty"`
	DisableBFD        *bool           `json:"disable_bfd,omitempty"`
	Disabled          *bool           `json:"disabled,omitempty"`
	From              *config.LinkEnd `json:"from,omitempty"`
	To                *config.LinkEnd `json:"to,omitempty"`
}

func (s *Server) handleUpdateLink(w http.ResponseWriter, r *http.Request) {
	var req updateLinkRequest
	expectedUpdatedAt, err := decodeJSONWithCAS(r, &req)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid link payload")
		return
	}

	fromNode := req.FromNode
	toNode := req.ToNode
	if req.Type != "" {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.From.Type = req.Type
		req.To.Type = req.Type
	}
	if req.Psk != nil {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		val := strings.TrimSpace(*req.Psk)
		if val == "" {
			val = "__NONE__"
		}
		req.From.Psk = val
		req.To.Psk = val
	}
	if fromNode == "" && req.From != nil {
		fromNode = req.From.Name
	}
	if toNode == "" && req.To != nil {
		toNode = req.To.Name
	}
	if fromNode == "" {
		fromNode = r.URL.Query().Get("from")
	}
	if toNode == "" {
		toNode = r.URL.Query().Get("to")
	}

	if fromNode == "" || toNode == "" {
		writeError(w, http.StatusBadRequest, "Both from and to node names required")
		return
	}

	fromPort := req.FromPort
	toPort := req.ToPort
	if fromPort == 0 && req.From != nil {
		fromPort = req.From.ListenPort
	}
	if toPort == 0 && req.To != nil {
		toPort = req.To.ListenPort
	}

	fromMTU := req.FromMTU
	toMTU := req.ToMTU
	if req.MTU > 0 {
		if fromMTU <= 0 {
			fromMTU = req.MTU
		}
		if toMTU <= 0 {
			toMTU = req.MTU
		}
	}
	if fromMTU <= 0 && req.From != nil && req.From.MTU > 0 {
		fromMTU = req.From.MTU
	}
	if toMTU <= 0 && req.To != nil && req.To.MTU > 0 {
		toMTU = req.To.MTU
	}

	if req.FromUseIP != nil {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		req.From.UseIp = *req.FromUseIP
	}
	if req.ToUseIP != nil {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.To.UseIp = *req.ToUseIP
	}
	if req.FromPolicy != "" {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		req.From.Policy = req.FromPolicy
	}
	if req.ToPolicy != "" {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.To.Policy = req.ToPolicy
	}
	if req.FromCost != nil {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		req.From.Cost = *req.FromCost
	}
	if req.ToCost != nil {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.To.Cost = *req.ToCost
	}
	if req.FromFwmark != nil {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		req.From.Fwmark = strings.TrimSpace(*req.FromFwmark)
	}
	if req.ToFwmark != nil {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.To.Fwmark = strings.TrimSpace(*req.ToFwmark)
	}
	if req.FromPreference != nil {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		req.From.Preference = req.FromPreference
	}
	if req.ToPreference != nil {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.To.Preference = req.ToPreference
	}
	if req.FromMark != nil {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		req.From.Mark = strings.TrimSpace(*req.FromMark)
	}
	if req.ToMark != nil {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.To.Mark = strings.TrimSpace(*req.ToMark)
	}
	if req.FromRoutingPolicy != "" {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		req.From.RoutingPolicy = req.FromRoutingPolicy
	}
	if req.ToRoutingPolicy != "" {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.To.RoutingPolicy = req.ToRoutingPolicy
	}
	if req.FromAddPaths != "" {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		req.From.AddPaths = req.FromAddPaths
	}
	if req.ToAddPaths != "" {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		req.To.AddPaths = req.ToAddPaths
	}
	if req.FromTag != nil {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		if strings.TrimSpace(*req.FromTag) == "" {
			req.From.Tag = "__CLEAR__"
		} else {
			req.From.Tag = strings.TrimSpace(*req.FromTag)
		}
	}
	if req.ToTag != nil {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		if strings.TrimSpace(*req.ToTag) == "" {
			req.To.Tag = "__CLEAR__"
		} else {
			req.To.Tag = strings.TrimSpace(*req.ToTag)
		}
	}

	if req.FromNote != nil {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		if *req.FromNote == "" {
			req.From.Note = "__CLEAR__"
		} else {
			req.From.Note = *req.FromNote
		}
	}
	if req.ToNote != nil {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		if *req.ToNote == "" {
			req.To.Note = "__CLEAR__"
		} else {
			req.To.Note = *req.ToNote
		}
	}

	if req.FromCost != nil || req.FromFwmark != nil || req.FromPreference != nil || req.FromMark != nil {
		if req.From == nil {
			req.From = &config.LinkEnd{}
		}
		if req.FromCost != nil {
			req.From.Cost = *req.FromCost
		}
		if req.FromFwmark != nil {
			req.From.Fwmark = strings.TrimSpace(*req.FromFwmark)
		}
		if req.FromPreference != nil {
			req.From.Preference = req.FromPreference
		}
		if req.FromMark != nil {
			req.From.Mark = strings.TrimSpace(*req.FromMark)
		}
	}

	if req.ToCost != nil || req.ToFwmark != nil || req.ToPreference != nil || req.ToMark != nil {
		if req.To == nil {
			req.To = &config.LinkEnd{}
		}
		if req.ToCost != nil {
			req.To.Cost = *req.ToCost
		}
		if req.ToFwmark != nil {
			req.To.Fwmark = strings.TrimSpace(*req.ToFwmark)
		}
		if req.ToPreference != nil {
			req.To.Preference = req.ToPreference
		}
		if req.ToMark != nil {
			req.To.Mark = strings.TrimSpace(*req.ToMark)
		}
	}

	var link *config.Link
	if req.From != nil || req.To != nil {
		if req.From == nil && (fromPort > 0 || fromMTU > 0) {
			req.From = &config.LinkEnd{ListenPort: fromPort, MTU: fromMTU}
		}
		if req.To == nil && (toPort > 0 || toMTU > 0) {
			req.To = &config.LinkEnd{ListenPort: toPort, MTU: toMTU}
		}
		if req.From != nil && req.From.ListenPort == 0 && fromPort > 0 {
			req.From.ListenPort = fromPort
		}
		if req.To != nil && req.To.ListenPort == 0 && toPort > 0 {
			req.To.ListenPort = toPort
		}
		if req.From != nil && req.From.MTU == 0 && fromMTU > 0 {
			req.From.MTU = fromMTU
		}
		if req.To != nil && req.To.MTU == 0 && toMTU > 0 {
			req.To.MTU = toMTU
		}
		link, err = s.mgr.UpdateLinkWithAllOptionsCAS(fromNode, toNode, req.From, req.To, req.Tags, req.AssignIPv4, req.DisableBFD, req.Note, req.Disabled, expectedUpdatedAt)
	} else if req.AssignIPv4 != nil || req.DisableBFD != nil || req.Note != nil || req.Disabled != nil {
		link, err = s.mgr.UpdateLinkWithAllOptionsCAS(fromNode, toNode, nil, nil, req.Tags, req.AssignIPv4, req.DisableBFD, req.Note, req.Disabled, expectedUpdatedAt)
	} else {
		link, err = s.mgr.UpdateLinkWithCAS(fromNode, toNode, fromPort, toPort, req.Tags, fromMTU, toMTU, expectedUpdatedAt)
	}

	if err != nil {
		if writeConflictIfMatch(w, err) {
			return
		}
		if err == crypto.ErrVaultLocked {
			writeError(w, http.StatusLocked, "Vault is locked. Unlock with password first.")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, link)
}

// Blocks Handlers

func (s *Server) handleGetBlocks(w http.ResponseWriter, r *http.Request) {
	blocks := s.mgr.GetBlocks()
	writeJSON(w, http.StatusOK, blocks)
}

func (s *Server) handleUpdateBlocks(w http.ResponseWriter, r *http.Request) {
	var blocks []config.Block
	if err := json.NewDecoder(r.Body).Decode(&blocks); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid blocks payload")
		return
	}

	if err := s.mgr.UpdateBlocks(blocks); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, blocks)
}

// Network Settings Handlers

func (s *Server) handleGetNetworkSettings(w http.ResponseWriter, r *http.Request) {
	settings := s.mgr.GetNetworkSettings()
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) handleUpdateNetworkSettings(w http.ResponseWriter, r *http.Request) {
	var settings config.NetworkSettings
	if err := json.NewDecoder(r.Body).Decode(&settings); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid network settings payload")
		return
	}

	if err := s.mgr.UpdateNetworkSettings(settings); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, settings)
}

// DNS Settings Handlers

func (s *Server) handleGetDNSConfig(w http.ResponseWriter, r *http.Request) {
	dnsCfg := s.mgr.GetDNSConfig()
	writeJSON(w, http.StatusOK, dnsCfg)
}

func (s *Server) handleUpdateDNSConfig(w http.ResponseWriter, r *http.Request) {
	var dnsCfg config.DNSConfig
	if err := json.NewDecoder(r.Body).Decode(&dnsCfg); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid DNS settings payload")
		return
	}

	if err := s.mgr.UpdateDNSConfig(dnsCfg); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, dnsCfg)
}

type syncDNSRequest struct {
	Force bool `json:"force"`
}

func (s *Server) handleSyncDNS(w http.ResponseWriter, r *http.Request) {
	force := false
	if r.URL.Query().Get("force") == "true" {
		force = true
	}
	if r.Body != nil && r.ContentLength > 0 {
		var req syncDNSRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
			if req.Force {
				force = true
			}
		}
	}

	res, err := s.mgr.SyncDNS(r.Context(), force)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, res)
}

// Network Policy Handlers

func (s *Server) handleGetNetworkPolicies(w http.ResponseWriter, r *http.Request) {
	policies := s.mgr.GetNetworkPolicies()
	writeJSON(w, http.StatusOK, policies)
}

func (s *Server) handleGetNetworkPolicy(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	policy, err := s.mgr.GetNetworkPolicy(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, policy)
}

func (s *Server) handleCreateNetworkPolicy(w http.ResponseWriter, r *http.Request) {
	var p config.NetworkPolicy
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid network policy payload")
		return
	}

	created, err := s.mgr.CreateNetworkPolicy(p)
	if err != nil {
		if err == crypto.ErrVaultLocked {
			writeError(w, http.StatusLocked, "Vault is locked. Unlock with password first.")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateNetworkPolicy(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var p config.NetworkPolicy
	expectedUpdatedAt, err := decodeJSONWithCAS(r, &p)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid network policy payload")
		return
	}

	updated, err := s.mgr.UpdateNetworkPolicy(id, p, expectedUpdatedAt)
	if err != nil {
		if writeConflictIfMatch(w, err) {
			return
		}
		if err == crypto.ErrVaultLocked {
			writeError(w, http.StatusLocked, "Vault is locked. Unlock with password first.")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteNetworkPolicy(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	err := s.mgr.DeleteNetworkPolicy(id)
	if err != nil {
		if err == crypto.ErrVaultLocked {
			writeError(w, http.StatusLocked, "Vault is locked. Unlock with password first.")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"message": "Policy deleted successfully"})
}

func (s *Server) handleRefreshPolicyROA(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.mgr.RefreshPolicyROA(r.Context(), id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "Policy ROA refreshed successfully"})
}

// Config Template Handlers

func (s *Server) handleGetTemplates(w http.ResponseWriter, r *http.Request) {
	templates := s.mgr.GetTemplates()
	writeJSON(w, http.StatusOK, templates)
}

func (s *Server) handleGetTemplate(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	tmpl, err := s.mgr.GetTemplate(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, tmpl)
}

func (s *Server) handleCreateTemplate(w http.ResponseWriter, r *http.Request) {
	var t config.ConfigTemplate
	if err := json.NewDecoder(r.Body).Decode(&t); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid template payload")
		return
	}

	created, err := s.mgr.CreateTemplate(t)
	if err != nil {
		if err == crypto.ErrVaultLocked {
			writeError(w, http.StatusLocked, "Vault is locked. Unlock with password first.")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateTemplate(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var t config.ConfigTemplate
	expectedUpdatedAt, err := decodeJSONWithCAS(r, &t)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid template payload")
		return
	}

	updated, err := s.mgr.UpdateTemplate(id, t, expectedUpdatedAt)
	if err != nil {
		if writeConflictIfMatch(w, err) {
			return
		}
		if err == crypto.ErrVaultLocked {
			writeError(w, http.StatusLocked, "Vault is locked. Unlock with password first.")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteTemplate(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	err := s.mgr.DeleteTemplate(id)
	if err != nil {
		if err == crypto.ErrVaultLocked {
			writeError(w, http.StatusLocked, "Vault is locked. Unlock with password first.")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"message": "Template deleted successfully"})
}

func (s *Server) handleRefreshAllROA(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.RefreshAllROA(r.Context(), true); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "All ROA tables refreshed successfully"})
}

func (s *Server) handleClearROACache(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.ROAManager().ClearCache(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "ROA cache cleared successfully"})
}

func (s *Server) handleDeleteLink(w http.ResponseWriter, r *http.Request) {
	from := r.URL.Query().Get("from")
	to := r.URL.Query().Get("to")
	if from == "" || to == "" {
		writeError(w, http.StatusBadRequest, "Both 'from' and 'to' query parameters required")
		return
	}

	iface := r.URL.Query().Get("interface")
	if iface == "" {
		iface = r.URL.Query().Get("from_iface")
	}
	if iface == "" {
		iface = r.URL.Query().Get("to_iface")
	}

	if err := s.mgr.DeleteLink(from, to, iface); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

type revealLinkPskRequest struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Interface string `json:"interface,omitempty"`
	Password  string `json:"password"`
}

func (s *Server) handleRevealLinkPsk(w http.ResponseWriter, r *http.Request) {
	if !loginRateLimiter.allow("reveal_secret:" + clientIPFromRequest(r)) {
		writeError(w, http.StatusTooManyRequests, "Too many attempts. Please wait a few minutes and try again.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8*1024)
	var req revealLinkPskRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if req.From == "" || req.To == "" {
		writeError(w, http.StatusBadRequest, "Both from and to nodes are required")
		return
	}
	if req.Password == "" {
		writeError(w, http.StatusBadRequest, "Password is required to reveal PSK")
		return
	}

	psk, err := func() (string, error) {
		acquireArgon2Slot()
		defer releaseArgon2Slot()
		return s.mgr.RevealLinkPsk(req.From, req.To, req.Interface, req.Password)
	}()
	if err != nil {
		if err.Error() == "invalid password" {
			writeError(w, http.StatusUnauthorized, "Invalid password")
			return
		}
		if err == engine.ErrLinkNotFound {
			writeError(w, http.StatusNotFound, "Link not found")
			return
		}
		if err == crypto.ErrVaultLocked {
			writeError(w, http.StatusLocked, "Vault is locked. Unlock with password first.")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"from":      req.From,
		"to":        req.To,
		"interface": req.Interface,
		"psk":       psk,
	})
}

type resetLinkPskRequest struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Interface string `json:"interface,omitempty"`
	Psk       string `json:"psk,omitempty"`
}

func (s *Server) handleResetLinkPsk(w http.ResponseWriter, r *http.Request) {
	var req resetLinkPskRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if req.From == "" || req.To == "" {
		writeError(w, http.StatusBadRequest, "Both from and to nodes are required")
		return
	}

	newPsk, err := s.mgr.ResetLinkPsk(req.From, req.To, req.Interface, req.Psk)
	if err != nil {
		if err == engine.ErrLinkNotFound {
			writeError(w, http.StatusNotFound, "Link not found")
			return
		}
		if err == crypto.ErrVaultLocked {
			writeError(w, http.StatusLocked, "Vault is locked. Unlock with password first.")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"from":      req.From,
		"to":        req.To,
		"interface": req.Interface,
		"psk":       newPsk,
		"message":   "WireGuard PSK reset successfully",
	})
}

type revealLinkPrivateKeyRequest struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Node      string `json:"node"`
	Interface string `json:"interface,omitempty"`
	Password  string `json:"password"`
}

func (s *Server) handleRevealLinkPrivateKey(w http.ResponseWriter, r *http.Request) {
	if !loginRateLimiter.allow("reveal_secret:" + clientIPFromRequest(r)) {
		writeError(w, http.StatusTooManyRequests, "Too many attempts. Please wait a few minutes and try again.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8*1024)
	var req revealLinkPrivateKeyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if req.From == "" || req.To == "" {
		writeError(w, http.StatusBadRequest, "Both from and to nodes are required")
		return
	}
	if req.Node == "" {
		req.Node = req.From
	}
	if req.Password == "" {
		writeError(w, http.StatusBadRequest, "Password is required to reveal WireGuard private key")
		return
	}

	privKey, pubKey, err := func() (string, string, error) {
		acquireArgon2Slot()
		defer releaseArgon2Slot()
		return s.mgr.RevealLinkPrivateKey(req.From, req.To, req.Node, req.Interface, req.Password)
	}()
	if err != nil {
		if err.Error() == "invalid password" {
			writeError(w, http.StatusUnauthorized, "Invalid password")
			return
		}
		if err == engine.ErrLinkNotFound {
			writeError(w, http.StatusNotFound, "Link not found")
			return
		}
		if err == crypto.ErrVaultLocked {
			writeError(w, http.StatusLocked, "Vault is locked. Unlock with password first.")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"from":        req.From,
		"to":          req.To,
		"node":        req.Node,
		"interface":   req.Interface,
		"private_key": privKey,
		"public_key":  pubKey,
	})
}

type resetLinkPrivateKeyRequest struct {
	From       string `json:"from"`
	To         string `json:"to"`
	Node       string `json:"node"`
	Interface  string `json:"interface,omitempty"`
	PrivateKey string `json:"private_key,omitempty"`
}

func (s *Server) handleResetLinkPrivateKey(w http.ResponseWriter, r *http.Request) {
	var req resetLinkPrivateKeyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request payload")
		return
	}
	if req.From == "" || req.To == "" {
		writeError(w, http.StatusBadRequest, "Both from and to nodes are required")
		return
	}
	if req.Node == "" {
		req.Node = req.From
	}

	privKey, pubKey, err := s.mgr.ResetLinkPrivateKey(req.From, req.To, req.Node, req.Interface, req.PrivateKey)
	if err != nil {
		if err == engine.ErrLinkNotFound {
			writeError(w, http.StatusNotFound, "Link not found")
			return
		}
		if err == crypto.ErrVaultLocked {
			writeError(w, http.StatusLocked, "Vault is locked. Unlock with password first.")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"from":        req.From,
		"to":          req.To,
		"node":        req.Node,
		"interface":   req.Interface,
		"private_key": privKey,
		"public_key":  pubKey,
		"message":     "WireGuard private key reset successfully",
	})
}

// Sync Handlers

func (s *Server) handleSyncPreview(w http.ResponseWriter, r *http.Request) {
	var targetNodes []string
	if nodeParam := r.URL.Query().Get("node"); nodeParam != "" {
		for _, part := range strings.Split(nodeParam, ",") {
			trimmed := strings.TrimSpace(part)
			if trimmed != "" {
				targetNodes = append(targetNodes, trimmed)
			}
		}
	}
	scope := r.URL.Query().Get("scope")

	// Preview is read-only: it is computed from cached state and never triggers
	// upstream artifact downloads, so opening the sync dialog stays fast.
	actions, err := s.mgr.PlanSyncPreview(scope, targetNodes...)
	if err != nil {
		if err == crypto.ErrVaultLocked {
			writeError(w, http.StatusLocked, "Vault is locked. Unlock with password first.")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if actions == nil {
		actions = []config.SyncAction{}
	}
	writeJSON(w, http.StatusOK, actions)
}

func (s *Server) handleExecuteSync(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "true"
	scope := r.URL.Query().Get("scope")
	var targetNodes []string
	if nodeParam := r.URL.Query().Get("node"); nodeParam != "" {
		for _, part := range strings.Split(nodeParam, ",") {
			trimmed := strings.TrimSpace(part)
			if trimmed != "" {
				targetNodes = append(targetNodes, trimmed)
			}
		}
	}

	if r.Body != nil {
		var req struct {
			Force bool     `json:"force"`
			Scope string   `json:"scope"`
			Node  string   `json:"node"`
			Nodes []string `json:"nodes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
			if !force && req.Force {
				force = true
			}
			if req.Scope != "" && scope == "" {
				scope = req.Scope
			}
			if req.Node != "" {
				targetNodes = append(targetNodes, strings.TrimSpace(req.Node))
			}
			for _, n := range req.Nodes {
				trimmed := strings.TrimSpace(n)
				if trimmed != "" {
					targetNodes = append(targetNodes, trimmed)
				}
			}
		}
	}

	results, err := s.mgr.ExecuteSyncNodesWithScope(force, scope, targetNodes...)
	if err != nil {
		if err == crypto.ErrVaultLocked {
			writeError(w, http.StatusLocked, "Vault is locked. Unlock with password first.")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if results == nil {
		results = []config.SyncResult{}
	}
	writeJSON(w, http.StatusOK, results)
}

func (s *Server) handleUpdateState(w http.ResponseWriter, r *http.Request) {
	var targetNodes []string
	if nodeParam := r.URL.Query().Get("node"); nodeParam != "" {
		for _, part := range strings.Split(nodeParam, ",") {
			trimmed := strings.TrimSpace(part)
			if trimmed != "" {
				targetNodes = append(targetNodes, trimmed)
			}
		}
	} else if r.Body != nil {
		var req struct {
			Node  string   `json:"node"`
			Nodes []string `json:"nodes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
			if req.Node != "" {
				targetNodes = append(targetNodes, strings.TrimSpace(req.Node))
			}
			for _, n := range req.Nodes {
				trimmed := strings.TrimSpace(n)
				if trimmed != "" {
					targetNodes = append(targetNodes, trimmed)
				}
			}
		}
	}

	state, warnings, err := s.mgr.UpdateState(targetNodes...)
	if err != nil {
		if err == crypto.ErrVaultLocked {
			writeError(w, http.StatusLocked, "Vault is locked. Unlock with password first.")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	failedNodes := make(map[string]string)
	statuses := s.mgr.GetNodeStatuses()
	if len(targetNodes) > 0 {
		for _, name := range targetNodes {
			if st, ok := statuses[name]; ok && !st.Connected && st.Error != "" {
				failedNodes[name] = st.Error
			}
		}
	} else {
		for name, st := range statuses {
			if !st.Connected && st.Error != "" {
				failedNodes[name] = st.Error
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"success":      true,
		"state":        state,
		"warnings":     warnings,
		"failed_nodes": failedNodes,
	})
}

func (s *Server) handleUpdateNodeState(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "node name is required")
		return
	}

	state, warnings, err := s.mgr.UpdateState(name)
	if err != nil {
		if err == crypto.ErrVaultLocked {
			writeError(w, http.StatusLocked, "Vault is locked. Unlock with password first.")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	failedNodes := make(map[string]string)
	statuses := s.mgr.GetNodeStatuses()
	if st, ok := statuses[name]; ok && !st.Connected && st.Error != "" {
		failedNodes[name] = st.Error
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"success":      true,
		"state":        state,
		"warnings":     warnings,
		"failed_nodes": failedNodes,
	})
}

func (s *Server) handleGetState(w http.ResponseWriter, r *http.Request) {
	state := s.mgr.GetNetworkState()
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) handleSyncStatus(w http.ResponseWriter, r *http.Request) {
	lastSync, results := s.mgr.GetLastSyncResults()
	if results == nil {
		results = []config.SyncResult{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"last_sync": lastSync,
		"results":   results,
	})
}
