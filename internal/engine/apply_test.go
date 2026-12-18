package engine

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"easy42/internal/config"
)

func setupTestManager(t *testing.T) (*Manager, string) {
	tmpDir, err := os.MkdirTemp("", "easy42-apply-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}

	store := config.NewStore(tmpDir)
	_, err = store.Initialize()
	if err != nil {
		t.Fatalf("failed to initialize store: %v", err)
	}

	mgr := NewManager(store)
	cfg := store.Get()
	cfg.Nodes = append(cfg.Nodes, config.Node{
		Name:         "foobar",
		Host:         "foobar.test",
		IP:           "192.168.142.202",
		IP6:          "fd42:a159:f9f0:8000::ca",
		Interface:    "dummy0",
		ASN:          4224420202,
		Table:        254,
		StaticRoutes: []string{"0.0.0.0/0", "::/0"},
	})
	if err := store.Save(cfg); err != nil {
		t.Fatalf("failed to save initial config: %v", err)
	}

	return mgr, tmpDir
}

func TestApply_PreviewSingleNode(t *testing.T) {
	mgr, tmpDir := setupTestManager(t)
	defer os.RemoveAll(tmpDir)
	defer mgr.Close()

	patch := `{
		"nodes": [
			{
				"name": "foobar",
				"static_routes": [
					"1.2.3.4",
					"192.168.100.0/24"
				]
			}
		]
	}`

	preview, err := mgr.PreviewApply(patch)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !preview.Valid {
		t.Fatalf("expected preview to be valid")
	}
	if preview.Summary.ModifiedNodes != 1 {
		t.Errorf("expected 1 modified node, got %d", preview.Summary.ModifiedNodes)
	}
	if len(preview.Nodes) != 1 || preview.Nodes[0].Name != "foobar" {
		t.Fatalf("unexpected nodes diff: %+v", preview.Nodes)
	}

	// Verify original config is untouched
	node, err := mgr.GetNode("foobar")
	if err != nil {
		t.Fatalf("failed to get node: %v", err)
	}
	if len(node.StaticRoutes) != 2 || node.StaticRoutes[0] != "0.0.0.0/0" {
		t.Errorf("original node was modified during preview: %+v", node.StaticRoutes)
	}
}

func TestApply_ExecuteSingleNode(t *testing.T) {
	mgr, tmpDir := setupTestManager(t)
	defer os.RemoveAll(tmpDir)
	defer mgr.Close()

	patch := `{
		"nodes": [
			{
				"name": "foobar",
				"static_routes": [
					"1.2.3.4",
					"192.168.100.0/24"
				]
			}
		]
	}`

	res, err := mgr.ApplyConfigChange(patch)
	if err != nil {
		t.Fatalf("failed to apply config change: %v", err)
	}

	if !res.Success {
		t.Fatalf("expected success = true")
	}
	if len(res.AffectedNodes) != 1 || res.AffectedNodes[0] != "foobar" {
		t.Errorf("expected affected nodes ['foobar'], got %v", res.AffectedNodes)
	}

	// Verify node static routes updated
	node, err := mgr.GetNode("foobar")
	if err != nil {
		t.Fatalf("failed to get node: %v", err)
	}
	if len(node.StaticRoutes) != 2 || node.StaticRoutes[0] != "1.2.3.4" || node.StaticRoutes[1] != "192.168.100.0/24" {
		t.Errorf("unexpected updated static routes: %+v", node.StaticRoutes)
	}

	// Verify backup file exists
	bakPath := filepath.Join(tmpDir, "config.json.bak")
	if _, err := os.Stat(bakPath); err != nil {
		t.Errorf("backup file was not created: %v", err)
	}
}

func TestApply_CreateNewNodeViaApply(t *testing.T) {
	mgr, tmpDir := setupTestManager(t)
	defer os.RemoveAll(tmpDir)
	defer mgr.Close()

	patch := `{
		"nodes": [
			{
				"name": "fra01",
				"host": "fra.test",
				"ip": "192.168.142.10",
				"ip6": "fd42:a159:f9f0:8000::10",
				"asn": 4224420010
			}
		]
	}`

	res, err := mgr.ApplyConfigChange(patch)
	if err != nil {
		t.Fatalf("failed to apply new node: %v", err)
	}

	if res.Summary.AddedNodes != 1 {
		t.Errorf("expected 1 added node, got %d", res.Summary.AddedNodes)
	}

	node, err := mgr.GetNode("fra01")
	if err != nil {
		t.Fatalf("new node was not found: %v", err)
	}
	if node.ASN != 4224420010 {
		t.Errorf("expected ASN 4224420010, got %d", node.ASN)
	}
}

func TestApply_SavedConfigChanges(t *testing.T) {
	mgr, tmpDir := setupTestManager(t)
	defer os.RemoveAll(tmpDir)
	defer mgr.Close()

	validSnippet := `{
		"nodes": [
			{
				"name": "foobar",
				"static_routes": ["1.1.1.1/32"]
			}
		]
	}`

	// 1. Save valid change
	saved, err := mgr.SaveConfigChange(config.ConfigChange{
		Name:    "Update foobar DNS route",
		Content: validSnippet,
	})
	if err != nil {
		t.Fatalf("failed to save config change: %v", err)
	}
	if saved.ID == "" {
		t.Fatalf("expected generated ID")
	}

	// 2. Try to save invalid change (should fail strict verification)
	invalidSnippet := `{
		"nodes": [
			{
				"name": "foobar",
				"static_routes": ["not-a-valid-cidr-or-ip"]
			}
		]
	}`
	_, err = mgr.SaveConfigChange(config.ConfigChange{
		Name:    "Bad route",
		Content: invalidSnippet,
	})
	if err == nil {
		t.Fatalf("expected error saving invalid config change, got nil")
	}

	// 3. List saved changes
	list := mgr.ListConfigChanges()
	if len(list) != 1 {
		t.Fatalf("expected 1 saved change, got %d", len(list))
	}

	// 3b. Overwrite snippet with same name (case-insensitive, no ID passed)
	updatedSnippet := `{
		"nodes": [
			{
				"name": "foobar",
				"static_routes": ["2.2.2.2/32"]
			}
		]
	}`
	saved2, err := mgr.SaveConfigChange(config.ConfigChange{
		Name:    "update foobar dns route",
		Content: updatedSnippet,
	})
	if err != nil {
		t.Fatalf("failed to overwrite config change with same name: %v", err)
	}
	if saved2.ID != saved.ID {
		t.Fatalf("expected overwritten snippet to retain ID %s, got %s", saved.ID, saved2.ID)
	}
	if len(mgr.ListConfigChanges()) != 1 {
		t.Fatalf("expected still exactly 1 snippet after overwrite, got %d", len(mgr.ListConfigChanges()))
	}

	// 4. Apply saved change
	res, err := mgr.ApplySavedConfigChange(saved.ID)
	if err != nil {
		t.Fatalf("failed to apply saved change: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected apply success")
	}

	node, _ := mgr.GetNode("foobar")
	if len(node.StaticRoutes) != 1 || node.StaticRoutes[0] != "2.2.2.2/32" {
		t.Errorf("expected route 2.2.2.2/32, got %v", node.StaticRoutes)
	}

	// 5. Delete saved change
	if err := mgr.DeleteConfigChange(saved.ID); err != nil {
		t.Fatalf("failed to delete saved change: %v", err)
	}
	if len(mgr.ListConfigChanges()) != 0 {
		t.Errorf("expected 0 saved changes after delete")
	}
}

func TestApply_NodeCaption(t *testing.T) {
	mgr, tmpDir := setupTestManager(t)
	defer os.RemoveAll(tmpDir)
	defer mgr.Close()

	patch := `{
		"nodes": [
			{
				"name": "foobar",
				"caption": "Frankfurt Edge Node"
			}
		]
	}`

	preview, err := mgr.PreviewApply(patch)
	if err != nil {
		t.Fatalf("unexpected error previewing caption patch: %v", err)
	}
	if !preview.Valid {
		t.Fatalf("expected preview to be valid")
	}
	if len(preview.Nodes) != 1 || len(preview.Nodes[0].Changes) != 1 {
		t.Fatalf("expected 1 change on foobar, got %+v", preview.Nodes)
	}
	if preview.Nodes[0].Changes[0].Field != "caption" || preview.Nodes[0].Changes[0].NewValue != "Frankfurt Edge Node" {
		t.Fatalf("unexpected diff: %+v", preview.Nodes[0].Changes)
	}

	res, err := mgr.ApplyConfigChange(patch)
	if err != nil {
		t.Fatalf("unexpected error executing caption patch: %v", err)
	}
	if !res.Success {
		t.Fatalf("apply failed: %+v", res)
	}

	node, err := mgr.GetNode("foobar")
	if err != nil {
		t.Fatalf("failed to get node: %v", err)
	}
	if node.Caption != "Frankfurt Edge Node" {
		t.Errorf("expected node caption 'Frankfurt Edge Node', got %q", node.Caption)
	}
}

func TestApply_NodeRouteReflector(t *testing.T) {
	mgr, tmpDir := setupTestManager(t)
	defer os.RemoveAll(tmpDir)
	defer mgr.Close()

	patch := `{
		"nodes": [
			{
				"name": "foobar",
				"route_reflector": true
			}
		]
	}`

	preview, err := mgr.PreviewApply(patch)
	if err != nil {
		t.Fatalf("unexpected error previewing route_reflector patch: %v", err)
	}
	if !preview.Valid {
		t.Fatalf("expected preview to be valid")
	}
	if len(preview.Nodes) != 1 || len(preview.Nodes[0].Changes) != 1 {
		t.Fatalf("expected 1 change on foobar, got %+v", preview.Nodes)
	}
	if preview.Nodes[0].Changes[0].Field != "route_reflector" || preview.Nodes[0].Changes[0].NewValue != true {
		t.Fatalf("unexpected diff: %+v", preview.Nodes[0].Changes)
	}

	res, err := mgr.ApplyConfigChange(patch)
	if err != nil {
		t.Fatalf("unexpected error executing route_reflector patch: %v", err)
	}
	if !res.Success {
		t.Fatalf("apply failed: %+v", res)
	}

	node, err := mgr.GetNode("foobar")
	if err != nil {
		t.Fatalf("failed to get node: %v", err)
	}
	if !node.RouteReflector {
		t.Errorf("expected node route_reflector to be true, got %v", node.RouteReflector)
	}
}

func TestApply_StaticRoutesDelta(t *testing.T) {
	mgr, tmpDir := setupTestManager(t)
	defer os.RemoveAll(tmpDir)
	defer mgr.Close()

	// Initial node has static_routes: ["0.0.0.0/0", "::/0"] (from setupTestManager)

	// 1. Add new routes using static_routes_add
	patchAdd := `{
		"nodes": [
			{
				"name": "foobar",
				"static_routes_add": [
					"1.2.3.4",
					"192.168.100.0/24"
				]
			}
		]
	}`

	preview, err := mgr.PreviewApply(patchAdd)
	if err != nil {
		t.Fatalf("unexpected error previewing static_routes_add: %v", err)
	}
	if !preview.Valid {
		t.Fatalf("expected preview to be valid")
	}
	if preview.Summary.ModifiedNodes != 1 {
		t.Fatalf("expected 1 modified node, got %d", preview.Summary.ModifiedNodes)
	}
	if len(preview.Nodes[0].Changes) != 1 || preview.Nodes[0].Changes[0].Field != "static_routes" {
		t.Fatalf("expected 1 change on static_routes, got %+v", preview.Nodes[0].Changes)
	}

	res, err := mgr.ApplyConfigChange(patchAdd)
	if err != nil {
		t.Fatalf("unexpected error applying static_routes_add: %v", err)
	}
	if !res.Success {
		t.Fatalf("apply failed")
	}

	node, err := mgr.GetNode("foobar")
	if err != nil {
		t.Fatalf("failed to get node: %v", err)
	}
	expected := []string{"0.0.0.0/0", "::/0", "1.2.3.4", "192.168.100.0/24"}
	if len(node.StaticRoutes) != len(expected) {
		t.Fatalf("expected %d routes, got %d: %v", len(expected), len(node.StaticRoutes), node.StaticRoutes)
	}
	for i, r := range expected {
		if node.StaticRoutes[i] != r {
			t.Errorf("expected route [%d]=%s, got %s", i, r, node.StaticRoutes[i])
		}
	}

	// 2. Idempotency: applying the exact same static_routes_add when node already includes them must do nothing
	previewIdempotent, err := mgr.PreviewApply(patchAdd)
	if err != nil {
		t.Fatalf("unexpected error previewing idempotent patch: %v", err)
	}
	if !previewIdempotent.Valid {
		t.Fatalf("expected preview to be valid")
	}
	if previewIdempotent.Summary.ModifiedNodes != 0 || previewIdempotent.Summary.TotalChanges != 0 {
		t.Fatalf("expected 0 modified nodes and 0 changes when routes already present, got %d nodes / %d changes",
			previewIdempotent.Summary.ModifiedNodes, previewIdempotent.Summary.TotalChanges)
	}
	if len(previewIdempotent.Nodes) != 0 {
		t.Fatalf("expected empty nodes diff for no-op change, got %+v", previewIdempotent.Nodes)
	}

	resIdempotent, err := mgr.ApplyConfigChange(patchAdd)
	if err != nil {
		t.Fatalf("unexpected error applying idempotent patch: %v", err)
	}
	if len(resIdempotent.AffectedNodes) != 0 {
		t.Errorf("expected 0 affected nodes for idempotent apply, got %v", resIdempotent.AffectedNodes)
	}

	// 3. Delete routes using static_routes_del
	patchDel := `{
		"nodes": [
			{
				"name": "foobar",
				"static_routes_del": [
					"1.2.3.4"
				]
			}
		]
	}`

	resDel, err := mgr.ApplyConfigChange(patchDel)
	if err != nil {
		t.Fatalf("unexpected error applying static_routes_del: %v", err)
	}
	if len(resDel.AffectedNodes) != 1 {
		t.Errorf("expected 1 affected node, got %d", len(resDel.AffectedNodes))
	}

	nodeAfterDel, _ := mgr.GetNode("foobar")
	expectedAfterDel := []string{"0.0.0.0/0", "::/0", "192.168.100.0/24"}
	if len(nodeAfterDel.StaticRoutes) != len(expectedAfterDel) {
		t.Fatalf("expected %d routes after del, got %d: %v", len(expectedAfterDel), len(nodeAfterDel.StaticRoutes), nodeAfterDel.StaticRoutes)
	}
	for i, r := range expectedAfterDel {
		if nodeAfterDel.StaticRoutes[i] != r {
			t.Errorf("expected route [%d]=%s, got %s", i, r, nodeAfterDel.StaticRoutes[i])
		}
	}

	// 4. Deleting a route that doesn't exist is a no-op
	patchDelNonExistent := `{
		"nodes": [
			{
				"name": "foobar",
				"static_routes_del": [
					"10.0.0.0/8"
				]
			}
		]
	}`
	previewNonExistent, err := mgr.PreviewApply(patchDelNonExistent)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if previewNonExistent.Summary.TotalChanges != 0 || len(previewNonExistent.Nodes) != 0 {
		t.Errorf("expected 0 changes for deleting non-existent route, got %d", previewNonExistent.Summary.TotalChanges)
	}
}

func TestApply_TagsDelta(t *testing.T) {
	mgr, tmpDir := setupTestManager(t)
	defer os.RemoveAll(tmpDir)
	defer mgr.Close()

	// Give foobar an initial tag
	patchInit := `{
		"nodes": [
			{
				"name": "foobar",
				"tags": ["core", "gateway"]
			}
		]
	}`
	_, _ = mgr.ApplyConfigChange(patchInit)

	// Add tag "edge" and delete tag "gateway"
	patchDelta := `{
		"nodes": [
			{
				"name": "foobar",
				"tags_add": ["edge"],
				"tags_del": ["gateway"]
			}
		]
	}`
	res, err := mgr.ApplyConfigChange(patchDelta)
	if err != nil {
		t.Fatalf("failed to apply tags delta: %v", err)
	}
	if len(res.AffectedNodes) != 1 {
		t.Fatalf("expected 1 affected node, got %d", len(res.AffectedNodes))
	}

	node, _ := mgr.GetNode("foobar")
	if len(node.Tags) != 2 || node.Tags[0] != "core" || node.Tags[1] != "edge" {
		t.Errorf("unexpected tags after delta: %v", node.Tags)
	}
}

func TestApply_AtStaticRoutes(t *testing.T) {
	mgr, tmpDir := setupTestManager(t)
	defer os.RemoveAll(tmpDir)
	defer mgr.Close()

	patchAdd := `{
		"nodes": [
			{
				"name": "foobar",
				"static_routes_add": [
					"@192.168.100.0/24"
				]
			}
		]
	}`

	res, err := mgr.ApplyConfigChange(patchAdd)
	if err != nil {
		t.Fatalf("failed to apply @ static route: %v", err)
	}
	if !res.Success {
		t.Fatalf("apply failed")
	}

	node, err := mgr.GetNode("foobar")
	if err != nil {
		t.Fatalf("failed to get node: %v", err)
	}
	found := false
	for _, r := range node.StaticRoutes {
		if r == "@192.168.100.0/24" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected @192.168.100.0/24 in static routes, got %v", node.StaticRoutes)
	}

	// Idempotency: re-adding @192.168.100.0/24 should result in 0 changes
	preview, err := mgr.PreviewApply(patchAdd)
	if err != nil {
		t.Fatalf("preview failed: %v", err)
	}
	if preview.Summary.TotalChanges != 0 {
		t.Fatalf("expected 0 changes on idempotent add of @ route, got %d", preview.Summary.TotalChanges)
	}

	// Delete @192.168.100.0/24
	patchDel := `{
		"nodes": [
			{
				"name": "foobar",
				"static_routes_del": [
					"@192.168.100.0/24"
				]
			}
		]
	}`
	resDel, err := mgr.ApplyConfigChange(patchDel)
	if err != nil || !resDel.Success {
		t.Fatalf("failed to delete @ static route: %v", err)
	}
	nodeAfterDel, err := mgr.GetNode("foobar")
	if err != nil {
		t.Fatalf("failed to get node: %v", err)
	}
	for _, r := range nodeAfterDel.StaticRoutes {
		if r == "@192.168.100.0/24" {
			t.Fatalf("@192.168.100.0/24 was not deleted: %v", nodeAfterDel.StaticRoutes)
		}
	}
}

func TestApply_CreateAndUpdateApp(t *testing.T) {
	mgr, tmpDir := setupTestManager(t)
	defer os.RemoveAll(tmpDir)
	defer mgr.Close()

	// 1. Preview creating an app
	patchCreate := `{
		"apps": [
			{
				"name": "myapp",
				"app_type": "docker",
				"main_content": "services:\n  web:\n    image: nginx\n",
				"env_content": "PORT=80\n",
				"description": "My Web App",
				"tags": ["web", "prod"],
				"enabled": true
			}
		]
	}`

	preview, err := mgr.PreviewApply(patchCreate)
	if err != nil {
		t.Fatalf("PreviewApply failed: %v", err)
	}
	if !preview.Valid {
		t.Fatalf("expected preview to be valid")
	}
	if preview.Summary.AddedApps != 1 {
		t.Errorf("expected 1 added app, got %d", preview.Summary.AddedApps)
	}
	if len(preview.Apps) != 1 || preview.Apps[0].Name != "myapp" || preview.Apps[0].Action != "create" {
		t.Fatalf("unexpected apps preview: %+v", preview.Apps)
	}

	// 2. Execute apply creating the app
	res, err := mgr.ApplyConfigChange(patchCreate)
	if err != nil {
		t.Fatalf("ApplyConfigChange failed: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected success = true")
	}
	if res.Summary.AddedApps != 1 {
		t.Errorf("expected 1 added app, got %d", res.Summary.AddedApps)
	}
	if len(res.AffectedApps) != 1 || res.AffectedApps[0] != "myapp" {
		t.Errorf("expected affected apps ['myapp'], got %v", res.AffectedApps)
	}

	app, err := mgr.FindAppByName("myapp")
	if err != nil {
		t.Fatalf("FindAppByName failed: %v", err)
	}
	if app.Description != "My Web App" || !app.Enabled {
		t.Errorf("unexpected app state: %+v", app)
	}
	if len(app.Tags) != 2 || app.Tags[0] != "web" || app.Tags[1] != "prod" {
		t.Errorf("expected app tags ['web', 'prod'], got %v", app.Tags)
	}

	// 3. Update existing app
	patchUpdate := `{
		"apps": [
			{
				"name": "myapp",
				"description": "Updated Web App",
				"tags_add": ["edge"],
				"tags_del": ["prod"],
				"enabled": false
			}
		]
	}`

	previewUpdate, err := mgr.PreviewApply(patchUpdate)
	if err != nil {
		t.Fatalf("PreviewApply update failed: %v", err)
	}
	if previewUpdate.Summary.ModifiedApps != 1 {
		t.Errorf("expected 1 modified app, got %d", previewUpdate.Summary.ModifiedApps)
	}
	if len(previewUpdate.Apps) != 1 || previewUpdate.Apps[0].Action != "update" {
		t.Fatalf("unexpected apps update preview: %+v", previewUpdate.Apps)
	}

	resUpdate, err := mgr.ApplyConfigChange(patchUpdate)
	if err != nil {
		t.Fatalf("ApplyConfigChange update failed: %v", err)
	}
	if resUpdate.Summary.ModifiedApps != 1 {
		t.Errorf("expected 1 modified app, got %d", resUpdate.Summary.ModifiedApps)
	}

	updatedApp, err := mgr.FindAppByName("myapp")
	if err != nil {
		t.Fatalf("FindAppByName after update failed: %v", err)
	}
	if updatedApp.Description != "Updated Web App" || updatedApp.Enabled {
		t.Errorf("expected description 'Updated Web App' and enabled=false, got %+v", updatedApp)
	}
	if len(updatedApp.Tags) != 2 || updatedApp.Tags[0] != "web" || updatedApp.Tags[1] != "edge" {
		t.Errorf("expected updated app tags ['web', 'edge'], got %v", updatedApp.Tags)
	}
}

func TestApply_AdditionalResourceTypes(t *testing.T) {
	mgr, tmpDir := setupTestManager(t)
	defer os.RemoveAll(tmpDir)
	defer mgr.Close()

	// 1. Create all 6 resource types via ApplyConfigChange
	createPatch := `{
		"network_policies": [
			{
				"id": "pol-edge",
				"name": "Edge Policy",
				"description": "Initial policy",
				"cost": 150,
				"reject_internet": true
			}
		],
		"blocks": [
			{
				"id": "blk-eu",
				"name": "EU Region",
				"color": "#3b82f6",
				"x": 10,
				"y": 20,
				"nodes": ["foobar"]
			}
		],
		"templates": [
			{
				"id": "tmpl-bird",
				"name": "Custom BIRD",
				"type": "bird",
				"content": "router id {{ .ip }};"
			}
		],
		"server_tasks": [
			{
				"id": "update_roa",
				"cron_expr": "0 */2 * * *",
				"enabled": false
			}
		],
		"cron_tasks": [
			{
				"id": "cron-ping",
				"name": "Ping Check",
				"task_type": "ping",
				"cron_expr": "*/5 * * * *",
				"selector": {"all": "1"},
				"params": {"target": "1.1.1.1"}
			}
		],
		"ssh_key_rules": [
			{
				"id": "ssh-admin",
				"type": "authorized_keys",
				"source_keys": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA test@host",
				"dst_selector": {"all": "1"},
				"enabled": true
			}
		]
	}`

	preview, err := mgr.PreviewApply(createPatch)
	if err != nil {
		t.Fatalf("PreviewApply failed: %v", err)
	}
	if !preview.Valid {
		t.Fatalf("expected preview to be valid")
	}
	if preview.Summary.AddedNetworkPolicies != 1 ||
		preview.Summary.AddedBlocks != 1 ||
		preview.Summary.AddedTemplates != 1 ||
		preview.Summary.ModifiedServerTasks != 1 ||
		preview.Summary.AddedCronTasks != 1 ||
		preview.Summary.AddedSSHKeyRules != 1 {
		t.Fatalf("unexpected summary counts: %+v", preview.Summary)
	}

	res, err := mgr.ApplyConfigChange(createPatch)
	if err != nil {
		t.Fatalf("ApplyConfigChange failed: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected success = true")
	}

	cfg := mgr.store.Get()
	if len(cfg.NetworkPolicies) != 1 || cfg.NetworkPolicies[0].ID != "pol-edge" || cfg.NetworkPolicies[0].Cost != 150 {
		t.Errorf("unexpected network policies: %+v", cfg.NetworkPolicies)
	}
	if len(cfg.Blocks) != 1 || cfg.Blocks[0].ID != "blk-eu" || cfg.Blocks[0].Name != "EU Region" {
		t.Errorf("unexpected blocks: %+v", cfg.Blocks)
	}
	if len(cfg.Templates) != 1 || cfg.Templates[0].ID != "tmpl-bird" || cfg.Templates[0].Type != "bird" {
		t.Errorf("unexpected templates: %+v", cfg.Templates)
	}
	var foundServerTask bool
	for _, st := range cfg.ServerTasks {
		if st.ID == "update_roa" {
			foundServerTask = true
			if st.CronExpr != "0 */2 * * *" || st.Enabled {
				t.Errorf("unexpected update_roa task: %+v", st)
			}
		}
	}
	if !foundServerTask {
		t.Errorf("expected update_roa in server_tasks")
	}
	if len(cfg.CronTasks) != 1 || cfg.CronTasks[0].ID != "cron-ping" || cfg.CronTasks[0].Params["target"] != "1.1.1.1" {
		t.Errorf("unexpected cron tasks: %+v", cfg.CronTasks)
	}
	if len(cfg.SSHKeyRules) != 1 || cfg.SSHKeyRules[0].ID != "ssh-admin" || !cfg.SSHKeyRules[0].Enabled {
		t.Errorf("unexpected ssh key rules: %+v", cfg.SSHKeyRules)
	}

	// 2. Partial update of all 6 resource types by ID
	updatePatch := `{
		"network_policies": [
			{
				"id": "pol-edge",
				"cost": 200
			}
		],
		"blocks": [
			{
				"id": "blk-eu",
				"x": 50
			}
		],
		"templates": [
			{
				"id": "tmpl-bird",
				"description": "Updated BIRD template"
			}
		],
		"server_tasks": [
			{
				"id": "update_roa",
				"enabled": true
			}
		],
		"cron_tasks": [
			{
				"id": "cron-ping",
				"enabled": false
			}
		],
		"ssh_key_rules": [
			{
				"id": "ssh-admin",
				"enabled": false
			}
		]
	}`

	resUpdate, err := mgr.ApplyConfigChange(updatePatch)
	if err != nil {
		t.Fatalf("ApplyConfigChange update failed: %v", err)
	}
	if resUpdate.Summary.ModifiedNetworkPolicies != 1 ||
		resUpdate.Summary.ModifiedBlocks != 1 ||
		resUpdate.Summary.ModifiedTemplates != 1 ||
		resUpdate.Summary.ModifiedServerTasks != 1 ||
		resUpdate.Summary.ModifiedCronTasks != 1 ||
		resUpdate.Summary.ModifiedSSHKeyRules != 1 {
		t.Fatalf("unexpected update summary counts: %+v", resUpdate.Summary)
	}

	cfg = mgr.store.Get()
	if cfg.NetworkPolicies[0].Cost != 200 || cfg.NetworkPolicies[0].Name != "Edge Policy" {
		t.Errorf("expected partial update to preserve name and update cost, got %+v", cfg.NetworkPolicies[0])
	}
	if cfg.Blocks[0].X != 50 || cfg.Blocks[0].Y != 20 {
		t.Errorf("expected partial update to preserve Y=20 and update X=50, got %+v", cfg.Blocks[0])
	}
	if cfg.Templates[0].Description != "Updated BIRD template" || cfg.Templates[0].Content == "" {
		t.Errorf("expected partial update to preserve content and update description, got %+v", cfg.Templates[0])
	}
	if cfg.CronTasks[0].Enabled || cfg.CronTasks[0].Name != "Ping Check" {
		t.Errorf("expected cron task disabled with name preserved, got %+v", cfg.CronTasks[0])
	}
	if cfg.SSHKeyRules[0].Enabled || cfg.SSHKeyRules[0].Type != "authorized_keys" {
		t.Errorf("expected ssh key rule disabled with type preserved, got %+v", cfg.SSHKeyRules[0])
	}
}

func setupUnlockedTestManager(t *testing.T) (*Manager, string) {
	t.Helper()
	tmpDir, err := os.MkdirTemp("", "easy42-apply-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	store := config.NewStore(tmpDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("failed to initialize store: %v", err)
	}
	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("failed to unlock vault: %v", err)
	}
	return mgr, tmpDir
}

func TestApply_MultipleLinksBetweenSameNodePair(t *testing.T) {
	mgr, tmpDir := setupUnlockedTestManager(t)
	defer os.RemoveAll(tmpDir)
	defer mgr.Close()

	// Setup two managed nodes
	if err := mgr.AddNode(config.Node{Name: "node-a", Host: "1.1.1.1", IP: "172.20.1.10", IP6: "fd00::10"}); err != nil {
		t.Fatalf("AddNode node-a failed: %v", err)
	}
	if err := mgr.AddNode(config.Node{Name: "node-b", Host: "2.2.2.2", IP: "172.20.1.11", IP6: "fd00::11"}); err != nil {
		t.Fatalf("AddNode node-b failed: %v", err)
	}

	// Create 1st link normally
	link1, err := mgr.AddLinkWithOptions("node-a", "node-b", nil, nil, []string{"primary"}, true)
	if err != nil {
		t.Fatalf("AddLink 1 failed: %v", err)
	}
	if link1.From.Interface != "wg42node-b" || link1.To.Interface != "wg42node-a" {
		t.Fatalf("unexpected link1 interfaces: %s / %s", link1.From.Interface, link1.To.Interface)
	}

	// 1. Create a 2nd link between the same node pair via ApplyConfigChange
	createSecondPatch := `{
		"links": [
			{
				"from": { "name": "node-b", "interface": "wg42node-a1", "cost": 250 },
				"to": { "name": "node-a" },
				"assign_ipv4": true,
				"tags": ["backup"],
				"note": "second link"
			}
		]
	}`
	preview, err := mgr.PreviewApply(createSecondPatch)
	if err != nil {
		t.Fatalf("PreviewApply 2nd link failed: %v", err)
	}
	if preview.Summary.AddedLinks != 1 || preview.Summary.ModifiedLinks != 0 {
		t.Fatalf("expected 1 added link and 0 modified, got %+v", preview.Summary)
	}

	res, err := mgr.ApplyConfigChange(createSecondPatch)
	if err != nil {
		t.Fatalf("ApplyConfigChange 2nd link failed: %v", err)
	}
	if res.Summary.AddedLinks != 1 {
		t.Fatalf("expected AddedLinks=1, got %d", res.Summary.AddedLinks)
	}

	links := mgr.GetLinks()
	if len(links) != 2 {
		t.Fatalf("expected 2 links, got %d", len(links))
	}
	l1, l2 := links[0], links[1]
	if l1.From.Interface != "wg42node-b" || l1.To.Interface != "wg42node-a" || l1.Note != "" {
		t.Errorf("link1 was unexpectedly modified: %+v", l1)
	}
	if l2.From.Name != "node-a" || l2.To.Name != "node-b" {
		t.Errorf("expected link2 to be normalized lexicographically (node-a -> node-b), got %s -> %s", l2.From.Name, l2.To.Name)
	}
	if l2.From.Interface != "wg42node-b1" || l2.To.Interface != "wg42node-a1" {
		t.Errorf("expected link2 interfaces wg42node-b1 / wg42node-a1, got %s / %s", l2.From.Interface, l2.To.Interface)
	}
	if l2.From.ListenPort == 0 || l2.From.ListenPort == l1.From.ListenPort {
		t.Errorf("expected distinct non-zero From.ListenPort for link2, got l1=%d l2=%d", l1.From.ListenPort, l2.From.ListenPort)
	}
	if l2.To.ListenPort == 0 || l2.To.ListenPort == l1.To.ListenPort {
		t.Errorf("expected distinct non-zero To.ListenPort for link2, got l1=%d l2=%d", l1.To.ListenPort, l2.To.ListenPort)
	}
	if l2.From.Address4 == "" || l2.From.Address4 == l1.From.Address4 {
		t.Errorf("expected distinct IPv4 link-local for link2, got l1=%s l2=%s", l1.From.Address4, l2.From.Address4)
	}
	if l2.From.Address == "" || l2.From.Address == l1.From.Address {
		t.Errorf("expected distinct IPv6 link-local (+1) for link2 From, got l1=%s l2=%s", l1.From.Address, l2.From.Address)
	}
	if l2.To.Address == "" || l2.To.Address == l1.To.Address {
		t.Errorf("expected distinct IPv6 link-local (+1) for link2 To, got l1=%s l2=%s", l1.To.Address, l2.To.Address)
	}
	if l2.To.Cost != 250 {
		t.Errorf("expected link2 To.Cost=250 (node-b side), got %d", l2.To.Cost)
	}

	// 2. Update ONLY link #2 by specifying its interface (in reversed node order)
	updateSecondPatch := `{
		"links": [
			{
				"from": { "name": "node-b", "interface": "wg42node-a1", "cost": 300 },
				"to": { "name": "node-a" },
				"note": "updated second link"
			}
		]
	}`
	resUpdate, err := mgr.ApplyConfigChange(updateSecondPatch)
	if err != nil {
		t.Fatalf("ApplyConfigChange update 2nd link failed: %v", err)
	}
	if resUpdate.Summary.ModifiedLinks != 1 || resUpdate.Summary.AddedLinks != 0 {
		t.Fatalf("expected ModifiedLinks=1 AddedLinks=0, got %+v", resUpdate.Summary)
	}

	links = mgr.GetLinks()
	if len(links) != 2 {
		t.Fatalf("expected 2 links after update, got %d", len(links))
	}
	if links[0].Note != "" || links[0].To.Cost != 0 {
		t.Errorf("link1 should remain unchanged, got note=%q to.cost=%d", links[0].Note, links[0].To.Cost)
	}
	if links[1].Note != "updated second link" || links[1].To.Cost != 300 {
		t.Errorf("link2 should be updated, got note=%q to.cost=%d", links[1].Note, links[1].To.Cost)
	}

	// 3. Ambiguous patch without interface when 2 links exist must fail
	ambiguousPatch := `{
		"links": [
			{
				"from": { "name": "node-a" },
				"to": { "name": "node-b" },
				"note": "ambiguous"
			}
		]
	}`
	if _, err := mgr.PreviewApply(ambiguousPatch); err == nil {
		t.Errorf("expected error for ambiguous link patch without interface when multiple links exist")
	}

	// 4. Duplicate listen_port on the same node must fail validation
	dupPortPatch := `{
		"links": [
			{
				"from": { "name": "node-a", "interface": "wg42node-b1", "listen_port": ` + strconv.Itoa(links[0].From.ListenPort) + ` },
				"to": { "name": "node-b" }
			}
		]
	}`
	if _, err := mgr.ApplyConfigChange(dupPortPatch); err == nil {
		t.Errorf("expected error for duplicate listen_port on the same node")
	}
}

func TestBuildLink_UsedIfacesAndPortCollisionFix(t *testing.T) {
	mgr, tmpDir := setupUnlockedTestManager(t)
	defer os.RemoveAll(tmpDir)
	defer mgr.Close()

	// node-a (.10), node-b (.11), node-c (.12)
	if err := mgr.AddNode(config.Node{Name: "node-a", Host: "1.1.1.1", IP: "172.20.1.10", IP6: "fd00::10"}); err != nil {
		t.Fatalf("AddNode node-a failed: %v", err)
	}
	if err := mgr.AddNode(config.Node{Name: "node-b", Host: "2.2.2.2", IP: "172.20.1.11", IP6: "fd00::11"}); err != nil {
		t.Fatalf("AddNode node-b failed: %v", err)
	}
	if err := mgr.AddNode(config.Node{Name: "node-c", Host: "3.3.3.3", IP: "172.20.1.12", IP6: "fd00::12"}); err != nil {
		t.Fatalf("AddNode node-c failed: %v", err)
	}

	// Link node-a <-> node-b (node-b is To end; its interface is wg42node-a)
	lAB, err := mgr.AddLink("node-a", "node-b", 0, 0, nil)
	if err != nil {
		t.Fatalf("AddLink a-b failed: %v", err)
	}
	// Link node-a <-> node-c (node-a listens on DerivePortFromIP(172.20.1.12) = DerivePortFromIP(172.20.1.11) + 1)
	lAC, err := mgr.AddLink("node-a", "node-c", 0, 0, nil)
	if err != nil {
		t.Fatalf("AddLink a-c failed: %v", err)
	}

	// 1. Adding a link node-b <-> node-c trying to reuse node-b's existing interface wg42node-a must fail
	_, err = mgr.AddLinkAdvanced("node-b", "node-c", &config.LinkEnd{Name: "node-b", Interface: lAB.To.Interface}, nil, nil)
	if err == nil {
		t.Errorf("expected interface collision error when reusing node-b's existing To interface %s", lAB.To.Interface)
	}

	// 2. Adding a 2nd link node-a <-> node-b must NOT collide with node-a's port used by node-a <-> node-c
	lAB2, err := mgr.AddLink("node-a", "node-b", 0, 0, nil)
	if err != nil {
		t.Fatalf("AddLink 2nd a-b failed: %v", err)
	}
	if lAB2.From.ListenPort == lAC.From.ListenPort {
		t.Errorf("2nd link node-a<->node-b port (%d) collided with node-a<->node-c port (%d)", lAB2.From.ListenPort, lAC.From.ListenPort)
	}
	if lAB2.From.ListenPort == lAB.From.ListenPort {
		t.Errorf("2nd link node-a<->node-b port (%d) collided with 1st link port (%d)", lAB2.From.ListenPort, lAB.From.ListenPort)
	}
}

func TestLinkEndTag_MultiLinkAndApply(t *testing.T) {
	mgr, tmpDir := setupUnlockedTestManager(t)
	defer os.RemoveAll(tmpDir)
	defer mgr.Close()

	// Both nodes have two entrypoints with different tags: cn2 and cmi
	if err := mgr.AddNode(config.Node{
		Name: "node-a",
		Host: "1.1.1.1",
		IP:   "172.20.1.10",
		IP6:  "fd00::10",
		Entrypoints: []config.Entrypoint{
			{IP: "1.1.1.1", Tags: []string{"cn2"}},
			{IP: "1.1.1.2", Tags: []string{"cmi"}},
		},
	}); err != nil {
		t.Fatalf("AddNode node-a failed: %v", err)
	}
	if err := mgr.AddNode(config.Node{
		Name: "node-b",
		Host: "2.2.2.1",
		IP:   "172.20.1.11",
		IP6:  "fd00::11",
		Entrypoints: []config.Entrypoint{
			{IP: "2.2.2.1", Tags: []string{"cn2"}},
			{IP: "2.2.2.2", Tags: []string{"cmi"}},
		},
	}); err != nil {
		t.Fatalf("AddNode node-b failed: %v", err)
	}

	// 1. Link #1 without Tag uses built-in matching -> cn2 (1.1.1.1 / 2.2.2.1)
	l1, err := mgr.AddLink("node-a", "node-b", 0, 0, nil)
	if err != nil {
		t.Fatalf("AddLink 1 failed: %v", err)
	}
	if !strings.HasPrefix(l1.From.Endpoint, "2.2.2.1:") || !strings.HasPrefix(l1.To.Endpoint, "1.1.1.1:") {
		t.Fatalf("expected link1 endpoints 2.2.2.1:* / 1.1.1.1:*, got %s / %s", l1.From.Endpoint, l1.To.Endpoint)
	}

	// 2. Link #2 pins both ends to tag "cmi" -> endpoints use 2.2.2.2 / 1.1.1.2
	l2, err := mgr.AddLinkAdvanced(
		"node-a",
		"node-b",
		&config.LinkEnd{Name: "node-a", Tag: "cmi"},
		&config.LinkEnd{Name: "node-b", Tag: "cmi"},
		nil,
	)
	if err != nil {
		t.Fatalf("AddLink 2 with Tag failed: %v", err)
	}
	if l2.From.Tag != "cmi" || l2.To.Tag != "cmi" {
		t.Fatalf("expected link2 tags cmi/cmi, got %q/%q", l2.From.Tag, l2.To.Tag)
	}
	if !strings.HasPrefix(l2.From.Endpoint, "2.2.2.2:") || !strings.HasPrefix(l2.To.Endpoint, "1.1.1.2:") {
		t.Fatalf("expected link2 endpoints 2.2.2.2:* / 1.1.1.2:*, got %s / %s", l2.From.Endpoint, l2.To.Endpoint)
	}

	// 3. Updating node-b's "cmi" entrypoint IP updates link #2's From.Endpoint (2.2.2.99) without affecting link #1
	nodeB, _ := mgr.GetNode("node-b")
	nodeB.Entrypoints[1].IP = "2.2.2.99"
	if err := mgr.UpdateNode("node-b", *nodeB); err != nil {
		t.Fatalf("UpdateNode node-b failed: %v", err)
	}
	links := mgr.GetLinks()
	if !strings.HasPrefix(links[0].From.Endpoint, "2.2.2.1:") {
		t.Errorf("link1 From.Endpoint should stay 2.2.2.1:*, got %s", links[0].From.Endpoint)
	}
	if !strings.HasPrefix(links[1].From.Endpoint, "2.2.2.99:") {
		t.Errorf("link2 From.Endpoint should update to 2.2.2.99:*, got %s", links[1].From.Endpoint)
	}

	// 4. Update link #2 via ApplyConfigChange: clear to.tag -> reverts node-a's peer endpoint to built-in matching (2.2.2.1)
	clearTagPatch := `{
		"links": [
			{
				"from": { "name": "node-a", "interface": "wg42node-b1" },
				"to": { "name": "node-b", "tag": "" }
			}
		]
	}`
	if _, err := mgr.ApplyConfigChange(clearTagPatch); err != nil {
		t.Fatalf("ApplyConfigChange clear tag failed: %v", err)
	}
	links = mgr.GetLinks()
	if links[1].To.Tag != "" {
		t.Errorf("expected link2 To.Tag cleared, got %q", links[1].To.Tag)
	}
	if !strings.HasPrefix(links[1].From.Endpoint, "2.2.2.1:") {
		t.Errorf("expected link2 From.Endpoint to revert to 2.2.2.1:*, got %s", links[1].From.Endpoint)
	}
	if !strings.HasPrefix(links[1].To.Endpoint, "1.1.1.2:") {
		t.Errorf("expected link2 To.Endpoint to remain pinned to 1.1.1.2:* via From.Tag, got %s", links[1].To.Endpoint)
	}
}





