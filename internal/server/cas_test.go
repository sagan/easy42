package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func loginTestSession(t *testing.T, srv *Server, pass string) []*http.Cookie {
	t.Helper()
	loginBody, _ := json.Marshal(map[string]string{"password": pass})
	req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(loginBody))
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Login failed: code %d, body: %s", w.Code, w.Body.String())
	}
	return w.Result().Cookies()
}

func doAuthedJSON(t *testing.T, srv *Server, cookies []*http.Cookie, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	return w
}

func TestCASConflictAndSuccess(t *testing.T) {
	srv, tempDir, pass := setupTestServer(t)
	defer os.RemoveAll(tempDir)
	cookies := loginTestSession(t, srv, pass)

	staleTS := "2020-01-01T00:00:00Z"

	// 1. Node + RenameNode
	w := doAuthedJSON(t, srv, cookies, "POST", "/api/nodes", map[string]any{
		"name": "node1", "host": "1.2.3.4", "ip": "10.0.0.1", "asn": 4224420001,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create node1: %d %s", w.Code, w.Body.String())
	}
	var nodeResp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &nodeResp)
	nodeTS := nodeResp["modified_at"].(string)

	// Stale update -> 409
	w = doAuthedJSON(t, srv, cookies, "PUT", "/api/nodes/node1", map[string]any{
		"name": "node1", "host": "1.2.3.4", "ip": "10.0.0.1", "asn": 4224420001,
		"description": "stale", "updated_at": staleTS,
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for stale node update, got %d %s", w.Code, w.Body.String())
	}

	// Valid CAS update -> 200
	w = doAuthedJSON(t, srv, cookies, "PUT", "/api/nodes/node1", map[string]any{
		"name": "node1", "host": "1.2.3.4", "ip": "10.0.0.1", "asn": 4224420001,
		"description": "fresh", "updated_at": nodeTS,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid CAS node update, got %d %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &nodeResp)
	nodeTS2 := nodeResp["modified_at"].(string)
	if nodeTS2 == nodeTS {
		t.Fatalf("expected modified_at to advance")
	}

	// RenameNode with old nodeTS -> 409
	w = doAuthedJSON(t, srv, cookies, "POST", "/api/nodes/node1/rename", map[string]any{
		"new_name": "node1-renamed", "updated_at": nodeTS,
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for stale rename node, got %d %s", w.Code, w.Body.String())
	}

	// RenameNode with current nodeTS2 -> 200
	w = doAuthedJSON(t, srv, cookies, "POST", "/api/nodes/node1/rename", map[string]any{
		"new_name": "node1-renamed", "updated_at": nodeTS2,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid rename node, got %d %s", w.Code, w.Body.String())
	}

	// 2. NetworkPolicy
	w = doAuthedJSON(t, srv, cookies, "POST", "/api/network-policies", map[string]any{
		"id": "pol1", "name": "Policy 1",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create policy: %d %s", w.Code, w.Body.String())
	}
	var polResp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &polResp)
	polTS := polResp["updated_at"].(string)

	w = doAuthedJSON(t, srv, cookies, "PUT", "/api/network-policies/pol1", map[string]any{
		"id": "pol1", "name": "Policy 1b", "updated_at": staleTS,
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for stale policy update, got %d %s", w.Code, w.Body.String())
	}
	w = doAuthedJSON(t, srv, cookies, "PUT", "/api/network-policies/pol1", map[string]any{
		"id": "pol1", "name": "Policy 1b", "updated_at": polTS,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid policy update, got %d %s", w.Code, w.Body.String())
	}

	// 3. LookingGlassTask
	w = doAuthedJSON(t, srv, cookies, "POST", "/api/looking-glass/tasks", map[string]any{
		"name": "LG Task 1", "command_tmpl": "echo hi",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create lg task: %d %s", w.Code, w.Body.String())
	}
	var lgResp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &lgResp)
	lgID := lgResp["id"].(string)
	lgTS := lgResp["updated_at"].(string)

	w = doAuthedJSON(t, srv, cookies, "PUT", "/api/looking-glass/tasks/"+lgID, map[string]any{
		"id": lgID, "name": "LG Task 1b", "command_tmpl": "echo hi2", "updated_at": staleTS,
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for stale lg task update, got %d %s", w.Code, w.Body.String())
	}
	w = doAuthedJSON(t, srv, cookies, "PUT", "/api/looking-glass/tasks/"+lgID, map[string]any{
		"id": lgID, "name": "LG Task 1b", "command_tmpl": "echo hi2", "updated_at": lgTS,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid lg task update, got %d %s", w.Code, w.Body.String())
	}

	// 4. App + RenameApp + AppVariable
	w = doAuthedJSON(t, srv, cookies, "POST", "/api/apps", map[string]any{
		"name": "app1", "app_type": "script", "main_content": "#!/bin/sh\necho ok",
		"node_selector": map[string]string{},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create app1: %d %s", w.Code, w.Body.String())
	}
	var appResp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &appResp)
	appID := appResp["id"].(string)
	appTS := appResp["updated_at"].(string)

	w = doAuthedJSON(t, srv, cookies, "PUT", "/api/apps/"+appID, map[string]any{
		"id": appID, "name": "app1", "app_type": "script", "main_content": "#!/bin/sh\necho 2",
		"node_selector": map[string]string{}, "updated_at": staleTS,
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for stale app update, got %d %s", w.Code, w.Body.String())
	}
	time.Sleep(2 * time.Millisecond)
	w = doAuthedJSON(t, srv, cookies, "PUT", "/api/apps/"+appID, map[string]any{
		"id": appID, "name": "app1", "app_type": "script", "main_content": "#!/bin/sh\necho 2",
		"node_selector": map[string]string{}, "updated_at": appTS,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid app update, got %d %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &appResp)
	appTS2 := appResp["updated_at"].(string)

	w = doAuthedJSON(t, srv, cookies, "POST", "/api/apps/"+appID+"/rename", map[string]any{
		"new_name": "app1-renamed", "updated_at": appTS,
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for stale app rename, got %d %s", w.Code, w.Body.String())
	}
	w = doAuthedJSON(t, srv, cookies, "POST", "/api/apps/"+appID+"/rename", map[string]any{
		"new_name": "app1-renamed", "updated_at": appTS2,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid app rename, got %d %s", w.Code, w.Body.String())
	}

	// AppVariable
	w = doAuthedJSON(t, srv, cookies, "POST", "/api/apps/variables", map[string]any{
		"key": "MY_VAR", "value": "v1",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create app var: %d %s", w.Code, w.Body.String())
	}
	var varResp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &varResp)
	varTS := varResp["updated_at"].(string)

	w = doAuthedJSON(t, srv, cookies, "POST", "/api/apps/variables", map[string]any{
		"key": "MY_VAR", "value": "v2", "updated_at": staleTS,
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for stale app var update, got %d %s", w.Code, w.Body.String())
	}
	w = doAuthedJSON(t, srv, cookies, "POST", "/api/apps/variables", map[string]any{
		"key": "MY_VAR", "value": "v2", "updated_at": varTS,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid app var update, got %d %s", w.Code, w.Body.String())
	}

	// 5. CronTask
	w = doAuthedJSON(t, srv, cookies, "POST", "/api/cron-tasks", map[string]any{
		"name": "cron1", "task_type": "ping", "cron_expr": "*/5 * * * *",
		"selector": map[string]string{"name": "node1-renamed"},
		"params":   map[string]string{"target": "1.1.1.1"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create cron task: %d %s", w.Code, w.Body.String())
	}
	var cronResp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &cronResp)
	cronID := cronResp["id"].(string)
	cronTS := cronResp["updated_at"].(string)

	w = doAuthedJSON(t, srv, cookies, "PUT", "/api/cron-tasks/"+cronID, map[string]any{
		"id": cronID, "name": "cron1b", "task_type": "ping", "cron_expr": "*/5 * * * *",
		"selector": map[string]string{"name": "node1-renamed"},
		"params":   map[string]string{"target": "1.1.1.1"},
		"updated_at": staleTS,
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for stale cron task update, got %d %s", w.Code, w.Body.String())
	}
	w = doAuthedJSON(t, srv, cookies, "PUT", "/api/cron-tasks/"+cronID, map[string]any{
		"id": cronID, "name": "cron1b", "task_type": "ping", "cron_expr": "*/5 * * * *",
		"selector": map[string]string{"name": "node1-renamed"},
		"params":   map[string]string{"target": "1.1.1.1"},
		"updated_at": cronTS,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid cron task update, got %d %s", w.Code, w.Body.String())
	}

	// 6. SSHKeyRule
	w = doAuthedJSON(t, srv, cookies, "POST", "/api/ssh-keys/rules", map[string]any{
		"id": "rule1", "type": "authorized_keys", "source_keys": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl test@example",
		"dst_selector": map[string]string{"name": "node1-renamed"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create ssh rule: %d %s", w.Code, w.Body.String())
	}
	var sshResp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &sshResp)
	sshTS := sshResp["updated_at"].(string)

	w = doAuthedJSON(t, srv, cookies, "PUT", "/api/ssh-keys/rules/rule1", map[string]any{
		"id": "rule1", "type": "authorized_keys", "source_keys": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl test2@example",
		"dst_selector": map[string]string{"name": "node1-renamed"}, "updated_at": staleTS,
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for stale ssh rule update, got %d %s", w.Code, w.Body.String())
	}
	w = doAuthedJSON(t, srv, cookies, "PUT", "/api/ssh-keys/rules/rule1", map[string]any{
		"id": "rule1", "type": "authorized_keys", "source_keys": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl test2@example",
		"dst_selector": map[string]string{"name": "node1-renamed"}, "updated_at": sshTS,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid ssh rule update, got %d %s", w.Code, w.Body.String())
	}
}
