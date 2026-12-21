package server

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"easy42/internal/agent"
	"easy42/internal/config"
	"easy42/internal/engine"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"
)

var safeHostRegex = regexp.MustCompile(`^[a-zA-Z0-9._:\[\]-]+$`)

func isSafeHost(host string) bool {
	return host != "" && safeHostRegex.MatchString(host)
}

// parseValidIP parses a single candidate IP token (stripping surrounding quotes,
// brackets, or an optional port) and returns its canonical string form, or "".
func parseValidIP(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, `"'`)
	if s == "" || strings.EqualFold(s, "unknown") {
		return ""
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	s = strings.TrimPrefix(s, "[")
	s = strings.TrimSuffix(s, "]")
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return ""
	}
	return addr.Unmap().String()
}

// extractAgentRemoteIP resolves the agent's real-time IP address from the
// incoming WebSocket upgrade request. It checks common reverse-proxy headers
// first (X-Forwarded-For, X-Real-IP, CF-Connecting-IP, True-Client-IP,
// Forwarded) and falls back to the TCP connection source IP (r.RemoteAddr).
func extractAgentRemoteIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	for _, header := range r.Header.Values("X-Forwarded-For") {
		for _, part := range strings.Split(header, ",") {
			if ip := parseValidIP(part); ip != "" {
				return ip
			}
		}
	}
	for _, name := range []string{"X-Real-IP", "CF-Connecting-IP", "True-Client-IP"} {
		if ip := parseValidIP(r.Header.Get(name)); ip != "" {
			return ip
		}
	}
	for _, header := range r.Header.Values("Forwarded") {
		for _, entry := range strings.Split(header, ",") {
			for _, param := range strings.Split(entry, ";") {
				kv := strings.SplitN(strings.TrimSpace(param), "=", 2)
				if len(kv) == 2 && strings.EqualFold(strings.TrimSpace(kv[0]), "for") {
					if ip := parseValidIP(kv[1]); ip != "" {
						return ip
					}
				}
			}
		}
	}
	return parseValidIP(r.RemoteAddr)
}

var agentWsUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true // Allow agents connecting from any remote IP
	},
	ReadBufferSize:  64 * 1024,
	WriteBufferSize: 64 * 1024,
}

// handleAgentWebSocket handles incoming agent WebSocket connections
func (s *Server) handleAgentWebSocket(w http.ResponseWriter, r *http.Request) {
	// Extract token from header or query param
	token := ""
	authHeader := r.Header.Get("Authorization")
	if strings.HasPrefix(authHeader, "Bearer ") {
		token = strings.TrimPrefix(authHeader, "Bearer ")
	}
	if token == "" {
		token = r.Header.Get("X-Easy42-Agent-Token")
	}

	token = strings.TrimSpace(token)
	if token == "" {
		http.Error(w, "missing agent authentication token", http.StatusUnauthorized)
		return
	}

	node := s.mgr.FindNodeByAgentToken(token)
	if node == nil {
		http.Error(w, "invalid agent authentication token", http.StatusUnauthorized)
		return
	}

	ws, err := agentWsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	remoteIP := extractAgentRemoteIP(r)
	if remoteIP == "" && ws.RemoteAddr() != nil {
		remoteIP = parseValidIP(ws.RemoteAddr().String())
	}

	conn := agent.NewConnection(node.Name, ws, s.mgr.AgentHub())
	conn.SetRemoteIP(remoteIP)
	s.mgr.AgentHub().Register(conn)

	// Ensure node mode is set to "agent" in config if not already
	if !strings.EqualFold(node.Mode, "agent") {
		_ = s.mgr.SetNodeMode(node.Name, "agent")
	}

	// Update node runtime status
	go func() {
		_, _ = s.mgr.RefreshNodeStatus(node.Name)
	}()

	// Run ReadLoop synchronously in this connection handler
	conn.ReadLoop()
}

// appendAgentNoteArgs extracts agent options from node Note and appends CLI flags to the install command
func appendAgentNoteArgs(cmd string, note string) string {
	noteData := config.ExtractNoteData(note)
	preSync, ok := noteData["agent_pre_sync"]
	if !ok {
		preSync, ok = noteData["pre_sync"]
	}
	if ok {
		if s := fmt.Sprint(preSync); s != "" {
			cmd += fmt.Sprintf(" --pre-sync %q", s)
		}
	}
	postSync, ok := noteData["agent_post_sync"]
	if !ok {
		postSync, ok = noteData["post_sync"]
	}
	if ok {
		if s := fmt.Sprint(postSync); s != "" {
			cmd += fmt.Sprintf(" --post-sync %q", s)
		}
	}
	disableApps, ok := noteData["agent_disable_apps"]
	if !ok {
		disableApps, ok = noteData["disable_apps"]
	}
	if ok {
		if b, ok := disableApps.(bool); ok && b {
			cmd += " --disable-apps"
		}
	}
	return cmd
}

// handleGenerateAgentToken generates a new agent authentication token for a node
func (s *Server) handleGenerateAgentToken(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	token, err := s.mgr.GenerateAgentToken(name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	scheme := "https"
	if r.TLS == nil && !strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "http"
	}
	host := r.Host
	if !isSafeHost(host) {
		writeError(w, http.StatusBadRequest, "Invalid Host header")
		return
	}
	serverURL := fmt.Sprintf("%s://%s", scheme, host)
	if configuredURL := s.mgr.GetServerURL(); configuredURL != "" {
		serverURL = configuredURL
	}

	installCmd := fmt.Sprintf("curl %s/api/agent/install.sh | sh -s -- --token %q", serverURL, token)
	if node := s.mgr.FindNode(name); node != nil {
		installCmd = appendAgentNoteArgs(installCmd, node.Note)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"node":            name,
		"token":           token,
		"server_url":      serverURL,
		"install_command": installCmd,
	})
}

// handleGetNodeAgent returns agent configuration, token, install command, and status for a node
func (s *Server) handleGetNodeAgent(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	node := s.mgr.FindNode(name)
	if node == nil {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}

	scheme := "https"
	if r.TLS == nil && !strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "http"
	}
	host := r.Host
	if !isSafeHost(host) {
		writeError(w, http.StatusBadRequest, "Invalid Host header")
		return
	}
	serverURL := fmt.Sprintf("%s://%s", scheme, host)
	if configuredURL := s.mgr.GetServerURL(); configuredURL != "" {
		serverURL = configuredURL
	}

	token := node.AgentToken
	installCmd := ""
	if token != "" {
		installCmd = fmt.Sprintf("curl %s/api/agent/install.sh | sh -s -- --token %q", serverURL, token)
		installCmd = appendAgentNoteArgs(installCmd, node.Note)
	}

	connected := s.mgr.AgentHub().IsConnected(name)
	lastSeen := s.mgr.AgentHub().GetLastSeen(name)
	remoteIP := s.mgr.AgentHub().GetRemoteIP(name)
	telemetry := s.mgr.AgentHub().GetTelemetry(name)

	writeJSON(w, http.StatusOK, map[string]any{
		"node":            name,
		"mode":            node.Mode,
		"token":           token,
		"server_url":      serverURL,
		"install_command": installCmd,
		"connected":       connected,
		"last_seen":       lastSeen,
		"remote_ip":       remoteIP,
		"agent_version":   node.AgentVersion,
		"telemetry":       telemetry,
	})
}

// handleUninstallAgent uninstalls the agent from a node
func (s *Server) handleUninstallAgent(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if err := s.mgr.UninstallAgent(name); err != nil {
		if errors.Is(err, engine.ErrNodeNotFound) {
			writeError(w, http.StatusNotFound, "node not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": fmt.Sprintf("Agent uninstalled for node %s", name),
		"node":    name,
	})
}

// handleGetNodeTelemetry returns the latest live telemetry reported by the node's agent
func (s *Server) handleGetNodeTelemetry(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	node := s.mgr.FindNode(name)
	if node == nil {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}

	telemetry := s.mgr.AgentHub().GetTelemetry(name)
	connected := s.mgr.AgentHub().IsConnected(name)
	lastSeen := s.mgr.AgentHub().GetLastSeen(name)
	remoteIP := s.mgr.AgentHub().GetRemoteIP(name)

	writeJSON(w, http.StatusOK, map[string]any{
		"node":      name,
		"connected": connected,
		"last_seen": lastSeen,
		"remote_ip": remoteIP,
		"telemetry": telemetry,
	})
}

// handleAgentBinary serves the embedded agent binary for the requested architecture
func (s *Server) handleAgentBinary(w http.ResponseWriter, r *http.Request) {
	arch := chi.URLParam(r, "arch")
	data, err := agent.GetAgentBinary(arch)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"easy42-agent-%s\"", agent.NormalizeArch(arch)))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	_, _ = w.Write(data)
}

// handleAgentInstallScript serves the dynamic bash installation script for easy deployment
func (s *Server) handleAgentInstallScript(w http.ResponseWriter, r *http.Request) {
	scheme := "https"
	if r.TLS == nil && !strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "http"
	}
	host := r.Host
	if !isSafeHost(host) {
		http.Error(w, "Invalid Host header", http.StatusBadRequest)
		return
	}
	serverURL := fmt.Sprintf("%s://%s", scheme, host)
	if configuredURL := s.mgr.GetServerURL(); configuredURL != "" {
		serverURL = configuredURL
	}

	script := `#!/bin/sh
set -e

SERVER_URL="` + serverURL + `"
TOKEN=""
OVERWRITE_CONFIG="false"
DISABLE_APPS="false"
PRE_SYNC=""
POST_SYNC=""
NODE_NAME=""

while [ $# -gt 0 ]; do
  case $1 in
    --server)
      SERVER_URL="$2"
      shift 2
      ;;
    --server=*)
      SERVER_URL="${1#*=}"
      shift
      ;;
    --token)
      TOKEN="$2"
      shift 2
      ;;
    --token=*)
      TOKEN="${1#*=}"
      shift
      ;;
    --pre-sync|--pre_sync)
      PRE_SYNC="$2"
      shift 2
      ;;
    --pre-sync=*|--pre_sync=*)
      PRE_SYNC="${1#*=}"
      shift
      ;;
    --post-sync|--post_sync)
      POST_SYNC="$2"
      shift 2
      ;;
    --post-sync=*|--post_sync=*)
      POST_SYNC="${1#*=}"
      shift
      ;;
    --node-name|--node_name)
      NODE_NAME="$2"
      shift 2
      ;;
    --node-name=*|--node_name=*)
      NODE_NAME="${1#*=}"
      shift
      ;;
    --overwrite-config|--overwrite_config)
      OVERWRITE_CONFIG="true"
      shift
      ;;
    --disable-apps|--disable_apps)
      DISABLE_APPS="true"
      shift
      ;;
    *)
      shift
      ;;
  esac
done

if [ -z "$TOKEN" ]; then
  echo "Error: --token <TOKEN> is required." >&2
  exit 1
fi

echo "[Easy42 Agent Installer] Starting installation..."

ARCH=$(uname -m)
case $ARCH in
  x86_64|amd64)
    TARGET_ARCH="x86_64"
    ;;
  aarch64|arm64)
    TARGET_ARCH="aarch64"
    ;;
  armv7*|armhf)
    TARGET_ARCH="armv7"
    ;;
  mips*el|mipsel)
    TARGET_ARCH="mipsel"
    ;;
  mips*)
    # OpenWrt and Linux MIPS kernels often report 'mips' even on little-endian (mipsel) hardware.
    # Detect endianness using hexdump, od, OpenWrt release info, or ELF header EI_DATA.
    IS_LE=""
    if (printf '\001\000' 2>/dev/null || echo -n -e '\x01\x00' 2>/dev/null) | hexdump -x 2>/dev/null | grep -q "0001"; then
      IS_LE=1
    elif printf '\001\000' 2>/dev/null | od -An -t x2 2>/dev/null | grep -q "0001"; then
      IS_LE=1
    elif [ -f /etc/openwrt_release ] && grep -qi "mipsel" /etc/openwrt_release; then
      IS_LE=1
    elif [ -f /etc/os-release ] && grep -qi "mipsel" /etc/os-release; then
      IS_LE=1
    elif od -j 5 -N 1 -An -t x1 /bin/sh 2>/dev/null | grep -q "01"; then
      IS_LE=1
    elif command -v lscpu >/dev/null 2>&1 && lscpu 2>/dev/null | grep -qi "Little Endian"; then
      IS_LE=1
    fi

    if [ "$IS_LE" = "1" ]; then
      TARGET_ARCH="mipsel"
    else
      echo "Unsupported architecture: $ARCH (big-endian MIPS is not currently supported; only mipsel is available)" >&2
      exit 1
    fi
    ;;
  *)
    echo "Unsupported architecture: $ARCH" >&2
    exit 1
    ;;
esac

echo "[Easy42 Agent Installer] Detected architecture: $TARGET_ARCH"

# Detect init system
INIT_SYSTEM=""
if [ -d /run/systemd/system ]; then
  INIT_SYSTEM="systemd"
elif [ -d /run/openrc ] || [ -f /run/openrc/softlevel ]; then
  INIT_SYSTEM="openrc"
elif [ -f /etc/rc.common ] || [ -f /sbin/procd ]; then
  INIT_SYSTEM="procd"
elif [ -f /sbin/openrc-run ] || (command -v rc-service >/dev/null 2>&1 && command -v rc-update >/dev/null 2>&1); then
  INIT_SYSTEM="openrc"
elif command -v systemctl >/dev/null 2>&1; then
  INIT_SYSTEM="systemd"
else
  INIT_SYSTEM="unknown"
fi

echo "[Easy42 Agent Installer] Detected init system: $INIT_SYSTEM"

mkdir -p /etc/easy42 /usr/local/bin

update_json_field() {
  _k="$1"
  _v="$2"
  _f="$3"
  if command -v python3 >/dev/null 2>&1; then
    if JSON_FILE="$_f" JSON_KEY="$_k" JSON_VAL="$_v" python3 -c '
import json, os
p, k, v = os.environ["JSON_FILE"], os.environ["JSON_KEY"], os.environ["JSON_VAL"]
with open(p, "r") as f:
    d = json.load(f)
d[k] = v
with open(p, "w") as f:
    json.dump(d, f)
' 2>/dev/null; then
      return 0
    fi
  fi
  if command -v awk >/dev/null 2>&1; then
    _tmp="${_f}.tmp.$$"
    JSON_KEY="$_k" JSON_VAL="$_v" awk '
BEGIN {
  k = ENVIRON["JSON_KEY"]
  v = ENVIRON["JSON_VAL"]
  gsub(/\\/, "\\\\", v)
  gsub(/"/, "\\\"", v)
  found = 0
}
{
  if ($0 ~ "\"" k "\"") {
    gsub("\"" k "\"[[:space:]]*:[[:space:]]*\"([^\"\\\\]|\\\\.)*\"[[:space:]]*,?", "")
    gsub(",[[:space:]]*}", "}")
  }
  lines[NR] = $0
}
END {
  for (i = 1; i <= NR; i++) {
    if (i == NR) {
      idx = match(lines[i], /}[[:space:]]*$/)
      if (idx > 0) {
        prefix = substr(lines[i], 1, idx - 1)
        suffix = substr(lines[i], idx)
        if (prefix ~ /[^,{[:space:]][[:space:]]*$/) {
          prefix = prefix ","
        }
        lines[i] = prefix "\"" k "\":\"" v "\"" suffix
      }
    }
    print lines[i]
  }
}' "$_f" > "$_tmp" 2>/dev/null && mv -f "$_tmp" "$_f" && return 0
    rm -f "$_tmp" 2>/dev/null
  fi
  return 1
}

# Write configuration
if [ -f /etc/easy42/agent.json ] && [ "$OVERWRITE_CONFIG" != "true" ]; then
  echo "[Easy42 Agent Installer] Preserving existing /etc/easy42/agent.json"
  if [ "$DISABLE_APPS" = "true" ]; then
    if command -v sed >/dev/null 2>&1; then
      if grep -q '"disable_apps"' /etc/easy42/agent.json; then
        sed -i 's/"disable_apps"[[:space:]]*:[[:space:]]*false/"disable_apps":true/g' /etc/easy42/agent.json
      else
        sed -i 's/}/,"disable_apps":true}/' /etc/easy42/agent.json
      fi
      echo "[Easy42 Agent Installer] Configured disable_apps: true in existing /etc/easy42/agent.json"
    fi
  fi
  if [ -n "$PRE_SYNC" ]; then
    update_json_field "pre_sync" "$PRE_SYNC" /etc/easy42/agent.json
    echo "[Easy42 Agent Installer] Configured pre_sync in existing /etc/easy42/agent.json"
  fi
  if [ -n "$POST_SYNC" ]; then
    update_json_field "post_sync" "$POST_SYNC" /etc/easy42/agent.json
    echo "[Easy42 Agent Installer] Configured post_sync in existing /etc/easy42/agent.json"
  fi
  if [ -n "$NODE_NAME" ]; then
    update_json_field "node_name" "$NODE_NAME" /etc/easy42/agent.json
    echo "[Easy42 Agent Installer] Configured node_name in existing /etc/easy42/agent.json"
  fi
else
  cat <<EOF > /etc/easy42/agent.json
{"server":"${SERVER_URL}","token":"${TOKEN}","log_level":"info"}
EOF
  if [ -n "$NODE_NAME" ]; then
    update_json_field "node_name" "$NODE_NAME" /etc/easy42/agent.json
  fi
  if [ -n "$PRE_SYNC" ]; then
    update_json_field "pre_sync" "$PRE_SYNC" /etc/easy42/agent.json
  fi
  if [ -n "$POST_SYNC" ]; then
    update_json_field "post_sync" "$POST_SYNC" /etc/easy42/agent.json
  fi
  if [ "$DISABLE_APPS" = "true" ]; then
    if grep -q '"disable_apps"' /etc/easy42/agent.json; then
      sed -i 's/"disable_apps"[[:space:]]*:[[:space:]]*false/"disable_apps":true/g' /etc/easy42/agent.json
    else
      sed -i 's/}/,"disable_apps":true}/' /etc/easy42/agent.json
    fi
  fi
  chmod 600 /etc/easy42/agent.json
  echo "[Easy42 Agent Installer] Configuration written to /etc/easy42/agent.json"
fi

# Download binary from server embedded resources
BIN_URL="${SERVER_URL}/api/agent/bin/${TARGET_ARCH}"
echo "[Easy42 Agent Installer] Downloading bundled agent binary from ${BIN_URL}..."
if curl -fsSL -o /usr/local/bin/easy42-agent "${BIN_URL}"; then
  chmod 755 /usr/local/bin/easy42-agent
  echo "[Easy42 Agent Installer] Agent binary installed to /usr/local/bin/easy42-agent"
else
  echo "[Easy42 Agent Installer] Download failed from ${BIN_URL}" >&2
  exit 1
fi

# Stop any running agent service and clean up mismatched service files
case "$INIT_SYSTEM" in
  systemd)
    systemctl stop easy42-agent 2>/dev/null || true
    if [ -f /etc/init.d/easy42-agent ]; then
      rm -f /etc/init.d/easy42-agent 2>/dev/null || true
    fi
    ;;
  openrc)
    if command -v rc-service >/dev/null 2>&1; then
      rc-service easy42-agent stop 2>/dev/null || true
    elif [ -x /etc/init.d/easy42-agent ]; then
      /etc/init.d/easy42-agent stop 2>/dev/null || true
    fi
    if [ -f /etc/systemd/system/easy42-agent.service ]; then
      rm -f /etc/systemd/system/easy42-agent.service 2>/dev/null || true
    fi
    ;;
  procd)
    if [ -x /etc/init.d/easy42-agent ]; then
      /etc/init.d/easy42-agent stop 2>/dev/null || true
    fi
    if [ -f /etc/systemd/system/easy42-agent.service ]; then
      rm -f /etc/systemd/system/easy42-agent.service 2>/dev/null || true
    fi
    ;;
esac
killall easy42-agent 2>/dev/null || true

# Install service unit based on init system
case "$INIT_SYSTEM" in
  systemd)
    mkdir -p /etc/systemd/system
    cat <<EOF > /etc/systemd/system/easy42-agent.service
[Unit]
Description=Easy42 Node Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=root
ExecStart=/usr/local/bin/easy42-agent --config /etc/easy42/agent.json
Restart=always
RestartSec=5
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
EOF
    chmod 644 /etc/systemd/system/easy42-agent.service
    systemctl daemon-reload
    systemctl enable easy42-agent.service
    systemctl restart easy42-agent.service 2>/dev/null || systemctl start easy42-agent.service
    echo "[Easy42 Agent Installer] easy42-agent service enabled and started via systemd."
    ;;

  openrc)
    mkdir -p /etc/init.d
    cat <<EOF > /etc/init.d/easy42-agent
#!/sbin/openrc-run

name="easy42-agent"
description="Easy42 Node Agent"

command="/usr/local/bin/easy42-agent"
command_args="--config /etc/easy42/agent.json"
command_background=true
pidfile="/run/easy42-agent.pid"
output_log="/var/log/easy42-agent.log"
error_log="/var/log/easy42-agent.log"

depend() {
    need net
    after firewall
}
EOF
    chmod 755 /etc/init.d/easy42-agent
    if command -v rc-update >/dev/null 2>&1; then
      rc-update add easy42-agent default
    fi
    if command -v rc-service >/dev/null 2>&1; then
      rc-service easy42-agent restart 2>/dev/null || rc-service easy42-agent start
    elif [ -x /etc/init.d/easy42-agent ]; then
      /etc/init.d/easy42-agent restart 2>/dev/null || /etc/init.d/easy42-agent start
    fi
    echo "[Easy42 Agent Installer] easy42-agent service enabled and started via openrc."
    ;;

  procd)
    mkdir -p /etc/init.d
    cat <<EOF > /etc/init.d/easy42-agent
#!/bin/sh /etc/rc.common

START=95
STOP=10
USE_PROCD=1

start_service() {
    procd_open_instance
    procd_set_param command /usr/local/bin/easy42-agent --config /etc/easy42/agent.json
    procd_set_param respawn
    procd_set_param stdout 1
    procd_set_param stderr 1
    procd_close_instance
}
EOF
    chmod 755 /etc/init.d/easy42-agent
    /etc/init.d/easy42-agent enable
    /etc/init.d/easy42-agent restart 2>/dev/null || /etc/init.d/easy42-agent start
    echo "[Easy42 Agent Installer] easy42-agent service enabled and started via procd."
    ;;

  *)
    echo "[Easy42 Agent Installer] Warning: unsupported init system '$INIT_SYSTEM'. Starting binary directly in background..."
    nohup /usr/local/bin/easy42-agent --config /etc/easy42/agent.json >/var/log/easy42-agent.log 2>&1 &
    ;;
esac

echo "[Easy42 Agent Installer] Installation completed successfully!"
`

	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	_, _ = w.Write([]byte(script))
}

// handleGetNodeMetrics returns recorded historical metrics snapshots for a node
func (s *Server) handleGetNodeMetrics(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	node := s.mgr.FindNode(name)
	if node == nil {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}

	rangeStr := r.URL.Query().Get("range")
	if rangeStr == "" {
		rangeStr = "24h"
	}
	iface := r.URL.Query().Get("interface")

	if r.URL.Query().Get("flush") == "true" {
		_, _ = s.mgr.RefreshNodeStatus(name)
	}

	points, interfaces, selectedIface, err := s.mgr.GetNodeMetricsHistory(name, rangeStr, iface)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"node":       name,
		"range":      rangeStr,
		"interface":  selectedIface,
		"interfaces": interfaces,
		"points":     points,
	})
}

// handleGetNodeTraffic returns derived network traffic usage for a node interface in any specified timespan
func (s *Server) handleGetNodeTraffic(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	node := s.mgr.FindNode(name)
	if node == nil {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}

	iface := r.URL.Query().Get("interface")
	rangeStr := r.URL.Query().Get("range")
	startStr := r.URL.Query().Get("start")
	endStr := r.URL.Query().Get("end")

	var start, end time.Time
	if startStr != "" {
		if sec, err := strconv.ParseInt(startStr, 10, 64); err == nil {
			start = time.Unix(sec, 0)
		} else if t, err := time.Parse(time.RFC3339, startStr); err == nil {
			start = t
		}
	}
	if endStr != "" {
		if sec, err := strconv.ParseInt(endStr, 10, 64); err == nil {
			end = time.Unix(sec, 0)
		} else if t, err := time.Parse(time.RFC3339, endStr); err == nil {
			end = t
		}
	}

	if start.IsZero() {
		dur, _ := engine.ParseMetricRange(rangeStr)
		start = time.Now().Add(-dur)
	}
	if end.IsZero() {
		end = time.Now()
	}

	summary, err := s.mgr.GetNodeInterfaceTraffic(name, iface, start, end, 250)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, summary)
}

// handleGetFleetLiveStatus returns aggregate fleet metrics and live status for all nodes
func (s *Server) handleGetFleetLiveStatus(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("flush") == "true" {
		s.mgr.FlushFleetInterfaceCache(r.Context())
	}
	summary, nodes, err := s.mgr.GetFleetLiveStatus()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"summary": summary,
		"nodes":   nodes,
	})
}

// handleArtifactDownload serves uncompressed native app artifact binaries to agents
// using an ephemeral signed download token, supporting HTTP Range requests for resume.
func (s *Server) handleArtifactDownload(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if token == "" {
		http.Error(w, "missing download token", http.StatusUnauthorized)
		return
	}

	tokenMgr := s.mgr.GetArtifactTokenManager()
	if tokenMgr == nil {
		http.Error(w, "artifact token manager not initialized", http.StatusInternalServerError)
		return
	}

	info, ok := tokenMgr.ValidateToken(token)
	if !ok || info == nil {
		http.Error(w, "invalid or expired download token", http.StatusNotFound)
		return
	}

	f, err := os.Open(info.FilePath)
	if err != nil {
		if os.IsNotExist(err) && info.AppName != "" && s.mgr != nil {
			// Physical file was purged from server to free disk space; re-download from origin on demand
			if restoreErr := s.mgr.EnsureArtifactPhysicalFile(r.Context(), info); restoreErr == nil {
				f, err = os.Open(info.FilePath)
			}
		}
		if err != nil {
			http.Error(w, "artifact file not found on server", http.StatusNotFound)
			return
		}
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil {
		http.Error(w, "failed to stat artifact file", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", info.FileName))
	w.Header().Set("X-Artifact-SHA256", info.SHA256)
	w.Header().Set("Accept-Ranges", "bytes")

	http.ServeContent(w, r, info.FileName, stat.ModTime(), f)
}

