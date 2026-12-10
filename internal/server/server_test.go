package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"easy42/internal/config"
	"easy42/internal/engine"
	"easy42/internal/version"
)

func setupTestServer(t *testing.T) (*Server, string, string) {
	loginRateLimiter.reset()
	oauthRateLimiter.reset()

	tempDir, err := os.MkdirTemp("", "easy42-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := engine.NewManager(store)
	srv := New(Config{
		ListenAddr: "127.0.0.1:0",
		Manager:    mgr,
	})

	return srv, tempDir, pass
}

func TestLogoutDoesNotLockVault(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Login failed: code %d, body: %s", w.Code, w.Body.String())
	}
	if !srv.mgr.IsUnlocked() {
		t.Fatalf("Expected vault to be unlocked after login")
	}

	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "easy42_session" {
			cookie = c
			break
		}
	}
	if cookie == nil || cookie.Value == "" {
		t.Fatalf("Expected a valid session cookie after login")
	}

	// A normal logout must only clear the browser session. The vault is shared
	// by the whole cluster, so it must stay unlocked.
	logoutReq := httptest.NewRequest("POST", "/api/auth/logout", nil)
	logoutReq.AddCookie(cookie)
	logoutW := httptest.NewRecorder()
	srv.router.ServeHTTP(logoutW, logoutReq)
	if logoutW.Code != http.StatusOK {
		t.Fatalf("Logout failed: code %d, body: %s", logoutW.Code, logoutW.Body.String())
	}
	if !srv.mgr.IsUnlocked() {
		t.Fatalf("Normal logout must not lock the vault")
	}

	// The cookie returned to the client must be cleared.
	for _, c := range logoutW.Result().Cookies() {
		if c.Name == "easy42_session" && c.Value == "" && c.MaxAge < 0 {
			return
		}
	}
	t.Fatalf("Expected logout to clear the session cookie")
}

func TestUnauthenticatedLogoutDoesNotLockVault(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	if err := srv.mgr.Unlock(initPass); err != nil {
		t.Fatalf("Failed to unlock vault: %v", err)
	}

	req := httptest.NewRequest("POST", "/api/auth/logout", nil)
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Logout failed: code %d, body: %s", w.Code, w.Body.String())
	}
	if !srv.mgr.IsUnlocked() {
		t.Fatalf("Unauthenticated logout must not lock the vault")
	}
}

func TestExplicitLockStillLocksVault(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Login failed: code %d, body: %s", w.Code, w.Body.String())
	}
	if !srv.mgr.IsUnlocked() {
		t.Fatalf("Expected vault to be unlocked after login")
	}

	cookie := w.Result().Cookies()[0]
	lockReq := httptest.NewRequest("POST", "/api/auth/lock", nil)
	lockReq.AddCookie(cookie)
	lockW := httptest.NewRecorder()
	srv.router.ServeHTTP(lockW, lockReq)
	if lockW.Code != http.StatusOK {
		t.Fatalf("Explicit lock failed: code %d, body: %s", lockW.Code, lockW.Body.String())
	}
	if srv.mgr.IsUnlocked() {
		t.Fatalf("Explicit lock must lock the vault")
	}
}

func TestChangePasswordAndLogoutAll(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// 1. Test Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Login failed: code %d, body: %s", w.Code, w.Body.String())
	}

	cookie := w.Result().Cookies()[0]
	if cookie.Name != "easy42_session" || cookie.Value == "" {
		t.Fatalf("Expected valid cookie, got %v", cookie)
	}

	// 2. Test ChangePassword with incorrect current password
	badChangeBody, _ := json.Marshal(map[string]string{
		"current_password": "wrongpassword123",
		"new_password":     "newpassword12345",
	})
	reqBad := httptest.NewRequest("POST", "/api/auth/change-password", bytes.NewReader(badChangeBody))
	reqBad.AddCookie(cookie)
	wBad := httptest.NewRecorder()
	srv.router.ServeHTTP(wBad, reqBad)

	if wBad.Code != http.StatusBadRequest {
		t.Fatalf("Expected bad request for wrong old password, got code %d", wBad.Code)
	}

	// 3. Test ChangePassword with correct current password
	newPass := "validNewPassword999!"
	goodChangeBody, _ := json.Marshal(map[string]string{
		"current_password": initPass,
		"new_password":     newPass,
	})
	reqGood := httptest.NewRequest("POST", "/api/auth/change-password", bytes.NewReader(goodChangeBody))
	reqGood.AddCookie(cookie)
	wGood := httptest.NewRecorder()
	srv.router.ServeHTTP(wGood, reqGood)

	if wGood.Code != http.StatusOK {
		t.Fatalf("Expected 200 on change password, got %d: %s", wGood.Code, wGood.Body.String())
	}

	// New cookie was set
	cookies := wGood.Result().Cookies()
	var newCookie *http.Cookie
	for _, c := range cookies {
		if c.Name == "easy42_session" {
			newCookie = c
			break
		}
	}
	if newCookie == nil || newCookie.Value == "" {
		t.Fatalf("Expected updated session cookie after password change")
	}

	// Old cookie should now be invalid because password_hash changed
	reqOldCookie := httptest.NewRequest("GET", "/api/nodes", nil)
	reqOldCookie.AddCookie(cookie)
	wOldCookie := httptest.NewRecorder()
	srv.router.ServeHTTP(wOldCookie, reqOldCookie)
	if wOldCookie.Code != http.StatusUnauthorized {
		t.Fatalf("Expected old cookie to be unauthorized, got %d", wOldCookie.Code)
	}

	// New cookie should be valid
	reqNewCookie := httptest.NewRequest("GET", "/api/nodes", nil)
	reqNewCookie.AddCookie(newCookie)
	wNewCookie := httptest.NewRecorder()
	srv.router.ServeHTTP(wNewCookie, reqNewCookie)
	if wNewCookie.Code != http.StatusOK {
		t.Fatalf("Expected new cookie to be authorized, got %d", wNewCookie.Code)
	}

	// 4. Test Logout All
	reqLogoutAll := httptest.NewRequest("POST", "/api/auth/logout-all", nil)
	reqLogoutAll.AddCookie(newCookie)
	wLogoutAll := httptest.NewRecorder()
	srv.router.ServeHTTP(wLogoutAll, reqLogoutAll)

	if wLogoutAll.Code != http.StatusOK {
		t.Fatalf("Expected 200 on logout all, got %d: %s", wLogoutAll.Code, wLogoutAll.Body.String())
	}
	if srv.mgr.IsUnlocked() {
		t.Fatalf("Logout all must lock the vault")
	}

	// Verify session secret was changed in config.json
	cfgData, err := os.ReadFile(filepath.Join(tempDir, "config.json"))
	if err != nil {
		t.Fatalf("Failed to read config.json: %v", err)
	}
	var cfg config.Config
	if err := json.Unmarshal(cfgData, &cfg); err != nil {
		t.Fatalf("Failed to unmarshal config: %v", err)
	}
	if cfg.SessionSecret == "" {
		t.Fatalf("Session secret is empty")
	}

	// New cookie should now ALSO be unauthorized because session_secret was reset
	reqAfterLogoutAll := httptest.NewRequest("GET", "/api/nodes", nil)
	reqAfterLogoutAll.AddCookie(newCookie)
	wAfterLogoutAll := httptest.NewRecorder()
	srv.router.ServeHTTP(wAfterLogoutAll, reqAfterLogoutAll)
	if wAfterLogoutAll.Code != http.StatusUnauthorized {
		t.Fatalf("Expected cookie to be unauthorized after logout all, got %d", wAfterLogoutAll.Code)
	}
}

func TestUpdateLinkAPI(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	cookie := w.Result().Cookies()[0]

	// Add two nodes
	nodeA := config.Node{Name: "n1", Host: "1.1.1.1", IP: "10.0.0.1", Interface: "lo", ASN: 4224420001}
	nodeB := config.Node{Name: "n2", Host: "2.2.2.2", IP: "10.0.0.2", Interface: "lo", ASN: 4224420002}
	bodyA, _ := json.Marshal(nodeA)
	reqA := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(bodyA))
	reqA.AddCookie(cookie)
	wA := httptest.NewRecorder()
	srv.router.ServeHTTP(wA, reqA)

	bodyB, _ := json.Marshal(nodeB)
	reqB := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(bodyB))
	reqB.AddCookie(cookie)
	wB := httptest.NewRecorder()
	srv.router.ServeHTTP(wB, reqB)

	// Add link
	linkReq := map[string]any{
		"from_node":       "n1",
		"to_node":         "n2",
		"from_port":       50001,
		"to_port":         50002,
		"from_mtu":        1400,
		"to_mtu":          1400,
		"from_cost":       35,
		"to_cost":         45,
		"from_fwmark":     "51820",
		"to_fwmark":       "0xca64",
		"from_preference": 120,
		"to_preference":   180,
		"from_mark":       "0x1234",
		"to_mark":         "42",
	}
	bodyLink, _ := json.Marshal(linkReq)
	reqLink := httptest.NewRequest("POST", "/api/links", bytes.NewReader(bodyLink))
	reqLink.AddCookie(cookie)
	wLink := httptest.NewRecorder()
	srv.router.ServeHTTP(wLink, reqLink)
	if wLink.Code != http.StatusCreated {
		t.Fatalf("AddLink failed: %d %s", wLink.Code, wLink.Body.String())
	}

	var added config.Link
	if err := json.Unmarshal(wLink.Body.Bytes(), &added); err != nil {
		t.Fatalf("Failed to decode added link response: %v", err)
	}
	if added.From.ListenPort != 50001 || added.To.ListenPort != 50002 {
		t.Errorf("Unexpected added link ports: from=%d, to=%d", added.From.ListenPort, added.To.ListenPort)
	}
	if added.From.Cost != 35 || added.To.Cost != 45 {
		t.Errorf("Unexpected added link costs: from=%d, to=%d", added.From.Cost, added.To.Cost)
	}
	if added.From.Fwmark != "51820" || added.To.Fwmark != "0xca64" {
		t.Errorf("Unexpected added link fwmark: from=%q, to=%q", added.From.Fwmark, added.To.Fwmark)
	}
	if added.From.Preference == nil || *added.From.Preference != 120 || added.To.Preference == nil || *added.To.Preference != 180 {
		t.Errorf("Unexpected added link preference: from=%v, to=%v", added.From.Preference, added.To.Preference)
	}
	if added.From.Mark != "0x1234" || added.To.Mark != "42" {
		t.Errorf("Unexpected added link mark: from=%q, to=%q", added.From.Mark, added.To.Mark)
	}

	// Update link
	updateReq := map[string]any{
		"from_node":       "n1",
		"to_node":         "n2",
		"from_port":       51000,
		"to_port":         52000,
		"from_mtu":        1360,
		"to_mtu":          1360,
		"from_cost":       80,
		"from_fwmark":     "0x1234",
		"from_preference": 220,
		"from_mark":       "0x9999",
	}
	bodyUpdate, _ := json.Marshal(updateReq)
	reqUpdate := httptest.NewRequest("PUT", "/api/links", bytes.NewReader(bodyUpdate))
	reqUpdate.AddCookie(cookie)
	wUpdate := httptest.NewRecorder()
	srv.router.ServeHTTP(wUpdate, reqUpdate)

	if wUpdate.Code != http.StatusOK {
		t.Fatalf("UpdateLink failed: %d %s", wUpdate.Code, wUpdate.Body.String())
	}

	var updated config.Link
	if err := json.Unmarshal(wUpdate.Body.Bytes(), &updated); err != nil {
		t.Fatalf("Failed to decode response: %v", err)
	}

	if updated.From.ListenPort != 51000 || updated.To.ListenPort != 52000 {
		t.Errorf("Unexpected ports: %d, %d", updated.From.ListenPort, updated.To.ListenPort)
	}
	if updated.From.MTU != 1360 || updated.To.MTU != 1360 {
		t.Errorf("Unexpected MTUs: %d, %d", updated.From.MTU, updated.To.MTU)
	}
	if updated.From.Cost != 80 {
		t.Errorf("Unexpected updated From.Cost: %d (expected 80)", updated.From.Cost)
	}
	if updated.From.Fwmark != "0x1234" {
		t.Errorf("Unexpected updated From.Fwmark: %q (expected 0x1234)", updated.From.Fwmark)
	}
	if updated.From.Preference == nil || *updated.From.Preference != 220 {
		t.Errorf("Unexpected updated From.Preference: %v (expected 220)", updated.From.Preference)
	}
	if updated.From.Mark != "0x9999" {
		t.Errorf("Unexpected updated From.Mark: %q (expected 0x9999)", updated.From.Mark)
	}
}

func TestUpdateNodePositionAPI(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	reqLogin := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	wLogin := httptest.NewRecorder()
	srv.router.ServeHTTP(wLogin, reqLogin)
	cookie := wLogin.Result().Cookies()[0]

	// Add node
	node := config.Node{
		Name:      "test-pos",
		Host:      "192.168.1.50",
		IP:        "192.168.100.50",
		Interface: "lo",
		ASN:       4224420050,
	}
	bodyNode, _ := json.Marshal(node)
	reqNode := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(bodyNode))
	reqNode.AddCookie(cookie)
	wNode := httptest.NewRecorder()
	srv.router.ServeHTTP(wNode, reqNode)
	if wNode.Code != http.StatusCreated {
		t.Fatalf("AddNode failed: %d %s", wNode.Code, wNode.Body.String())
	}

	// Update position via PUT /api/nodes/test-pos/position
	posBody, _ := json.Marshal(map[string]float64{"x": 620.0, "y": 380.5})
	reqPos := httptest.NewRequest("PUT", "/api/nodes/test-pos/position", bytes.NewReader(posBody))
	reqPos.AddCookie(cookie)
	wPos := httptest.NewRecorder()
	srv.router.ServeHTTP(wPos, reqPos)
	if wPos.Code != http.StatusOK {
		t.Fatalf("UpdateNodePosition PUT failed: %d %s", wPos.Code, wPos.Body.String())
	}

	// Get nodes and check coordinates
	reqGet := httptest.NewRequest("GET", "/api/nodes", nil)
	reqGet.AddCookie(cookie)
	wGet := httptest.NewRecorder()
	srv.router.ServeHTTP(wGet, reqGet)
	if wGet.Code != http.StatusOK {
		t.Fatalf("GetNodes failed: %d %s", wGet.Code, wGet.Body.String())
	}

	var nodes []config.Node
	if err := json.Unmarshal(wGet.Body.Bytes(), &nodes); err != nil {
		t.Fatalf("Failed to decode nodes: %v", err)
	}
	if len(nodes) != 1 {
		t.Fatalf("Expected 1 node, got %d", len(nodes))
	}
	if nodes[0].X == nil || *nodes[0].X != 620.0 || nodes[0].Y == nil || *nodes[0].Y != 380.5 {
		t.Fatalf("Expected X=620.0, Y=380.5, got X=%v, Y=%v", nodes[0].X, nodes[0].Y)
	}

	// Also test PATCH /api/nodes/test-pos/position
	patchBody, _ := json.Marshal(map[string]float64{"x": 700.0, "y": 400.0})
	reqPatch := httptest.NewRequest("PATCH", "/api/nodes/test-pos/position", bytes.NewReader(patchBody))
	reqPatch.AddCookie(cookie)
	wPatch := httptest.NewRecorder()
	srv.router.ServeHTTP(wPatch, reqPatch)
	if wPatch.Code != http.StatusOK {
		t.Fatalf("UpdateNodePosition PATCH failed: %d %s", wPatch.Code, wPatch.Body.String())
	}

	reqGet2 := httptest.NewRequest("GET", "/api/nodes", nil)
	reqGet2.AddCookie(cookie)
	wGet2 := httptest.NewRecorder()
	srv.router.ServeHTTP(wGet2, reqGet2)
	nodes = nil
	_ = json.Unmarshal(wGet2.Body.Bytes(), &nodes)
	if nodes[0].X == nil || *nodes[0].X != 700.0 || nodes[0].Y == nil || *nodes[0].Y != 400.0 {
		t.Fatalf("Expected X=700.0, Y=400.0, got X=%v, Y=%v", nodes[0].X, nodes[0].Y)
	}
}

func TestSyncMeshEmptyGraph(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Login failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// 1. Test GET /api/sync/preview with empty graph
	reqPreview := httptest.NewRequest("GET", "/api/sync/preview", nil)
	reqPreview.AddCookie(cookie)
	wPreview := httptest.NewRecorder()
	srv.router.ServeHTTP(wPreview, reqPreview)

	if wPreview.Code != http.StatusOK {
		t.Fatalf("Sync preview failed: %d %s", wPreview.Code, wPreview.Body.String())
	}
	if strings.TrimSpace(wPreview.Body.String()) != "[]" {
		t.Fatalf("Expected [] from sync preview on empty graph, got: %s", wPreview.Body.String())
	}

	// 2. Test POST /api/sync with empty graph
	reqSync := httptest.NewRequest("POST", "/api/sync", nil)
	reqSync.AddCookie(cookie)
	wSync := httptest.NewRecorder()
	srv.router.ServeHTTP(wSync, reqSync)

	if wSync.Code != http.StatusOK {
		t.Fatalf("Sync execute failed: %d %s", wSync.Code, wSync.Body.String())
	}
	if strings.TrimSpace(wSync.Body.String()) != "[]" {
		t.Fatalf("Expected [] from sync execute on empty graph, got: %s", wSync.Body.String())
	}

	// 3. Test POST /api/sync?force=true with empty graph
	reqSyncForce := httptest.NewRequest("POST", "/api/sync?force=true", nil)
	reqSyncForce.AddCookie(cookie)
	wSyncForce := httptest.NewRecorder()
	srv.router.ServeHTTP(wSyncForce, reqSyncForce)

	if wSyncForce.Code != http.StatusOK {
		t.Fatalf("Sync force failed: %d %s", wSyncForce.Code, wSyncForce.Body.String())
	}

	// 3b. Test GET /api/sync/preview?node=node-1
	reqPreviewNode := httptest.NewRequest("GET", "/api/sync/preview?node=node-1", nil)
	reqPreviewNode.AddCookie(cookie)
	wPreviewNode := httptest.NewRecorder()
	srv.router.ServeHTTP(wPreviewNode, reqPreviewNode)
	if wPreviewNode.Code != http.StatusOK {
		t.Fatalf("Sync preview with node failed: %d %s", wPreviewNode.Code, wPreviewNode.Body.String())
	}

	// 3c. Test POST /api/sync?node=node-1
	reqSyncNode := httptest.NewRequest("POST", "/api/sync?node=node-1", nil)
	reqSyncNode.AddCookie(cookie)
	wSyncNode := httptest.NewRecorder()
	srv.router.ServeHTTP(wSyncNode, reqSyncNode)
	if wSyncNode.Code != http.StatusOK {
		t.Fatalf("Sync execute with node failed: %d %s", wSyncNode.Code, wSyncNode.Body.String())
	}

	// 4. Test GET /api/state
	reqState := httptest.NewRequest("GET", "/api/state", nil)
	reqState.AddCookie(cookie)
	wState := httptest.NewRecorder()
	srv.router.ServeHTTP(wState, reqState)

	if wState.Code != http.StatusOK {
		t.Fatalf("Get state failed: %d %s", wState.Code, wState.Body.String())
	}

	// 5. Test POST /api/state/update
	reqStateUpdate := httptest.NewRequest("POST", "/api/state/update", nil)
	reqStateUpdate.AddCookie(cookie)
	wStateUpdate := httptest.NewRecorder()
	srv.router.ServeHTTP(wStateUpdate, reqStateUpdate)

	if wStateUpdate.Code != http.StatusOK {
		t.Fatalf("Update state failed: %d %s", wStateUpdate.Code, wStateUpdate.Body.String())
	}
}

func TestCreateMeshLinksAPI(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	reqLogin := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	wLogin := httptest.NewRecorder()
	srv.router.ServeHTTP(wLogin, reqLogin)
	cookie := wLogin.Result().Cookies()[0]

	// Add 3 nodes
	nodes := []config.Node{
		{Name: "n1", Host: "10.0.0.1", IP: "192.168.100.1", Interface: "lo", ASN: 4224420001, Tags: []string{"zone1"}},
		{Name: "n2", Host: "10.0.0.2", IP: "192.168.100.2", Interface: "lo", ASN: 4224420002, Tags: []string{"zone1"}},
		{Name: "n3", Host: "10.0.0.3", IP: "192.168.100.3", Interface: "lo", ASN: 4224420003, Tags: []string{"zone2"}},
	}
	for _, n := range nodes {
		b, _ := json.Marshal(n)
		req := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(b))
		req.AddCookie(cookie)
		w := httptest.NewRecorder()
		srv.router.ServeHTTP(w, req)
		if w.Code != http.StatusCreated {
			t.Fatalf("AddNode failed: %d %s", w.Code, w.Body.String())
		}
	}

	// Create mesh for subset ["n1", "n2"]
	meshBody, _ := json.Marshal(map[string]any{"nodes": []string{"n1", "n2"}})
	reqMesh := httptest.NewRequest("POST", "/api/links/mesh", bytes.NewReader(meshBody))
	reqMesh.AddCookie(cookie)
	wMesh := httptest.NewRecorder()
	srv.router.ServeHTTP(wMesh, reqMesh)

	if wMesh.Code != http.StatusCreated {
		t.Fatalf("CreateMesh failed: %d %s", wMesh.Code, wMesh.Body.String())
	}

	var createdLinks []*config.Link
	if err := json.Unmarshal(wMesh.Body.Bytes(), &createdLinks); err != nil {
		t.Fatalf("Unmarshal created links failed: %v", err)
	}
	if len(createdLinks) != 1 {
		t.Fatalf("Expected 1 link created between n1 and n2, got %d", len(createdLinks))
	}

	// Now create mesh for all nodes
	reqMeshAll := httptest.NewRequest("POST", "/api/links/mesh", bytes.NewReader([]byte("{}")))
	reqMeshAll.AddCookie(cookie)
	wMeshAll := httptest.NewRecorder()
	srv.router.ServeHTTP(wMeshAll, reqMeshAll)

	if wMeshAll.Code != http.StatusCreated {
		t.Fatalf("CreateMeshAll failed: %d %s", wMeshAll.Code, wMeshAll.Body.String())
	}

	var createdLinksAll []*config.Link
	if err := json.Unmarshal(wMeshAll.Body.Bytes(), &createdLinksAll); err != nil {
		t.Fatalf("Unmarshal created links all failed: %v", err)
	}
	if len(createdLinksAll) != 2 {
		t.Fatalf("Expected 2 additional links created for full mesh of 3, got %d", len(createdLinksAll))
	}
}

func TestGetNodeBirdConfigAPI(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	cookie := w.Result().Cookies()[0]

	// Add node
	node := config.Node{
		Name:      "gateway1",
		Host:      "192.168.1.1",
		IP:        "192.168.50.100",
		Interface: "lo",
		ASN:       4224420001,
		StaticRoutes: []string{
			"192.168.50.0/24",
		},
		Routes: []config.KernelRouteRule{
			{
				Table:    100,
				Prefixes: []string{"10.0.0.0/8+"},
			},
		},
	}
	bodyNode, _ := json.Marshal(node)
	reqNode := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(bodyNode))
	reqNode.AddCookie(cookie)
	wNode := httptest.NewRecorder()
	srv.router.ServeHTTP(wNode, reqNode)
	if wNode.Code != http.StatusCreated {
		t.Fatalf("AddNode failed: %d %s", wNode.Code, wNode.Body.String())
	}

	// 1. Test JSON response
	reqBird := httptest.NewRequest("GET", "/api/nodes/gateway1/bird", nil)
	reqBird.AddCookie(cookie)
	wBird := httptest.NewRecorder()
	srv.router.ServeHTTP(wBird, reqBird)

	if wBird.Code != http.StatusOK {
		t.Fatalf("GetBirdConfig failed: %d %s", wBird.Code, wBird.Body.String())
	}
	var res map[string]any
	if err := json.Unmarshal(wBird.Body.Bytes(), &res); err != nil {
		t.Fatalf("Failed to parse JSON response: %v", err)
	}
	confStr, ok := res["config"].(string)
	if !ok || !strings.Contains(confStr, "define SELF_IP = 192.168.50.100;") {
		t.Fatalf("Unexpected bird config content: %v", res)
	}

	// 2. Test raw text response
	reqBirdRaw := httptest.NewRequest("GET", "/api/nodes/gateway1/bird?raw=true", nil)
	reqBirdRaw.AddCookie(cookie)
	wBirdRaw := httptest.NewRecorder()
	srv.router.ServeHTTP(wBirdRaw, reqBirdRaw)

	if wBirdRaw.Code != http.StatusOK {
		t.Fatalf("GetBirdConfig raw failed: %d %s", wBirdRaw.Code, wBirdRaw.Body.String())
	}
	if !strings.Contains(wBirdRaw.Body.String(), "define SELF_AS = 4224420001;") {
		t.Fatalf("Expected raw bird config with SELF_AS, got:\n%s", wBirdRaw.Body.String())
	}
}

func TestTasksAPI(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	cookie := w.Result().Cookies()[0]

	// 1. GET /api/tasks
	reqTasks := httptest.NewRequest("GET", "/api/tasks", nil)
	reqTasks.AddCookie(cookie)
	wTasks := httptest.NewRecorder()
	srv.router.ServeHTTP(wTasks, reqTasks)

	if wTasks.Code != http.StatusOK {
		t.Fatalf("GetTasks failed: %d %s", wTasks.Code, wTasks.Body.String())
	}

	var taskList []map[string]any
	if err := json.Unmarshal(wTasks.Body.Bytes(), &taskList); err != nil {
		t.Fatalf("Failed to parse tasks response: %v", err)
	}

	if len(taskList) < 5 {
		t.Fatalf("Expected at least 5 tasks, got %d", len(taskList))
	}

	// 2. Test unknown task status
	reqBadTask := httptest.NewRequest("POST", "/api/tasks/unknown_task_123/status", nil)
	reqBadTask.AddCookie(cookie)
	wBadTask := httptest.NewRecorder()
	srv.router.ServeHTTP(wBadTask, reqBadTask)

	if wBadTask.Code != http.StatusBadRequest {
		t.Fatalf("Expected 400 for unknown task, got %d", wBadTask.Code)
	}

	// 3. GET /api/tasks/config_network/source
	reqSource := httptest.NewRequest("GET", "/api/tasks/config_network/source", nil)
	reqSource.AddCookie(cookie)
	wSource := httptest.NewRecorder()
	srv.router.ServeHTTP(wSource, reqSource)

	if wSource.Code != http.StatusOK {
		t.Fatalf("GetTaskSource failed: %d %s", wSource.Code, wSource.Body.String())
	}

	var sourceFiles []map[string]any
	if err := json.Unmarshal(wSource.Body.Bytes(), &sourceFiles); err != nil {
		t.Fatalf("Failed to parse task source response: %v", err)
	}
	if len(sourceFiles) < 3 {
		t.Fatalf("Expected at least 3 source files, got %d", len(sourceFiles))
	}

	// 4. Test unknown task source
	reqBadSource := httptest.NewRequest("GET", "/api/tasks/unknown_task_123/source", nil)
	reqBadSource.AddCookie(cookie)
	wBadSource := httptest.NewRecorder()
	srv.router.ServeHTTP(wBadSource, reqBadSource)

	if wBadSource.Code != http.StatusBadRequest {
		t.Fatalf("Expected 400 for unknown task source, got %d", wBadSource.Code)
	}
}

func TestNetworkSettingsAndExternalPeeringAPI(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	cookie := w.Result().Cookies()[0]

	// 1. GET /api/settings/network (initially empty)
	reqGetSettings := httptest.NewRequest("GET", "/api/settings/network", nil)
	reqGetSettings.AddCookie(cookie)
	wGetSettings := httptest.NewRecorder()
	srv.router.ServeHTTP(wGetSettings, reqGetSettings)
	if wGetSettings.Code != http.StatusOK {
		t.Fatalf("GetNetworkSettings failed: %d %s", wGetSettings.Code, wGetSettings.Body.String())
	}
	var initialSettings config.NetworkSettings
	_ = json.Unmarshal(wGetSettings.Body.Bytes(), &initialSettings)
	if initialSettings.GetName() != "Easy42" {
		t.Errorf("Expected initial network name 'Easy42', got '%s'", initialSettings.GetName())
	}

	// 2. PUT /api/settings/network
	settingsUpdate := config.NetworkSettings{
		Name:                   "DN42-TestNet",
		PublicASN:              4242421234,
		Prefixes:               []string{"172.20.10.0/24", "172.20.0.0/14{21,29}"},
		DisallowedDN42Networks: []string{"fd42:1234:5678::/48", "172.20.99.0/24"},
		FlapAlertedAddress:     "fd42:a159:f9f0:8000::c8",
		FlapAlertedPort:        1790,
		FlapAlertedASN:         4224420000,
	}
	bodyPutSettings, _ := json.Marshal(settingsUpdate)
	reqPutSettings := httptest.NewRequest("PUT", "/api/settings/network", bytes.NewReader(bodyPutSettings))
	reqPutSettings.AddCookie(cookie)
	wPutSettings := httptest.NewRecorder()
	srv.router.ServeHTTP(wPutSettings, reqPutSettings)
	if wPutSettings.Code != http.StatusOK {
		t.Fatalf("PutNetworkSettings failed: %d %s", wPutSettings.Code, wPutSettings.Body.String())
	}

	var savedSettings config.NetworkSettings
	_ = json.Unmarshal(wPutSettings.Body.Bytes(), &savedSettings)
	if savedSettings.Name != "DN42-TestNet" {
		t.Errorf("Expected Name 'DN42-TestNet', got '%s'", savedSettings.Name)
	}
	if savedSettings.PublicASN != 4242421234 {
		t.Errorf("Expected PublicASN 4242421234, got %d", savedSettings.PublicASN)
	}
	if len(savedSettings.DisallowedDN42Networks) != 2 || savedSettings.DisallowedDN42Networks[0] != "fd42:1234:5678::/48" {
		t.Errorf("Expected DisallowedDN42Networks [fd42:1234:5678::/48, 172.20.99.0/24], got %v", savedSettings.DisallowedDN42Networks)
	}
	if savedSettings.GetFlapAlertedAddress() != "fd42:a159:f9f0:8000::c8" {
		t.Errorf("Expected FlapAlertedAddress fd42:a159:f9f0:8000::c8, got %s", savedSettings.GetFlapAlertedAddress())
	}
	if savedSettings.GetFlapAlertedPort() != 1790 {
		t.Errorf("Expected FlapAlertedPort 1790, got %d", savedSettings.GetFlapAlertedPort())
	}
	if savedSettings.GetFlapAlertedASN() != 4224420000 {
		t.Errorf("Expected FlapAlertedASN 4224420000, got %d", savedSettings.GetFlapAlertedASN())
	}

	// Verify that built-in dn42 policy automatically inherits DisallowedDstCIDRs & DisallowedSrcCIDRs
	policies := srv.mgr.GetNetworkPolicies()
	var dn42Policy *config.NetworkPolicy
	for i := range policies {
		if policies[i].ID == config.PolicyDN42 {
			dn42Policy = &policies[i]
			break
		}
	}
	if dn42Policy == nil {
		t.Fatalf("built-in dn42 policy not found")
	}
	if len(dn42Policy.DisallowedDstCIDRs) != 2 || dn42Policy.DisallowedDstCIDRs[0] != "fd42:1234:5678::/48" {
		t.Errorf("Expected dn42 policy DisallowedDstCIDRs to inherit global setting, got %v", dn42Policy.DisallowedDstCIDRs)
	}
	if len(dn42Policy.DisallowedSrcCIDRs) != 2 || dn42Policy.DisallowedSrcCIDRs[0] != "fd42:1234:5678::/48" {
		t.Errorf("Expected dn42 policy DisallowedSrcCIDRs to inherit global setting, got %v", dn42Policy.DisallowedSrcCIDRs)
	}

	// 3. Add Managed Node via POST /api/nodes
	nodeManaged := config.Node{
		Name:      "r1",
		Host:      "10.0.0.1",
		IP:        "192.168.100.1",
		Interface: "lo",
		ASN:       4224420001,
	}
	bodyMNode, _ := json.Marshal(nodeManaged)
	reqMNode := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(bodyMNode))
	reqMNode.AddCookie(cookie)
	wMNode := httptest.NewRecorder()
	srv.router.ServeHTTP(wMNode, reqMNode)
	if wMNode.Code != http.StatusCreated {
		t.Fatalf("Add managed node failed: %d %s", wMNode.Code, wMNode.Body.String())
	}

	// 4. Add External Node via POST /api/nodes (no host, no ip)
	nodeExt := config.Node{
		Name:        "extpeer",
		IsExternal:  true,
		ASN:         4242429999,
		Description: "External Peer Router",
	}
	bodyExtNode, _ := json.Marshal(nodeExt)
	reqExtNode := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(bodyExtNode))
	reqExtNode.AddCookie(cookie)
	wExtNode := httptest.NewRecorder()
	srv.router.ServeHTTP(wExtNode, reqExtNode)
	if wExtNode.Code != http.StatusCreated {
		t.Fatalf("Add external node failed: %d %s", wExtNode.Code, wExtNode.Body.String())
	}

	// 5. Add Link between r1 and extpeer with custom ends
	addLinkReq := map[string]any{
		"from_node": "r1",
		"to_node":   "extpeer",
		"from": map[string]any{
			"name":        "r1",
			"listen_port": 51820,
			"address":     "fe80::1001/64",
		},
		"to": map[string]any{
			"name":       "extpeer",
			"endpoint":   "peer.dn42.net:51820",
			"address":    "fe80::9999/64",
			"public_key": "dGhpcy1pcy1hLXRlc3QtcHVibGljLWtleS0xMjM0NQ==",
		},
	}
	bodyLink, _ := json.Marshal(addLinkReq)
	reqLink := httptest.NewRequest("POST", "/api/links", bytes.NewReader(bodyLink))
	reqLink.AddCookie(cookie)
	wLink := httptest.NewRecorder()
	srv.router.ServeHTTP(wLink, reqLink)
	if wLink.Code != http.StatusCreated {
		t.Fatalf("AddLinkAdvanced failed: %d %s", wLink.Code, wLink.Body.String())
	}

	// 6. Test GET BIRD config via /api/nodes/r1/bird
	reqBird := httptest.NewRequest("GET", "/api/nodes/r1/bird", nil)
	reqBird.AddCookie(cookie)
	wBird := httptest.NewRecorder()
	srv.router.ServeHTTP(wBird, reqBird)
	if wBird.Code != http.StatusOK {
		t.Fatalf("GetNodeBirdConfig failed: %d %s", wBird.Code, wBird.Body.String())
	}
	if !strings.Contains(wBird.Body.String(), "confederation CONFED_AS;") {
		t.Errorf("Expected confederation CONFED_AS in bird config: %s", wBird.Body.String())
	}
}

func TestRenameNodeAPI(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-srv-rename-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to initialize store: %v", err)
	}

	mgr := engine.NewManager(store)
	srv := New(Config{
		ListenAddr: "127.0.0.1:0",
		Manager:    mgr,
	})

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": pass})
	reqLogin := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	wLogin := httptest.NewRecorder()
	srv.router.ServeHTTP(wLogin, reqLogin)
	cookie := wLogin.Result().Cookies()[0]

	// Add node1 and node2
	node1 := config.Node{
		Name:      "test-orig",
		Host:      "192.168.1.100",
		IP:        "192.168.100.100",
		Interface: "lo",
		ASN:       4224420100,
	}
	b1, _ := json.Marshal(node1)
	req1 := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(b1))
	req1.AddCookie(cookie)
	w1 := httptest.NewRecorder()
	srv.router.ServeHTTP(w1, req1)
	if w1.Code != http.StatusCreated {
		t.Fatalf("AddNode 1 failed: %d %s", w1.Code, w1.Body.String())
	}

	node2 := config.Node{
		Name:      "other-node",
		Host:      "192.168.1.101",
		IP:        "192.168.100.101",
		Interface: "lo",
		ASN:       4224420101,
	}
	b2, _ := json.Marshal(node2)
	req2 := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(b2))
	req2.AddCookie(cookie)
	w2 := httptest.NewRecorder()
	srv.router.ServeHTTP(w2, req2)
	if w2.Code != http.StatusCreated {
		t.Fatalf("AddNode 2 failed: %d %s", w2.Code, w2.Body.String())
	}

	// 1. Rename nonexistent node -> 404
	renameBody, _ := json.Marshal(map[string]string{"new_name": "any-name"})
	reqNonExistent := httptest.NewRequest("POST", "/api/nodes/doesnotexist/rename", bytes.NewReader(renameBody))
	reqNonExistent.AddCookie(cookie)
	wNonExistent := httptest.NewRecorder()
	srv.router.ServeHTTP(wNonExistent, reqNonExistent)
	if wNonExistent.Code != http.StatusNotFound {
		t.Errorf("Expected 404 for nonexistent node, got %d", wNonExistent.Code)
	}

	// 2. Rename to already existing name -> 400
	dupBody, _ := json.Marshal(map[string]string{"new_name": "other-node"})
	reqDup := httptest.NewRequest("POST", "/api/nodes/test-orig/rename", bytes.NewReader(dupBody))
	reqDup.AddCookie(cookie)
	wDup := httptest.NewRecorder()
	srv.router.ServeHTTP(wDup, reqDup)
	if wDup.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 for duplicate name, got %d: %s", wDup.Code, wDup.Body.String())
	}

	// 3. Rename with empty name -> 400
	emptyBody, _ := json.Marshal(map[string]string{"new_name": ""})
	reqEmpty := httptest.NewRequest("POST", "/api/nodes/test-orig/rename", bytes.NewReader(emptyBody))
	reqEmpty.AddCookie(cookie)
	wEmpty := httptest.NewRecorder()
	srv.router.ServeHTTP(wEmpty, reqEmpty)
	if wEmpty.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 for empty name, got %d", wEmpty.Code)
	}

	// 4. Successful rename via POST -> 200
	goodBody, _ := json.Marshal(map[string]string{"new_name": "test-ren"})
	reqGood := httptest.NewRequest("POST", "/api/nodes/test-orig/rename", bytes.NewReader(goodBody))
	reqGood.AddCookie(cookie)
	wGood := httptest.NewRecorder()
	srv.router.ServeHTTP(wGood, reqGood)
	if wGood.Code != http.StatusOK {
		t.Fatalf("Rename POST failed: %d %s", wGood.Code, wGood.Body.String())
	}

	var renNode config.Node
	if err := json.Unmarshal(wGood.Body.Bytes(), &renNode); err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}
	if renNode.Name != "test-ren" {
		t.Errorf("Expected node name 'test-ren', got %q", renNode.Name)
	}

	// 5. Successful rename via PUT
	putBody, _ := json.Marshal(map[string]string{"new_name": "test-final"})
	reqPut := httptest.NewRequest("PUT", "/api/nodes/test-ren/rename", bytes.NewReader(putBody))
	reqPut.AddCookie(cookie)
	wPut := httptest.NewRecorder()
	srv.router.ServeHTTP(wPut, reqPut)
	if wPut.Code != http.StatusOK {
		t.Fatalf("Rename PUT failed: %d %s", wPut.Code, wPut.Body.String())
	}
}

func TestNetworkPoliciesAPI(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	cookie := w.Result().Cookies()[0]

	// 1. GET /api/network-policies (initially 4 built-in policies)
	reqGet := httptest.NewRequest("GET", "/api/network-policies", nil)
	reqGet.AddCookie(cookie)
	wGet := httptest.NewRecorder()
	srv.router.ServeHTTP(wGet, reqGet)
	if wGet.Code != http.StatusOK {
		t.Fatalf("Get policies failed: %d %s", wGet.Code, wGet.Body.String())
	}
	var policies []config.NetworkPolicy
	_ = json.Unmarshal(wGet.Body.Bytes(), &policies)
	if len(policies) != 4 {
		t.Fatalf("Expected 4 initial policies, got %d", len(policies))
	}

	// 2. POST /api/network-policies with reserved ID -> 400
	reservedBody, _ := json.Marshal(config.NetworkPolicy{ID: "default", Name: "Hacked Default"})
	reqReserved := httptest.NewRequest("POST", "/api/network-policies", bytes.NewReader(reservedBody))
	reqReserved.AddCookie(cookie)
	wReserved := httptest.NewRecorder()
	srv.router.ServeHTTP(wReserved, reqReserved)
	if wReserved.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 for reserved ID, got %d", wReserved.Code)
	}

	// 3. POST /api/network-policies with custom policy -> 201
	custPref := 140
	customPol := config.NetworkPolicy{
		ID:              "guest-net",
		Name:            "Guest Network",
		Description:     "Guest DMZ",
		AllowedDstCIDRs: []string{"172.20.10.0/24"},
		FilterForward:   true,
		Fwmark:          "51820",
		Preference:      &custPref,
		Mark:            "0x1234",
		BlockIngressNew: "forward",
	}
	customBody, _ := json.Marshal(customPol)
	reqCustom := httptest.NewRequest("POST", "/api/network-policies", bytes.NewReader(customBody))
	reqCustom.AddCookie(cookie)
	wCustom := httptest.NewRecorder()
	srv.router.ServeHTTP(wCustom, reqCustom)
	if wCustom.Code != http.StatusCreated {
		t.Fatalf("Create policy failed: %d %s", wCustom.Code, wCustom.Body.String())
	}

	// 4. GET /api/network-policies/guest-net -> 200
	reqGetSingle := httptest.NewRequest("GET", "/api/network-policies/guest-net", nil)
	reqGetSingle.AddCookie(cookie)
	wGetSingle := httptest.NewRecorder()
	srv.router.ServeHTTP(wGetSingle, reqGetSingle)
	if wGetSingle.Code != http.StatusOK {
		t.Fatalf("Get policy failed: %d %s", wGetSingle.Code, wGetSingle.Body.String())
	}
	var fetchedPol config.NetworkPolicy
	_ = json.Unmarshal(wGetSingle.Body.Bytes(), &fetchedPol)
	if fetchedPol.Fwmark != "51820" || fetchedPol.Preference == nil || *fetchedPol.Preference != 140 || fetchedPol.Mark != "0x1234" || fetchedPol.BlockIngressNew != "forward" {
		t.Errorf("Unexpected fetched policy: fwmark=%q, preference=%v, mark=%q, block_ingress_new=%q", fetchedPol.Fwmark, fetchedPol.Preference, fetchedPol.Mark, fetchedPol.BlockIngressNew)
	}

	// 5. PUT /api/network-policies/guest-net -> 200
	updPref := 160
	updatePol := config.NetworkPolicy{
		Name:            "Updated Guest Network",
		AllowedDstCIDRs: []string{"172.20.15.0/24"},
		Fwmark:          "0xca64",
		Preference:      &updPref,
		Mark:            "0x5678",
		BlockIngressNew: "all",
	}
	updateBody, _ := json.Marshal(updatePol)
	reqUpdate := httptest.NewRequest("PUT", "/api/network-policies/guest-net", bytes.NewReader(updateBody))
	reqUpdate.AddCookie(cookie)
	wUpdate := httptest.NewRecorder()
	srv.router.ServeHTTP(wUpdate, reqUpdate)
	if wUpdate.Code != http.StatusOK {
		t.Fatalf("Update policy failed: %d %s", wUpdate.Code, wUpdate.Body.String())
	}
	var updatedPol config.NetworkPolicy
	_ = json.Unmarshal(wUpdate.Body.Bytes(), &updatedPol)
	if updatedPol.Mark != "0x5678" || updatedPol.BlockIngressNew != "all" {
		t.Errorf("Unexpected updated policy mark=%q, block_ingress_new=%q", updatedPol.Mark, updatedPol.BlockIngressNew)
	}

	// 6. PUT /api/network-policies/default -> 400 (cannot edit built-in)
	reqUpdateDef := httptest.NewRequest("PUT", "/api/network-policies/default", bytes.NewReader(updateBody))
	reqUpdateDef.AddCookie(cookie)
	wUpdateDef := httptest.NewRecorder()
	srv.router.ServeHTTP(wUpdateDef, reqUpdateDef)
	if wUpdateDef.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 when updating built-in policy, got %d", wUpdateDef.Code)
	}

	// 7. DELETE /api/network-policies/dn42 -> 400 (cannot delete built-in)
	reqDelBuiltin := httptest.NewRequest("DELETE", "/api/network-policies/dn42", nil)
	reqDelBuiltin.AddCookie(cookie)
	wDelBuiltin := httptest.NewRecorder()
	srv.router.ServeHTTP(wDelBuiltin, reqDelBuiltin)
	if wDelBuiltin.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 when deleting built-in policy, got %d", wDelBuiltin.Code)
	}

	// 8. DELETE /api/network-policies/guest-net -> 200
	reqDel := httptest.NewRequest("DELETE", "/api/network-policies/guest-net", nil)
	reqDel.AddCookie(cookie)
	wDel := httptest.NewRecorder()
	srv.router.ServeHTTP(wDel, reqDel)
	if wDel.Code != http.StatusOK {
		t.Fatalf("Delete policy failed: %d %s", wDel.Code, wDel.Body.String())
	}

	// 9. GET /api/network-policies/guest-net -> 404
	reqGetDeleted := httptest.NewRequest("GET", "/api/network-policies/guest-net", nil)
	reqGetDeleted.AddCookie(cookie)
	wGetDeleted := httptest.NewRecorder()
	srv.router.ServeHTTP(wGetDeleted, reqGetDeleted)
	if wGetDeleted.Code != http.StatusNotFound {
		t.Errorf("Expected 404 for deleted policy, got %d", wGetDeleted.Code)
	}
}

func TestUpdateStateSpecifiedNodeAndObservability(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	reqLogin := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	wLogin := httptest.NewRecorder()
	srv.router.ServeHTTP(wLogin, reqLogin)
	cookie := wLogin.Result().Cookies()[0]

	// Add 2 nodes: node1 (offline host) and extNode (external)
	n1 := config.Node{Name: "offnode", Host: "127.0.0.1:59999", IP: "172.20.1.1", Interface: "eth0", ASN: 4224420001}
	b1, _ := json.Marshal(n1)
	req1 := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(b1))
	req1.AddCookie(cookie)
	w1 := httptest.NewRecorder()
	srv.router.ServeHTTP(w1, req1)
	if w1.Code != http.StatusCreated {
		t.Fatalf("AddNode 1 failed: %d %s", w1.Code, w1.Body.String())
	}

	n2 := config.Node{Name: "extnode", Host: "none", IP: "172.20.1.2", IsExternal: true, ASN: 4224420002}
	b2, _ := json.Marshal(n2)
	req2 := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(b2))
	req2.AddCookie(cookie)
	w2 := httptest.NewRecorder()
	srv.router.ServeHTTP(w2, req2)
	if w2.Code != http.StatusCreated {
		t.Fatalf("AddNode 2 failed: %d %s", w2.Code, w2.Body.String())
	}

	// 1. Test POST /api/nodes/extnode/state (specific external node state update)
	reqExtState := httptest.NewRequest("POST", "/api/nodes/extnode/state", nil)
	reqExtState.AddCookie(cookie)
	wExtState := httptest.NewRecorder()
	srv.router.ServeHTTP(wExtState, reqExtState)
	if wExtState.Code != http.StatusOK {
		t.Fatalf("Update specific node state failed: %d %s", wExtState.Code, wExtState.Body.String())
	}

	var extResp map[string]any
	if err := json.Unmarshal(wExtState.Body.Bytes(), &extResp); err != nil {
		t.Fatalf("Failed to parse json: %v", err)
	}
	if extResp["success"] != true {
		t.Errorf("Expected success true, got %v", extResp["success"])
	}

	// 2. Test POST /api/state/update?node=offnode (specific offline node state update)
	// It should complete quickly and report offnode in failed_nodes and warnings
	reqOfflineState := httptest.NewRequest("POST", "/api/state/update?node=offnode", nil)
	reqOfflineState.AddCookie(cookie)
	wOfflineState := httptest.NewRecorder()
	srv.router.ServeHTTP(wOfflineState, reqOfflineState)
	if wOfflineState.Code != http.StatusOK {
		t.Fatalf("Update offline node state failed: %d %s", wOfflineState.Code, wOfflineState.Body.String())
	}

	var offlineResp struct {
		Success     bool              `json:"success"`
		FailedNodes map[string]string `json:"failed_nodes"`
		Warnings    []string          `json:"warnings"`
	}
	if err := json.Unmarshal(wOfflineState.Body.Bytes(), &offlineResp); err != nil {
		t.Fatalf("Failed to parse json: %v", err)
	}
	if !offlineResp.Success {
		t.Errorf("Expected success true even with failed node warning")
	}
	if offlineResp.FailedNodes["offnode"] == "" {
		t.Errorf("Expected offnode to be listed in failed_nodes, got %+v", offlineResp.FailedNodes)
	}
	if len(offlineResp.Warnings) == 0 {
		t.Errorf("Expected warning for offnode connection failure")
	}

	// 3. Delete offnode
	reqDel := httptest.NewRequest("DELETE", "/api/nodes/offnode", nil)
	reqDel.AddCookie(cookie)
	wDel := httptest.NewRecorder()
	srv.router.ServeHTTP(wDel, reqDel)
	if wDel.Code != http.StatusOK {
		t.Fatalf("DeleteNode failed: %d %s", wDel.Code, wDel.Body.String())
	}

	// 4. Verify GET /api/nodes/status does not contain deleted node
	reqStatus := httptest.NewRequest("GET", "/api/nodes/status", nil)
	reqStatus.AddCookie(cookie)
	wStatus := httptest.NewRecorder()
	srv.router.ServeHTTP(wStatus, reqStatus)
	var statuses map[string]config.NodeStatus
	if err := json.Unmarshal(wStatus.Body.Bytes(), &statuses); err != nil {
		t.Fatalf("Failed to decode statuses: %v", err)
	}
	if _, exists := statuses["offnode"]; exists {
		t.Errorf("Deleted offnode still exists in /api/nodes/status")
	}

	// 5. Run full POST /api/state/update (like clicking Update State in UI)
	reqFullUpdate := httptest.NewRequest("POST", "/api/state/update", nil)
	reqFullUpdate.AddCookie(cookie)
	wFullUpdate := httptest.NewRecorder()
	srv.router.ServeHTTP(wFullUpdate, reqFullUpdate)
	if wFullUpdate.Code != http.StatusOK {
		t.Fatalf("Full UpdateState failed: %d %s", wFullUpdate.Code, wFullUpdate.Body.String())
	}

	var fullResp struct {
		Success     bool              `json:"success"`
		FailedNodes map[string]string `json:"failed_nodes"`
	}
	if err := json.Unmarshal(wFullUpdate.Body.Bytes(), &fullResp); err != nil {
		t.Fatalf("Failed to parse json: %v", err)
	}
	if len(fullResp.FailedNodes) != 0 {
		t.Errorf("Expected no failed nodes after deleting offnode, got %+v", fullResp.FailedNodes)
	}
}

func TestMultipleLinksAPI(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-srv-multilinks-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to initialize store: %v", err)
	}

	mgr := engine.NewManager(store)
	srv := New(Config{
		ListenAddr: "127.0.0.1:0",
		Manager:    mgr,
	})

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": pass})
	reqLogin := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	wLogin := httptest.NewRecorder()
	srv.router.ServeHTTP(wLogin, reqLogin)
	cookie := wLogin.Result().Cookies()[0]

	// Add node1 and node2
	node1 := config.Node{
		Name:      "test-n1",
		Host:      "192.168.1.10",
		IP:        "192.168.100.10",
		Interface: "lo",
		ASN:       4224420010,
	}
	node2 := config.Node{
		Name:      "test-n2",
		Host:      "192.168.1.20",
		IP:        "192.168.100.20",
		Interface: "lo",
		ASN:       4224420020,
	}
	bodyN1, _ := json.Marshal(node1)
	reqN1 := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(bodyN1))
	reqN1.AddCookie(cookie)
	wN1 := httptest.NewRecorder()
	srv.router.ServeHTTP(wN1, reqN1)
	if wN1.Code != http.StatusCreated {
		t.Fatalf("Add node1 failed: %d %s", wN1.Code, wN1.Body.String())
	}

	bodyN2, _ := json.Marshal(node2)
	reqN2 := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(bodyN2))
	reqN2.AddCookie(cookie)
	wN2 := httptest.NewRecorder()
	srv.router.ServeHTTP(wN2, reqN2)
	if wN2.Code != http.StatusCreated {
		t.Fatalf("Add node2 failed: %d %s", wN2.Code, wN2.Body.String())
	}

	// Create Link 1
	linkReq1, _ := json.Marshal(map[string]string{
		"from_node": "test-n1",
		"to_node":   "test-n2",
	})
	reqL1 := httptest.NewRequest("POST", "/api/links", bytes.NewReader(linkReq1))
	reqL1.AddCookie(cookie)
	wL1 := httptest.NewRecorder()
	srv.router.ServeHTTP(wL1, reqL1)
	if wL1.Code != http.StatusCreated {
		t.Fatalf("Create link 1 failed: %d %s", wL1.Code, wL1.Body.String())
	}
	var l1 config.Link
	_ = json.Unmarshal(wL1.Body.Bytes(), &l1)
	if l1.From.Interface != "wg42test-n2" || l1.To.Interface != "wg42test-n1" {
		t.Errorf("Link 1 interfaces unexpected: %s / %s", l1.From.Interface, l1.To.Interface)
	}

	// Create Link 2 between same nodes
	linkReq2, _ := json.Marshal(map[string]string{
		"from_node": "test-n1",
		"to_node":   "test-n2",
	})
	reqL2 := httptest.NewRequest("POST", "/api/links", bytes.NewReader(linkReq2))
	reqL2.AddCookie(cookie)
	wL2 := httptest.NewRecorder()
	srv.router.ServeHTTP(wL2, reqL2)
	if wL2.Code != http.StatusCreated {
		t.Fatalf("Create link 2 failed: %d %s", wL2.Code, wL2.Body.String())
	}
	var l2 config.Link
	_ = json.Unmarshal(wL2.Body.Bytes(), &l2)
	if l2.From.Interface != "wg42test-n21" || l2.To.Interface != "wg42test-n11" {
		t.Errorf("Link 2 interfaces unexpected: %s / %s", l2.From.Interface, l2.To.Interface)
	}
	if l2.From.ListenPort != l1.From.ListenPort+1 || l2.To.ListenPort != l1.To.ListenPort+1 {
		t.Errorf("Link 2 ports not incremented: l1=%d/%d, l2=%d/%d",
			l1.From.ListenPort, l1.To.ListenPort, l2.From.ListenPort, l2.To.ListenPort)
	}

	// Delete Link 2 specifically by interface
	delURL := fmt.Sprintf("/api/links?from=test-n1&to=test-n2&interface=%s", l2.From.Interface)
	reqDel := httptest.NewRequest("DELETE", delURL, nil)
	reqDel.AddCookie(cookie)
	wDel := httptest.NewRecorder()
	srv.router.ServeHTTP(wDel, reqDel)
	if wDel.Code != http.StatusOK {
		t.Fatalf("Delete link 2 failed: %d %s", wDel.Code, wDel.Body.String())
	}

	// Verify remaining links count is 1 and it is link 1
	reqLinks := httptest.NewRequest("GET", "/api/links", nil)
	reqLinks.AddCookie(cookie)
	wLinks := httptest.NewRecorder()
	srv.router.ServeHTTP(wLinks, reqLinks)
	var links []config.Link
	_ = json.Unmarshal(wLinks.Body.Bytes(), &links)
	if len(links) != 1 {
		t.Fatalf("Expected 1 remaining link, got %d", len(links))
	}
	if links[0].From.Interface != "wg42test-n2" {
		t.Errorf("Expected remaining link to be link 1, got interface %s", links[0].From.Interface)
	}
}

func TestBlocksPersistence(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// 1. Unauthenticated request to /api/blocks should fail
	reqUnauth := httptest.NewRequest("GET", "/api/blocks", nil)
	wUnauth := httptest.NewRecorder()
	srv.router.ServeHTTP(wUnauth, reqUnauth)
	if wUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("Expected 401 for unauthenticated GET /api/blocks, got %d", wUnauth.Code)
	}

	// 2. Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	reqLogin := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	wLogin := httptest.NewRecorder()
	srv.router.ServeHTTP(wLogin, reqLogin)
	if wLogin.Code != http.StatusOK {
		t.Fatalf("Login failed: %d %s", wLogin.Code, wLogin.Body.String())
	}
	cookie := wLogin.Result().Cookies()[0]

	// 3. Authenticated GET /api/blocks should return empty list initially
	reqGet := httptest.NewRequest("GET", "/api/blocks", nil)
	reqGet.AddCookie(cookie)
	wGet := httptest.NewRecorder()
	srv.router.ServeHTTP(wGet, reqGet)
	if wGet.Code != http.StatusOK {
		t.Fatalf("Expected 200 for GET /api/blocks, got %d: %s", wGet.Code, wGet.Body.String())
	}
	var blocks []config.Block
	if err := json.Unmarshal(wGet.Body.Bytes(), &blocks); err != nil {
		t.Fatalf("Failed to unmarshal blocks: %v", err)
	}
	if len(blocks) != 0 {
		t.Fatalf("Expected 0 blocks initially, got %d", len(blocks))
	}

	// 4. Add two nodes: nodeA and nodeB
	for i, name := range []string{"nodeA", "nodeB"} {
		nodeObj := config.Node{Name: name, Host: "10.0.0.1", IP: fmt.Sprintf("192.168.1.%d", i+1)}
		b, _ := json.Marshal(nodeObj)
		reqNode := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(b))
		reqNode.AddCookie(cookie)
		wNode := httptest.NewRecorder()
		srv.router.ServeHTTP(wNode, reqNode)
		if wNode.Code != http.StatusCreated {
			t.Fatalf("Failed to create node %s: %d %s", name, wNode.Code, wNode.Body.String())
		}
	}

	// 5. Update blocks via PUT /api/blocks
	testBlocks := []config.Block{
		{
			ID:     "block-core",
			Name:   "Core Mesh",
			Color:  "#6366F1",
			X:      100,
			Y:      150,
			Width:  500,
			Height: 300,
			Nodes:  []string{"nodeA", "nodeB"},
		},
		{
			ID:     "block-edge",
			Name:   "Edge Block",
			Color:  "#10B981",
			X:      700,
			Y:      150,
			Width:  400,
			Height: 250,
			Nodes:  []string{},
		},
	}
	putPayload, _ := json.Marshal(testBlocks)
	reqPut := httptest.NewRequest("PUT", "/api/blocks", bytes.NewReader(putPayload))
	reqPut.AddCookie(cookie)
	wPut := httptest.NewRecorder()
	srv.router.ServeHTTP(wPut, reqPut)
	if wPut.Code != http.StatusOK {
		t.Fatalf("Expected 200 for PUT /api/blocks, got %d: %s", wPut.Code, wPut.Body.String())
	}

	// 6. Verify GET returns updated blocks
	reqGet2 := httptest.NewRequest("GET", "/api/blocks", nil)
	reqGet2.AddCookie(cookie)
	wGet2 := httptest.NewRecorder()
	srv.router.ServeHTTP(wGet2, reqGet2)
	var gotBlocks []config.Block
	_ = json.Unmarshal(wGet2.Body.Bytes(), &gotBlocks)
	if len(gotBlocks) != 2 {
		t.Fatalf("Expected 2 blocks, got %d", len(gotBlocks))
	}
	if gotBlocks[0].ID != "block-core" || len(gotBlocks[0].Nodes) != 2 {
		t.Errorf("Unexpected block-core: %+v", gotBlocks[0])
	}

	// 7. Rename nodeA -> nodeA-renamed, verify block-core nodes updated
	renamePayload, _ := json.Marshal(map[string]string{"new_name": "nodeA-new"})
	reqRename := httptest.NewRequest("POST", "/api/nodes/nodeA/rename", bytes.NewReader(renamePayload))
	reqRename.AddCookie(cookie)
	wRename := httptest.NewRecorder()
	srv.router.ServeHTTP(wRename, reqRename)
	if wRename.Code != http.StatusOK {
		t.Fatalf("Rename failed: %d %s", wRename.Code, wRename.Body.String())
	}

	reqGet3 := httptest.NewRequest("GET", "/api/blocks", nil)
	reqGet3.AddCookie(cookie)
	wGet3 := httptest.NewRecorder()
	srv.router.ServeHTTP(wGet3, reqGet3)
	var gotBlocksRename []config.Block
	_ = json.Unmarshal(wGet3.Body.Bytes(), &gotBlocksRename)
	if len(gotBlocksRename[0].Nodes) != 2 || gotBlocksRename[0].Nodes[0] != "nodeA-new" {
		t.Errorf("Expected nodeA-new in block-core, got: %v", gotBlocksRename[0].Nodes)
	}

	// 8. Delete nodeB, verify block-core nodes updated
	reqDel := httptest.NewRequest("DELETE", "/api/nodes/nodeB", nil)
	reqDel.AddCookie(cookie)
	wDel := httptest.NewRecorder()
	srv.router.ServeHTTP(wDel, reqDel)
	if wDel.Code != http.StatusOK {
		t.Fatalf("Delete failed: %d %s", wDel.Code, wDel.Body.String())
	}

	reqGet4 := httptest.NewRequest("GET", "/api/blocks", nil)
	reqGet4.AddCookie(cookie)
	wGet4 := httptest.NewRecorder()
	srv.router.ServeHTTP(wGet4, reqGet4)
	var gotBlocksDel []config.Block
	_ = json.Unmarshal(wGet4.Body.Bytes(), &gotBlocksDel)
	if len(gotBlocksDel[0].Nodes) != 1 || gotBlocksDel[0].Nodes[0] != "nodeA-new" {
		t.Errorf("Expected only nodeA-new in block-core after deleting nodeB, got: %v", gotBlocksDel[0].Nodes)
	}

	// 9. Recreate server instance from same tempDir to verify config.json persistence on disk
	storeReload := config.NewStore(tempDir)
	mgrReload := engine.NewManager(storeReload)
	srvReload := New(Config{
		ListenAddr: "127.0.0.1:0",
		Manager:    mgrReload,
	})
	reqReload := httptest.NewRequest("GET", "/api/blocks", nil)
	reqReload.AddCookie(cookie)
	wReload := httptest.NewRecorder()
	srvReload.router.ServeHTTP(wReload, reqReload)
	if wReload.Code != http.StatusOK {
		t.Fatalf("Expected 200 on reloaded server, got %d", wReload.Code)
	}
	var gotBlocksReload []config.Block
	_ = json.Unmarshal(wReload.Body.Bytes(), &gotBlocksReload)
	if len(gotBlocksReload) != 2 {
		t.Fatalf("Expected 2 blocks on disk reload, got %d", len(gotBlocksReload))
	}
	if gotBlocksReload[0].ID != "block-core" || gotBlocksReload[0].Name != "Core Mesh" {
		t.Errorf("Unexpected reloaded block data: %+v", gotBlocksReload[0])
	}
}

func TestRoutingPolicyServerAPI(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login to get session cookie
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	reqLogin := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	wLogin := httptest.NewRecorder()
	srv.router.ServeHTTP(wLogin, reqLogin)
	if wLogin.Code != http.StatusOK {
		t.Fatalf("Login failed: %d", wLogin.Code)
	}
	cookie := wLogin.Result().Cookies()[0]

	// 1. Create custom NetworkPolicy with routing_policy
	polPayload := map[string]interface{}{
		"id":             "pol-custom-stub",
		"name":           "Custom Stub Policy",
		"routing_policy": "stub",
	}
	polBody, _ := json.Marshal(polPayload)
	reqPol := httptest.NewRequest("POST", "/api/network-policies", bytes.NewReader(polBody))
	reqPol.AddCookie(cookie)
	wPol := httptest.NewRecorder()
	srv.router.ServeHTTP(wPol, reqPol)
	if wPol.Code != http.StatusCreated {
		t.Fatalf("Create policy failed: %d %s", wPol.Code, wPol.Body.String())
	}

	var createdPol config.NetworkPolicy
	_ = json.Unmarshal(wPol.Body.Bytes(), &createdPol)
	if createdPol.RoutingPolicy != "stub" {
		t.Errorf("Expected policy RoutingPolicy 'stub', got %q", createdPol.RoutingPolicy)
	}

	// 2. Add two nodes
	n1Body, _ := json.Marshal(config.Node{Name: "n-rt1", Host: "h1", IP: "192.168.1.1", Interface: "eth0", ASN: 4224420001})
	reqN1 := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(n1Body))
	reqN1.AddCookie(cookie)
	wN1 := httptest.NewRecorder()
	srv.router.ServeHTTP(wN1, reqN1)
	if wN1.Code != http.StatusCreated {
		t.Fatalf("AddNode 1 failed: %d", wN1.Code)
	}

	n2Body, _ := json.Marshal(config.Node{Name: "n-rt2", Host: "h2", IP: "192.168.1.2", Interface: "eth0", ASN: 4224420002})
	reqN2 := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(n2Body))
	reqN2.AddCookie(cookie)
	wN2 := httptest.NewRecorder()
	srv.router.ServeHTTP(wN2, reqN2)
	if wN2.Code != http.StatusCreated {
		t.Fatalf("AddNode 2 failed: %d", wN2.Code)
	}

	// 3. Add link with from_routing_policy
	linkPayload := map[string]interface{}{
		"from_node":           "n-rt1",
		"to_node":             "n-rt2",
		"from_routing_policy": "stub",
	}
	linkBody, _ := json.Marshal(linkPayload)
	reqLink := httptest.NewRequest("POST", "/api/links", bytes.NewReader(linkBody))
	reqLink.AddCookie(cookie)
	wLink := httptest.NewRecorder()
	srv.router.ServeHTTP(wLink, reqLink)
	if wLink.Code != http.StatusCreated {
		t.Fatalf("AddLink failed: %d %s", wLink.Code, wLink.Body.String())
	}

	var createdLink config.Link
	_ = json.Unmarshal(wLink.Body.Bytes(), &createdLink)
	var end1 *config.LinkEnd
	if createdLink.From.Name == "n-rt1" {
		end1 = &createdLink.From
	} else {
		end1 = &createdLink.To
	}
	if end1.RoutingPolicy != "stub" {
		t.Errorf("Expected link end routing_policy 'stub', got %q", end1.RoutingPolicy)
	}

	// 4. Update link with from_routing_policy: receive_only
	updatePayload := map[string]interface{}{
		"from_node":           "n-rt1",
		"to_node":             "n-rt2",
		"from_routing_policy": "receive_only",
	}
	updateBody, _ := json.Marshal(updatePayload)
	reqUpdate := httptest.NewRequest("PUT", "/api/links", bytes.NewReader(updateBody))
	reqUpdate.AddCookie(cookie)
	wUpdate := httptest.NewRecorder()
	srv.router.ServeHTTP(wUpdate, reqUpdate)
	if wUpdate.Code != http.StatusOK {
		t.Fatalf("UpdateLink failed: %d %s", wUpdate.Code, wUpdate.Body.String())
	}

	var updatedLink config.Link
	_ = json.Unmarshal(wUpdate.Body.Bytes(), &updatedLink)
	if updatedLink.From.Name == "n-rt1" {
		end1 = &updatedLink.From
	} else {
		end1 = &updatedLink.To
	}
	if end1.RoutingPolicy != "receive_only" {
		t.Errorf("Expected updated link end routing_policy 'receive_only', got %q", end1.RoutingPolicy)
	}
}

func TestAddPathsAPI(t *testing.T) {
	srv, tmpDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tmpDir)

	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	reqLogin := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	wLogin := httptest.NewRecorder()
	srv.router.ServeHTTP(wLogin, reqLogin)
	if wLogin.Code != http.StatusOK {
		t.Fatalf("Login failed: %d", wLogin.Code)
	}
	cookie := wLogin.Result().Cookies()[0]

	// 1. Create custom NetworkPolicy with add_paths
	polPayload := map[string]interface{}{
		"id":        "pol-custom-addpaths",
		"name":      "Custom AddPaths Policy",
		"add_paths": "on",
	}
	polBody, _ := json.Marshal(polPayload)
	reqPol := httptest.NewRequest("POST", "/api/network-policies", bytes.NewReader(polBody))
	reqPol.AddCookie(cookie)
	wPol := httptest.NewRecorder()
	srv.router.ServeHTTP(wPol, reqPol)
	if wPol.Code != http.StatusCreated {
		t.Fatalf("Create policy failed: %d %s", wPol.Code, wPol.Body.String())
	}

	var createdPol config.NetworkPolicy
	_ = json.Unmarshal(wPol.Body.Bytes(), &createdPol)
	if createdPol.AddPaths != "on" {
		t.Errorf("Expected policy AddPaths 'on', got %q", createdPol.AddPaths)
	}

	// 2. Add two nodes
	n1Body, _ := json.Marshal(config.Node{Name: "n-ap1", Host: "h1", IP: "192.168.1.1", Interface: "eth0", ASN: 4224420001})
	reqN1 := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(n1Body))
	reqN1.AddCookie(cookie)
	wN1 := httptest.NewRecorder()
	srv.router.ServeHTTP(wN1, reqN1)
	if wN1.Code != http.StatusCreated {
		t.Fatalf("AddNode 1 failed: %d", wN1.Code)
	}

	n2Body, _ := json.Marshal(config.Node{Name: "n-ap2", Host: "h2", IP: "192.168.1.2", Interface: "eth0", ASN: 4224420002})
	reqN2 := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(n2Body))
	reqN2.AddCookie(cookie)
	wN2 := httptest.NewRecorder()
	srv.router.ServeHTTP(wN2, reqN2)
	if wN2.Code != http.StatusCreated {
		t.Fatalf("AddNode 2 failed: %d", wN2.Code)
	}

	// 3. Add link with from_add_paths
	linkPayload := map[string]interface{}{
		"from_node":      "n-ap1",
		"to_node":        "n-ap2",
		"from_add_paths": "rx",
	}
	linkBody, _ := json.Marshal(linkPayload)
	reqLink := httptest.NewRequest("POST", "/api/links", bytes.NewReader(linkBody))
	reqLink.AddCookie(cookie)
	wLink := httptest.NewRecorder()
	srv.router.ServeHTTP(wLink, reqLink)
	if wLink.Code != http.StatusCreated {
		t.Fatalf("AddLink failed: %d %s", wLink.Code, wLink.Body.String())
	}

	var createdLink config.Link
	_ = json.Unmarshal(wLink.Body.Bytes(), &createdLink)
	var end1 *config.LinkEnd
	if createdLink.From.Name == "n-ap1" {
		end1 = &createdLink.From
	} else {
		end1 = &createdLink.To
	}
	if end1.AddPaths != "rx" {
		t.Errorf("Expected link end add_paths 'rx', got %q", end1.AddPaths)
	}

	// 4. Update link with from_add_paths: tx
	updatePayload := map[string]interface{}{
		"from_node":      "n-ap1",
		"to_node":        "n-ap2",
		"from_add_paths": "tx",
	}
	updateBody, _ := json.Marshal(updatePayload)
	reqUpdate := httptest.NewRequest("PUT", "/api/links", bytes.NewReader(updateBody))
	reqUpdate.AddCookie(cookie)
	wUpdate := httptest.NewRecorder()
	srv.router.ServeHTTP(wUpdate, reqUpdate)
	if wUpdate.Code != http.StatusOK {
		t.Fatalf("UpdateLink failed: %d %s", wUpdate.Code, wUpdate.Body.String())
	}

	var updatedLink config.Link
	_ = json.Unmarshal(wUpdate.Body.Bytes(), &updatedLink)
	if updatedLink.From.Name == "n-ap1" {
		end1 = &updatedLink.From
	} else {
		end1 = &updatedLink.To
	}
	if end1.AddPaths != "tx" {
		t.Errorf("Expected updated link end add_paths 'tx', got %q", end1.AddPaths)
	}
}

func TestRestartEndpoints(t *testing.T) {
	srv, tmpDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tmpDir)

	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	cookie := w.Result().Cookies()[0]

	// Add an external node
	extNode := config.Node{
		Name:       "ext-node",
		IsExternal: true,
		ASN:        4242421000,
	}
	bodyNode, _ := json.Marshal(extNode)
	reqNode := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(bodyNode))
	reqNode.AddCookie(cookie)
	wNode := httptest.NewRecorder()
	srv.router.ServeHTTP(wNode, reqNode)
	if wNode.Code != http.StatusCreated {
		t.Fatalf("AddNode failed: %d %s", wNode.Code, wNode.Body.String())
	}

	// 1. Test POST /api/nodes/nonexistent/restart-wg -> error
	reqRestartNonexistent := httptest.NewRequest("POST", "/api/nodes/nonexistent/restart-wg", nil)
	reqRestartNonexistent.AddCookie(cookie)
	wRestartNonexistent := httptest.NewRecorder()
	srv.router.ServeHTTP(wRestartNonexistent, reqRestartNonexistent)
	if wRestartNonexistent.Code == http.StatusOK {
		t.Fatalf("Expected error for nonexistent node restart-wg, got 200")
	}

	// 2. Test POST /api/nodes/ext-node/restart-wg -> error (external node cannot be SSH managed)
	reqRestartExt := httptest.NewRequest("POST", "/api/nodes/ext-node/restart-wg", nil)
	reqRestartExt.AddCookie(cookie)
	wRestartExt := httptest.NewRecorder()
	srv.router.ServeHTTP(wRestartExt, reqRestartExt)
	if wRestartExt.Code == http.StatusOK {
		t.Fatalf("Expected error for external node restart-wg, got 200")
	}

	// 3. Test POST /api/nodes/ext-node/restart-bird -> error
	reqRestartBird := httptest.NewRequest("POST", "/api/nodes/ext-node/restart-bird", nil)
	reqRestartBird.AddCookie(cookie)
	wRestartBird := httptest.NewRecorder()
	srv.router.ServeHTTP(wRestartBird, reqRestartBird)
	if wRestartBird.Code == http.StatusOK {
		t.Fatalf("Expected error for external node restart-bird, got 200")
	}

	// 4. Test POST /api/nodes/ext-node/interfaces/wg42001/restart -> error
	reqRestartIface := httptest.NewRequest("POST", "/api/nodes/ext-node/interfaces/wg42001/restart", nil)
	reqRestartIface.AddCookie(cookie)
	wRestartIface := httptest.NewRecorder()
	srv.router.ServeHTTP(wRestartIface, reqRestartIface)
	if wRestartIface.Code == http.StatusOK {
		t.Fatalf("Expected error for external node interface restart, got 200")
	}

	// 5. Test POST /api/nodes/ext-node/restart-wg/wg42001 -> error (alias)
	reqRestartIfaceAlias := httptest.NewRequest("POST", "/api/nodes/ext-node/restart-wg/wg42001", nil)
	reqRestartIfaceAlias.AddCookie(cookie)
	wRestartIfaceAlias := httptest.NewRecorder()
	srv.router.ServeHTTP(wRestartIfaceAlias, reqRestartIfaceAlias)
	if wRestartIfaceAlias.Code == http.StatusOK {
		t.Fatalf("Expected error for external node interface restart alias, got 200")
	}
}

func TestNodeAndLinkEndNotes(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Login failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// 1. Add node with markdown note
	nodeA := config.Node{
		Name: "node-a",
		Host: "192.168.1.10",
		IP:   "192.168.100.1",
		ASN:  4224420001,
		Note: "# Node A Documentation\n- Primary datacenter router\n- **OS**: Debian 12",
	}
	bodyA, _ := json.Marshal(nodeA)
	reqNodeA := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(bodyA))
	reqNodeA.AddCookie(cookie)
	wNodeA := httptest.NewRecorder()
	srv.router.ServeHTTP(wNodeA, reqNodeA)
	if wNodeA.Code != http.StatusCreated {
		t.Fatalf("Add node A failed: %d %s", wNodeA.Code, wNodeA.Body.String())
	}

	// 2. Add second node
	nodeB := config.Node{
		Name: "node-b",
		Host: "192.168.1.11",
		IP:   "192.168.100.2",
		ASN:  4224420002,
		Note: "### Secondary edge peer",
	}
	bodyB, _ := json.Marshal(nodeB)
	reqNodeB := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(bodyB))
	reqNodeB.AddCookie(cookie)
	wNodeB := httptest.NewRecorder()
	srv.router.ServeHTTP(wNodeB, reqNodeB)
	if wNodeB.Code != http.StatusCreated {
		t.Fatalf("Add node B failed: %d %s", wNodeB.Code, wNodeB.Body.String())
	}

	// 3. Verify Node Notes via GET /api/nodes
	reqGetNodes := httptest.NewRequest("GET", "/api/nodes", nil)
	reqGetNodes.AddCookie(cookie)
	wGetNodes := httptest.NewRecorder()
	srv.router.ServeHTTP(wGetNodes, reqGetNodes)
	var nodes []config.Node
	_ = json.Unmarshal(wGetNodes.Body.Bytes(), &nodes)
	if len(nodes) != 2 {
		t.Fatalf("Expected 2 nodes, got %d", len(nodes))
	}
	for _, n := range nodes {
		if n.Name == "node-a" && n.Note != nodeA.Note {
			t.Fatalf("Expected node-a note %q, got %q", nodeA.Note, n.Note)
		}
		if n.Name == "node-b" && n.Note != nodeB.Note {
			t.Fatalf("Expected node-b note %q, got %q", nodeB.Note, n.Note)
		}
	}

	// 4. Update Node A note via PUT /api/nodes/node-a
	nodeA.Note = "Updated note with `code snippet`"
	bodyUpdateA, _ := json.Marshal(nodeA)
	reqUpdateNodeA := httptest.NewRequest("PUT", "/api/nodes/node-a", bytes.NewReader(bodyUpdateA))
	reqUpdateNodeA.AddCookie(cookie)
	wUpdateNodeA := httptest.NewRecorder()
	srv.router.ServeHTTP(wUpdateNodeA, reqUpdateNodeA)
	if wUpdateNodeA.Code != http.StatusOK {
		t.Fatalf("Update node A failed: %d %s", wUpdateNodeA.Code, wUpdateNodeA.Body.String())
	}

	// 5. Add Link between node-a and node-b with LinkEnd notes
	fromNote := "**From node-a side note**"
	toNote := "**To node-b side note**"
	linkReq := map[string]interface{}{
		"from_node": "node-a",
		"to_node":   "node-b",
		"note":      "Initial link markdown note",
		"from": map[string]interface{}{
			"note": fromNote,
		},
		"to": map[string]interface{}{
			"note": toNote,
		},
	}
	bodyLink, _ := json.Marshal(linkReq)
	reqLink := httptest.NewRequest("POST", "/api/links", bytes.NewReader(bodyLink))
	reqLink.AddCookie(cookie)
	wLink := httptest.NewRecorder()
	srv.router.ServeHTTP(wLink, reqLink)
	if wLink.Code != http.StatusCreated {
		t.Fatalf("Add link failed: %d %s", wLink.Code, wLink.Body.String())
	}

	var createdLink config.Link
	_ = json.Unmarshal(wLink.Body.Bytes(), &createdLink)
	if createdLink.Note != "Initial link markdown note" {
		t.Fatalf("Expected link.Note 'Initial link markdown note', got %q", createdLink.Note)
	}
	if createdLink.From.Note != fromNote {
		t.Fatalf("Expected from.Note %q, got %q", fromNote, createdLink.From.Note)
	}
	if createdLink.To.Note != toNote {
		t.Fatalf("Expected to.Note %q, got %q", toNote, createdLink.To.Note)
	}

	// 6. Update LinkEnd notes via PUT /api/links using from_note / to_note, and update link-scope note
	newFromNote := "New from note"
	clearToNote := ""
	newLinkNote := "Updated link-scope markdown note"
	updateLinkReq := map[string]interface{}{
		"from_node": "node-a",
		"to_node":   "node-b",
		"from_note": newFromNote,
		"to_note":   clearToNote,
		"note":      newLinkNote,
	}
	bodyUpdateLink, _ := json.Marshal(updateLinkReq)
	reqUpdateLink := httptest.NewRequest("PUT", "/api/links", bytes.NewReader(bodyUpdateLink))
	reqUpdateLink.AddCookie(cookie)
	wUpdateLink := httptest.NewRecorder()
	srv.router.ServeHTTP(wUpdateLink, reqUpdateLink)
	if wUpdateLink.Code != http.StatusOK {
		t.Fatalf("Update link failed: %d %s", wUpdateLink.Code, wUpdateLink.Body.String())
	}

	var updatedLink config.Link
	_ = json.Unmarshal(wUpdateLink.Body.Bytes(), &updatedLink)
	if updatedLink.Note != newLinkNote {
		t.Fatalf("Expected updated link.Note %q, got %q", newLinkNote, updatedLink.Note)
	}
	if updatedLink.From.Note != newFromNote {
		t.Fatalf("Expected updated from.Note %q, got %q", newFromNote, updatedLink.From.Note)
	}
	if updatedLink.To.Note != "" {
		t.Fatalf("Expected cleared to.Note, got %q", updatedLink.To.Note)
	}

	// 7. Clear link-scope note via PUT /api/links with empty note
	clearLinkReq := map[string]interface{}{
		"from_node": "node-a",
		"to_node":   "node-b",
		"note":      "",
	}
	bodyClearLink, _ := json.Marshal(clearLinkReq)
	reqClearLink := httptest.NewRequest("PUT", "/api/links", bytes.NewReader(bodyClearLink))
	reqClearLink.AddCookie(cookie)
	wClearLink := httptest.NewRecorder()
	srv.router.ServeHTTP(wClearLink, reqClearLink)
	if wClearLink.Code != http.StatusOK {
		t.Fatalf("Clear link note failed: %d %s", wClearLink.Code, wClearLink.Body.String())
	}
	var clearedLink config.Link
	_ = json.Unmarshal(wClearLink.Body.Bytes(), &clearedLink)
	if clearedLink.Note != "" {
		t.Fatalf("Expected cleared link.Note, got %q", clearedLink.Note)
	}
}

func TestNodeCaptionAPI(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Login failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// 1. Add node with caption
	node := config.Node{
		Name:        "router-fra",
		Host:        "192.168.1.50",
		IP:          "192.168.100.50",
		ASN:         4224420050,
		Caption:     "Frankfurt core border gateway",
		Description: "Colo datacenter rack 4",
	}
	body, _ := json.Marshal(node)
	reqNode := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(body))
	reqNode.AddCookie(cookie)
	wNode := httptest.NewRecorder()
	srv.router.ServeHTTP(wNode, reqNode)
	if wNode.Code != http.StatusCreated {
		t.Fatalf("Add node failed: %d %s", wNode.Code, wNode.Body.String())
	}

	var createdNode config.Node
	_ = json.Unmarshal(wNode.Body.Bytes(), &createdNode)
	if createdNode.Caption != "Frankfurt core border gateway" {
		t.Fatalf("Expected caption %q, got %q", "Frankfurt core border gateway", createdNode.Caption)
	}

	// 2. Fetch via GET /api/nodes
	reqGet := httptest.NewRequest("GET", "/api/nodes", nil)
	reqGet.AddCookie(cookie)
	wGet := httptest.NewRecorder()
	srv.router.ServeHTTP(wGet, reqGet)
	if wGet.Code != http.StatusOK {
		t.Fatalf("Get nodes failed: %d %s", wGet.Code, wGet.Body.String())
	}
	var nodes []config.Node
	_ = json.Unmarshal(wGet.Body.Bytes(), &nodes)
	var found *config.Node
	for i := range nodes {
		if nodes[i].Name == "router-fra" {
			found = &nodes[i]
			break
		}
	}
	if found == nil || found.Caption != "Frankfurt core border gateway" {
		t.Fatalf("Expected found node to have caption 'Frankfurt core border gateway', got %+v", found)
	}

	// 3. Update caption
	found.Caption = "Updated EU border router"
	bodyUpdate, _ := json.Marshal(found)
	reqUpdate := httptest.NewRequest("PUT", "/api/nodes/router-fra", bytes.NewReader(bodyUpdate))
	reqUpdate.AddCookie(cookie)
	wUpdate := httptest.NewRecorder()
	srv.router.ServeHTTP(wUpdate, reqUpdate)
	if wUpdate.Code != http.StatusOK {
		t.Fatalf("Update node failed: %d %s", wUpdate.Code, wUpdate.Body.String())
	}

	var updatedNode config.Node
	_ = json.Unmarshal(wUpdate.Body.Bytes(), &updatedNode)
	if updatedNode.Caption != "Updated EU border router" {
		t.Fatalf("Expected updated caption 'Updated EU border router', got %q", updatedNode.Caption)
	}
}

func TestNodeRouteReflectorAPI(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Login failed: %d %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// 1. Add node with RouteReflector: true
	node := config.Node{
		Name:           "rr-berlin",
		Host:           "192.168.1.60",
		IP:             "192.168.100.60",
		ASN:            4224420060,
		RouteReflector: true,
	}
	body, _ := json.Marshal(node)
	reqNode := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(body))
	reqNode.AddCookie(cookie)
	wNode := httptest.NewRecorder()
	srv.router.ServeHTTP(wNode, reqNode)
	if wNode.Code != http.StatusCreated {
		t.Fatalf("Add node failed: %d %s", wNode.Code, wNode.Body.String())
	}

	var createdNode config.Node
	_ = json.Unmarshal(wNode.Body.Bytes(), &createdNode)
	if !createdNode.RouteReflector {
		t.Fatalf("Expected route_reflector to be true, got %v", createdNode.RouteReflector)
	}

	// 2. Fetch via GET /api/nodes
	reqGet := httptest.NewRequest("GET", "/api/nodes", nil)
	reqGet.AddCookie(cookie)
	wGet := httptest.NewRecorder()
	srv.router.ServeHTTP(wGet, reqGet)
	if wGet.Code != http.StatusOK {
		t.Fatalf("Get nodes failed: %d %s", wGet.Code, wGet.Body.String())
	}
	var nodes []config.Node
	_ = json.Unmarshal(wGet.Body.Bytes(), &nodes)
	var found *config.Node
	for i := range nodes {
		if nodes[i].Name == "rr-berlin" {
			found = &nodes[i]
			break
		}
	}
	if found == nil || !found.RouteReflector {
		t.Fatalf("Expected found node to have route_reflector true, got %+v", found)
	}

	// 3. Update route_reflector to false
	found.RouteReflector = false
	bodyUpdate, _ := json.Marshal(found)
	reqUpdate := httptest.NewRequest("PUT", "/api/nodes/rr-berlin", bytes.NewReader(bodyUpdate))
	reqUpdate.AddCookie(cookie)
	wUpdate := httptest.NewRecorder()
	srv.router.ServeHTTP(wUpdate, reqUpdate)
	if wUpdate.Code != http.StatusOK {
		t.Fatalf("Update node failed: %d %s", wUpdate.Code, wUpdate.Body.String())
	}

	var updatedNode config.Node
	_ = json.Unmarshal(wUpdate.Body.Bytes(), &updatedNode)
	if updatedNode.RouteReflector {
		t.Fatalf("Expected updated route_reflector to be false, got %v", updatedNode.RouteReflector)
	}
}

func TestDNSConfigEndpoints(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Login failed: code %d, body: %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// 1. GET /api/settings/dns initial (empty)
	reqGet := httptest.NewRequest("GET", "/api/settings/dns", nil)
	reqGet.AddCookie(cookie)
	wGet := httptest.NewRecorder()
	srv.router.ServeHTTP(wGet, reqGet)
	if wGet.Code != http.StatusOK {
		t.Fatalf("Get DNS config failed: %d %s", wGet.Code, wGet.Body.String())
	}
	var dnsCfg config.DNSConfig
	_ = json.Unmarshal(wGet.Body.Bytes(), &dnsCfg)
	if dnsCfg.ZoneID != "" {
		t.Fatalf("Expected empty zone_id initially, got %s", dnsCfg.ZoneID)
	}

	// 2. PUT /api/settings/dns
	updateBody, _ := json.Marshal(config.DNSConfig{
		ZoneID:             "zone-test-123",
		APIToken:           "token-xyz",
		BaseDomain:         "easy42.example.com",
		PublishIPv6OwnName: true,
	})
	reqPut := httptest.NewRequest("PUT", "/api/settings/dns", bytes.NewReader(updateBody))
	reqPut.AddCookie(cookie)
	wPut := httptest.NewRecorder()
	srv.router.ServeHTTP(wPut, reqPut)
	if wPut.Code != http.StatusOK {
		t.Fatalf("Update DNS config failed: %d %s", wPut.Code, wPut.Body.String())
	}

	// Verify updated
	var updatedCfg config.DNSConfig
	_ = json.Unmarshal(wPut.Body.Bytes(), &updatedCfg)
	if updatedCfg.ZoneID != "zone-test-123" || updatedCfg.BaseDomain != "easy42.example.com" || !updatedCfg.PublishIPv6OwnName {
		t.Fatalf("Unexpected updated config: %+v", updatedCfg)
	}

	// 3. Verify GET returns updated
	reqGet2 := httptest.NewRequest("GET", "/api/settings/dns", nil)
	reqGet2.AddCookie(cookie)
	wGet2 := httptest.NewRecorder()
	srv.router.ServeHTTP(wGet2, reqGet2)
	var dnsCfg2 config.DNSConfig
	_ = json.Unmarshal(wGet2.Body.Bytes(), &dnsCfg2)
	if dnsCfg2.ZoneID != "zone-test-123" || !dnsCfg2.PublishIPv6OwnName {
		t.Fatalf("GET /api/settings/dns did not return updated config: %+v", dnsCfg2)
	}

	// 4. Test Sync on unconfigured server returns error
	srvUnconf, tempDir2, initPass2 := setupTestServer(t)
	defer os.RemoveAll(tempDir2)
	loginBody2, _ := json.Marshal(map[string]string{"password": initPass2})
	req2 := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody2))
	w2 := httptest.NewRecorder()
	srvUnconf.router.ServeHTTP(w2, req2)
	cookie2 := w2.Result().Cookies()[0]

	reqSync := httptest.NewRequest("POST", "/api/settings/dns/sync", nil)
	reqSync.AddCookie(cookie2)
	wSync := httptest.NewRecorder()
	srvUnconf.router.ServeHTTP(wSync, reqSync)
	if wSync.Code != http.StatusInternalServerError {
		t.Fatalf("Expected 500 when DNS unconfigured, got %d %s", wSync.Code, wSync.Body.String())
	}
}

func TestLinkAssignIPv4API(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Login failed: code %d, body: %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// Create two nodes
	n1Body, _ := json.Marshal(config.Node{Name: "srv-n1", Host: "192.168.10.1", IP: "192.168.10.1", ASN: 4224420001})
	reqN1 := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(n1Body))
	reqN1.AddCookie(cookie)
	wN1 := httptest.NewRecorder()
	srv.router.ServeHTTP(wN1, reqN1)
	if wN1.Code != http.StatusCreated {
		t.Fatalf("Create node 1 failed: %d %s", wN1.Code, wN1.Body.String())
	}

	n2Body, _ := json.Marshal(config.Node{Name: "srv-n2", Host: "192.168.10.2", IP: "192.168.10.2", ASN: 4224420002})
	reqN2 := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(n2Body))
	reqN2.AddCookie(cookie)
	wN2 := httptest.NewRecorder()
	srv.router.ServeHTTP(wN2, reqN2)
	if wN2.Code != http.StatusCreated {
		t.Fatalf("Create node 2 failed: %d %s", wN2.Code, wN2.Body.String())
	}

	// 1. Create link with assign_ipv4 = true
	assignIPv4 := true
	linkReqBody, _ := json.Marshal(map[string]any{
		"from_node":   "srv-n1",
		"to_node":     "srv-n2",
		"assign_ipv4": assignIPv4,
	})
	reqLink := httptest.NewRequest("POST", "/api/links", bytes.NewReader(linkReqBody))
	reqLink.AddCookie(cookie)
	wLink := httptest.NewRecorder()
	srv.router.ServeHTTP(wLink, reqLink)
	if wLink.Code != http.StatusCreated {
		t.Fatalf("Create link failed: %d %s", wLink.Code, wLink.Body.String())
	}

	var createdLink config.Link
	_ = json.Unmarshal(wLink.Body.Bytes(), &createdLink)
	if !createdLink.AssignIPv4 {
		t.Fatalf("Expected AssignIPv4 == true in created link, got false")
	}
	if !strings.HasPrefix(createdLink.From.Address4, "169.254.") || !strings.HasSuffix(createdLink.From.Address4, "/32") {
		t.Fatalf("Expected From.Address4 to be 169.254.X.X/32, got %q", createdLink.From.Address4)
	}
	if !strings.HasPrefix(createdLink.To.Address4, "169.254.") || !strings.HasSuffix(createdLink.To.Address4, "/32") {
		t.Fatalf("Expected To.Address4 to be 169.254.X.X/32, got %q", createdLink.To.Address4)
	}

	// 2. Update link with assign_ipv4 = false
	disableIPv4 := false
	updateReqBody, _ := json.Marshal(map[string]any{
		"from_node":   "srv-n1",
		"to_node":     "srv-n2",
		"assign_ipv4": disableIPv4,
	})
	reqUpdate := httptest.NewRequest("PUT", "/api/links", bytes.NewReader(updateReqBody))
	reqUpdate.AddCookie(cookie)
	wUpdate := httptest.NewRecorder()
	srv.router.ServeHTTP(wUpdate, reqUpdate)
	if wUpdate.Code != http.StatusOK {
		t.Fatalf("Update link failed: %d %s", wUpdate.Code, wUpdate.Body.String())
	}

	var updatedLink config.Link
	_ = json.Unmarshal(wUpdate.Body.Bytes(), &updatedLink)
	if updatedLink.AssignIPv4 {
		t.Fatalf("Expected AssignIPv4 == false after update")
	}
	if updatedLink.From.Address4 != "" || updatedLink.To.Address4 != "" {
		t.Fatalf("Expected cleared Address4, got from=%q to=%q", updatedLink.From.Address4, updatedLink.To.Address4)
	}
}

func TestLinkDisableBFD_API(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Login failed: code %d, body: %s", w.Code, w.Body.String())
	}
	cookie := w.Result().Cookies()[0]

	// Create two nodes
	n1Body, _ := json.Marshal(config.Node{Name: "bfd-n1", Host: "192.168.10.1", IP: "10.42.1.1", ASN: 4242421111})
	reqN1 := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(n1Body))
	reqN1.AddCookie(cookie)
	wN1 := httptest.NewRecorder()
	srv.router.ServeHTTP(wN1, reqN1)
	if wN1.Code != http.StatusCreated {
		t.Fatalf("Create node 1 failed: %d %s", wN1.Code, wN1.Body.String())
	}

	n2Body, _ := json.Marshal(config.Node{Name: "bfd-n2", Host: "192.168.10.2", IP: "10.42.1.2", ASN: 4242421112})
	reqN2 := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(n2Body))
	reqN2.AddCookie(cookie)
	wN2 := httptest.NewRecorder()
	srv.router.ServeHTTP(wN2, reqN2)
	if wN2.Code != http.StatusCreated {
		t.Fatalf("Create node 2 failed: %d %s", wN2.Code, wN2.Body.String())
	}

	// 1. Create link with disable_bfd = true
	disableBFD := true
	linkReqBody, _ := json.Marshal(map[string]any{
		"from_node":   "bfd-n1",
		"to_node":     "bfd-n2",
		"disable_bfd": disableBFD,
	})
	reqLink := httptest.NewRequest("POST", "/api/links", bytes.NewReader(linkReqBody))
	reqLink.AddCookie(cookie)
	wLink := httptest.NewRecorder()
	srv.router.ServeHTTP(wLink, reqLink)
	if wLink.Code != http.StatusCreated {
		t.Fatalf("Create link failed: %d %s", wLink.Code, wLink.Body.String())
	}

	var createdLink config.Link
	_ = json.Unmarshal(wLink.Body.Bytes(), &createdLink)
	if !createdLink.DisableBFD {
		t.Fatalf("Expected DisableBFD == true in created link, got false")
	}

	// 2. Update link with disable_bfd = false
	enableBFD := false
	updateReqBody, _ := json.Marshal(map[string]any{
		"from_node":   "bfd-n1",
		"to_node":     "bfd-n2",
		"disable_bfd": enableBFD,
	})
	reqUpdate := httptest.NewRequest("PUT", "/api/links", bytes.NewReader(updateReqBody))
	reqUpdate.AddCookie(cookie)
	wUpdate := httptest.NewRecorder()
	srv.router.ServeHTTP(wUpdate, reqUpdate)
	if wUpdate.Code != http.StatusOK {
		t.Fatalf("Update link failed: %d %s", wUpdate.Code, wUpdate.Body.String())
	}

	var updatedLink config.Link
	_ = json.Unmarshal(wUpdate.Body.Bytes(), &updatedLink)
	if updatedLink.DisableBFD {
		t.Fatalf("Expected DisableBFD == false after update, got true")
	}
}

func TestServerMultipleListeners(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-multi-listen-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	if _, err := store.Initialize(); err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := engine.NewManager(store)
	srv := New(Config{
		ListenAddr: "127.0.0.1:0, 127.0.0.1:0",
		Manager:    mgr,
	})

	if len(srv.ListenAddrs()) != 2 {
		t.Fatalf("Expected 2 listen addrs, got %d: %v", len(srv.ListenAddrs()), srv.ListenAddrs())
	}

	errChan := make(chan error, 1)
	go func() {
		errChan <- srv.Start()
	}()

	// Wait for listeners to start
	var listeners []net.Listener
	for i := 0; i < 50; i++ {
		listeners = srv.Listeners()
		if len(listeners) == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	if len(listeners) != 2 {
		t.Fatalf("Expected 2 active listeners, got %d", len(listeners))
	}

	// Verify both listeners respond to HTTP requests
	client := &http.Client{Timeout: 2 * time.Second}
	for i, ln := range listeners {
		addr := ln.Addr().String()
		resp, err := client.Get(fmt.Sprintf("http://%s/api/auth/status", addr))
		if err != nil {
			t.Fatalf("Failed to query listener %d (%s): %v", i, addr, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Listener %d (%s) returned status %d, expected 200", i, addr, resp.StatusCode)
		}
	}

	// Graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}

	select {
	case err := <-errChan:
		if err != nil {
			t.Fatalf("Start returned error after shutdown: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Server did not stop within timeout")
	}
}

func TestServerInvalidAddress(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-multi-listen-fail-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	_, _ = store.Initialize()

	mgr := engine.NewManager(store)
	srv := New(Config{
		ListenAddr: "127.0.0.1:0, 999.999.999.999:99999",
		Manager:    mgr,
	})

	err = srv.Start()
	if err == nil {
		t.Fatal("Expected error from invalid address, got nil")
	}
}

func TestLinkPskAndPrivateKeyEndpoints(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-link-key-endpoints-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to initialize store: %v", err)
	}

	mgr := engine.NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	srv := New(Config{
		ListenAddr: "127.0.0.1:0",
		Manager:    mgr,
	})

	loginBody, _ := json.Marshal(map[string]string{"password": pass})
	reqLogin := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	wLogin := httptest.NewRecorder()
	srv.router.ServeHTTP(wLogin, reqLogin)
	if wLogin.Code != http.StatusOK {
		t.Fatalf("Login failed: %d %s", wLogin.Code, wLogin.Body.String())
	}
	cookie := wLogin.Result().Cookies()[0]

	// Add 2 internal nodes and 1 external node
	nodeA := config.Node{Name: "srv-a", Host: "1.1.1.1", IP: "10.0.0.1", Interface: "lo", ASN: 4224420001}
	nodeB := config.Node{Name: "srv-b", Host: "2.2.2.2", IP: "10.0.0.2", Interface: "lo", ASN: 4224420002}
	extNode := config.Node{Name: "srv-ext", IsExternal: true, ASN: 4224429999}
	for _, n := range []config.Node{nodeA, nodeB, extNode} {
		b, _ := json.Marshal(n)
		req := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(b))
		req.AddCookie(cookie)
		w := httptest.NewRecorder()
		srv.router.ServeHTTP(w, req)
		if w.Code != http.StatusCreated {
			t.Fatalf("AddNode %s failed: %d", n.Name, w.Code)
		}
	}

	// Add link between srv-a and srv-b
	addLinkReq := map[string]any{
		"from_node": "srv-a",
		"to_node":   "srv-b",
	}
	bLink, _ := json.Marshal(addLinkReq)
	reqAddLink := httptest.NewRequest("POST", "/api/links", bytes.NewReader(bLink))
	reqAddLink.AddCookie(cookie)
	wAddLink := httptest.NewRecorder()
	srv.router.ServeHTTP(wAddLink, reqAddLink)
	if wAddLink.Code != http.StatusCreated {
		t.Fatalf("AddLink failed: %d %s", wAddLink.Code, wAddLink.Body.String())
	}

	// 1. Reveal PSK with wrong password -> 401
	revBadReq, _ := json.Marshal(map[string]string{
		"from":     "srv-a",
		"to":       "srv-b",
		"password": "wrongpassword",
	})
	reqRevBad := httptest.NewRequest("POST", "/api/links/psk/reveal", bytes.NewReader(revBadReq))
	reqRevBad.AddCookie(cookie)
	wRevBad := httptest.NewRecorder()
	srv.router.ServeHTTP(wRevBad, reqRevBad)
	if wRevBad.Code != http.StatusUnauthorized {
		t.Fatalf("Expected 401 for wrong password, got %d", wRevBad.Code)
	}

	// 2. Reveal PSK with correct password -> 200
	revGoodReq, _ := json.Marshal(map[string]string{
		"from":     "srv-a",
		"to":       "srv-b",
		"password": pass,
	})
	reqRevGood := httptest.NewRequest("POST", "/api/links/psk/reveal", bytes.NewReader(revGoodReq))
	reqRevGood.AddCookie(cookie)
	wRevGood := httptest.NewRecorder()
	srv.router.ServeHTTP(wRevGood, reqRevGood)
	if wRevGood.Code != http.StatusOK {
		t.Fatalf("Expected 200 for correct password, got %d %s", wRevGood.Code, wRevGood.Body.String())
	}
	var revResp map[string]any
	_ = json.Unmarshal(wRevGood.Body.Bytes(), &revResp)
	origPsk, ok := revResp["psk"].(string)
	if !ok || origPsk == "" {
		t.Fatalf("Expected non-empty PSK in response, got %+v", revResp)
	}

	// 3. Reset PSK to random value -> 200
	resetRandReq, _ := json.Marshal(map[string]string{
		"from": "srv-a",
		"to":   "srv-b",
	})
	reqResetRand := httptest.NewRequest("POST", "/api/links/psk/reset", bytes.NewReader(resetRandReq))
	reqResetRand.AddCookie(cookie)
	wResetRand := httptest.NewRecorder()
	srv.router.ServeHTTP(wResetRand, reqResetRand)
	if wResetRand.Code != http.StatusOK {
		t.Fatalf("Expected 200 on reset PSK, got %d %s", wResetRand.Code, wResetRand.Body.String())
	}
	var resetResp map[string]any
	_ = json.Unmarshal(wResetRand.Body.Bytes(), &resetResp)
	newPsk := resetResp["psk"].(string)
	if newPsk == "" || newPsk == origPsk {
		t.Fatalf("Expected newly generated PSK to differ from original PSK, got %s", newPsk)
	}

	// 4. Reveal WireGuard private key with correct password -> 200
	revPrivReq, _ := json.Marshal(map[string]string{
		"from":     "srv-a",
		"to":       "srv-b",
		"node":     "srv-a",
		"password": pass,
	})
	reqRevPriv := httptest.NewRequest("POST", "/api/links/private-key/reveal", bytes.NewReader(revPrivReq))
	reqRevPriv.AddCookie(cookie)
	wRevPriv := httptest.NewRecorder()
	srv.router.ServeHTTP(wRevPriv, reqRevPriv)
	if wRevPriv.Code != http.StatusOK {
		t.Fatalf("Expected 200 on reveal private key, got %d %s", wRevPriv.Code, wRevPriv.Body.String())
	}
	var revPrivResp map[string]any
	_ = json.Unmarshal(wRevPriv.Body.Bytes(), &revPrivResp)
	privKey := revPrivResp["private_key"].(string)
	pubKey := revPrivResp["public_key"].(string)
	if privKey == "" || pubKey == "" {
		t.Fatalf("Expected private_key and public_key, got %+v", revPrivResp)
	}

	// 5. Reset WireGuard private key -> 200
	resetPrivReq, _ := json.Marshal(map[string]string{
		"from": "srv-a",
		"to":   "srv-b",
		"node": "srv-a",
	})
	reqResetPriv := httptest.NewRequest("POST", "/api/links/private-key/reset", bytes.NewReader(resetPrivReq))
	reqResetPriv.AddCookie(cookie)
	wResetPriv := httptest.NewRecorder()
	srv.router.ServeHTTP(wResetPriv, reqResetPriv)
	if wResetPriv.Code != http.StatusOK {
		t.Fatalf("Expected 200 on reset private key, got %d %s", wResetPriv.Code, wResetPriv.Body.String())
	}
	var resetPrivResp map[string]any
	_ = json.Unmarshal(wResetPriv.Body.Bytes(), &resetPrivResp)
	newPrivKey := resetPrivResp["private_key"].(string)
	newPubKey := resetPrivResp["public_key"].(string)
	if newPrivKey == "" || newPrivKey == privKey {
		t.Fatalf("Expected different new private key, got %s", newPrivKey)
	}
	if newPubKey == "" || newPubKey == pubKey {
		t.Fatalf("Expected different new public key, got %s", newPubKey)
	}
}

func TestVersionEndpoint(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Unauthenticated request returns public version fields only
	req := httptest.NewRequest("GET", "/api/version", nil)
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200 from /api/version, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to parse /api/version response: %v", err)
	}

	if resp["version"] == nil || resp["version"] == "" {
		t.Errorf("Expected non-empty version in response, got %+v", resp)
	}
	if resp["agent_version"] != version.AgentVersion {
		t.Errorf("Expected agent_version to be %s, got %v", version.AgentVersion, resp["agent_version"])
	}
	if resp["github_url"] != "https://github.com/sagan/easy42" {
		t.Errorf("Expected github_url to match, got %v", resp["github_url"])
	}
	if resp["listen_address"] != nil || resp["data_dir"] != nil || resp["config_file"] != nil {
		t.Errorf("Expected sensitive paths to be omitted when unauthenticated, got %+v", resp)
	}

	// Authenticated request includes listen_address, data_dir, and config_file
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	loginReq := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	loginW := httptest.NewRecorder()
	srv.router.ServeHTTP(loginW, loginReq)
	cookie := loginW.Result().Cookies()[0]

	authReq := httptest.NewRequest("GET", "/api/version", nil)
	authReq.AddCookie(cookie)
	authW := httptest.NewRecorder()
	srv.router.ServeHTTP(authW, authReq)
	if authW.Code != http.StatusOK {
		t.Fatalf("Expected 200 from authenticated /api/version, got %d: %s", authW.Code, authW.Body.String())
	}

	var authResp map[string]any
	if err := json.Unmarshal(authW.Body.Bytes(), &authResp); err != nil {
		t.Fatalf("Failed to parse authenticated /api/version response: %v", err)
	}
	if authResp["listen_address"] != "127.0.0.1:0" {
		t.Errorf("Expected listen_address to be 127.0.0.1:0, got %v", authResp["listen_address"])
	}
	if authResp["data_dir"] != tempDir {
		t.Errorf("Expected data_dir to match tempDir, got %v", authResp["data_dir"])
	}
	expectedConfigFile := filepath.Join(tempDir, "config.json")
	if authResp["config_file"] != expectedConfigFile {
		t.Errorf("Expected config_file to be %v, got %v", expectedConfigFile, authResp["config_file"])
	}
}

func TestUpdateLinkPSKDisableAndRemove(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	cookie := w.Result().Cookies()[0]

	// Add two nodes
	nodeA := config.Node{Name: "n1", Host: "1.1.1.1", IP: "10.0.0.1", Interface: "lo", ASN: 4224420001}
	nodeB := config.Node{Name: "n2", Host: "2.2.2.2", IP: "10.0.0.2", Interface: "lo", ASN: 4224420002}
	for _, n := range []config.Node{nodeA, nodeB} {
		b, _ := json.Marshal(n)
		r := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(b))
		r.AddCookie(cookie)
		rec := httptest.NewRecorder()
		srv.router.ServeHTTP(rec, r)
	}

	// Add WireGuard link (has auto-generated PSK)
	addLinkReq := map[string]any{
		"from_node": "n1",
		"to_node":   "n2",
		"from_port": 50001,
		"to_port":   50002,
	}
	bodyAdd, _ := json.Marshal(addLinkReq)
	reqAdd := httptest.NewRequest("POST", "/api/links", bytes.NewReader(bodyAdd))
	reqAdd.AddCookie(cookie)
	wAdd := httptest.NewRecorder()
	srv.router.ServeHTTP(wAdd, reqAdd)
	if wAdd.Code != http.StatusCreated {
		t.Fatalf("AddLink failed: %d %s", wAdd.Code, wAdd.Body.String())
	}

	var addedLink config.Link
	_ = json.Unmarshal(wAdd.Body.Bytes(), &addedLink)
	if addedLink.Psk == "" {
		t.Fatalf("Expected new WireGuard link to have PSK")
	}

	// Verify config.json has psk initially
	cfgPath := filepath.Join(tempDir, "config.json")
	initialCfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("Failed to read config.json: %v", err)
	}
	if !strings.Contains(string(initialCfg), `"psk"`) {
		t.Fatalf("Expected config.json to contain psk initially")
	}

	// Update link to disable PSK with psk = "__NONE__" (like frontend does when unchecking PSK)
	updateReq := map[string]any{
		"from_node": "n1",
		"to_node":   "n2",
		"from":      addedLink.From,
		"to":        addedLink.To,
		"psk":       "__NONE__",
	}
	bodyUpdate, _ := json.Marshal(updateReq)
	reqUpdate := httptest.NewRequest("PUT", "/api/links", bytes.NewReader(bodyUpdate))
	reqUpdate.AddCookie(cookie)
	wUpdate := httptest.NewRecorder()
	srv.router.ServeHTTP(wUpdate, reqUpdate)

	if wUpdate.Code != http.StatusOK {
		t.Fatalf("UpdateLink to disable PSK failed: %d %s", wUpdate.Code, wUpdate.Body.String())
	}

	var updatedLink config.Link
	_ = json.Unmarshal(wUpdate.Body.Bytes(), &updatedLink)
	if updatedLink.Psk != "" || updatedLink.From.Psk != "" || updatedLink.To.Psk != "" {
		t.Fatalf("Expected empty PSK on link, got link=%q from=%q to=%q", updatedLink.Psk, updatedLink.From.Psk, updatedLink.To.Psk)
	}

	// Verify config.json on disk no longer contains "psk"
	afterCfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("Failed to read config.json after update: %v", err)
	}
	if strings.Contains(string(afterCfg), `"psk"`) {
		t.Fatalf("Expected config.json not to contain psk after disabling, got:\n%s", string(afterCfg))
	}
}

func TestLinkDisabled_API(t *testing.T) {
	srv, tempDir, initPass := setupTestServer(t)
	defer os.RemoveAll(tempDir)

	// Login
	loginBody, _ := json.Marshal(map[string]string{"password": initPass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	cookie := w.Result().Cookies()[0]

	// Add two nodes
	nodeA := config.Node{Name: "n1", Host: "1.1.1.1", IP: "10.0.0.1", Interface: "lo", ASN: 4224420001}
	nodeB := config.Node{Name: "n2", Host: "2.2.2.2", IP: "10.0.0.2", Interface: "lo", ASN: 4224420002}
	for _, n := range []config.Node{nodeA, nodeB} {
		b, _ := json.Marshal(n)
		r := httptest.NewRequest("POST", "/api/nodes", bytes.NewReader(b))
		r.AddCookie(cookie)
		rec := httptest.NewRecorder()
		srv.router.ServeHTTP(rec, r)
	}

	// 1. Add link with disabled: true
	disabledTrue := true
	addReq := map[string]any{
		"from_node": "n1",
		"to_node":   "n2",
		"from_port": 50001,
		"to_port":   50002,
		"disabled":  disabledTrue,
	}
	bodyAdd, _ := json.Marshal(addReq)
	reqAdd := httptest.NewRequest("POST", "/api/links", bytes.NewReader(bodyAdd))
	reqAdd.AddCookie(cookie)
	wAdd := httptest.NewRecorder()
	srv.router.ServeHTTP(wAdd, reqAdd)
	if wAdd.Code != http.StatusCreated {
		t.Fatalf("AddLink with disabled=true failed: %d %s", wAdd.Code, wAdd.Body.String())
	}

	var addedLink config.Link
	_ = json.Unmarshal(wAdd.Body.Bytes(), &addedLink)
	if !addedLink.Disabled {
		t.Fatalf("Expected added link to have Disabled=true, got false")
	}

	// Verify in config.json on disk
	cfgPath := filepath.Join(tempDir, "config.json")
	diskCfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("Failed to read config.json: %v", err)
	}
	if !strings.Contains(string(diskCfg), `"disabled": true`) {
		t.Fatalf("Expected config.json to contain '\"disabled\": true', got:\n%s", string(diskCfg))
	}

	// 2. Update link to re-enable (disabled: false)
	disabledFalse := false
	updateReq := map[string]any{
		"from_node": "n1",
		"to_node":   "n2",
		"from":      addedLink.From,
		"to":        addedLink.To,
		"disabled":  disabledFalse,
	}
	bodyUpdate, _ := json.Marshal(updateReq)
	reqUpdate := httptest.NewRequest("PUT", "/api/links", bytes.NewReader(bodyUpdate))
	reqUpdate.AddCookie(cookie)
	wUpdate := httptest.NewRecorder()
	srv.router.ServeHTTP(wUpdate, reqUpdate)
	if wUpdate.Code != http.StatusOK {
		t.Fatalf("UpdateLink with disabled=false failed: %d %s", wUpdate.Code, wUpdate.Body.String())
	}

	var updatedLink config.Link
	_ = json.Unmarshal(wUpdate.Body.Bytes(), &updatedLink)
	if updatedLink.Disabled {
		t.Fatalf("Expected updated link to have Disabled=false, got true")
	}

	diskCfg2, _ := os.ReadFile(cfgPath)
	if strings.Contains(string(diskCfg2), `"disabled": true`) {
		t.Fatalf("Expected config.json not to contain '\"disabled\": true' after re-enabling, got:\n%s", string(diskCfg2))
	}

	// 3. Update link to disable again (disabled: true)
	updateReq2 := map[string]any{
		"from_node": "n1",
		"to_node":   "n2",
		"from":      addedLink.From,
		"to":        addedLink.To,
		"disabled":  true,
	}
	bodyUpdate2, _ := json.Marshal(updateReq2)
	reqUpdate2 := httptest.NewRequest("PUT", "/api/links", bytes.NewReader(bodyUpdate2))
	reqUpdate2.AddCookie(cookie)
	wUpdate2 := httptest.NewRecorder()
	srv.router.ServeHTTP(wUpdate2, reqUpdate2)
	if wUpdate2.Code != http.StatusOK {
		t.Fatalf("UpdateLink with disabled=true failed: %d %s", wUpdate2.Code, wUpdate2.Body.String())
	}

	var updatedLink2 config.Link
	_ = json.Unmarshal(wUpdate2.Body.Bytes(), &updatedLink2)
	if !updatedLink2.Disabled {
		t.Fatalf("Expected updated link to have Disabled=true, got false")
	}

	diskCfg3, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(diskCfg3), `"disabled": true`) {
		t.Fatalf("Expected config.json to contain '\"disabled\": true' after re-disabling, got:\n%s", string(diskCfg3))
	}
}

func TestStaticFrontendRouting(t *testing.T) {
	mockFS := fstest.MapFS{
		"index.html":          &fstest.MapFile{Data: []byte("<html>Mock Index</html>")},
		"sw.js":               &fstest.MapFile{Data: []byte("// sw.js")},
		"assets/index-123.js": &fstest.MapFile{Data: []byte("// js asset")},
	}
	srv := New(Config{
		DistFS: mockFS,
	})

	// Test 1: Direct /index.html must return 200 OK without 301 redirect
	req := httptest.NewRequest("GET", "/index.html", nil)
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected /index.html to return 200, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Mock Index") {
		t.Fatalf("expected /index.html to return index content, got %s", w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-cache, must-revalidate" {
		t.Fatalf("expected /index.html Cache-Control, got %s", w.Header().Get("Cache-Control"))
	}

	// Test 2: SPA Route /topology must return 200 OK with index.html
	req = httptest.NewRequest("GET", "/topology", nil)
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected /topology to return 200, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Mock Index") {
		t.Fatalf("expected /topology to return index content, got %s", w.Body.String())
	}

	// Test 3: /sw.js must have no-cache, no-store headers
	req = httptest.NewRequest("GET", "/sw.js", nil)
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected /sw.js to return 200, got %d", w.Code)
	}
	if w.Header().Get("Cache-Control") != "no-cache, no-store, must-revalidate" {
		t.Fatalf("expected /sw.js Cache-Control, got %s", w.Header().Get("Cache-Control"))
	}

	// Test 4: /assets/index-123.js must have immutable caching header
	req = httptest.NewRequest("GET", "/assets/index-123.js", nil)
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected /assets/index-123.js to return 200, got %d", w.Code)
	}
	if w.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("expected assets Cache-Control, got %s", w.Header().Get("Cache-Control"))
	}
}
