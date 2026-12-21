package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"easy42/internal/config"
	"easy42/internal/engine"
	"easy42/internal/version"
	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"
)

func setupAgentTestServer(t *testing.T) (*Server, *engine.Manager, func()) {
	t.Helper()
	tmpDir := t.TempDir()
	store := config.NewStore(tmpDir)

	cfg := &config.Config{
		PasswordHash:  "test-pass",
		SessionSecret: "test-secret-12345678901234567890",
		Nodes: []config.Node{
			{
				Name: "node-test-1",
				Host: "192.168.1.10",
				IP:   "10.0.0.1",
				ASN:  4224420001,
			},
		},
	}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("failed to save test config: %v", err)
	}

	mgr := engine.NewManager(store)
	srv := New(Config{
		ListenAddr: "127.0.0.1:0",
		Manager:    mgr,
	})

	return srv, mgr, func() {}
}

func TestAgentInstallScript(t *testing.T) {
	srv, _, cleanup := setupAgentTestServer(t)
	defer cleanup()

	req := httptest.NewRequest(http.MethodGet, "/api/agent/install.sh", nil)
	rr := httptest.NewRecorder()

	srv.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got: %d", rr.Code)
	}
	body := rr.Body.String()
	if (!strings.Contains(body, "#!/bin/sh") && !strings.Contains(body, "#!/bin/bash")) || !strings.Contains(body, "easy42-agent") {
		t.Fatalf("unexpected install script content: %s", body)
	}
	if !strings.Contains(body, "--overwrite-config") {
		t.Fatalf("expected install.sh to support --overwrite-config")
	}
	if !strings.Contains(body, "--disable-apps") {
		t.Fatalf("expected install.sh to support --disable-apps")
	}
	if !strings.Contains(body, "disable_apps") {
		t.Fatalf("expected install.sh to configure disable_apps")
	}
	if !strings.Contains(body, "--pre-sync") {
		t.Fatalf("expected install.sh to support --pre-sync")
	}
	if !strings.Contains(body, "--post-sync") {
		t.Fatalf("expected install.sh to support --post-sync")
	}
	if !strings.Contains(body, "--node-name") {
		t.Fatalf("expected install.sh to support --node-name")
	}
	if !strings.Contains(body, "pre_sync") {
		t.Fatalf("expected install.sh to configure pre_sync")
	}
	if !strings.Contains(body, "post_sync") {
		t.Fatalf("expected install.sh to configure post_sync")
	}
	if !strings.Contains(body, "Preserving existing /etc/easy42/agent.json") {
		t.Fatalf("expected install.sh to preserve existing config by default")
	}
}

func TestAgentNodeNoteParamsInInstallCommand(t *testing.T) {
	srv, mgr, cleanup := setupAgentTestServer(t)
	defer cleanup()

	// Update node-test-1 Note with agent_pre_sync, agent_post_sync, and agent_disable_apps
	node := mgr.FindNode("node-test-1")
	if node == nil {
		t.Fatalf("node-test-1 not found")
	}
	updatedNode := *node
	updatedNode.Note = "```json\n{\n  \"agent_pre_sync\": \"/usr/local/bin/easy42-pre-sync.sh\",\n  \"agent_post_sync\": \"/usr/local/bin/easy42-post-sync.sh\",\n  \"agent_disable_apps\": true\n}\n```"
	if err := mgr.UpdateNode("node-test-1", updatedNode); err != nil {
		t.Fatalf("failed to update node: %v", err)
	}

	// 1. Test handleGenerateAgentToken
	reqGen := httptest.NewRequest(http.MethodPost, "/api/nodes/node-test-1/agent/token", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("name", "node-test-1")
	reqGen = reqGen.WithContext(context.WithValue(reqGen.Context(), chi.RouteCtxKey, rctx))
	rrGen := httptest.NewRecorder()
	srv.handleGenerateAgentToken(rrGen, reqGen)

	if rrGen.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rrGen.Code, rrGen.Body.String())
	}
	var genResp map[string]any
	if err := json.Unmarshal(rrGen.Body.Bytes(), &genResp); err != nil {
		t.Fatalf("failed to decode json: %v", err)
	}
	genCmd, _ := genResp["install_command"].(string)
	if !strings.Contains(genCmd, `--pre-sync "/usr/local/bin/easy42-pre-sync.sh"`) {
		t.Fatalf("expected install_command to contain --pre-sync hook, got: %s", genCmd)
	}
	if !strings.Contains(genCmd, `--post-sync "/usr/local/bin/easy42-post-sync.sh"`) {
		t.Fatalf("expected install_command to contain --post-sync hook, got: %s", genCmd)
	}
	if !strings.Contains(genCmd, "--disable-apps") {
		t.Fatalf("expected install_command to contain --disable-apps, got: %s", genCmd)
	}

	// 2. Test handleGetNodeAgent
	reqGet := httptest.NewRequest(http.MethodGet, "/api/nodes/node-test-1/agent", nil)
	reqGet = reqGet.WithContext(context.WithValue(reqGet.Context(), chi.RouteCtxKey, rctx))
	rrGet := httptest.NewRecorder()
	srv.handleGetNodeAgent(rrGet, reqGet)

	if rrGet.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rrGet.Code, rrGet.Body.String())
	}
	var getResp map[string]any
	if err := json.Unmarshal(rrGet.Body.Bytes(), &getResp); err != nil {
		t.Fatalf("failed to decode json: %v", err)
	}
	getCmd, _ := getResp["install_command"].(string)
	if !strings.Contains(getCmd, `--pre-sync "/usr/local/bin/easy42-pre-sync.sh"`) {
		t.Fatalf("expected install_command to contain --pre-sync hook, got: %s", getCmd)
	}
	if !strings.Contains(getCmd, `--post-sync "/usr/local/bin/easy42-post-sync.sh"`) {
		t.Fatalf("expected install_command to contain --post-sync hook, got: %s", getCmd)
	}
	if !strings.Contains(getCmd, "--disable-apps") {
		t.Fatalf("expected install_command to contain --disable-apps, got: %s", getCmd)
	}
}

func TestAgentBinaryDownload(t *testing.T) {
	srv, _, cleanup := setupAgentTestServer(t)
	defer cleanup()

	archs := []string{"x86_64", "aarch64", "armv7", "mipsel"}
	for _, arch := range archs {
		req := httptest.NewRequest(http.MethodGet, "/api/agent/bin/"+arch, nil)
		rr := httptest.NewRecorder()
		srv.router.ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Fatalf("expected 200 for arch %s, got: %d", arch, rr.Code)
		}
		if rr.Body.Len() == 0 {
			t.Fatalf("downloaded binary for arch %s is empty", arch)
		}
		if !strings.HasPrefix(rr.Body.String(), "\x7fELF") {
			t.Fatalf("downloaded binary for arch %s is not an ELF binary", arch)
		}
	}

	// Test 404 on invalid arch
	req := httptest.NewRequest(http.MethodGet, "/api/agent/bin/nonexistent", nil)
	rr := httptest.NewRecorder()
	srv.router.ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for nonexistent arch, got: %d", rr.Code)
	}
}

func TestGenerateAgentTokenAndTelemetry(t *testing.T) {
	srv, mgr, cleanup := setupAgentTestServer(t)
	defer cleanup()

	// 1. Generate agent token
	token, err := mgr.GenerateAgentToken("node-test-1")
	if err != nil {
		t.Fatalf("GenerateAgentToken failed: %v", err)
	}
	if !strings.HasPrefix(token, "e42_") {
		t.Fatalf("unexpected token format: %s", token)
	}

	node := mgr.FindNode("node-test-1")
	if node == nil || node.Mode != "agent" || node.AgentToken != token {
		t.Fatalf("expected node to have agent mode and token set: %+v", node)
	}

	// 2. Query telemetry endpoint
	req := httptest.NewRequest(http.MethodGet, "/api/nodes/node-test-1/telemetry", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("name", "node-test-1")
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	rr := httptest.NewRecorder()
	srv.handleGetNodeTelemetry(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got: %d, body: %s", rr.Code, rr.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode json response: %v", err)
	}
	if resp["node"] != "node-test-1" {
		t.Fatalf("expected node-test-1, got: %v", resp["node"])
	}
}

func TestAgentWebSocketAuthentication(t *testing.T) {
	srv, mgr, cleanup := setupAgentTestServer(t)
	defer cleanup()

	token, _ := mgr.GenerateAgentToken("node-test-1")

	ts := httptest.NewServer(srv.router)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/agent/ws"

	// 1. Dial without token should fail with 401
	_, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err == nil {
		t.Fatalf("expected connection to fail without token")
	}
	if resp != nil && resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got: %d", resp.StatusCode)
	}

	// 2. Dial with token in query param should fail with 401 (query param token disabled)
	_, qResp, qErr := websocket.DefaultDialer.Dial(wsURL+"?token="+token, nil)
	if qErr == nil {
		t.Fatalf("expected connection with query param token to fail")
	}
	if qResp != nil && qResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for query param token, got: %d", qResp.StatusCode)
	}

	// 3. Dial with valid token in X-Easy42-Agent-Token header
	headers := http.Header{"X-Easy42-Agent-Token": []string{token}}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, headers)
	if err != nil {
		t.Fatalf("expected successful WebSocket connection with token header: %v", err)
	}
	defer conn.Close()

	// Wait for registration
	time.Sleep(50 * time.Millisecond)

	if !mgr.AgentHub().IsConnected("node-test-1") {
		t.Fatalf("expected node-test-1 to be marked as connected in AgentHub")
	}

	// 3. Status should show connected
	st, err := mgr.RefreshNodeStatus("node-test-1")
	if err != nil {
		t.Fatalf("RefreshNodeStatus failed: %v", err)
	}
	if !st.Connected {
		t.Fatalf("expected status.Connected to be true")
	}
}

func TestFleetLiveStatusAndMetricsEndpoints(t *testing.T) {
	srv, mgr, cleanup := setupAgentTestServer(t)
	defer cleanup()

	// 1. Test GET /api/nodes/live
	reqLive := httptest.NewRequest(http.MethodGet, "/api/nodes/live", nil)
	rrLive := httptest.NewRecorder()
	srv.handleGetFleetLiveStatus(rrLive, reqLive)

	if rrLive.Code != http.StatusOK {
		t.Fatalf("expected 200, got: %d, body: %s", rrLive.Code, rrLive.Body.String())
	}

	var liveResp struct {
		Summary struct {
			TotalNodes   int    `json:"total_nodes"`
			AgentVersion string `json:"agent_version"`
		} `json:"summary"`
		Nodes []any `json:"nodes"`
	}
	if err := json.Unmarshal(rrLive.Body.Bytes(), &liveResp); err != nil {
		t.Fatalf("failed to decode live json: %v", err)
	}
	if liveResp.Summary.TotalNodes != 1 {
		t.Fatalf("expected 1 total node, got %d", liveResp.Summary.TotalNodes)
	}
	if liveResp.Summary.AgentVersion != version.AgentVersion {
		t.Fatalf("expected agent_version %s, got %s", version.AgentVersion, liveResp.Summary.AgentVersion)
	}

	// 2. Record dummy metric point
	_ = mgr.StateStore().RecordMetrics("node-test-1", config.NodeMetricInput{
		Timestamp:        time.Now(),
		CPUPercent:       33.3,
		MemoryUsedBytes:  1000,
		MemoryTotalBytes: 2000,
		UptimeSeconds:    5000,
	})

	// 3. Test GET /api/nodes/{name}/metrics
	reqMetrics := httptest.NewRequest(http.MethodGet, "/api/nodes/node-test-1/metrics?range=1h", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("name", "node-test-1")
	reqMetrics = reqMetrics.WithContext(context.WithValue(reqMetrics.Context(), chi.RouteCtxKey, rctx))
	rrMetrics := httptest.NewRecorder()
	srv.handleGetNodeMetrics(rrMetrics, reqMetrics)

	if rrMetrics.Code != http.StatusOK {
		t.Fatalf("expected 200, got: %d, body: %s", rrMetrics.Code, rrMetrics.Body.String())
	}

	var metricsResp struct {
		Node       string                   `json:"node"`
		Range      string                   `json:"range"`
		Interface  string                   `json:"interface"`
		Interfaces []string                 `json:"interfaces"`
		Points     []config.NodeMetricPoint `json:"points"`
	}
	if err := json.Unmarshal(rrMetrics.Body.Bytes(), &metricsResp); err != nil {
		t.Fatalf("failed to decode metrics json: %v", err)
	}
	if metricsResp.Node != "node-test-1" || len(metricsResp.Points) != 1 {
		t.Fatalf("expected 1 metric point for node-test-1, got: %+v", metricsResp)
	}
	if metricsResp.Points[0].CPUPercent != 33.3 {
		t.Fatalf("expected 33.3 CPU, got %f", metricsResp.Points[0].CPUPercent)
	}

	// 4. Record interface samples with reset and test interface query
	baseT := time.Now().Add(-20 * time.Minute)
	_ = mgr.StateStore().RecordMetrics("node-test-1", config.NodeMetricInput{
		Timestamp:  baseT,
		CPUPercent: 10,
		Interfaces: []config.InterfaceMetricInput{
			{Name: "eth0", RxBytes: 1000, TxBytes: 2000, IsPrimary: true},
		},
	})
	_ = mgr.StateStore().RecordMetrics("node-test-1", config.NodeMetricInput{
		Timestamp:  baseT.Add(10 * time.Second),
		CPUPercent: 20,
		Interfaces: []config.InterfaceMetricInput{
			{Name: "eth0", RxBytes: 2500, TxBytes: 3000, IsPrimary: true},
		},
	})
	// Reset event:
	_ = mgr.StateStore().RecordMetrics("node-test-1", config.NodeMetricInput{
		Timestamp:  baseT.Add(20 * time.Second),
		CPUPercent: 25,
		Interfaces: []config.InterfaceMetricInput{
			{Name: "eth0", RxBytes: 200, TxBytes: 150, IsPrimary: true},
		},
	})

	// Query /api/nodes/{name}/metrics with interface=eth0
	reqIfaceMetrics := httptest.NewRequest(http.MethodGet, "/api/nodes/node-test-1/metrics?range=1h&interface=eth0", nil)
	rctxIface := chi.NewRouteContext()
	rctxIface.URLParams.Add("name", "node-test-1")
	reqIfaceMetrics = reqIfaceMetrics.WithContext(context.WithValue(reqIfaceMetrics.Context(), chi.RouteCtxKey, rctxIface))
	rrIfaceMetrics := httptest.NewRecorder()
	srv.handleGetNodeMetrics(rrIfaceMetrics, reqIfaceMetrics)
	if rrIfaceMetrics.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rrIfaceMetrics.Code)
	}
	var ifaceResp struct {
		Node       string                   `json:"node"`
		Interface  string                   `json:"interface"`
		Interfaces []string                 `json:"interfaces"`
		Points     []config.NodeMetricPoint `json:"points"`
	}
	if err := json.Unmarshal(rrIfaceMetrics.Body.Bytes(), &ifaceResp); err != nil {
		t.Fatalf("failed to decode iface metrics: %v", err)
	}
	if ifaceResp.Interface != "eth0" {
		t.Errorf("expected eth0 interface, got %s", ifaceResp.Interface)
	}
	if len(ifaceResp.Points) < 3 {
		t.Fatalf("expected at least 3 points, got %d", len(ifaceResp.Points))
	}

	// 5. Query /api/nodes/{name}/traffic
	reqTraffic := httptest.NewRequest(http.MethodGet, "/api/nodes/node-test-1/traffic?interface=eth0&range=1h", nil)
	rctxTraffic := chi.NewRouteContext()
	rctxTraffic.URLParams.Add("name", "node-test-1")
	reqTraffic = reqTraffic.WithContext(context.WithValue(reqTraffic.Context(), chi.RouteCtxKey, rctxTraffic))
	rrTraffic := httptest.NewRecorder()
	srv.handleGetNodeTraffic(rrTraffic, reqTraffic)
	if rrTraffic.Code != http.StatusOK {
		t.Fatalf("expected 200 from traffic handler, got %d", rrTraffic.Code)
	}
	var trafficSummary config.NodeInterfaceTrafficSummary
	if err := json.Unmarshal(rrTraffic.Body.Bytes(), &trafficSummary); err != nil {
		t.Fatalf("failed to decode traffic summary: %v", err)
	}
	if trafficSummary.InterfaceName != "eth0" {
		t.Errorf("expected eth0, got %s", trafficSummary.InterfaceName)
	}
	if len(trafficSummary.Points) < 3 {
		t.Fatalf("expected at least 3 traffic points, got %d", len(trafficSummary.Points))
	}
	// First point must start from 0
	if trafficSummary.Points[0].TrafficRxBytes != 0 {
		t.Errorf("expected point 0 traffic rx to start from 0, got %d", trafficSummary.Points[0].TrafficRxBytes)
	}
}

func TestAgentGetAndUninstall(t *testing.T) {
	srv, mgr, cleanup := setupAgentTestServer(t)
	defer cleanup()

	// Generate agent token for node-test-1
	token, err := mgr.GenerateAgentToken("node-test-1")
	if err != nil {
		t.Fatalf("GenerateAgentToken failed: %v", err)
	}

	// 1. Test GET /api/nodes/{name}/agent
	reqGet := httptest.NewRequest(http.MethodGet, "/api/nodes/node-test-1/agent", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("name", "node-test-1")
	reqGet = reqGet.WithContext(context.WithValue(reqGet.Context(), chi.RouteCtxKey, rctx))
	rrGet := httptest.NewRecorder()
	srv.handleGetNodeAgent(rrGet, reqGet)

	if rrGet.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rrGet.Code, rrGet.Body.String())
	}
	var agentInfo map[string]any
	if err := json.Unmarshal(rrGet.Body.Bytes(), &agentInfo); err != nil {
		t.Fatalf("failed to decode json: %v", err)
	}
	if agentInfo["token"] != token {
		t.Fatalf("expected token %s, got %v", token, agentInfo["token"])
	}
	installCmd, ok := agentInfo["install_command"].(string)
	if !ok || !strings.Contains(installCmd, "curl") || !strings.Contains(installCmd, "--token") {
		t.Fatalf("unexpected install_command: %v", agentInfo["install_command"])
	}

	// 2. Test POST /api/nodes/{name}/agent/uninstall
	reqUninstall := httptest.NewRequest(http.MethodPost, "/api/nodes/node-test-1/agent/uninstall", nil)
	rctxUninstall := chi.NewRouteContext()
	rctxUninstall.URLParams.Add("name", "node-test-1")
	reqUninstall = reqUninstall.WithContext(context.WithValue(reqUninstall.Context(), chi.RouteCtxKey, rctxUninstall))
	rrUninstall := httptest.NewRecorder()
	srv.handleUninstallAgent(rrUninstall, reqUninstall)

	if rrUninstall.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rrUninstall.Code, rrUninstall.Body.String())
	}

	// Verify node is no longer in agent mode
	node := mgr.FindNode("node-test-1")
	if node == nil {
		t.Fatalf("node-test-1 missing")
	}
	if node.Mode != "ssh" || node.AgentToken != "" {
		t.Fatalf("expected node to have mode ssh and empty token, got mode=%s token=%s", node.Mode, node.AgentToken)
	}
}

func TestAgentSyncAndStateUpdateNoSSH(t *testing.T) {
	srv, mgr, cleanup := setupAgentTestServer(t)
	defer cleanup()

	// 1. Generate token and connect agent WebSocket
	token, err := mgr.GenerateAgentToken("node-test-1")
	if err != nil {
		t.Fatalf("GenerateAgentToken failed: %v", err)
	}

	_ = mgr.Vault().Unlock([]byte("12345678901234567890123456789012"))

	ts := httptest.NewServer(srv.router)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/agent/ws"
	headers := http.Header{"X-Easy42-Agent-Token": []string{token}}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, headers)
	if err != nil {
		t.Fatalf("WebSocket connection failed: %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	if !mgr.AgentHub().IsConnected("node-test-1") {
		t.Fatalf("expected node-test-1 to be connected")
	}

	// 2. PlanSync for node-test-1 should use agent and succeed without attempting SSH to dummy IP
	actions, err := mgr.PlanSync("node-test-1")
	if err != nil {
		t.Fatalf("PlanSync failed: %v", err)
	}
	_ = actions

	// 3. UpdateState for node-test-1 should use agent without SSH
	state, warnings, err := mgr.UpdateState("node-test-1")
	if err != nil {
		t.Fatalf("UpdateState failed: %v", err)
	}
	if state == nil {
		t.Fatalf("expected non-nil state")
	}
	_ = warnings

	// 4. Close agent connection
	_ = conn.Close()
	time.Sleep(50 * time.Millisecond)

	// 5. When agent is disconnected, UpdateState should NOT attempt SSH for agent-mode node
	_, warningsDisc, errDisc := mgr.UpdateState("node-test-1")
	if errDisc != nil {
		t.Fatalf("UpdateState on disconnected agent node failed: %v", errDisc)
	}
	foundDiscWarning := false
	for _, w := range warningsDisc {
		if strings.Contains(w, "agent is disconnected") {
			foundDiscWarning = true
			break
		}
	}
	if !foundDiscWarning {
		t.Fatalf("expected 'agent is disconnected' warning, got: %v", warningsDisc)
	}
}

func TestExtractAgentRemoteIP(t *testing.T) {
	tests := []struct {
		name       string
		headers    map[string]string
		remoteAddr string
		want       string
	}{
		{
			name:       "x-forwarded-for single ipv4",
			headers:    map[string]string{"X-Forwarded-For": "203.0.113.10"},
			remoteAddr: "127.0.0.1:54321",
			want:       "203.0.113.10",
		},
		{
			name:       "x-forwarded-for chain picks leftmost valid",
			headers:    map[string]string{"X-Forwarded-For": "198.51.100.7, 10.0.0.1, 172.16.0.1"},
			remoteAddr: "127.0.0.1:54321",
			want:       "198.51.100.7",
		},
		{
			name:       "x-forwarded-for skips unknown and parses ipv6 with port",
			headers:    map[string]string{"X-Forwarded-For": "unknown, [2001:db8::5]:12345, 10.0.0.1"},
			remoteAddr: "127.0.0.1:54321",
			want:       "2001:db8::5",
		},
		{
			name:       "x-real-ip fallback",
			headers:    map[string]string{"X-Real-IP": "192.0.2.88"},
			remoteAddr: "127.0.0.1:54321",
			want:       "192.0.2.88",
		},
		{
			name:       "cf-connecting-ip fallback",
			headers:    map[string]string{"CF-Connecting-IP": "2001:db8:cafe::1"},
			remoteAddr: "127.0.0.1:54321",
			want:       "2001:db8:cafe::1",
		},
		{
			name:       "true-client-ip fallback",
			headers:    map[string]string{"True-Client-IP": "198.51.100.22"},
			remoteAddr: "127.0.0.1:54321",
			want:       "198.51.100.22",
		},
		{
			name:       "rfc7239 forwarded header ipv4",
			headers:    map[string]string{"Forwarded": "for=192.0.2.60;proto=https;by=203.0.113.43"},
			remoteAddr: "127.0.0.1:54321",
			want:       "192.0.2.60",
		},
		{
			name:       "rfc7239 forwarded header quoted ipv6 with port",
			headers:    map[string]string{"Forwarded": `for="[2001:db8:cafe::17]:4711"`},
			remoteAddr: "127.0.0.1:54321",
			want:       "2001:db8:cafe::17",
		},
		{
			name:       "fallback to tcp remote addr ipv4",
			remoteAddr: "198.51.100.99:44321",
			want:       "198.51.100.99",
		},
		{
			name:       "fallback to tcp remote addr ipv6",
			remoteAddr: "[2001:db8::99]:44321",
			want:       "2001:db8::99",
		},
		{
			name:       "unmaps ipv4-mapped ipv6",
			headers:    map[string]string{"X-Forwarded-For": "::ffff:198.51.100.2"},
			remoteAddr: "127.0.0.1:54321",
			want:       "198.51.100.2",
		},
		{
			name:       "invalid header falls back to remote addr",
			headers:    map[string]string{"X-Forwarded-For": "not-an-ip"},
			remoteAddr: "192.0.2.55:9999",
			want:       "192.0.2.55",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/agent/ws", nil)
			req.RemoteAddr = tc.remoteAddr
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			got := extractAgentRemoteIP(req)
			if got != tc.want {
				t.Errorf("extractAgentRemoteIP() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAgentWebSocketRemoteIPInMemoryOnly(t *testing.T) {
	srv, mgr, cleanup := setupAgentTestServer(t)
	defer cleanup()

	token, err := mgr.GenerateAgentToken("node-test-1")
	if err != nil {
		t.Fatalf("GenerateAgentToken failed: %v", err)
	}

	ts := httptest.NewServer(http.HandlerFunc(srv.handleAgentWebSocket))
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http")

	// 1. Connect with X-Forwarded-For header
	headers := http.Header{
		"X-Easy42-Agent-Token": []string{token},
		"X-Forwarded-For":      []string{"203.0.113.42, 10.0.0.1"},
	}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, headers)
	if err != nil {
		t.Fatalf("WebSocket dial failed: %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	if got := mgr.AgentHub().GetRemoteIP("node-test-1"); got != "203.0.113.42" {
		t.Fatalf("GetRemoteIP = %q, want %q", got, "203.0.113.42")
	}

	// Verify /api/nodes/live includes remote_ip
	reqLive := httptest.NewRequest(http.MethodGet, "/api/nodes/live", nil)
	rrLive := httptest.NewRecorder()
	srv.handleGetFleetLiveStatus(rrLive, reqLive)
	if rrLive.Code != http.StatusOK {
		t.Fatalf("handleGetFleetLiveStatus status = %d", rrLive.Code)
	}
	var liveResp struct {
		Nodes []config.NodeLiveStatus `json:"nodes"`
	}
	if err := json.Unmarshal(rrLive.Body.Bytes(), &liveResp); err != nil {
		t.Fatalf("decode live resp: %v", err)
	}
	if len(liveResp.Nodes) != 1 || liveResp.Nodes[0].RemoteIP != "203.0.113.42" {
		t.Fatalf("expected live remote_ip 203.0.113.42, got %+v", liveResp.Nodes)
	}

	// Verify /api/nodes/{name}/agent includes remote_ip
	reqAgent := httptest.NewRequest(http.MethodGet, "/api/nodes/node-test-1/agent", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("name", "node-test-1")
	reqAgent = reqAgent.WithContext(context.WithValue(reqAgent.Context(), chi.RouteCtxKey, rctx))
	rrAgent := httptest.NewRecorder()
	srv.handleGetNodeAgent(rrAgent, reqAgent)
	if rrAgent.Code != http.StatusOK {
		t.Fatalf("handleGetNodeAgent status = %d", rrAgent.Code)
	}
	var agentResp struct {
		RemoteIP string `json:"remote_ip"`
	}
	if err := json.Unmarshal(rrAgent.Body.Bytes(), &agentResp); err != nil {
		t.Fatalf("decode agent resp: %v", err)
	}
	if agentResp.RemoteIP != "203.0.113.42" {
		t.Fatalf("expected agent remote_ip 203.0.113.42, got %q", agentResp.RemoteIP)
	}

	// Verify RefreshNodeStatus includes remote_ip
	st, err := mgr.RefreshNodeStatus("node-test-1")
	if err != nil {
		t.Fatalf("RefreshNodeStatus failed: %v", err)
	}
	if st.RemoteIP != "203.0.113.42" {
		t.Fatalf("expected status.RemoteIP 203.0.113.42, got %q", st.RemoteIP)
	}

	// Verify remote_ip is NOT persisted in SQLite agent_cache
	if db, err := mgr.StateStore().DB(); err == nil && db != nil {
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM agent_cache WHERE value LIKE '%203.0.113.42%'`).Scan(&count); err == nil && count > 0 {
			t.Fatalf("remote_ip must not be persisted in SQLite agent_cache, found %d rows", count)
		}
	}

	// 2. Disconnect -> remote_ip must clear immediately
	_ = conn.Close()
	time.Sleep(50 * time.Millisecond)

	if got := mgr.AgentHub().GetRemoteIP("node-test-1"); got != "" {
		t.Fatalf("expected empty remote_ip after disconnect, got %q", got)
	}

	// 3. Reconnect without proxy headers -> fallback to TCP source IP (127.0.0.1 or ::1)
	conn2, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{
		"X-Easy42-Agent-Token": []string{token},
	})
	if err != nil {
		t.Fatalf("second WebSocket dial failed: %v", err)
	}
	defer conn2.Close()

	time.Sleep(50 * time.Millisecond)

	gotTCP := mgr.AgentHub().GetRemoteIP("node-test-1")
	if gotTCP != "127.0.0.1" && gotTCP != "::1" {
		t.Fatalf("expected TCP fallback IP (127.0.0.1 or ::1), got %q", gotTCP)
	}
}


