package engine

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"easy42/internal/agent"
	agentpb "easy42/internal/agent/proto"
	"easy42/internal/apps"
	"easy42/internal/compiler"
	"easy42/internal/config"
	"easy42/internal/crypto"

	"github.com/gorilla/websocket"
	"google.golang.org/protobuf/proto"
)

var testUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

func TestAddLinkMTU(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-engine-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	// 1. Add two nodes with default entrypoint MTU = 1500
	nodeA := config.Node{
		Name:      "node-a",
		Host:      "192.168.1.1",
		IP:        "192.168.100.1",
		Interface: "lo",
		ASN:       4224420001,
		Entrypoints: []config.Entrypoint{
			{
				IP:   "1.1.1.1",
				Tags: []string{"default"},
				MTU:  1500,
			},
		},
	}
	nodeB := config.Node{
		Name:      "node-b",
		Host:      "192.168.1.2",
		IP:        "192.168.100.2",
		Interface: "lo",
		ASN:       4224420002,
		Entrypoints: []config.Entrypoint{
			{
				IP:   "2.2.2.2",
				Tags: []string{"default"},
				MTU:  1500,
			},
		},
	}

	if err := mgr.AddNode(nodeA); err != nil {
		t.Fatalf("Failed to add nodeA: %v", err)
	}
	if err := mgr.AddNode(nodeB); err != nil {
		t.Fatalf("Failed to add nodeB: %v", err)
	}

	// Add link
	link, err := mgr.AddLink("node-a", "node-b", 0, 0, nil)
	if err != nil {
		t.Fatalf("AddLink failed: %v", err)
	}

	// LinkEnd mtu should be 1500 - 80 = 1420
	if link.From.MTU != 1420 {
		t.Errorf("Expected link.From.MTU to be 1420, got %d", link.From.MTU)
	}
	if link.To.MTU != 1420 {
		t.Errorf("Expected link.To.MTU to be 1420, got %d", link.To.MTU)
	}

	// Link ports and endpoints
	if link.From.ListenPort != 28389 {
		t.Errorf("Expected link.From.ListenPort = 28389, got %d", link.From.ListenPort)
	}
	if link.From.Endpoint != "2.2.2.2:25532" {
		t.Errorf("Expected link.From.Endpoint = '2.2.2.2:25532', got '%s'", link.From.Endpoint)
	}
	if link.To.ListenPort != 25532 {
		t.Errorf("Expected link.To.ListenPort = 25532, got %d", link.To.ListenPort)
	}
	if link.To.Endpoint != "1.1.1.1:28389" {
		t.Errorf("Expected link.To.Endpoint = '1.1.1.1:28389', got '%s'", link.To.Endpoint)
	}

	// Test wg config content contains MTU = 1420
	cfgFrom, err := compiler.GenerateWgConfigContent(&nodeA, &nodeB, &link.From, &link.To, mgr.Vault())
	if err != nil {
		t.Fatalf("GenerateWgConfigContent failed: %v", err)
	}
	if !strings.Contains(cfgFrom, "MTU = 1420") {
		t.Errorf("Expected generated WireGuard config to contain 'MTU = 1420', got:\n%s", cfgFrom)
	}

	// 2. Add two nodes with custom jumbo MTU = 9000
	nodeC := config.Node{
		Name:      "node-c",
		Host:      "192.168.1.3",
		IP:        "192.168.100.3",
		Interface: "lo",
		ASN:       4224420003,
		Entrypoints: []config.Entrypoint{
			{
				IP:   "3.3.3.3",
				Tags: []string{"lan"},
				MTU:  9000,
			},
		},
	}
	nodeD := config.Node{
		Name:      "node-d",
		Host:      "192.168.1.4",
		IP:        "192.168.100.4",
		Interface: "lo",
		ASN:       4224420004,
		Entrypoints: []config.Entrypoint{
			{
				IP:   "4.4.4.4",
				Tags: []string{"lan"},
				MTU:  9000,
			},
		},
	}

	if err := mgr.AddNode(nodeC); err != nil {
		t.Fatalf("Failed to add nodeC: %v", err)
	}
	if err := mgr.AddNode(nodeD); err != nil {
		t.Fatalf("Failed to add nodeD: %v", err)
	}

	linkCD, err := mgr.AddLink("node-c", "node-d", 0, 0, nil)
	if err != nil {
		t.Fatalf("AddLink node-c node-d failed: %v", err)
	}

	// LinkEnd mtu should be 9000 - 80 = 8920
	if linkCD.From.MTU != 8920 {
		t.Errorf("Expected linkCD.From.MTU to be 8920, got %d", linkCD.From.MTU)
	}
	if linkCD.To.MTU != 8920 {
		t.Errorf("Expected linkCD.To.MTU to be 8920, got %d", linkCD.To.MTU)
	}

	cfgCD, err := compiler.GenerateWgConfigContent(&nodeC, &nodeD, &linkCD.From, &linkCD.To, mgr.Vault())
	if err != nil {
		t.Fatalf("GenerateWgConfigContent failed: %v", err)
	}
	if !strings.Contains(cfgCD, "MTU = 8920") {
		t.Errorf("Expected generated WireGuard config to contain 'MTU = 8920', got:\n%s", cfgCD)
	}
}

func TestUpdateLink(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-engine-update-link-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	nodeA := config.Node{
		Name:      "node-a",
		Host:      "192.168.1.1",
		IP:        "192.168.100.1",
		Interface: "lo",
		ASN:       4224420001,
	}
	nodeB := config.Node{
		Name:      "node-b",
		Host:      "192.168.1.2",
		IP:        "192.168.100.2",
		Interface: "lo",
		ASN:       4224420002,
	}

	_ = mgr.AddNode(nodeA)
	_ = mgr.AddNode(nodeB)

	link, err := mgr.AddLink("node-a", "node-b", 51820, 51821, []string{"fast"})
	if err != nil {
		t.Fatalf("AddLink failed: %v", err)
	}
	origPubKeyA := link.From.PublicKey

	// Update the link
	updated, err := mgr.UpdateLink("node-a", "node-b", 52000, 52001, []string{"updated"}, 1380, 1380)
	if err != nil {
		t.Fatalf("UpdateLink failed: %v", err)
	}

	if updated.From.ListenPort != 52000 {
		t.Errorf("Expected From.ListenPort 52000, got %d", updated.From.ListenPort)
	}
	if updated.To.ListenPort != 52001 {
		t.Errorf("Expected To.ListenPort 52001, got %d", updated.To.ListenPort)
	}
	if updated.From.MTU != 1380 || updated.To.MTU != 1380 {
		t.Errorf("Expected MTU 1380, got %d and %d", updated.From.MTU, updated.To.MTU)
	}
	// Keypairs must be preserved
	if updated.From.PublicKey != origPubKeyA {
		t.Errorf("Expected public key to remain identical")
	}
}

func TestLinkUseIpAndResolvedEndpoint(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-engine-useip-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	origLookup := compiler.DefaultLookupIP
	defer func() { compiler.DefaultLookupIP = origLookup }()
	compiler.DefaultLookupIP = func(host string) ([]net.IP, error) {
		if host == "peer.testdomain.com" {
			return []net.IP{net.ParseIP("198.51.100.99")}, nil
		}
		return nil, fmt.Errorf("lookup error")
	}

	nodeA := config.Node{
		Name:      "node-a",
		Host:      "192.168.1.1",
		Interface: "lo",
		ASN:       4224420001,
		IP:        "192.168.100.1",
	}
	nodeB := config.Node{
		Name:      "node-b",
		Host:      "192.168.1.2",
		Interface: "lo",
		ASN:       4224420002,
		IP:        "192.168.100.2",
		Entrypoints: []config.Entrypoint{
			{IP: "peer.testdomain.com"},
		},
	}
	if err := mgr.AddNode(nodeA); err != nil {
		t.Fatalf("AddNode nodeA failed: %v", err)
	}
	if err := mgr.AddNode(nodeB); err != nil {
		t.Fatalf("AddNode nodeB failed: %v", err)
	}

	// Add link with from.UseIp = false
	link, err := mgr.AddLinkAdvanced("node-a", "node-b", &config.LinkEnd{UseIp: false}, &config.LinkEnd{}, nil)
	if err != nil {
		t.Fatalf("AddLinkAdvanced failed: %v", err)
	}
	if link.From.UseIp {
		t.Errorf("Expected link.From.UseIp to be false")
	}

	links := mgr.GetLinks()
	if len(links) != 1 {
		t.Fatalf("Expected 1 link, got %d", len(links))
	}
	if links[0].From.UseIp {
		t.Errorf("Expected From.UseIp to be false")
	}
	if !strings.Contains(links[0].From.ResolvedEndpoint, "peer.testdomain.com") {
		t.Errorf("Expected domain in From.ResolvedEndpoint when UseIp=false, got %s", links[0].From.ResolvedEndpoint)
	}

	// Update link with from.UseIp = true
	updated, err := mgr.UpdateLinkAdvanced("node-a", "node-b", &config.LinkEnd{UseIp: true}, &config.LinkEnd{}, nil)
	if err != nil {
		t.Fatalf("UpdateLinkAdvanced failed: %v", err)
	}
	if !updated.From.UseIp {
		t.Errorf("Expected updated From.UseIp to be true")
	}
	if !strings.Contains(updated.From.ResolvedEndpoint, "198.51.100.99") {
		t.Errorf("Expected resolved IP in From.ResolvedEndpoint when UseIp=true, got %s", updated.From.ResolvedEndpoint)
	}

	// Verify GetLinks also returns resolved IP
	links = mgr.GetLinks()
	if !links[0].From.UseIp {
		t.Errorf("Expected GetLinks From.UseIp to be true")
	}
	if !strings.Contains(links[0].From.ResolvedEndpoint, "198.51.100.99") {
		t.Errorf("Expected GetLinks From.ResolvedEndpoint to contain 198.51.100.99, got %s", links[0].From.ResolvedEndpoint)
	}

	// Verify generated WireGuard config for nodeA uses the resolved IP
	wgConf, err := compiler.GenerateWgConfigContent(&nodeA, &nodeB, &links[0].From, &links[0].To, mgr.Vault())
	if err != nil {
		t.Fatalf("GenerateWgConfigContent failed: %v", err)
	}
	if !strings.Contains(wgConf, "Endpoint = 198.51.100.99:") {
		t.Errorf("Expected wg config to contain Endpoint = 198.51.100.99:, got:\n%s", wgConf)
	}
}

func TestPlanSyncCleanDeletedLinks(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-engine-plansync-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	nodeA := config.Node{
		Name:      "node-a",
		Host:      "127.0.0.1",
		IP:        "192.168.100.1",
		Interface: "lo",
		ASN:       4224420001,
	}
	nodeB := config.Node{
		Name:      "node-b",
		Host:      "127.0.0.1",
		IP:        "192.168.100.2",
		Interface: "lo",
		ASN:       4224420002,
	}

	_ = mgr.AddNode(nodeA)
	_ = mgr.AddNode(nodeB)

	_, err = mgr.AddLink("node-a", "node-b", 51820, 51821, nil)
	if err != nil {
		t.Fatalf("AddLink failed: %v", err)
	}

	actions, err := mgr.PlanSync()
	if err != nil {
		t.Fatalf("PlanSync failed: %v", err)
	}

	// Should have 2 configure actions (node-a and node-b)
	configActionCount := 0
	for _, act := range actions {
		if act.Type == config.ActionSyncConfig {
			configActionCount++
		}
	}
	if configActionCount != 2 {
		t.Fatalf("Expected 2 sync_config actions, got %d", configActionCount)
	}

	// Delete the link
	if err := mgr.DeleteLink("node-a", "node-b"); err != nil {
		t.Fatalf("DeleteLink failed: %v", err)
	}

	actionsAfterDelete, err := mgr.PlanSync()
	if err != nil {
		t.Fatalf("PlanSync after delete failed: %v", err)
	}
	// Config actions should now be 0 since link was removed
	for _, act := range actionsAfterDelete {
		if act.Type == config.ActionSyncConfig {
			t.Fatalf("Expected no sync_config actions after link deletion, got %v", act)
		}
	}
}

func TestUpdateNodePosition(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-pos-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	node := config.Node{
		Name:      "test-node",
		Host:      "192.168.1.10",
		IP:        "192.168.100.10",
		Interface: "lo",
		ASN:       4224420010,
	}
	if err := mgr.AddNode(node); err != nil {
		t.Fatalf("Failed to add node: %v", err)
	}

	// Verify initially coordinates are nil
	n := mgr.FindNode("test-node")
	if n == nil {
		t.Fatalf("Node not found")
	}
	if n.X != nil || n.Y != nil {
		t.Fatalf("Expected X and Y to be nil initially, got X=%v, Y=%v", n.X, n.Y)
	}

	// Update coordinates
	if err := mgr.UpdateNodePosition("test-node", 450.5, 320.0); err != nil {
		t.Fatalf("UpdateNodePosition failed: %v", err)
	}

	n = mgr.FindNode("test-node")
	if n == nil || n.X == nil || n.Y == nil {
		t.Fatalf("Expected non-nil coordinates")
	}
	if *n.X != 450.5 || *n.Y != 320.0 {
		t.Fatalf("Expected X=450.5, Y=320.0, got X=%f, Y=%f", *n.X, *n.Y)
	}

	// Update general node details without passing X/Y, ensure X/Y are preserved
	updatedNode := *n
	updatedNode.Host = "192.168.1.11"
	updatedNode.X = nil
	updatedNode.Y = nil
	if err := mgr.UpdateNode("test-node", updatedNode); err != nil {
		t.Fatalf("UpdateNode failed: %v", err)
	}

	n = mgr.FindNode("test-node")
	if n.Host != "192.168.1.11" {
		t.Fatalf("Expected host updated to 192.168.1.11")
	}
	if n.X == nil || *n.X != 450.5 || n.Y == nil || *n.Y != 320.0 {
		t.Fatalf("Expected coordinates preserved after UpdateNode: X=%v, Y=%v", n.X, n.Y)
	}
}

func TestNodeAndLinkModifiedAt(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-engine-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	nodeA := config.Node{
		Name:      "node-a",
		Host:      "1.1.1.1",
		IP:        "192.168.100.1",
		Interface: "lo",
		ASN:       4224420001,
	}
	nodeB := config.Node{
		Name:      "node-b",
		Host:      "2.2.2.2",
		IP:        "192.168.100.2",
		Interface: "lo",
		ASN:       4224420002,
	}

	if err := mgr.AddNode(nodeA); err != nil {
		t.Fatalf("AddNode nodeA failed: %v", err)
	}
	nA := mgr.FindNode("node-a")
	if nA == nil || nA.ModifiedAt.IsZero() {
		t.Fatalf("Expected node-a to have non-zero ModifiedAt after AddNode")
	}
	tA1 := nA.ModifiedAt

	time.Sleep(10 * time.Millisecond)

	if err := mgr.AddNode(nodeB); err != nil {
		t.Fatalf("AddNode nodeB failed: %v", err)
	}
	nB := mgr.FindNode("node-b")
	if nB == nil || nB.ModifiedAt.IsZero() {
		t.Fatalf("Expected node-b to have non-zero ModifiedAt after AddNode")
	}
	if !nB.ModifiedAt.After(tA1) {
		t.Fatalf("Expected node-b ModifiedAt (%v) to be after node-a (%v)", nB.ModifiedAt, tA1)
	}

	// Add link
	link, err := mgr.AddLink("node-a", "node-b", 0, 0, nil)
	if err != nil {
		t.Fatalf("AddLink failed: %v", err)
	}
	if link.ModifiedAt.IsZero() {
		t.Fatalf("Expected link to have non-zero ModifiedAt after AddLink")
	}
	tLink1 := link.ModifiedAt

	time.Sleep(10 * time.Millisecond)

	// Update node position
	if err := mgr.UpdateNodePosition("node-a", 100, 200); err != nil {
		t.Fatalf("UpdateNodePosition failed: %v", err)
	}
	nA = mgr.FindNode("node-a")
	if !nA.ModifiedAt.After(tA1) {
		t.Fatalf("Expected node-a ModifiedAt updated after UpdateNodePosition")
	}
	tA2 := nA.ModifiedAt

	time.Sleep(10 * time.Millisecond)

	// Update node
	updatedA := *nA
	updatedA.Host = "1.1.1.2"
	if err := mgr.UpdateNode("node-a", updatedA); err != nil {
		t.Fatalf("UpdateNode failed: %v", err)
	}
	nA = mgr.FindNode("node-a")
	if !nA.ModifiedAt.After(tA2) {
		t.Fatalf("Expected node-a ModifiedAt updated after UpdateNode")
	}

	time.Sleep(10 * time.Millisecond)

	// Update link
	updatedLink, err := mgr.UpdateLink("node-a", "node-b", 51821, 51822, []string{"fast"})
	if err != nil {
		t.Fatalf("UpdateLink failed: %v", err)
	}
	if !updatedLink.ModifiedAt.After(tLink1) {
		t.Fatalf("Expected link ModifiedAt updated after UpdateLink")
	}
}

func TestCreateFullMesh(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-mesh-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	nodes := []config.Node{
		{Name: "node-1", Host: "10.0.0.1", IP: "192.168.100.1", Interface: "lo", ASN: 4224420001, Tags: []string{"core"}},
		{Name: "node-2", Host: "10.0.0.2", IP: "192.168.100.2", Interface: "lo", ASN: 4224420002, Tags: []string{"core"}},
		{Name: "node-3", Host: "10.0.0.3", IP: "192.168.100.3", Interface: "lo", ASN: 4224420003, Tags: []string{"edge"}},
	}
	for _, n := range nodes {
		if err := mgr.AddNode(n); err != nil {
			t.Fatalf("AddNode %s failed: %v", n.Name, err)
		}
	}

	// 1. Create mesh for only the "core" tagged nodes: node-1 and node-2
	added, err := mgr.CreateFullMesh([]string{"node-1", "node-2"})
	if err != nil {
		t.Fatalf("CreateFullMesh failed: %v", err)
	}
	if len(added) != 1 {
		t.Fatalf("Expected 1 link added between 2 nodes, got %d", len(added))
	}

	// Calling again should add 0 links
	addedAgain, err := mgr.CreateFullMesh([]string{"node-1", "node-2"})
	if err != nil {
		t.Fatalf("CreateFullMesh repeat failed: %v", err)
	}
	if len(addedAgain) != 0 {
		t.Fatalf("Expected 0 links added when mesh already exists, got %d", len(addedAgain))
	}

	// 2. Create mesh across all 3 nodes (should add missing links for node-3 with node-1 and node-2 = 2 new links)
	addedAll, err := mgr.CreateFullMesh(nil)
	if err != nil {
		t.Fatalf("CreateFullMesh all failed: %v", err)
	}
	if len(addedAll) != 2 {
		t.Fatalf("Expected 2 links added for full mesh of 3 nodes, got %d", len(addedAll))
	}

	// Total links in config should be 3
	cfg := store.Get()
	if len(cfg.Links) != 3 {
		t.Fatalf("Expected 3 total links, got %d", len(cfg.Links))
	}
}

func TestGenerateBirdConfig(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-bird-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	nodeA := config.Node{
		Name:      "node-a",
		Host:      "10.0.0.1",
		IP:        "192.168.10.1",
		Interface: "lo",
		ASN:       4224420001,
		StaticRoutes: []string{
			"192.168.10.0/24",
		},
		Routes: []config.KernelRouteRule{
			{
				Table:    101,
				Prefixes: []string{"10.10.0.0/16+"},
			},
		},
	}
	nodeB := config.Node{
		Name:      "node-b",
		Host:      "10.0.0.2",
		IP:        "192.168.10.2",
		Interface: "lo",
		ASN:       4224420002,
	}

	if err := mgr.AddNode(nodeA); err != nil {
		t.Fatalf("AddNode A failed: %v", err)
	}
	if err := mgr.AddNode(nodeB); err != nil {
		t.Fatalf("AddNode B failed: %v", err)
	}

	// Verify default table was set to 254
	savedNodeA := mgr.FindNode("node-a")
	if savedNodeA.Table != 254 {
		t.Fatalf("Expected table 254, got %d", savedNodeA.Table)
	}

	// Add link
	if _, err := mgr.AddLink("node-a", "node-b", 0, 0, []string{"mesh"}); err != nil {
		t.Fatalf("AddLink failed: %v", err)
	}

	// Generate BIRD config for node-a
	birdConf, err := mgr.GenerateBirdConfig("node-a")
	if err != nil {
		t.Fatalf("GenerateBirdConfig failed: %v", err)
	}

	expected := []string{
		"define SELF_IP = 192.168.10.1;",
		"define SELF_AS = 4224420001;",
		"define TABLE = 254;",
		"protocol kernel kernel_101 {",
		"kernel table 101;",
		"route 192.168.10.0/24 reject;",
		"protocol bgp 'easy42_peer_node-b' from easy42_peer {",
		"as 4224420002;",
	}
	for _, exp := range expected {
		if !strings.Contains(birdConf, exp) {
			t.Fatalf("Expected %q in birdConf:\n%s", exp, birdConf)
		}
	}
}

func TestExternalNodeAndPeering(t *testing.T) {
	tmpDir := t.TempDir()
	store := config.NewStore(tmpDir)
	rawPass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(rawPass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	// 1. Test NetworkSettings
	netSettings := config.NetworkSettings{
		PublicASN:        4242421234,
		Prefixes:         []string{"172.20.1.0/24", "172.20.0.0/14{21,29}"},
		BirdImportFilter: "  bgp_large_community.add((4242420000, 1, 1));  ",
		BirdExportFilter: "  bgp_community.delete([(64512, *)]);  ",
		BirdPreSnippet:   "  define PRE_HOOK = 1;  ",
		BirdPostSnippet:  "  define POST_HOOK = 2;  ",
	}
	if err := mgr.UpdateNetworkSettings(netSettings); err != nil {
		t.Fatalf("UpdateNetworkSettings failed: %v", err)
	}
	loadedSettings := mgr.GetNetworkSettings()
	if loadedSettings.PublicASN != 4242421234 {
		t.Fatalf("Expected PublicASN 4242421234, got %d", loadedSettings.PublicASN)
	}
	if loadedSettings.BirdImportFilter != "bgp_large_community.add((4242420000, 1, 1));" {
		t.Fatalf("Expected trimmed BirdImportFilter, got %q", loadedSettings.BirdImportFilter)
	}
	if loadedSettings.BirdExportFilter != "bgp_community.delete([(64512, *)]);" {
		t.Fatalf("Expected trimmed BirdExportFilter, got %q", loadedSettings.BirdExportFilter)
	}
	if loadedSettings.BirdPreSnippet != "define PRE_HOOK = 1;" {
		t.Fatalf("Expected trimmed BirdPreSnippet, got %q", loadedSettings.BirdPreSnippet)
	}
	if loadedSettings.BirdPostSnippet != "define POST_HOOK = 2;" {
		t.Fatalf("Expected trimmed BirdPostSnippet, got %q", loadedSettings.BirdPostSnippet)
	}

	// 2. Add Managed Node
	managed := config.Node{
		Name:      "gw1",
		Host:      "10.0.0.1",
		IP:        "192.168.100.1",
		Interface: "lo",
		ASN:       4224420001,
	}
	if err := mgr.AddNode(managed); err != nil {
		t.Fatalf("AddNode managed failed: %v", err)
	}

	// 3. Add External Node (no Host, no IP)
	external := config.Node{
		Name:        "peer-dn42",
		IsExternal:  true,
		ASN:         4242429876,
		Description: "External DN42 peer",
	}
	if err := mgr.AddNode(external); err != nil {
		t.Fatalf("AddNode external failed: %v", err)
	}

	// External node should have no "none" entrypoint forced
	savedExt := mgr.FindNode("peer-dn42")
	if savedExt == nil || !savedExt.IsExternal {
		t.Fatalf("Expected saved node to be external")
	}

	// 4. Test CreateFullMesh ignores external nodes
	addedLinks, err := mgr.CreateFullMesh(nil)
	if err == nil && len(addedLinks) > 0 {
		t.Fatalf("Expected CreateFullMesh to not create links with only 1 managed node")
	}

	// 5. Add external link with custom properties
	fromEnd := config.LinkEnd{
		Name:       "gw1",
		ListenPort: 51820,
		Address:    "fe80::1001/64",
	}
	toEnd := config.LinkEnd{
		Name:      "peer-dn42",
		Endpoint:  "remote.dn42.org:51820",
		Address:   "fe80::9876/64",
		PublicKey: "dGhpcy1pcy1hLXRlc3QtcHVibGljLWtleS0xMjM0NQ==",
	}
	extLink, err := mgr.AddLinkAdvanced("gw1", "peer-dn42", &fromEnd, &toEnd, []string{"dn42"})
	if err != nil {
		t.Fatalf("AddLinkAdvanced failed: %v", err)
	}

	// Verify only gw1 has private key and interface uses wg42- prefix
	if extLink.From.Name == "gw1" {
		if extLink.From.PrivateKey == "" {
			t.Errorf("Expected gw1 to have private key")
		}
		if extLink.From.Interface != "wg42-peer-dn42" {
			t.Errorf("Expected external link interface wg42-peer-dn42, got %s", extLink.From.Interface)
		}
		if extLink.To.PrivateKey != "" {
			t.Errorf("Expected external peer to have no private key")
		}
		if extLink.To.PublicKey != toEnd.PublicKey {
			t.Errorf("Expected external peer public key preserved")
		}
		if extLink.From.ResolvedEndpoint != "remote.dn42.org:51820" {
			t.Errorf("Expected gw1 ResolvedEndpoint remote.dn42.org:51820, got %s", extLink.From.ResolvedEndpoint)
		}
		if extLink.To.ResolvedEndpoint != "10.0.0.1:51820" {
			t.Errorf("Expected peer-dn42 ResolvedEndpoint 10.0.0.1:51820, got %s", extLink.To.ResolvedEndpoint)
		}
	} else {
		if extLink.To.PrivateKey == "" {
			t.Errorf("Expected gw1 to have private key")
		}
		if extLink.To.Interface != "wg42-peer-dn42" {
			t.Errorf("Expected external link interface wg42-peer-dn42, got %s", extLink.To.Interface)
		}
		if extLink.From.PrivateKey != "" {
			t.Errorf("Expected external peer to have no private key")
		}
	}

	// Test external node with > 10 chars succeeds
	longExt := config.Node{
		Name:       "12345678901", // 11 chars
		IsExternal: true,
		ASN:        4242421111,
	}
	if err := mgr.AddNode(longExt); err != nil {
		t.Errorf("Expected success adding external peer with 11 chars, got: %v", err)
	}

	// Adding another node whose truncated interface name conflicts fails
	conflictingExt := config.Node{
		Name:       "12345678901_diff", // also truncates to wg42-1234567890
		IsExternal: true,
		ASN:        4242421112,
	}
	if err := mgr.AddNode(conflictingExt); err == nil {
		t.Errorf("Expected error adding external peer with conflicting interface, got nil")
	}

	// Empty name fails
	emptyExt := config.Node{
		Name:       "",
		IsExternal: true,
		ASN:        4242421113,
	}
	if err := mgr.AddNode(emptyExt); err == nil {
		t.Errorf("Expected error adding external peer with empty name, got nil")
	}

	// 6. Test RefreshNodeStatus for external node returns connected/synthetic without SSH
	status, err := mgr.RefreshNodeStatus("peer-dn42")
	if err != nil || !status.Connected {
		t.Fatalf("Expected external node status connected, err: %v", err)
	}

	// 7. Verify BIRD config includes confederation and external peering template
	birdConf, err := mgr.GenerateBirdConfig("gw1")
	if err != nil {
		t.Fatalf("GenerateBirdConfig gw1 failed: %v", err)
	}
	if !strings.Contains(birdConf, "define CONFED_AS = 4242421234;") {
		t.Errorf("Expected define CONFED_AS in bird config:\n%s", birdConf)
	}
	if !strings.Contains(birdConf, "confederation CONFED_AS;") {
		t.Errorf("Expected confederation CONFED_AS; in bird config:\n%s", birdConf)
	}
	if !strings.Contains(birdConf, "template bgp external_peer") {
		t.Errorf("Expected template bgp external_peer in bird config:\n%s", birdConf)
	}

	// 8. Test UpdateState excludes external nodes from SSH connection attempts
	_, warnings, err := mgr.UpdateState()
	if err != nil {
		t.Fatalf("UpdateState failed: %v", err)
	}
	for _, w := range warnings {
		if strings.Contains(w, "peer-dn42") || strings.Contains(w, "1234567890") {
			t.Errorf("UpdateState should not attempt to connect to external nodes, got warning: %s", w)
		}
	}
	statuses := mgr.GetNodeStatuses()
	if st, ok := statuses["peer-dn42"]; !ok || !st.Connected {
		t.Errorf("Expected synthetic status for external node peer-dn42, got %+v", st)
	}

	// 9. Test external node with empty host entrypoint (no endpoint / passive listener)
	noHostExt := config.Node{
		Name:       "peer-nohost",
		IsExternal: true,
		ASN:        4242429999,
		Entrypoints: []config.Entrypoint{
			{
				Tags: []string{"external"},
			},
		},
	}
	if err := mgr.AddNode(noHostExt); err != nil {
		t.Fatalf("AddNode peer-nohost failed: %v", err)
	}
	savedNoHost := mgr.FindNode("peer-nohost")
	if savedNoHost == nil || len(savedNoHost.Entrypoints) != 1 {
		t.Fatalf("Expected saved external node to preserve entrypoint with empty host")
	}
	if len(savedNoHost.Entrypoints[0].Tags) != 1 || savedNoHost.Entrypoints[0].Tags[0] != "external" {
		t.Errorf("Expected tag 'external', got %+v", savedNoHost.Entrypoints[0].Tags)
	}

	// Add link to peer-nohost without specifying explicit endpoint
	linkEndFrom := config.LinkEnd{
		Name:       "gw1",
		ListenPort: 51821,
		Address:    "fe80::1002/64",
	}
	linkEndTo := config.LinkEnd{
		Name:      "peer-nohost",
		Address:   "fe80::9999/64",
		PublicKey: "bm9ob3N0LXRlc3QtcHVibGljLWtleS0xMjM0NQ==",
	}
	nohostLink, err := mgr.AddLinkAdvanced("gw1", "peer-nohost", &linkEndFrom, &linkEndTo, []string{"dn42"})
	if err != nil {
		t.Fatalf("AddLinkAdvanced for peer-nohost failed: %v", err)
	}
	if nohostLink.From.ResolvedEndpoint != "" {
		t.Errorf("Expected empty resolved endpoint for peer without host, got %q", nohostLink.From.ResolvedEndpoint)
	}

	// Generate WireGuard config for gw1 and verify [Peer] for peer-nohost does not contain Endpoint =
	wgConf, err := compiler.GenerateWgConfigContent(&managed, &noHostExt, &nohostLink.From, &nohostLink.To, mgr.Vault())
	if err != nil {
		t.Fatalf("GenerateWgConfigContent failed: %v", err)
	}
	if strings.Contains(wgConf, "Endpoint =") {
		t.Errorf("Expected WG config to have no Endpoint directive for passive peer, got:\n%s", wgConf)
	}
}

func TestUpdateStatePartialNodeFilter(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-update-state-partial-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	node1 := config.Node{
		Name:       "node-a",
		Host:       "none",
		IP:         "172.20.1.1",
		Interface:  "eth0",
		ASN:        4224420001,
		IsExternal: true,
	}
	node2 := config.Node{
		Name:       "node-b",
		Host:       "none",
		IP:         "172.20.1.2",
		Interface:  "eth0",
		ASN:        4224420002,
		IsExternal: true,
	}

	if err := mgr.AddNode(node1); err != nil {
		t.Fatalf("AddNode node-a failed: %v", err)
	}
	if err := mgr.AddNode(node2); err != nil {
		t.Fatalf("AddNode node-b failed: %v", err)
	}

	// First run full update
	st1, _, err := mgr.UpdateState()
	if err != nil {
		t.Fatalf("Full UpdateState failed: %v", err)
	}
	if len(st1.Nodes) < 2 {
		// External nodes are handled synthetically
	}

	// Manually inject a recorded state node for node-a and node-b
	currentState := mgr.GetNetworkState()
	if currentState.Nodes == nil {
		currentState.Nodes = make(map[string]config.StateNode)
	}
	currentState.Nodes["node-a"] = config.StateNode{
		Name: "node-a",
		Host: "none",
		Interfaces: map[string]config.StateInterface{
			"wg42nodeb": {Name: "wg42nodeb", Status: "active"},
		},
	}
	currentState.Nodes["node-b"] = config.StateNode{
		Name: "node-b",
		Host: "none",
		Interfaces: map[string]config.StateInterface{
			"wg42nodea": {Name: "wg42nodea", Status: "active"},
		},
	}
	_ = mgr.stateStore.Save(currentState)

	// Now run partial UpdateState only targeting node-a
	stPartial, _, err := mgr.UpdateState("node-a")
	if err != nil {
		t.Fatalf("Partial UpdateState failed: %v", err)
	}

	// Ensure node-b was NOT deleted from recorded state during partial update
	if _, exists := stPartial.Nodes["node-b"]; !exists {
		t.Errorf("Partial update for node-a should have preserved node-b in state store")
	}
}

func TestUpdateStatePreservesRecordedConfigHashes(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-state-preserve-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	if _, err := store.Initialize(); err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	defer mgr.Close()

	// Unreachable SSH node: UpdateState cannot probe it.
	if err := mgr.AddNode(config.Node{Name: "unreachable-node", Host: "192.0.2.50", IP: "10.42.0.50/24"}); err != nil {
		t.Fatalf("Failed to add node: %v", err)
	}

	birdApplied := time.Now().Add(-time.Hour).Truncate(time.Second)
	nftApplied := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	state := &config.NetworkState{Nodes: map[string]config.StateNode{
		"unreachable-node": {
			Name:               "unreachable-node",
			Host:               "192.0.2.50",
			BirdConfigHash:     "bird-hash",
			BirdAppliedAt:      &birdApplied,
			NftablesConfigHash: "nft-hash",
			NftablesAppliedAt:  &nftApplied,
			RoaConfigHashes:    map[string]string{"/etc/easy42_default_roa4.conf": "roa-hash"},
			HostsConfigHash:    "hosts-hash",
			AppConfigHashes:    map[string]string{"my-app": "app-hash"},
			Interfaces: map[string]config.StateInterface{
				"wg42peer": {Name: "wg42peer", TargetFile: "/etc/wireguard/wg42peer.conf", ConfigHash: "wg-hash", Status: "active"},
			},
		},
	}}
	if err := mgr.stateStore.Save(state); err != nil {
		t.Fatalf("Failed to save state: %v", err)
	}

	if _, _, err := mgr.UpdateState(); err != nil {
		t.Fatalf("UpdateState failed: %v", err)
	}

	st := mgr.GetNetworkState()
	node, ok := st.Nodes["unreachable-node"]
	if !ok {
		t.Fatalf("UpdateState dropped recorded state for unreachable node")
	}
	if node.BirdConfigHash != "bird-hash" || node.NftablesConfigHash != "nft-hash" {
		t.Errorf("UpdateState discarded BIRD/nftables hashes: bird=%q nft=%q", node.BirdConfigHash, node.NftablesConfigHash)
	}
	if node.RoaConfigHashes["/etc/easy42_default_roa4.conf"] != "roa-hash" {
		t.Errorf("UpdateState discarded ROA hashes: %+v", node.RoaConfigHashes)
	}
	if node.HostsConfigHash != "hosts-hash" {
		t.Errorf("UpdateState discarded hosts hash: %q", node.HostsConfigHash)
	}
	if node.AppConfigHashes["my-app"] != "app-hash" {
		t.Errorf("UpdateState discarded app hashes: %+v", node.AppConfigHashes)
	}
	if node.BirdAppliedAt == nil || node.NftablesAppliedAt == nil {
		t.Errorf("UpdateState discarded applied timestamps")
	}
	if iface, ok := node.Interfaces["wg42peer"]; !ok || iface.ConfigHash != "wg-hash" || iface.TargetFile != "/etc/wireguard/wg42peer.conf" {
		t.Errorf("UpdateState discarded recorded interface state: %+v", node.Interfaces)
	}

	// The sync plan must not report recorded configurations as pending.
	actions, err := mgr.PlanSync()
	if err != nil {
		t.Fatalf("PlanSync failed: %v", err)
	}
	for _, act := range actions {
		if act.Type == config.ActionSyncConfig && act.NeedsApply {
			t.Errorf("recorded WireGuard interface reported as pending after UpdateState: %s", act.Interface)
		}
	}
}

func TestUpdateStateWithAgentMode(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-engine-agent-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	// 1. Add agent node with Host="none" (no SSH) and AgentToken
	err = mgr.AddNode(config.Node{
		Name:       "agent-router",
		Host:       "none",
		IP:         "172.20.1.1",
		AgentToken: "agent-test-token-xyz",
	})
	if err != nil {
		t.Fatalf("Failed to add agent node: %v", err)
	}

	// Add second node and a link
	err = mgr.AddNode(config.Node{
		Name: "core-router",
		Host: "none",
		IP:   "172.20.1.2",
	})
	if err != nil {
		t.Fatalf("Failed to add core node: %v", err)
	}

	link, err := mgr.AddLink("agent-router", "core-router", 0, 0, nil)
	if err != nil {
		t.Fatalf("Failed to add link: %v", err)
	}

	ifaceName := link.From.Interface

	// 2. Connect mock agent
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := testUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		conn := agent.NewConnection("agent-router", ws, mgr.AgentHub())
		mgr.AgentHub().Register(conn)
		go conn.ReadLoop()
	}))
	defer mockServer.Close()

	wsURL := "ws" + strings.TrimPrefix(mockServer.URL, "http")
	clientWs, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("failed to dial mock agent server: %v", err)
	}
	defer clientWs.Close()

	time.Sleep(50 * time.Millisecond)

	if !mgr.AgentHub().IsConnected("agent-router") {
		t.Fatalf("expected agent-router to be connected in AgentHub")
	}

	// Handle agent commands (like ProbeSystem) on clientWs
	go func() {
		for {
			_, data, err := clientWs.ReadMessage()
			if err != nil {
				return
			}
			var msg agentpb.AgentMessage
			if err := proto.Unmarshal(data, &msg); err == nil {
				if cmd := msg.GetCommandReq(); cmd != nil {
					probeResult := map[string]any{
						"hostname": "agent-linux-box",
						"configs": map[string]any{
							ifaceName: map[string]any{
								"path":    "/etc/wireguard/" + ifaceName + ".conf",
								"content": "[Interface]\nPrivateKey = ...\n",
								"hash":    "hash-core-123",
							},
						},
					}
					outJSON, _ := json.Marshal(probeResult)
					respMsg := &agentpb.AgentMessage{
						Payload: &agentpb.AgentMessage_CommandResp{
							CommandResp: &agentpb.CommandResponse{
								RequestId: cmd.RequestId,
								Success:   true,
								Stdout:    string(outJSON),
							},
						},
					}
					respData, _ := proto.Marshal(respMsg)
					_ = clientWs.WriteMessage(websocket.BinaryMessage, respData)
				}
			}
		}
	}()

	// Feed mock telemetry to AgentHub
	nowSec := time.Now().Unix()
	mgr.AgentHub().UpdateTelemetry("agent-router", &agentpb.TelemetryReport{
		Interfaces: []*agentpb.InterfaceMetrics{
			{Name: ifaceName, IsUp: true, Addresses: []string{"10.42.0.1/31"}},
		},
		WgPeers: []*agentpb.WgPeerMetrics{
			{
				InterfaceName:     ifaceName,
				PublicKey:         link.To.PublicKey,
				Endpoint:          "1.2.3.4:51820",
				LastHandshakeTime: nowSec,
				RxBytes:           54321,
				TxBytes:           12345,
			},
		},
	})

	// 3. Run UpdateState("agent-router") - should collect via agent without trying SSH
	st, warnings, err := mgr.UpdateState("agent-router")
	if err != nil {
		t.Fatalf("UpdateState failed: %v (warnings: %v)", err, warnings)
	}

	stNode, exists := st.Nodes["agent-router"]
	if !exists {
		t.Fatalf("expected agent-router to exist in state")
	}

	iface, ok := stNode.Interfaces[ifaceName]
	if !ok {
		t.Fatalf("expected %s interface in agent-router state: %+v", ifaceName, stNode.Interfaces)
	}

	if iface.Status != "active" {
		t.Errorf("expected interface status active, got %s", iface.Status)
	}
	if iface.WorkingState != config.WorkingStateWorking {
		t.Errorf("expected working state %s, got %s", config.WorkingStateWorking, iface.WorkingState)
	}
	if iface.TransferRxBytes != 54321 || iface.TransferTxBytes != 12345 {
		t.Errorf("transfer bytes mismatch: rx=%d tx=%d", iface.TransferRxBytes, iface.TransferTxBytes)
	}
	if iface.ConfigHash != "hash-core-123" {
		t.Errorf("expected config hash hash-core-123, got %s", iface.ConfigHash)
	}

	// Verify NodeStatus in manager
	nodeStatuses := mgr.GetNodeStatuses()
	nodeStatus, ok := nodeStatuses["agent-router"]
	if !ok || !nodeStatus.Connected {
		t.Fatalf("expected nodeStatus to be connected: %+v", nodeStatus)
	}
	if nodeStatus.Mode != "agent" {
		t.Errorf("expected nodeStatus mode to be agent, got %s", nodeStatus.Mode)
	}
}

func TestAgentTelemetryAutoUpdatesStateStore(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-telem-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	// Add nodes and link
	nodeA := config.Node{Name: "node-a", Host: "10.0.0.1", IP: "172.20.1.1", Mode: "agent"}
	nodeB := config.Node{Name: "node-b", Host: "10.0.0.2", IP: "172.20.1.2", Mode: "agent"}
	if err := mgr.AddNode(nodeA); err != nil {
		t.Fatalf("AddNode A failed: %v", err)
	}
	if err := mgr.AddNode(nodeB); err != nil {
		t.Fatalf("AddNode B failed: %v", err)
	}

	link, err := mgr.AddLink("node-a", "node-b", 0, 0, nil)
	if err != nil {
		t.Fatalf("AddLink failed: %v", err)
	}

	ifaceName := link.From.Interface

	// Simulate initial state where interface was not_working
	_ = mgr.StateStore().UpdateInterface("node-a", "10.0.0.1", config.StateInterface{
		Name:         ifaceName,
		TargetFile:   "/etc/wireguard/" + ifaceName + ".conf",
		ConfigHash:   "initial-hash",
		Status:       "down",
		WorkingState: config.WorkingStateNotWorking,
	})

	// Now agent on node-a pushes telemetry with recent handshake
	nowSec := time.Now().Unix()
	mgr.AgentHub().UpdateTelemetry("node-a", &agentpb.TelemetryReport{
		Interfaces: []*agentpb.InterfaceMetrics{
			{Name: ifaceName, IsUp: true},
		},
		WgPeers: []*agentpb.WgPeerMetrics{
			{
				InterfaceName:     ifaceName,
				PublicKey:         link.To.PublicKey,
				Endpoint:          "10.0.0.2:51820",
				LastHandshakeTime: nowSec,
				RxBytes:           1000,
				TxBytes:           2000,
			},
		},
	})

	// Wait briefly for telemetry listener goroutines
	time.Sleep(50 * time.Millisecond)

	// Verify stateStore was updated automatically without any manual UpdateState call
	st := mgr.StateStore().Get()
	iface, ok := st.Nodes["node-a"].Interfaces[ifaceName]
	if !ok {
		t.Fatalf("interface %s not found in stateStore", ifaceName)
	}
	if iface.WorkingState != config.WorkingStateWorking {
		t.Errorf("expected working state %s, got %s", config.WorkingStateWorking, iface.WorkingState)
	}
	if iface.Status != "active" {
		t.Errorf("expected status active, got %s", iface.Status)
	}
	if iface.ConfigHash != "initial-hash" {
		t.Errorf("expected ConfigHash to be preserved as initial-hash, got %s", iface.ConfigHash)
	}
}

func TestDeleteNodeCleansUpMemoryAndState(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-engine-del-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	node1 := config.Node{Name: "node-1", Host: "10.0.0.1", IP: "172.20.1.1", Interface: "eth0", ASN: 4224420001}
	node2 := config.Node{Name: "node-2", Host: "10.0.0.2", IP: "172.20.1.2", Interface: "eth0", ASN: 4224420002}
	_ = mgr.AddNode(node1)
	_ = mgr.AddNode(node2)

	// Simulate in-memory status and sync results for node-1
	mgr.mu.Lock()
	mgr.statuses["node-1"] = &config.NodeStatus{
		Name:      "node-1",
		Host:      "10.0.0.1",
		Connected: false,
		Error:     "probe timed out",
	}
	mgr.statuses["node-2"] = &config.NodeStatus{
		Name:      "node-2",
		Host:      "10.0.0.2",
		Connected: true,
	}
	mgr.lastResults = []config.SyncResult{
		{NodeName: "node-1", Action: "test", Success: false},
		{NodeName: "node-2", Action: "test", Success: true},
	}
	mgr.mu.Unlock()

	// Delete node-1
	if err := mgr.DeleteNode("node-1"); err != nil {
		t.Fatalf("DeleteNode failed: %v", err)
	}

	// 1. Check in-memory statuses map
	mgr.mu.RLock()
	if _, ok := mgr.statuses["node-1"]; ok {
		t.Errorf("node-1 still exists in mgr.statuses map")
	}
	for _, res := range mgr.lastResults {
		if res.NodeName == "node-1" {
			t.Errorf("node-1 still exists in mgr.lastResults")
		}
	}
	mgr.mu.RUnlock()

	// 2. Check GetNodeStatuses()
	stMap := mgr.GetNodeStatuses()
	if _, ok := stMap["node-1"]; ok {
		t.Errorf("node-1 still exists in GetNodeStatuses()")
	}
	if _, ok := stMap["node-2"]; !ok {
		t.Errorf("node-2 missing from GetNodeStatuses()")
	}

	// 3. Test that GetNodeStatuses() cleans up any ghost/stale nodes not in config
	mgr.mu.Lock()
	mgr.statuses["ghost"] = &config.NodeStatus{Name: "ghost", Connected: false, Error: "timeout"}
	mgr.mu.Unlock()

	stMapAfterGhost := mgr.GetNodeStatuses()
	if _, ok := stMapAfterGhost["ghost"]; ok {
		t.Errorf("ghost node should have been purged by GetNodeStatuses()")
	}
}

func TestNodeIP6(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-engine-ip6-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	node1 := config.Node{
		Name:      "node-1",
		Host:      "192.168.1.1",
		IP:        "192.168.100.1",
		IP6:       "fd42:a159:f9f0::1",
		Interface: "lo",
		ASN:       4224420001,
	}
	if err := mgr.AddNode(node1); err != nil {
		t.Fatalf("Failed to add node1: %v", err)
	}

	saved := mgr.FindNode("node-1")
	if saved == nil || saved.IP6 != "fd42:a159:f9f0::1" {
		t.Fatalf("Expected saved node1 to have IP6 fd42:a159:f9f0::1, got %+v", saved)
	}

	// Adding another node with duplicate IP6 should fail
	node2 := config.Node{
		Name:      "node-2",
		Host:      "192.168.1.2",
		IP:        "192.168.100.2",
		IP6:       "fd42:a159:f9f0::1",
		Interface: "lo",
		ASN:       4224420002,
	}
	if err := mgr.AddNode(node2); err == nil {
		t.Fatalf("Expected error when adding duplicate IP6, got nil")
	}

	// Adding node with unique IP6 should succeed
	node2.IP6 = "fd42:a159:f9f0::2"
	if err := mgr.AddNode(node2); err != nil {
		t.Fatalf("Failed to add node2 with unique IP6: %v", err)
	}

	// Updating node2 to collide with node1's IP6 should fail
	node2Update := *mgr.FindNode("node-2")
	node2Update.IP6 = "fd42:a159:f9f0::1"
	if err := mgr.UpdateNode("node-2", node2Update); err == nil {
		t.Fatalf("Expected error when updating to duplicate IP6, got nil")
	}

	// Updating node2 with non-colliding IP6 should succeed
	node2Update.IP6 = "fd42:a159:f9f0::22"
	if err := mgr.UpdateNode("node-2", node2Update); err != nil {
		t.Fatalf("Failed to update node2 IP6: %v", err)
	}
	if mgr.FindNode("node-2").IP6 != "fd42:a159:f9f0::22" {
		t.Fatalf("Expected updated IP6 to be fd42:a159:f9f0::22, got %s", mgr.FindNode("node-2").IP6)
	}
}

func TestNATNodePeerEndpointAndKeepalive(t *testing.T) {
	tmpDir := t.TempDir()
	store := config.NewStore(tmpDir)
	rawPass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(rawPass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	publicNode := config.Node{
		Name:      "public-node",
		Host:      "pub.sagan.me",
		IP:        "192.168.110.210",
		Interface: "wg0",
		ASN:       4224420210,
		Entrypoints: []config.Entrypoint{
			{
				IP:   "pub.sagan.me",
				Tags: []string{"default"},
				MTU:  1420,
			},
			{
				Tags: []string{"nat"},
			},
		},
	}
	if err := mgr.AddNode(publicNode); err != nil {
		t.Fatalf("AddNode publicNode failed: %v", err)
	}

	natNode := config.Node{
		Name:      "nat-node",
		Host:      "nat.sagan.me",
		IP:        "192.168.110.202",
		Interface: "wg0",
		ASN:       4224420202,
		Entrypoints: []config.Entrypoint{
			{
				Tags: []string{"nat"},
			},
		},
	}
	if err := mgr.AddNode(natNode); err != nil {
		t.Fatalf("AddNode natNode failed: %v", err)
	}

	link, err := mgr.AddLink("public-node", "nat-node", 21182, 28753, nil)
	if err != nil {
		t.Fatalf("AddLink failed: %v", err)
	}

	var natEnd, pubEnd *config.LinkEnd
	if link.From.Name == "nat-node" {
		natEnd = &link.From
		pubEnd = &link.To
	} else {
		natEnd = &link.To
		pubEnd = &link.From
	}

	// public-node connects to nat-node: since nat-node is behind NAT, endpoint must be empty
	if pubEnd.Endpoint != "" {
		t.Errorf("Expected public-node peer endpoint to be empty for NAT peer, got %s", pubEnd.Endpoint)
	}
	if pubEnd.ResolvedEndpoint != "" {
		t.Errorf("Expected public-node resolved endpoint to be empty, got %s", pubEnd.ResolvedEndpoint)
	}
	if pubEnd.PersistentKeepalive != 0 {
		t.Errorf("Expected public-node keepalive to be 0 (no endpoint), got %d", pubEnd.PersistentKeepalive)
	}

	// nat-node connects to public-node: endpoint must be public-node's entrypoint, with keepalive 25
	if natEnd.Endpoint != "pub.sagan.me:21182" {
		t.Errorf("Expected nat-node peer endpoint to be pub.sagan.me:21182, got %s", natEnd.Endpoint)
	}
	if natEnd.ResolvedEndpoint != "pub.sagan.me:21182" {
		t.Errorf("Expected nat-node resolved endpoint to be pub.sagan.me:21182, got %s", natEnd.ResolvedEndpoint)
	}
	if natEnd.PersistentKeepalive != 25 {
		t.Errorf("Expected nat-node keepalive to be 25, got %d", natEnd.PersistentKeepalive)
	}
}

func TestSharedTagEmptyEntrypointLink(t *testing.T) {
	tmpDir := t.TempDir()
	store := config.NewStore(tmpDir)
	rawPass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(rawPass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	foobar := config.Node{
		Name:      "foobar",
		Host:      "foobar.s.sagan.me",
		IP:        "192.168.110.202",
		Interface: "wg0",
		ASN:       4224420202,
		Entrypoints: []config.Entrypoint{
			{
				IP:   "foobar.s.sagan.me",
				Tags: []string{"ix"},
				MTU:  1500,
			},
			{
				Tags: []string{"direct"},
			},
		},
	}
	if err := mgr.AddNode(foobar); err != nil {
		t.Fatalf("AddNode foobar failed: %v", err)
	}

	linode := config.Node{
		Name:      "linode",
		Host:      "linode.s.sagan.me",
		IP:        "192.168.110.1",
		Interface: "wg0",
		ASN:       4224420001,
		Entrypoints: []config.Entrypoint{
			{
				IP:   "linode.s.sagan.me",
				Tags: []string{"direct"},
				MTU:  1520,
			},
			{
				Tags: []string{"nat"},
			},
		},
	}
	if err := mgr.AddNode(linode); err != nil {
		t.Fatalf("AddNode linode failed: %v", err)
	}

	link, err := mgr.AddLink("foobar", "linode", 26945, 21182, nil)
	if err != nil {
		t.Fatalf("AddLink failed: %v", err)
	}

	var foobarEnd, linodeEnd *config.LinkEnd
	if link.From.Name == "foobar" {
		foobarEnd = &link.From
		linodeEnd = &link.To
	} else {
		foobarEnd = &link.To
		linodeEnd = &link.From
	}

	// linode connects to foobar: since they share "direct" tag and foobar has no IP for "direct",
	// linode must NOT have an endpoint (must NOT fall back to foobar's "ix" endpoint!)
	if linodeEnd.Endpoint != "" {
		t.Errorf("Expected linode peer endpoint to be empty, got %s", linodeEnd.Endpoint)
	}
	if linodeEnd.ResolvedEndpoint != "" {
		t.Errorf("Expected linode resolved endpoint to be empty, got %s", linodeEnd.ResolvedEndpoint)
	}
	if linodeEnd.PersistentKeepalive != 0 {
		t.Errorf("Expected linode keepalive to be 0, got %d", linodeEnd.PersistentKeepalive)
	}

	// foobar connects to linode: linode has IP on "direct" tag
	if foobarEnd.Endpoint != "linode.s.sagan.me:21182" {
		t.Errorf("Expected foobar peer endpoint to be linode.s.sagan.me:21182, got %s", foobarEnd.Endpoint)
	}
	if foobarEnd.ResolvedEndpoint != "linode.s.sagan.me:21182" {
		t.Errorf("Expected foobar resolved endpoint to be linode.s.sagan.me:21182, got %s", foobarEnd.ResolvedEndpoint)
	}
	if foobarEnd.PersistentKeepalive != 25 {
		t.Errorf("Expected foobar keepalive to be 25, got %d", foobarEnd.PersistentKeepalive)
	}
}

func TestUpdateLinkListenPortUpdatesPeerEndpoint(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-engine-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	nbNode := config.Node{
		Name: "nb",
		Host: "nb.s.sagan.me",
		IP:   "192.168.110.11",
		Entrypoints: []config.Entrypoint{
			{
				IP:   "nb.s.sagan.me",
				Tags: []string{"default"},
				MTU:  1500,
			},
			{
				IP:   "nbix.s.sagan.me",
				Tags: []string{"ix"},
				MTU:  1500,
			},
			{
				Tags: []string{"nat"},
			},
		},
	}
	tcnjNode := config.Node{
		Name: "tcnj",
		Host: "tcnj.s.sagan.me",
		IP:   "192.168.110.22",
		Entrypoints: []config.Entrypoint{
			{
				IP:   "tcnj.s.sagan.me",
				Tags: []string{"cn"},
				MTU:  1500,
			},
			{
				Tags: []string{"nat", "ix"},
			},
		},
	}

	if err := mgr.AddNode(nbNode); err != nil {
		t.Fatalf("AddNode nb failed: %v", err)
	}
	if err := mgr.AddNode(tcnjNode); err != nil {
		t.Fatalf("AddNode tcnj failed: %v", err)
	}

	link, err := mgr.AddLink("nb", "tcnj", 21562, 21658, nil)
	if err != nil {
		t.Fatalf("AddLink failed: %v", err)
	}

	var nbEnd, tcnjEnd *config.LinkEnd
	if link.From.Name == "nb" {
		nbEnd = &link.From
		tcnjEnd = &link.To
	} else {
		nbEnd = &link.To
		tcnjEnd = &link.From
	}

	if tcnjEnd.Endpoint != "nbix.s.sagan.me:21562" {
		t.Fatalf("Expected initial tcnj endpoint nbix.s.sagan.me:21562, got %s", tcnjEnd.Endpoint)
	}

	// Update nb's listen port from 21562 to 6584 via UpdateLinkAdvanced, passing existing endpoint strings
	customNb := *nbEnd
	customNb.ListenPort = 6584
	customTcnj := *tcnjEnd

	updated, err := mgr.UpdateLinkAdvanced("nb", "tcnj", &customNb, &customTcnj, nil)
	if err != nil {
		t.Fatalf("UpdateLinkAdvanced failed: %v", err)
	}

	var updatedNbEnd, updatedTcnjEnd *config.LinkEnd
	if updated.From.Name == "nb" {
		updatedNbEnd = &updated.From
		updatedTcnjEnd = &updated.To
	} else {
		updatedNbEnd = &updated.To
		updatedTcnjEnd = &updated.From
	}

	if updatedNbEnd.ListenPort != 6584 {
		t.Errorf("Expected nb listen port 6584, got %d", updatedNbEnd.ListenPort)
	}
	if updatedTcnjEnd.Endpoint != "nbix.s.sagan.me:6584" {
		t.Errorf("Expected tcnj peer endpoint nbix.s.sagan.me:6584, got %s", updatedTcnjEnd.Endpoint)
	}
	if updatedTcnjEnd.ResolvedEndpoint != "nbix.s.sagan.me:6584" {
		t.Errorf("Expected tcnj resolved endpoint nbix.s.sagan.me:6584, got %s", updatedTcnjEnd.ResolvedEndpoint)
	}
}

func TestMultipleLinksBetweenNodes(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-engine-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}

	nodeA := config.Node{
		Name: "node-a",
		Host: "1.1.1.1",
		IP:   "192.168.100.1",
		ASN:  4224420001,
		Entrypoints: []config.Entrypoint{
			{IP: "1.1.1.1", Tags: []string{"default"}},
		},
	}
	nodeB := config.Node{
		Name: "node-b",
		Host: "2.2.2.2",
		IP:   "192.168.100.2",
		ASN:  4224420002,
		Entrypoints: []config.Entrypoint{
			{IP: "2.2.2.2", Tags: []string{"default"}},
		},
	}
	// 11 chars node name
	nodeLong := config.Node{
		Name: "abcdefghijk",
		Host: "3.3.3.3",
		IP:   "192.168.100.3",
		ASN:  4224420003,
		Entrypoints: []config.Entrypoint{
			{IP: "3.3.3.3", Tags: []string{"default"}},
		},
	}

	if err := mgr.AddNode(nodeA); err != nil {
		t.Fatalf("AddNode A failed: %v", err)
	}
	if err := mgr.AddNode(nodeB); err != nil {
		t.Fatalf("AddNode B failed: %v", err)
	}
	if err := mgr.AddNode(nodeLong); err != nil {
		t.Fatalf("AddNode Long failed: %v", err)
	}

	basePortA := compiler.DerivePortFromIP(nodeA.IP)
	basePortB := compiler.DerivePortFromIP(nodeB.IP)

	// Link 1 between node-a and node-b
	link1, err := mgr.AddLink("node-a", "node-b", 0, 0, nil)
	if err != nil {
		t.Fatalf("AddLink 1 failed: %v", err)
	}
	if link1.From.Interface != "wg42node-b" || link1.To.Interface != "wg42node-a" {
		t.Errorf("Link 1 unexpected interfaces: from=%s, to=%s", link1.From.Interface, link1.To.Interface)
	}
	if link1.From.ListenPort != basePortB || link1.To.ListenPort != basePortA {
		t.Errorf("Link 1 unexpected ports: from=%d (expected %d), to=%d (expected %d)",
			link1.From.ListenPort, basePortB, link1.To.ListenPort, basePortA)
	}

	// Link 2 between node-a and node-b: should have suffix "1" and port + 1
	link2, err := mgr.AddLink("node-a", "node-b", 0, 0, nil)
	if err != nil {
		t.Fatalf("AddLink 2 failed: %v", err)
	}
	if link2.From.Interface != "wg42node-b1" || link2.To.Interface != "wg42node-a1" {
		t.Errorf("Link 2 unexpected interfaces: from=%s, to=%s", link2.From.Interface, link2.To.Interface)
	}
	if link2.From.ListenPort != basePortB+1 || link2.To.ListenPort != basePortA+1 {
		t.Errorf("Link 2 unexpected ports: from=%d (expected %d), to=%d (expected %d)",
			link2.From.ListenPort, basePortB+1, link2.To.ListenPort, basePortA+1)
	}

	// Link 3 between node-a and node-b: should have suffix "2" and port + 2
	link3, err := mgr.AddLink("node-a", "node-b", 0, 0, nil)
	if err != nil {
		t.Fatalf("AddLink 3 failed: %v", err)
	}
	if link3.From.Interface != "wg42node-b2" || link3.To.Interface != "wg42node-a2" {
		t.Errorf("Link 3 unexpected interfaces: from=%s, to=%s", link3.From.Interface, link3.To.Interface)
	}
	if link3.From.ListenPort != basePortB+2 || link3.To.ListenPort != basePortA+2 {
		t.Errorf("Link 3 unexpected ports: from=%d (expected %d), to=%d (expected %d)",
			link3.From.ListenPort, basePortB+2, link3.To.ListenPort, basePortA+2)
	}

	// Links with 11-char node name (abcdefghijk):
	// Note: "abcdefghijk" < "node-a", so From is abcdefghijk and To is node-a
	// Link 1: interface on node-a connecting to abcdefghijk is To.Interface -> wg42abcdefghijk (15 chars)
	linkL1, err := mgr.AddLink("node-a", "abcdefghijk", 0, 0, nil)
	if err != nil {
		t.Fatalf("AddLink Long 1 failed: %v", err)
	}
	if linkL1.To.Interface != "wg42abcdefghijk" {
		t.Errorf("Expected linkL1 to interface wg42abcdefghijk, got %s", linkL1.To.Interface)
	}
	// Link 2: node name truncated to 10 chars + 1 -> wg42abcdefghij1 (15 chars)
	linkL2, err := mgr.AddLink("node-a", "abcdefghijk", 0, 0, nil)
	if err != nil {
		t.Fatalf("AddLink Long 2 failed: %v", err)
	}
	if linkL2.To.Interface != "wg42abcdefghij1" {
		t.Errorf("Expected linkL2 to interface wg42abcdefghij1, got %s", linkL2.To.Interface)
	}
	if len(linkL2.To.Interface) > 15 {
		t.Errorf("Interface exceeds 15 chars: %s", linkL2.To.Interface)
	}

	// Delete specific link (link 2) by interface
	if err := mgr.DeleteLink("node-a", "node-b", "wg42node-b1"); err != nil {
		t.Fatalf("DeleteLink link 2 failed: %v", err)
	}
	links := mgr.GetLinks()
	var remainingAB []config.Link
	for _, l := range links {
		if l.From.Name == "node-a" && l.To.Name == "node-b" {
			remainingAB = append(remainingAB, l)
		}
	}
	if len(remainingAB) != 2 {
		t.Fatalf("Expected 2 remaining links between node-a and node-b, got %d", len(remainingAB))
	}
	if remainingAB[0].From.Interface != "wg42node-b" || remainingAB[1].From.Interface != "wg42node-b2" {
		t.Errorf("Unexpected remaining interfaces: %s, %s", remainingAB[0].From.Interface, remainingAB[1].From.Interface)
	}

	// Add link again: should re-use slot 1 (wg42node-b1, port + 1)
	reAdded, err := mgr.AddLink("node-a", "node-b", 0, 0, nil)
	if err != nil {
		t.Fatalf("Re-adding link failed: %v", err)
	}
	if reAdded.From.Interface != "wg42node-b1" || reAdded.To.Interface != "wg42node-a1" {
		t.Errorf("Expected re-added link to use wg42node-b1/wg42node-a1, got %s/%s",
			reAdded.From.Interface, reAdded.To.Interface)
	}
	if reAdded.From.ListenPort != basePortB+1 {
		t.Errorf("Expected re-added link port %d, got %d", basePortB+1, reAdded.From.ListenPort)
	}
}

func TestManualLinkLifecycle(t *testing.T) {
	tmpDir := t.TempDir()
	store := config.NewStore(tmpDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}
	mgr := NewManager(store)

	// Add nodes without unlocking vault yet
	nodeA := config.Node{Name: "node-a", Host: "192.168.10.1", IP: "192.168.10.1", Interface: "lo", ASN: 4224420001}
	nodeB := config.Node{Name: "node-b", Host: "192.168.10.2", IP: "192.168.10.2", Interface: "lo", ASN: 4224420002}
	if err := mgr.AddNode(nodeA); err != nil {
		t.Fatalf("AddNode A failed: %v", err)
	}
	if err := mgr.AddNode(nodeB); err != nil {
		t.Fatalf("AddNode B failed: %v", err)
	}

	// 1. Validation tests
	// Missing interface
	_, err = mgr.AddLinkAdvanced("node-a", "node-b", &config.LinkEnd{
		Type: config.LinkTypeManual,
	}, &config.LinkEnd{
		Type: config.LinkTypeManual,
	}, nil)
	if err == nil {
		t.Fatal("Expected error for missing interface, got nil")
	}

	// Missing address
	_, err = mgr.AddLinkAdvanced("node-a", "node-b", &config.LinkEnd{
		Type:      config.LinkTypeManual,
		Interface: "eth1",
	}, &config.LinkEnd{
		Type:      config.LinkTypeManual,
		Interface: "eth2",
	}, nil)
	if err == nil {
		t.Fatal("Expected error for missing IP address, got nil")
	}

	// 2. Creation succeeds even with locked vault
	fromEnd := &config.LinkEnd{
		Type:            config.LinkTypeManual,
		Interface:       "eth1",
		Address:         "10.0.0.1/30",
		NeighborAddress: "10.0.0.2",
	}
	toEnd := &config.LinkEnd{
		Type:            config.LinkTypeManual,
		Interface:       "eth2",
		Address:         "10.0.0.2/30",
		NeighborAddress: "10.0.0.1",
	}
	link, err := mgr.AddLinkAdvanced("node-a", "node-b", fromEnd, toEnd, []string{"manual", "test"})
	if err != nil {
		t.Fatalf("AddLinkAdvanced for manual link failed: %v", err)
	}

	if !link.IsManual() {
		t.Errorf("Expected link.IsManual() to be true")
	}
	if link.Type != config.LinkTypeManual {
		t.Errorf("Expected link.Type to be manual, got %s", link.Type)
	}
	if link.From.Interface != "eth1" || link.To.Interface != "eth2" {
		t.Errorf("Unexpected interfaces: %s, %s", link.From.Interface, link.To.Interface)
	}
	if link.From.Address != "10.0.0.1/30" || link.To.Address != "10.0.0.2/30" {
		t.Errorf("Unexpected addresses: %s, %s", link.From.Address, link.To.Address)
	}

	// Unlock vault for PlanSync
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}

	// 3. PlanSync verification: no wireguard interface configs created for manual link
	actions, err := mgr.PlanSync()
	if err != nil {
		t.Fatalf("PlanSync failed: %v", err)
	}

	for _, a := range actions {
		if a.Type == config.ActionSyncConfig {
			t.Errorf("Unexpected WireGuard sync action for manual link: %+v", a)
		}
		if a.Type == config.ActionDeleteConfig && (a.Interface == "eth1" || a.Interface == "eth2") {
			t.Errorf("Unexpected delete action for manual interface: %+v", a)
		}
	}

	hasBirdAction := false
	hasNftAction := false
	for _, a := range actions {
		if a.Type == config.ActionSyncBirdConfig {
			hasBirdAction = true
		}
		if a.Type == config.ActionSyncNftablesConfig {
			hasNftAction = true
			if !strings.Contains(a.FileContent, `define easy42_ifname = { "wg42*", "eth1" }`) &&
				!strings.Contains(a.FileContent, `define easy42_ifname = { "wg42*", "eth2" }`) {
				t.Errorf("Expected easy42_ifname in nftables action to contain manual interface, got:\n%s", a.FileContent)
			}
		}
	}
	if !hasBirdAction {
		t.Errorf("Expected BIRD sync action")
	}
	if !hasNftAction {
		t.Errorf("Expected nftables sync action")
	}

	// 4. UpdateLinkAdvanced verification
	updatedFrom := *fromEnd
	updatedFrom.Address = "10.0.0.5/30"
	updatedTo := *toEnd
	updatedTo.Address = "10.0.0.6/30"

	updated, err := mgr.UpdateLinkAdvanced("node-a", "node-b", &updatedFrom, &updatedTo, nil)
	if err != nil {
		t.Fatalf("UpdateLinkAdvanced failed: %v", err)
	}
	if updated.From.Address != "10.0.0.5/30" || updated.To.Address != "10.0.0.6/30" {
		t.Errorf("Expected updated addresses 10.0.0.5/30 and 10.0.0.6/30, got %s, %s",
			updated.From.Address, updated.To.Address)
	}
}

func TestManualLinkWithExternalNode(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-manual-ext-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	mgr := NewManager(store)

	nodeManaged := config.Node{
		Name: "node-loc",
		Host: "192.168.1.10",
		IP:   "192.168.100.10",
		ASN:  4224420001,
	}
	nodeExt := config.Node{
		Name:       "node-ext",
		ASN:        4242421234,
		IsExternal: true,
	}
	if err := mgr.AddNode(nodeManaged); err != nil {
		t.Fatalf("AddNode managed failed: %v", err)
	}
	if err := mgr.AddNode(nodeExt); err != nil {
		t.Fatalf("AddNode external failed: %v", err)
	}

	// 1. Attempting manual link without interface on managed node should fail
	badFrom := &config.LinkEnd{
		Name:    "node-loc",
		Type:    config.LinkTypeManual,
		Address: "172.20.1.1/32",
	}
	badTo := &config.LinkEnd{
		Name:    "node-ext",
		Type:    config.LinkTypeManual,
		Address: "172.20.1.2/32",
	}
	if _, err := mgr.AddLinkAdvanced("node-loc", "node-ext", badFrom, badTo, nil); err == nil {
		t.Fatalf("Expected error when interface is missing on managed node")
	}

	// 2. Creating manual link with interface on managed node and omitting interface on external node should succeed
	locEnd := &config.LinkEnd{
		Name:            "node-loc",
		Type:            config.LinkTypeManual,
		Interface:       "gre-ext",
		Address:         "172.20.1.1/32",
		NeighborAddress: "172.20.1.2",
	}
	extEnd := &config.LinkEnd{
		Name: "node-ext",
		Type: config.LinkTypeManual,
	}
	link, err := mgr.AddLinkAdvanced("node-loc", "node-ext", locEnd, extEnd, []string{"manual", "external"})
	if err != nil {
		t.Fatalf("AddLinkAdvanced for manual external link failed: %v", err)
	}

	if !link.IsManual() {
		t.Errorf("Expected link.IsManual() to be true")
	}
	if link.Type != config.LinkTypeManual {
		t.Errorf("Expected link.Type manual, got %s", link.Type)
	}

	// Determine endpoints based on lexicographical order (node-ext < node-loc)
	var managedEnd, externalEnd *config.LinkEnd
	if link.From.Name == "node-loc" {
		managedEnd = &link.From
		externalEnd = &link.To
	} else {
		managedEnd = &link.To
		externalEnd = &link.From
	}

	if managedEnd.Interface != "gre-ext" {
		t.Errorf("Expected managed endpoint interface gre-ext, got %s", managedEnd.Interface)
	}
	if managedEnd.Address != "172.20.1.1/32" {
		t.Errorf("Expected managed endpoint address 172.20.1.1/32, got %s", managedEnd.Address)
	}
	if externalEnd.Address != "172.20.1.2" {
		t.Errorf("Expected external endpoint address cross-filled with 172.20.1.2, got %s", externalEnd.Address)
	}
	if managedEnd.Policy != config.PolicyDN42 {
		t.Errorf("Expected default policy dn42 for external link, got %s", managedEnd.Policy)
	}

	// 3. PlanSync verification: no wireguard config, nftables contains gre-ext, BIRD config contains ext_peer
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}
	actions, err := mgr.PlanSync()
	if err != nil {
		t.Fatalf("PlanSync failed: %v", err)
	}

	for _, a := range actions {
		if a.Type == config.ActionSyncConfig {
			t.Errorf("Unexpected WireGuard sync action for manual link: %+v", a)
		}
		if a.Type == config.ActionDeleteConfig && a.Interface == "gre-ext" {
			t.Errorf("Unexpected delete action for manual interface: %+v", a)
		}
	}

	hasBirdAction := false
	hasNftAction := false
	for _, a := range actions {
		if a.Type == config.ActionSyncBirdConfig && a.NodeName == "node-loc" {
			hasBirdAction = true
			if !strings.Contains(a.FileContent, "protocol bgp 'ext_peer_node-ext' from external_peer") {
				t.Errorf("Expected BIRD config to contain external_peer protocol, got:\n%s", a.FileContent)
			}
			if !strings.Contains(a.FileContent, `interface "gre-ext";`) {
				t.Errorf("Expected BIRD config to specify interface gre-ext, got:\n%s", a.FileContent)
			}
		}
		if a.Type == config.ActionSyncNftablesConfig && a.NodeName == "node-loc" {
			hasNftAction = true
			if !strings.Contains(a.FileContent, `define easy42_ifname = { "wg42*", "gre-ext" }`) {
				t.Errorf("Expected easy42_ifname in nftables to include gre-ext, got:\n%s", a.FileContent)
			}
		}
	}
	if !hasBirdAction {
		t.Errorf("Expected BIRD sync action for node-loc")
	}
	if !hasNftAction {
		t.Errorf("Expected nftables sync action for node-loc")
	}

	// 4. UpdateLinkAdvanced verification
	upLoc := *managedEnd
	upLoc.Address = "172.20.1.5/32"
	upLoc.NeighborAddress = "172.20.1.6"
	upExt := *externalEnd
	upExt.Address = "172.20.1.6/32"

	updated, err := mgr.UpdateLinkAdvanced("node-loc", "node-ext", &upLoc, &upExt, nil)
	if err != nil {
		t.Fatalf("UpdateLinkAdvanced failed: %v", err)
	}
	if updated.Type != config.LinkTypeManual {
		t.Errorf("Expected updated link type manual, got %s", updated.Type)
	}
}

func TestMultipleManualLinksOnSameInterface(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-multi-manual-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}

	// Internal managed node
	nodeManaged := config.Node{
		Name: "nbbug",
		Host: "192.168.1.50",
		IP:   "192.168.100.50",
		ASN:  4224420050,
	}
	// Multiple external peers
	peer1 := config.Node{
		Name:       "peer1",
		ASN:        4242421001,
		IsExternal: true,
	}
	peer2 := config.Node{
		Name:       "peer2",
		ASN:        4242421002,
		IsExternal: true,
	}
	peer3 := config.Node{
		Name:       "peer3",
		ASN:        4242421003,
		IsExternal: true,
	}

	for _, n := range []config.Node{nodeManaged, peer1, peer2, peer3} {
		if err := mgr.AddNode(n); err != nil {
			t.Fatalf("AddNode %s failed: %v", n.Name, err)
		}
	}

	// 1. Create first manual link on ens20 with peer1
	endFrom1 := &config.LinkEnd{
		Name:            "nbbug",
		Type:            config.LinkTypeManual,
		Interface:       "ens20",
		Address:         "172.20.1.1/24",
		NeighborAddress: "172.20.1.2",
	}
	endTo1 := &config.LinkEnd{
		Name: "peer1",
		Type: config.LinkTypeManual,
	}
	link1, err := mgr.AddLinkAdvanced("nbbug", "peer1", endFrom1, endTo1, []string{"manual", "ixp"})
	if err != nil {
		t.Fatalf("AddLinkAdvanced for peer1 on ens20 failed: %v", err)
	}
	if !link1.IsManual() {
		t.Errorf("Expected link1 to be manual")
	}

	// 2. Create second manual link on the SAME interface ens20 with peer2 (should succeed)
	endFrom2 := &config.LinkEnd{
		Name:            "nbbug",
		Type:            config.LinkTypeManual,
		Interface:       "ens20",
		Address:         "172.20.1.1/24",
		NeighborAddress: "172.20.1.3",
	}
	endTo2 := &config.LinkEnd{
		Name: "peer2",
		Type: config.LinkTypeManual,
	}
	link2, err := mgr.AddLinkAdvanced("nbbug", "peer2", endFrom2, endTo2, []string{"manual", "ixp"})
	if err != nil {
		t.Fatalf("AddLinkAdvanced for peer2 on ens20 should succeed, but failed: %v", err)
	}
	if !link2.IsManual() {
		t.Errorf("Expected link2 to be manual")
	}

	// 3. Create third manual link on the SAME interface ens20 with peer3 (should succeed)
	endFrom3 := &config.LinkEnd{
		Name:            "nbbug",
		Type:            config.LinkTypeManual,
		Interface:       "ens20",
		Address:         "172.20.1.1/24",
		NeighborAddress: "172.20.1.4",
	}
	endTo3 := &config.LinkEnd{
		Name: "peer3",
		Type: config.LinkTypeManual,
	}
	link3, err := mgr.AddLinkAdvanced("nbbug", "peer3", endFrom3, endTo3, []string{"manual", "ixp"})
	if err != nil {
		t.Fatalf("AddLinkAdvanced for peer3 on ens20 should succeed, but failed: %v", err)
	}
	if !link3.IsManual() {
		t.Errorf("Expected link3 to be manual")
	}

	// 4. Duplicate manual link between the SAME nodes on ens20 should fail
	_, err = mgr.AddLinkAdvanced("nbbug", "peer1", endFrom1, endTo1, nil)
	if err == nil {
		t.Fatalf("Expected error when adding duplicate manual link between same nodes on ens20")
	}

	// 5. WireGuard link attempting to use ens20 should fail (collision with existing interface)
	wgPeer := config.Node{
		Name:       "peer-wg",
		ASN:        4242429999,
		IsExternal: true,
	}
	if err := mgr.AddNode(wgPeer); err != nil {
		t.Fatalf("AddNode peer-wg failed: %v", err)
	}
	wgEndFrom := &config.LinkEnd{
		Name:      "nbbug",
		Interface: "ens20", // trying to reuse ens20 as WireGuard interface
	}
	wgEndTo := &config.LinkEnd{
		Name: "peer-wg",
	}
	_, err = mgr.AddLinkAdvanced("nbbug", "peer-wg", wgEndFrom, wgEndTo, nil)
	if err == nil {
		t.Fatalf("Expected error when WireGuard link attempts to use existing interface ens20")
	}
	if !strings.Contains(err.Error(), "already exists on node nbbug") {
		t.Errorf("Expected error to mention 'already exists on node nbbug', got: %v", err)
	}

	// 6. Verify BIRD configuration generation for nbbug contains peerings for all 3 peers
	birdConf, err := mgr.GenerateBirdConfig("nbbug")
	if err != nil {
		t.Fatalf("GenerateBirdConfig failed: %v", err)
	}
	if !strings.Contains(birdConf, "protocol bgp 'ext_peer_peer1' from") {
		t.Errorf("Expected birdConf to contain protocol bgp 'ext_peer_peer1', got:\n%s", birdConf)
	}
	if !strings.Contains(birdConf, "neighbor 172.20.1.2") {
		t.Errorf("Expected birdConf to contain neighbor 172.20.1.2, got:\n%s", birdConf)
	}
	if !strings.Contains(birdConf, "protocol bgp 'ext_peer_peer2' from") {
		t.Errorf("Expected birdConf to contain protocol bgp 'ext_peer_peer2', got:\n%s", birdConf)
	}
	if !strings.Contains(birdConf, "neighbor 172.20.1.3") {
		t.Errorf("Expected birdConf to contain neighbor 172.20.1.3, got:\n%s", birdConf)
	}
	if !strings.Contains(birdConf, "protocol bgp 'ext_peer_peer3' from") {
		t.Errorf("Expected birdConf to contain protocol bgp 'ext_peer_peer3', got:\n%s", birdConf)
	}
	if !strings.Contains(birdConf, "neighbor 172.20.1.4") {
		t.Errorf("Expected birdConf to contain neighbor 172.20.1.4, got:\n%s", birdConf)
	}

	// 7. Verify nftables configuration deduplicates ens20
	nftConf, err := mgr.GenerateNftablesConfig("nbbug")
	if err != nil {
		t.Fatalf("GenerateNftablesConfig failed: %v", err)
	}
	if !strings.Contains(nftConf, `"ens20"`) {
		t.Errorf("Expected nftConf to contain \"ens20\", got:\n%s", nftConf)
	}
	// Count occurrences of "ens20" in easy42_ifname definition
	easy42IfnameIdx := strings.Index(nftConf, "define easy42_ifname =")
	if easy42IfnameIdx != -1 {
		lineEnd := strings.Index(nftConf[easy42IfnameIdx:], "\n")
		line := nftConf[easy42IfnameIdx : easy42IfnameIdx+lineEnd]
		if strings.Count(line, `"ens20"`) != 1 {
			t.Errorf("Expected \"ens20\" to appear exactly once in define easy42_ifname, got: %s", line)
		}
	}

	// 8. Delete link with peer2, ensure peer1 and peer3 remain intact
	if err := mgr.DeleteLink("nbbug", "peer2", "ens20"); err != nil {
		t.Fatalf("DeleteLink for peer2 failed: %v", err)
	}
	remainingCfg := store.Get()
	if len(remainingCfg.Links) != 2 {
		t.Fatalf("Expected 2 links remaining after deletion, got %d", len(remainingCfg.Links))
	}
	peerNames := []string{remainingCfg.Links[0].To.Name, remainingCfg.Links[1].To.Name}
	if !slices.Contains(peerNames, "peer1") || !slices.Contains(peerNames, "peer3") {
		t.Errorf("Expected peer1 and peer3 remaining, got %v", peerNames)
	}
}

func TestNodeMetricPersistence(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-engine-metric-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}
	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	metricVal := 120
	node := config.Node{
		Name:      "node-metric",
		Host:      "192.168.1.10",
		IP:        "192.168.1.1",
		Interface: "eth0",
		ASN:       4224420001,
		Metric:    &metricVal,
	}

	if err := mgr.AddNode(node); err != nil {
		t.Fatalf("AddNode failed: %v", err)
	}

	saved := mgr.FindNode("node-metric")
	if saved == nil || saved.Metric == nil || *saved.Metric != 120 {
		t.Fatalf("Expected saved metric 120, got %v", saved.Metric)
	}

	// Update node with new metric
	metricUpdated := 42
	node.Metric = &metricUpdated
	if err := mgr.UpdateNode("node-metric", node); err != nil {
		t.Fatalf("UpdateNode failed: %v", err)
	}

	updated := mgr.FindNode("node-metric")
	if updated == nil || updated.Metric == nil || *updated.Metric != 42 {
		t.Fatalf("Expected updated metric 42, got %v", updated.Metric)
	}

	// Update node with metric nil
	node.Metric = nil
	if err := mgr.UpdateNode("node-metric", node); err != nil {
		t.Fatalf("UpdateNode with nil metric failed: %v", err)
	}

	cleared := mgr.FindNode("node-metric")
	if cleared == nil || cleared.Metric != nil {
		t.Fatalf("Expected cleared metric nil, got %v", cleared.Metric)
	}
}

func TestLinkAssignIPv4(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-engine-assignipv4-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}
	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	n1 := config.Node{Name: "node-a", Host: "192.168.100.1", IP: "192.168.100.1"}
	n2 := config.Node{Name: "node-b", Host: "192.168.100.2", IP: "192.168.100.2"}
	if err := mgr.AddNode(n1); err != nil {
		t.Fatalf("AddNode n1 failed: %v", err)
	}
	if err := mgr.AddNode(n2); err != nil {
		t.Fatalf("AddNode n2 failed: %v", err)
	}

	// 1. Add link with assignIPv4 = true
	link, err := mgr.AddLinkWithOptions("node-a", "node-b", nil, nil, nil, true)
	if err != nil {
		t.Fatalf("AddLinkWithOptions failed: %v", err)
	}
	if !link.AssignIPv4 {
		t.Errorf("Expected link.AssignIPv4 == true")
	}
	// From (node-a) and To (node-b) pair with linkIndex 0
	expectedFrom4, expectedTo4, _ := compiler.DeriveIPv4LinkLocal(n1.IP, n2.IP, 0)
	if link.From.Address4 != expectedFrom4 {
		t.Errorf("Expected From.Address4 = %s, got %s", expectedFrom4, link.From.Address4)
	}
	if link.To.Address4 != expectedTo4 {
		t.Errorf("Expected To.Address4 = %s, got %s", expectedTo4, link.To.Address4)
	}

	// 2. UpdateLinkWithOptions to disable assignIPv4
	disable := false
	updated, err := mgr.UpdateLinkWithOptions("node-a", "node-b", nil, nil, nil, &disable)
	if err != nil {
		t.Fatalf("UpdateLinkWithOptions failed: %v", err)
	}
	if updated.AssignIPv4 {
		t.Errorf("Expected link.AssignIPv4 == false after disable")
	}
	if updated.From.Address4 != "" || updated.To.Address4 != "" {
		t.Errorf("Expected Address4 cleared after disable, got %s, %s", updated.From.Address4, updated.To.Address4)
	}

	// 3. UpdateLinkWithOptions to enable assignIPv4 again
	enable := true
	reEnabled, err := mgr.UpdateLinkWithOptions("node-a", "node-b", nil, nil, nil, &enable)
	if err != nil {
		t.Fatalf("UpdateLinkWithOptions failed: %v", err)
	}
	if !reEnabled.AssignIPv4 {
		t.Errorf("Expected link.AssignIPv4 == true after re-enable")
	}
	if reEnabled.From.Address4 != expectedFrom4 || reEnabled.To.Address4 != expectedTo4 {
		t.Errorf("Expected re-enabled Address4: %s, %s (got %s, %s)", expectedFrom4, expectedTo4, reEnabled.From.Address4, reEnabled.To.Address4)
	}

	// 4. Update node-a IP: link's pair updates automatically
	n1Updated := n1
	n1Updated.IP = "192.168.200.1"
	if err := mgr.UpdateNode("node-a", n1Updated); err != nil {
		t.Fatalf("UpdateNode failed: %v", err)
	}
	expectedFrom4New, expectedTo4New, _ := compiler.DeriveIPv4LinkLocal(n1Updated.IP, n2.IP, 0)
	var foundLink config.Link
	found := false
	for _, l := range mgr.GetLinks() {
		if l.From.Name == "node-a" && l.To.Name == "node-b" {
			foundLink = l
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("Link node-a <-> node-b not found")
	}
	if foundLink.From.Address4 != expectedFrom4New {
		t.Errorf("Expected From.Address4 updated to %s, got %s", expectedFrom4New, foundLink.From.Address4)
	}
	if foundLink.To.Address4 != expectedTo4New {
		t.Errorf("Expected To.Address4 updated to %s, got %s", expectedTo4New, foundLink.To.Address4)
	}

	// 5. Add second link between node-a and node-b -> link index 1 produces distinct IPv4
	link2, err := mgr.AddLinkWithOptions("node-a", "node-b", nil, nil, nil, true)
	if err != nil {
		t.Fatalf("AddLinkWithOptions link 2 failed: %v", err)
	}
	expectedFrom4Link2, expectedTo4Link2, _ := compiler.DeriveIPv4LinkLocal(n1Updated.IP, n2.IP, 1)
	if link2.From.Address4 != expectedFrom4Link2 {
		t.Errorf("Expected link2 From.Address4 = %s, got %s", expectedFrom4Link2, link2.From.Address4)
	}
	if link2.To.Address4 != expectedTo4Link2 {
		t.Errorf("Expected link2 To.Address4 = %s, got %s", expectedTo4Link2, link2.To.Address4)
	}
	if link2.From.Address4 == foundLink.From.Address4 {
		t.Errorf("Expected link 1 and link 2 to have different From.Address4, both got %s", link2.From.Address4)
	}

	// 6. Add node-c and link between node-a and node-c -> distinct peer IP produces distinct IPv4
	n3 := config.Node{Name: "node-c", Host: "192.168.100.3", IP: "192.168.100.3"}
	if err := mgr.AddNode(n3); err != nil {
		t.Fatalf("AddNode n3 failed: %v", err)
	}
	link3, err := mgr.AddLinkWithOptions("node-a", "node-c", nil, nil, nil, true)
	if err != nil {
		t.Fatalf("AddLinkWithOptions link 3 failed: %v", err)
	}
	expectedFrom4Link3, expectedTo4Link3, _ := compiler.DeriveIPv4LinkLocal(n1Updated.IP, n3.IP, 0)
	if link3.From.Address4 != expectedFrom4Link3 {
		t.Errorf("Expected link3 From.Address4 = %s, got %s", expectedFrom4Link3, link3.From.Address4)
	}
	if link3.To.Address4 != expectedTo4Link3 {
		t.Errorf("Expected link3 To.Address4 = %s, got %s", expectedTo4Link3, link3.To.Address4)
	}
	if link3.From.Address4 == foundLink.From.Address4 || link3.From.Address4 == link2.From.Address4 {
		t.Errorf("Expected link 3 From.Address4 (%s) to differ from links to node-b (%s, %s)",
			link3.From.Address4, foundLink.From.Address4, link2.From.Address4)
	}
}

func TestLongNodeNamesAndInterfaceConflicts(t *testing.T) {
	tmpDir := t.TempDir()
	store := config.NewStore(tmpDir)
	rawPass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(rawPass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	// 1. Add node with long name (16 chars)
	longNode1 := config.Node{
		Name: "verylongnodename",
		Host: "192.168.1.10",
		IP:   "192.168.100.10",
		ASN:  4224420010,
	}
	if err := mgr.AddNode(longNode1); err != nil {
		t.Fatalf("Expected success adding longNode1, got: %v", err)
	}
	iface1 := compiler.GetInterfaceName(longNode1.Name, longNode1.IsExternal)
	if iface1 != "wg42verylongnod" || len(iface1) != 15 {
		t.Fatalf("Expected interface wg42verylongnod (15 chars), got: %s (%d chars)", iface1, len(iface1))
	}

	// 2. Add another node whose truncated interface conflicts
	conflictingNode := config.Node{
		Name: "verylongnodename2",
		Host: "192.168.1.11",
		IP:   "192.168.100.11",
		ASN:  4224420011,
	}
	if err := mgr.AddNode(conflictingNode); err == nil || !strings.Contains(err.Error(), "conflicts with existing node") {
		t.Fatalf("Expected conflict error adding conflictingNode, got: %v", err)
	}

	// 3. Node whose truncated name would end with hyphen is converted deterministically
	hyphenNode := config.Node{
		Name: "alpha-beta--extra",
		Host: "192.168.1.12",
		IP:   "192.168.100.12",
		ASN:  4224420012,
	}
	if err := mgr.AddNode(hyphenNode); err != nil {
		t.Fatalf("Expected success adding hyphenNode, got: %v", err)
	}
	ifaceHyphen := compiler.GetInterfaceName(hyphenNode.Name, hyphenNode.IsExternal)
	if ifaceHyphen != "wg42alpha-beta" {
		t.Fatalf("Expected interface wg42alpha-beta (no trailing hyphen), got: %s", ifaceHyphen)
	}

	// 4. External node with long name
	longExt := config.Node{
		Name:       "extpeerlongname",
		IsExternal: true,
		ASN:        4242421234,
	}
	if err := mgr.AddNode(longExt); err != nil {
		t.Fatalf("Expected success adding longExt, got: %v", err)
	}
	ifaceExt := compiler.GetInterfaceName(longExt.Name, longExt.IsExternal)
	if ifaceExt != "wg42-extpeerlon" || len(ifaceExt) != 15 {
		t.Fatalf("Expected interface wg42-extpeerlon (15 chars), got: %s", ifaceExt)
	}

	// 5. UpdateNode interface conflict
	hyphenNode.Name = "verylongnodenametest" // would conflict with verylongnodename
	if err := mgr.UpdateNode("alpha-beta--extra", hyphenNode); err == nil || !strings.Contains(err.Error(), "conflicts with existing node") {
		t.Fatalf("Expected conflict error on UpdateNode, got: %v", err)
	}

	// 6. RenameNode interface conflict
	if _, err := mgr.RenameNode("alpha-beta--extra", "verylongnodenametest"); err == nil || !strings.Contains(err.Error(), "conflicts with existing node") {
		t.Fatalf("Expected conflict error on RenameNode, got: %v", err)
	}
}

func TestUpdateNodePreservesAgentFields(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "mgr-agent-preserve-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	store := config.NewStore(tmpDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	lastSeen := time.Now().UTC().Add(-5 * time.Minute).Truncate(time.Second)
	initialNode := config.Node{
		Name:          "agent-node-1",
		Host:          "192.168.1.50",
		IP:            "192.168.100.50",
		ASN:           4224420050,
		Mode:          "agent",
		AgentToken:    "secret-agent-token-12345",
		AgentVersion:  "1.2.3",
		AgentLastSeen: lastSeen,
	}

	if err := mgr.AddNode(initialNode); err != nil {
		t.Fatalf("AddNode failed: %v", err)
	}

	// Update the node without specifying agent fields (e.g. from a UI modal edit)
	updatedPayload := config.Node{
		Name: initialNode.Name,
		Host: "192.168.1.51",
		IP:   "192.168.100.51",
		ASN:  4224420050,
		Note: "Updated note",
	}

	if err := mgr.UpdateNode(initialNode.Name, updatedPayload); err != nil {
		t.Fatalf("UpdateNode failed: %v", err)
	}

	saved := mgr.FindNode(initialNode.Name)
	if saved == nil {
		t.Fatalf("FindNode returned nil")
	}

	if saved.AgentToken != "secret-agent-token-12345" {
		t.Errorf("AgentToken was not preserved! got %q, want %q", saved.AgentToken, "secret-agent-token-12345")
	}
	if saved.Mode != "agent" {
		t.Errorf("Mode was not preserved! got %q, want %q", saved.Mode, "agent")
	}
	if saved.AgentVersion != "1.2.3" {
		t.Errorf("AgentVersion was not preserved! got %q, want %q", saved.AgentVersion, "1.2.3")
	}
	if !saved.AgentLastSeen.Equal(lastSeen) {
		t.Errorf("AgentLastSeen was not preserved! got %v, want %v", saved.AgentLastSeen, lastSeen)
	}
	if saved.IP != "192.168.100.51" || saved.Note != "Updated note" {
		t.Errorf("Updated fields were not applied properly: IP=%s Note=%s", saved.IP, saved.Note)
	}
}

func TestPlanSyncWhenVaultLocked(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-vault-sync-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	// Add two nodes and a link
	nodeA := config.Node{
		Name:      "test-node-a",
		Host:      "192.168.10.1",
		IP:        "192.168.100.1",
		Interface: "lo",
		ASN:       4224420001,
	}
	nodeB := config.Node{
		Name:      "test-node-b",
		Host:      "192.168.10.2",
		IP:        "192.168.100.2",
		Interface: "lo",
		ASN:       4224420002,
	}

	if err := mgr.AddNode(nodeA); err != nil {
		t.Fatalf("Failed to add nodeA: %v", err)
	}
	if err := mgr.AddNode(nodeB); err != nil {
		t.Fatalf("Failed to add nodeB: %v", err)
	}

	if _, err := mgr.AddLink("test-node-a", "test-node-b", 0, 0, nil); err != nil {
		t.Fatalf("Failed to add link: %v", err)
	}

	// 1. Lock the vault
	mgr.Lock()
	if mgr.IsUnlocked() {
		t.Fatalf("Manager should be locked")
	}

	// 2. PlanSync while locked should succeed without error
	actionsLocked, err := mgr.PlanSync()
	if err != nil {
		t.Fatalf("PlanSync while vault locked should NOT fail, got: %v", err)
	}

	// Verify that WireGuard interface actions are skipped
	for _, act := range actionsLocked {
		if act.Type == config.ActionSyncConfig || act.Type == config.ActionDeleteConfig {
			t.Errorf("Expected WireGuard action to be skipped when vault locked, got: %+v", act)
		}
	}

	// Verify that non-wireguard actions (e.g. BIRD routing) ARE planned
	hasBird := false
	for _, act := range actionsLocked {
		if act.Type == config.ActionSyncBirdConfig {
			hasBird = true
			break
		}
	}
	if !hasBird {
		t.Errorf("Expected BIRD config actions to be planned even when vault locked")
	}

	// 3. Unlock the vault and PlanSync again
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to re-unlock manager: %v", err)
	}

	actionsUnlocked, err := mgr.PlanSync()
	if err != nil {
		t.Fatalf("PlanSync while unlocked failed: %v", err)
	}

	// Verify WireGuard actions are present when unlocked
	hasWg := false
	for _, act := range actionsUnlocked {
		if act.Type == config.ActionSyncConfig {
			hasWg = true
			break
		}
	}
	if !hasWg {
		t.Errorf("Expected WireGuard actions to be planned when vault is unlocked")
	}
}

func TestPlanSyncAppsWhenVaultLockedOnRestart(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-apps-vault-sync-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	_, err = store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	defer mgr.Close()

	// 1. Add agent node
	node := config.Node{
		Name: "agent-node-1",
		Host: "192.168.10.10",
		IP:   "10.42.0.10/24",
		Mode: "agent",
	}
	if err := mgr.AddNode(node); err != nil {
		t.Fatalf("Failed to add node: %v", err)
	}

	// 2. Add an app
	app := config.App{
		ID:          "app-1",
		Name:        "my-service",
		AppType:     "docker",
		Enabled:     true,
		Published:   true,
		Selector:    map[string]string{"name": "agent-node-1"},
		MainContent: "version: '3'\nservices:\n  app:\n    image: my-image:latest\n",
		EnvContent:  "ENV_VAR=value\n",
	}
	if _, err := mgr.SaveApp(app); err != nil {
		t.Fatalf("Failed to save app: %v", err)
	}

	specs, err := mgr.BuildAppSpecsForNode("agent-node-1")
	if err != nil || len(specs) == 0 {
		t.Fatalf("Failed to build app specs: %v", err)
	}
	desiredSpec := specs[0]
	mainTargetFile := fmt.Sprintf("/etc/ezappc/ezapp-%s/compose.yaml", desiredSpec.Name)
	envTargetFile := fmt.Sprintf("/etc/ezappc/ezapp-%s/.env", desiredSpec.Name)

	probeResult := agentProbeResult{
		Hostname: "agent-node-1",
		AppHashes: map[string]string{
			desiredSpec.Name: desiredSpec.Sha256Hash,
		},
		AppFiles: map[string]agent.ProbeConfigFile{
			mainTargetFile: {
				Path:    mainTargetFile,
				Content: desiredSpec.MainContent,
				Hash:    config.HashConfig(desiredSpec.MainContent),
			},
			envTargetFile: {
				Path:    envTargetFile,
				Content: desiredSpec.EnvContent,
				Hash:    config.HashConfig(desiredSpec.EnvContent),
			},
		},
	}
	probeJSON, _ := json.Marshal(probeResult)

	// Set up mock websocket server to simulate agent connection
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := testUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		conn := agent.NewConnection("agent-node-1", ws, mgr.AgentHub())
		mgr.AgentHub().Register(conn)
		go conn.ReadLoop()
	}))
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	clientWs, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("Failed to connect mock agent: %v", err)
	}
	defer clientWs.Close()

	// Mock agent command handler loop: answer ProbeSystemCmd
	go func() {
		for {
			_, data, err := clientWs.ReadMessage()
			if err != nil {
				return
			}
			var msg agentpb.AgentMessage
			if err := proto.Unmarshal(data, &msg); err != nil {
				continue
			}
			if req, ok := msg.Payload.(*agentpb.AgentMessage_CommandReq); ok {
				cmd := req.CommandReq
				if _, isProbe := cmd.Command.(*agentpb.CommandRequest_ProbeSystem); isProbe {
					resp := &agentpb.AgentMessage{
						Payload: &agentpb.AgentMessage_CommandResp{
							CommandResp: &agentpb.CommandResponse{
								RequestId: cmd.RequestId,
								Success:   true,
								Stdout:    string(probeJSON),
							},
						},
					}
					respBytes, _ := proto.Marshal(resp)
					_ = clientWs.WriteMessage(websocket.BinaryMessage, respBytes)
				}
			}
		}
	}()

	// Wait for agent to register in hub
	time.Sleep(100 * time.Millisecond)

	// Ensure vault is locked (simulating server restart before vault unlock)
	mgr.Lock()
	if mgr.IsUnlocked() {
		t.Fatalf("Vault should be locked")
	}

	// 3. UpdateState while the vault is locked probes the connected agent and
	// refreshes the cached app state (PlanSync itself never contacts devices).
	if _, _, err := mgr.UpdateState(); err != nil {
		t.Fatalf("UpdateState failed: %v", err)
	}

	// 4. PlanSync while vault is locked should use the cached agent state and find apps synced!
	actions, err := mgr.PlanSync()
	if err != nil {
		t.Fatalf("PlanSync failed: %v", err)
	}

	// Verify that the app sync actions are NOT pending
	appActionFound := false
	for _, act := range actions {
		if act.Type == config.ActionSyncApp && act.Interface == "my-service" {
			appActionFound = true
			if act.NeedsApply {
				t.Errorf("App action should NOT need apply when files match on node, but was pending: %+v", act)
			}
			if act.Status != "synced" {
				t.Errorf("App status should be 'synced', got %s", act.Status)
			}
		}
	}
	if !appActionFound {
		t.Errorf("Expected to find app action for my-service in sync plan")
	}
}

func TestPlanSyncUsesCachedStateWithoutContactingDevices(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-cached-plan-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	if _, err := store.Initialize(); err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	defer mgr.Close()

	// Two managed nodes: one configured for agent mode, one managed via SSH.
	// Both hosts are unreachable, so any SSH attempt would be slow / fail.
	if err := mgr.AddNode(config.Node{Name: "agent-node", Host: "192.0.2.10", IP: "10.42.0.10/24", Mode: "agent"}); err != nil {
		t.Fatalf("Failed to add agent node: %v", err)
	}
	if err := mgr.AddNode(config.Node{Name: "ssh-node", Host: "192.0.2.11", IP: "10.42.0.11/24"}); err != nil {
		t.Fatalf("Failed to add ssh node: %v", err)
	}

	// Simulate a connected agent that never answers commands: any command sent
	// to it would block until the timeout, so a fast PlanSync proves the agent
	// is not contacted.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := testUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		conn := agent.NewConnection("agent-node", ws, mgr.AgentHub())
		mgr.AgentHub().Register(conn)
		go conn.ReadLoop()
	}))
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	clientWs, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("Failed to connect mock agent: %v", err)
	}
	defer clientWs.Close()

	// Drain incoming messages without ever replying.
	go func() {
		for {
			if _, _, err := clientWs.ReadMessage(); err != nil {
				return
			}
		}
	}()

	time.Sleep(100 * time.Millisecond)
	if !mgr.AgentHub().IsConnected("agent-node") {
		t.Fatalf("expected mock agent to be connected")
	}

	start := time.Now()
	actions, err := mgr.PlanSync()
	if err != nil {
		t.Fatalf("PlanSync failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("PlanSync took %v, expected it to use cached state only", elapsed)
	}
	if len(actions) == 0 {
		t.Fatalf("expected cached plan to contain actions")
	}
}

func TestPlanSyncAppsAfterServerRestart(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-apps-restart-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	if _, err := store.Initialize(); err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.AddNode(config.Node{Name: "app-node", Host: "192.168.10.30", IP: "10.42.0.30/24", Mode: "agent"}); err != nil {
		t.Fatalf("Failed to add node: %v", err)
	}

	enabledApp := config.App{
		ID:          "app-enabled",
		Name:        "enabled-app",
		AppType:     "docker",
		Enabled:     true,
		Published:   true,
		Selector:    map[string]string{"name": "app-node"},
		MainContent: "version: '3'\nservices:\n  app:\n    image: my-image:latest\n",
	}
	disabledApp := config.App{
		ID:          "app-disabled",
		Name:        "disabled-app",
		AppType:     "docker",
		Enabled:     false,
		Published:   true,
		Selector:    map[string]string{"name": "app-node"},
		MainContent: "version: '3'\nservices:\n  app:\n    image: other-image:latest\n",
	}
	for _, app := range []config.App{enabledApp, disabledApp} {
		if _, err := mgr.SaveApp(app); err != nil {
			t.Fatalf("Failed to save app: %v", err)
		}
	}

	// Simulate a successful sync: record hashes, artifacts and the applied
	// enabled state exactly like the agent sync path does.
	specs, err := mgr.BuildAppSpecsForNode("app-node")
	if err != nil || len(specs) != 2 {
		t.Fatalf("Failed to build app specs: %v (got %d)", err, len(specs))
	}
	for _, spec := range specs {
		enabled := spec.Name == enabledApp.Name
		if err := mgr.StateStore().UpdateAppState("app-node", "192.168.10.30", spec.Name, spec.Sha256Hash, time.Now()); err != nil {
			t.Fatalf("UpdateAppState failed: %v", err)
		}
		if err := mgr.StateStore().UpdateAppArtifactState("app-node", "192.168.10.30", spec.Name, apps.ComputeAppArtifactHash(spec), time.Now()); err != nil {
			t.Fatalf("UpdateAppArtifactState failed: %v", err)
		}
		if err := mgr.StateStore().UpdateAppEnabledState("app-node", "192.168.10.30", spec.Name, enabled); err != nil {
			t.Fatalf("UpdateAppEnabledState failed: %v", err)
		}
	}
	mgr.Close()

	// Restart: new manager, same data directory. The agent is offline and all
	// in-memory caches (app hashes/files/enabled state) are gone.
	restartedStore := config.NewStore(tempDir)
	if _, err := restartedStore.Load(); err != nil {
		t.Fatalf("Failed to load store after restart: %v", err)
	}
	restarted := NewManager(restartedStore)
	defer restarted.Close()

	actions, err := restarted.PlanSync()
	if err != nil {
		t.Fatalf("PlanSync failed: %v", err)
	}
	for _, act := range actions {
		if (act.Type == config.ActionSyncApp || act.Type == config.ActionDeleteApp) && act.NeedsApply {
			t.Errorf("app action reported as pending after restart: %s (%s) diff_status=%s",
				act.Interface, act.TargetFile, act.DiffStatus)
		}
	}

	// The agent reconnects after the restart and reports the apps it runs. The
	// plan must stay clean (no "Deploy app" actions) once live data arrives.
	restarted.AgentHub().UpdateTelemetry("app-node", &agentpb.TelemetryReport{
		Apps: []*agentpb.AppStatus{
			{Name: enabledApp.Name, State: "running"},
			{Name: disabledApp.Name, State: "stopped"},
		},
	})
	time.Sleep(100 * time.Millisecond)

	actions, err = restarted.PlanSync()
	if err != nil {
		t.Fatalf("PlanSync failed: %v", err)
	}
	for _, act := range actions {
		if (act.Type == config.ActionSyncApp || act.Type == config.ActionDeleteApp) && act.NeedsApply {
			t.Errorf("app action reported as pending after agent reconnect: %s (%s) diff_status=%s",
				act.Interface, act.TargetFile, act.DiffStatus)
		}
	}
}

func TestPlanSyncSkipsAppActionsForSSHNodes(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-apps-ssh-sync-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	if _, err := store.Initialize(); err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	defer mgr.Close()

	// Node without an installed agent (default SSH management mode)
	if err := mgr.AddNode(config.Node{
		Name: "ssh-node-1",
		Host: "192.168.10.20",
		IP:   "10.42.0.20/24",
	}); err != nil {
		t.Fatalf("Failed to add node: %v", err)
	}

	app := config.App{
		ID:          "app-ssh-1",
		Name:        "ssh-app",
		AppType:     "docker",
		Enabled:     true,
		Published:   true,
		Selector:    map[string]string{"name": "ssh-node-1"},
		MainContent: "version: '3'\nservices:\n  app:\n    image: my-image:latest\n",
	}
	if _, err := mgr.SaveApp(app); err != nil {
		t.Fatalf("Failed to save app: %v", err)
	}

	actions, err := mgr.PlanSync()
	if err != nil {
		t.Fatalf("PlanSync failed: %v", err)
	}
	for _, act := range actions {
		if act.Type == config.ActionSyncApp || act.Type == config.ActionDeleteApp {
			t.Errorf("Expected no app actions for SSH-managed node, got: %+v", act)
		}
	}

	// Once the node is switched to agent mode, the app must show up as pending.
	if err := mgr.SetNodeMode("ssh-node-1", "agent"); err != nil {
		t.Fatalf("SetNodeMode failed: %v", err)
	}
	actions, err = mgr.PlanSync()
	if err != nil {
		t.Fatalf("PlanSync failed: %v", err)
	}
	found := false
	for _, act := range actions {
		if act.Type == config.ActionSyncApp && act.Interface == "ssh-app" {
			found = true
			if !act.NeedsApply {
				t.Errorf("Expected app action to be pending on agent node, got: %+v", act)
			}
		}
	}
	if !found {
		t.Errorf("Expected app action for ssh-app when node is in agent mode")
	}
}

func TestRevealAndResetPsk(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "mgr-psk-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	store := config.NewStore(tmpDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to initialize store: %v", err)
	}
	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	nodeA := config.Node{Name: "psk-a", Host: "192.168.10.1", IP: "192.168.100.1", ASN: 4224420001}
	nodeB := config.Node{Name: "psk-b", Host: "192.168.10.2", IP: "192.168.100.2", ASN: 4224420002}
	if err := mgr.AddNode(nodeA); err != nil {
		t.Fatalf("AddNode A failed: %v", err)
	}
	if err := mgr.AddNode(nodeB); err != nil {
		t.Fatalf("AddNode B failed: %v", err)
	}

	link, err := mgr.AddLink("psk-a", "psk-b", 0, 0, nil)
	if err != nil {
		t.Fatalf("AddLink failed: %v", err)
	}
	if link.Psk == "" {
		t.Fatalf("Expected new link to have auto-generated encrypted PSK")
	}

	// 1. Reveal with wrong password
	if _, err := mgr.RevealLinkPsk("psk-a", "psk-b", "", "wrongpassword"); err == nil {
		t.Fatalf("Expected error revealing PSK with wrong password")
	}

	// 2. Reveal with correct password
	revealed1, err := mgr.RevealLinkPsk("psk-a", "psk-b", "", pass)
	if err != nil {
		t.Fatalf("RevealLinkPsk failed: %v", err)
	}
	if err := crypto.ValidateWgKey(revealed1); err != nil {
		t.Fatalf("Revealed PSK is invalid: %v", err)
	}

	// 3. Reset PSK to random generated value
	newPsk, err := mgr.ResetLinkPsk("psk-a", "psk-b", "", "")
	if err != nil {
		t.Fatalf("ResetLinkPsk (random) failed: %v", err)
	}
	if newPsk == revealed1 {
		t.Fatalf("New PSK should be different from original PSK")
	}
	if err := crypto.ValidateWgKey(newPsk); err != nil {
		t.Fatalf("New generated PSK is invalid: %v", err)
	}

	// Reveal to verify it matches
	revealed2, err := mgr.RevealLinkPsk("psk-a", "psk-b", "", pass)
	if err != nil {
		t.Fatalf("RevealLinkPsk after reset failed: %v", err)
	}
	if revealed2 != newPsk {
		t.Fatalf("Revealed PSK (%s) does not match newly reset PSK (%s)", revealed2, newPsk)
	}

	// 4. Reset PSK to custom provided value
	customPsk, _ := crypto.GenerateWgPsk()
	setResult, err := mgr.ResetLinkPsk("psk-a", "psk-b", "", customPsk)
	if err != nil {
		t.Fatalf("ResetLinkPsk (custom) failed: %v", err)
	}
	if setResult != customPsk {
		t.Fatalf("ResetLinkPsk result (%s) != customPsk (%s)", setResult, customPsk)
	}

	revealed3, err := mgr.RevealLinkPsk("psk-a", "psk-b", "", pass)
	if err != nil {
		t.Fatalf("RevealLinkPsk after custom reset failed: %v", err)
	}
	if revealed3 != customPsk {
		t.Fatalf("Revealed PSK (%s) does not match custom PSK (%s)", revealed3, customPsk)
	}

	// 5. Reset with invalid custom PSK
	if _, err := mgr.ResetLinkPsk("psk-a", "psk-b", "", "not-valid-base64-???"); err == nil {
		t.Fatalf("Expected error resetting PSK with invalid base64")
	}

	// 6. Disable PSK via UpdateLinkWithOptions using __NONE__
	updated, err := mgr.UpdateLinkWithOptions("psk-a", "psk-b", &config.LinkEnd{Psk: "__NONE__"}, &config.LinkEnd{Psk: "__NONE__"}, nil, nil)
	if err != nil {
		t.Fatalf("UpdateLinkWithOptions to disable PSK failed: %v", err)
	}
	if updated.Psk != "" || updated.From.Psk != "" || updated.To.Psk != "" {
		t.Fatalf("Expected empty PSK on updated link, got link.Psk=%q from.Psk=%q to.Psk=%q", updated.Psk, updated.From.Psk, updated.To.Psk)
	}

	// Verify config.json on disk does not contain psk
	rawCfg, err := os.ReadFile(filepath.Join(tmpDir, "config.json"))
	if err != nil {
		t.Fatalf("Failed to read config.json: %v", err)
	}
	if strings.Contains(string(rawCfg), `"psk"`) {
		t.Fatalf("Expected config.json not to contain psk field after disabling PSK, but found it in: %s", string(rawCfg))
	}

	// 7. Re-enable PSK via __GENERATE__
	updatedGen, err := mgr.UpdateLinkWithOptions("psk-a", "psk-b", &config.LinkEnd{Psk: "__GENERATE__"}, &config.LinkEnd{Psk: "__GENERATE__"}, nil, nil)
	if err != nil {
		t.Fatalf("UpdateLinkWithOptions with __GENERATE__ failed: %v", err)
	}
	if updatedGen.Psk == "" || updatedGen.From.Psk == "" || updatedGen.To.Psk == "" {
		t.Fatalf("Expected newly generated PSK on link, got empty")
	}
}

func TestRevealAndResetPrivateKey(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "mgr-privkey-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	store := config.NewStore(tmpDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to initialize store: %v", err)
	}
	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	nodeA := config.Node{Name: "priv-a", Host: "192.168.10.1", IP: "192.168.100.1", ASN: 4224420001}
	nodeB := config.Node{Name: "priv-b", Host: "192.168.10.2", IP: "192.168.100.2", ASN: 4224420002}
	extNode := config.Node{Name: "ext-peer", IsExternal: true, ASN: 4224429999}
	_ = mgr.AddNode(nodeA)
	_ = mgr.AddNode(nodeB)
	_ = mgr.AddNode(extNode)

	_, err = mgr.AddLink("priv-a", "priv-b", 0, 0, nil)
	if err != nil {
		t.Fatalf("AddLink internal failed: %v", err)
	}

	extEndA := config.LinkEnd{Name: "priv-a"}
	extEndPeer := config.LinkEnd{Name: "ext-peer", PublicKey: "dummy-peer-public-key="}
	_, err = mgr.AddLinkAdvanced("priv-a", "ext-peer", &extEndA, &extEndPeer, nil)
	if err != nil {
		t.Fatalf("AddLink external failed: %v", err)
	}

	// 1. Reveal with wrong password
	if _, _, err := mgr.RevealLinkPrivateKey("priv-a", "priv-b", "priv-a", "", "badpass"); err == nil {
		t.Fatalf("Expected error with wrong password")
	}

	// 2. Reveal with correct password
	privKeyA, pubKeyA, err := mgr.RevealLinkPrivateKey("priv-a", "priv-b", "priv-a", "", pass)
	if err != nil {
		t.Fatalf("RevealLinkPrivateKey failed: %v", err)
	}
	if err := crypto.ValidateWgKey(privKeyA); err != nil {
		t.Fatalf("Revealed private key invalid: %v", err)
	}
	derivedPub, err := crypto.GetWgPublicKey(privKeyA)
	if err != nil || derivedPub != pubKeyA {
		t.Fatalf("Derived public key %s does not match link pubKey %s", derivedPub, pubKeyA)
	}

	// 3. Reveal external peer's private key -> should fail
	if _, _, err := mgr.RevealLinkPrivateKey("priv-a", "ext-peer", "ext-peer", "", pass); err == nil {
		t.Fatalf("Expected error trying to reveal external peer's private key")
	}

	// 4. Reset private key to random keypair
	newPriv, newPub, err := mgr.ResetLinkPrivateKey("priv-a", "priv-b", "priv-a", "", "")
	if err != nil {
		t.Fatalf("ResetLinkPrivateKey (random) failed: %v", err)
	}
	if newPriv == privKeyA {
		t.Fatalf("New private key should differ from old private key")
	}
	derivedNewPub, _ := crypto.GetWgPublicKey(newPriv)
	if derivedNewPub != newPub {
		t.Fatalf("Derived new pubkey %s != returned pubkey %s", derivedNewPub, newPub)
	}

	// 5. Reset private key to custom private key
	customKp, _ := crypto.GenerateWgKeyPair()
	setPriv, setPub, err := mgr.ResetLinkPrivateKey("priv-a", "priv-b", "priv-a", "", customKp.PrivateKey)
	if err != nil {
		t.Fatalf("ResetLinkPrivateKey (custom) failed: %v", err)
	}
	if setPriv != customKp.PrivateKey {
		t.Fatalf("Expected custom private key %s, got %s", customKp.PrivateKey, setPriv)
	}
	if setPub != customKp.PublicKey {
		t.Fatalf("Expected custom public key %s, got %s", customKp.PublicKey, setPub)
	}
}

func TestLinkScopeNote(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-engine-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}
	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	n1 := config.Node{Name: "ln-a", Host: "192.168.1.1", IP: "10.0.0.1", ASN: 4224420001}
	n2 := config.Node{Name: "ln-b", Host: "192.168.1.2", IP: "10.0.0.2", ASN: 4224420002}
	if err := mgr.AddNode(n1); err != nil {
		t.Fatalf("AddNode ln-a failed: %v", err)
	}
	if err := mgr.AddNode(n2); err != nil {
		t.Fatalf("AddNode ln-b failed: %v", err)
	}

	// 1. Add link with Link Note
	initNote := "# Link Note\nThis is a link-scope markdown note."
	link, err := mgr.AddLinkWithAllOptionsAndNote("ln-a", "ln-b", nil, nil, nil, false, false, initNote)
	if err != nil {
		t.Fatalf("AddLinkWithAllOptionsAndNote failed: %v", err)
	}
	if link.Note != initNote {
		t.Fatalf("Expected link.Note %q, got %q", initNote, link.Note)
	}

	// 2. Update Link Note
	updatedNote := "Updated link note"
	updated, err := mgr.UpdateLinkWithAllOptions("ln-a", "ln-b", nil, nil, nil, nil, nil, &updatedNote)
	if err != nil {
		t.Fatalf("UpdateLinkWithAllOptions failed: %v", err)
	}
	if updated.Note != updatedNote {
		t.Fatalf("Expected updated link.Note %q, got %q", updatedNote, updated.Note)
	}

	// 3. Clear Link Note using __CLEAR__
	clearCmd := "__CLEAR__"
	cleared, err := mgr.UpdateLinkWithAllOptions("ln-a", "ln-b", nil, nil, nil, nil, nil, &clearCmd)
	if err != nil {
		t.Fatalf("UpdateLinkWithAllOptions clear failed: %v", err)
	}
	if cleared.Note != "" {
		t.Fatalf("Expected empty link.Note after clear, got %q", cleared.Note)
	}
}

func TestLinkDisabled(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "easy42-engine-link-disabled-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}
	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	nodeA := config.Node{
		Name: "dis-a",
		Host: "192.168.10.1",
		IP:   "10.0.0.1",
		ASN:  4242420001,
	}
	nodeB := config.Node{
		Name: "dis-b",
		Host: "192.168.10.2",
		IP:   "10.0.0.2",
		ASN:  4242420002,
	}
	if err := mgr.AddNode(nodeA); err != nil {
		t.Fatalf("AddNode nodeA failed: %v", err)
	}
	if err := mgr.AddNode(nodeB); err != nil {
		t.Fatalf("AddNode nodeB failed: %v", err)
	}

	// 1. Add link
	link, err := mgr.AddLink("dis-a", "dis-b", 51820, 51820, nil)
	if err != nil {
		t.Fatalf("AddLink failed: %v", err)
	}
	if link.Disabled {
		t.Fatalf("Expected link.Disabled == false initially")
	}

	// Active link: plan sync should include WireGuard configuration
	actionsActive, err := mgr.PlanSync("dis-a", "dis-b")
	if err != nil {
		t.Fatalf("PlanSync failed: %v", err)
	}
	var wgConfigActions []config.SyncAction
	for _, act := range actionsActive {
		if act.Type == config.ActionSyncConfig {
			wgConfigActions = append(wgConfigActions, act)
		}
	}
	if len(wgConfigActions) == 0 {
		t.Fatalf("Expected WireGuard sync actions for active link, got none")
	}

	// Active link: BIRD config should include peer protocol
	birdActive, err := mgr.GenerateBirdConfig("dis-a")
	if err != nil {
		t.Fatalf("GenerateBirdConfig failed: %v", err)
	}
	if !strings.Contains(birdActive, "protocol bgp") || !strings.Contains(birdActive, link.From.Interface) {
		t.Fatalf("Expected BIRD config to contain bgp protocol for %s, got:\n%s", link.From.Interface, birdActive)
	}

	// Simulate that the interface was previously synced and recorded in stateStore
	_ = mgr.StateStore().UpdateInterface("dis-a", nodeA.Host, config.StateInterface{
		Name:       link.From.Interface,
		TargetFile: fmt.Sprintf("/etc/wireguard/%s.conf", link.From.Interface),
		ConfigHash: "some-previous-hash",
		AppliedAt:  time.Now(),
	})

	// 2. Disable link
	disabledVal := true
	updated, err := mgr.UpdateLinkWithAllOptions("dis-a", "dis-b", nil, nil, nil, nil, nil, nil, &disabledVal)
	if err != nil {
		t.Fatalf("UpdateLinkWithAllOptions failed: %v", err)
	}
	if !updated.Disabled {
		t.Fatalf("Expected updated.Disabled == true")
	}

	// Verify info is NOT deleted from Easy42 config.json
	linksInStore := mgr.GetLinks()
	if len(linksInStore) != 1 {
		t.Fatalf("Expected 1 link preserved in store, got %d", len(linksInStore))
	}
	if !linksInStore[0].Disabled {
		t.Fatalf("Expected preserved link in store to have Disabled == true")
	}

	// 3. PlanSync when link is disabled:
	// Should treat link as deleted on nodes:
	// - No ActionSyncConfig for this link
	// - ActionDeleteConfig generated to remove the interface from dis-a
	actionsDisabled, err := mgr.PlanSync("dis-a", "dis-b")
	if err != nil {
		t.Fatalf("PlanSync when disabled failed: %v", err)
	}
	foundDeleteAction := false
	for _, act := range actionsDisabled {
		if act.Type == config.ActionSyncConfig && (act.Interface == link.From.Interface || act.Interface == link.To.Interface) {
			t.Fatalf("Unexpected ActionSyncConfig for disabled link interface %s", act.Interface)
		}
		if act.Type == config.ActionDeleteConfig && act.NodeName == "dis-a" && act.Interface == link.From.Interface {
			foundDeleteAction = true
		}
	}
	if !foundDeleteAction {
		t.Fatalf("Expected ActionDeleteConfig for interface %s on dis-a, got actions: %+v", link.From.Interface, actionsDisabled)
	}

	// BIRD config should omit the disabled link
	birdDisabled, err := mgr.GenerateBirdConfig("dis-a")
	if err != nil {
		t.Fatalf("GenerateBirdConfig when disabled failed: %v", err)
	}
	if strings.Contains(birdDisabled, link.From.Interface) {
		t.Fatalf("Expected BIRD config to omit disabled interface %s, but found it in:\n%s", link.From.Interface, birdDisabled)
	}

	// 4. Re-enable link
	enabledVal := false
	reEnabled, err := mgr.UpdateLinkWithAllOptions("dis-a", "dis-b", nil, nil, nil, nil, nil, nil, &enabledVal)
	if err != nil {
		t.Fatalf("UpdateLinkWithAllOptions re-enable failed: %v", err)
	}
	if reEnabled.Disabled {
		t.Fatalf("Expected reEnabled.Disabled == false")
	}

	// PlanSync should once again sync the link
	actionsReEnabled, err := mgr.PlanSync("dis-a", "dis-b")
	if err != nil {
		t.Fatalf("PlanSync re-enabled failed: %v", err)
	}
	hasSyncAction := false
	for _, act := range actionsReEnabled {
		if act.Type == config.ActionSyncConfig && act.Interface == link.From.Interface {
			hasSyncAction = true
			break
		}
	}
	if !hasSyncAction {
		t.Fatalf("Expected ActionSyncConfig for re-enabled link interface %s", link.From.Interface)
	}
}

func TestTelemetryDownInterfaceNotMaskedByWgPeers(t *testing.T) {
	tempDir := t.TempDir()
	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	nodeA := config.Node{Name: "node-a", Host: "10.0.0.1", IP: "172.20.1.1", Mode: "agent"}
	nodeB := config.Node{Name: "node-b", Host: "10.0.0.2", IP: "172.20.1.2", Mode: "agent"}
	if err := mgr.AddNode(nodeA); err != nil {
		t.Fatalf("AddNode A failed: %v", err)
	}
	if err := mgr.AddNode(nodeB); err != nil {
		t.Fatalf("AddNode B failed: %v", err)
	}

	link, err := mgr.AddLink("node-a", "node-b", 0, 0, nil)
	if err != nil {
		t.Fatalf("AddLink failed: %v", err)
	}
	ifaceName := link.From.Interface

	// Simulate broken WireGuard interface: operstate is DOWN (IsUp: false)
	// even though `wg show` still lists the peer.
	mgr.AgentHub().UpdateTelemetry("node-a", &agentpb.TelemetryReport{
		Interfaces: []*agentpb.InterfaceMetrics{
			{Name: ifaceName, IsUp: false},
		},
		WgPeers: []*agentpb.WgPeerMetrics{
			{
				InterfaceName: ifaceName,
				PublicKey:     link.To.PublicKey,
				Endpoint:      "10.0.0.2:51820",
			},
		},
	})

	time.Sleep(50 * time.Millisecond)

	st := mgr.StateStore().Get()
	iface, ok := st.Nodes["node-a"].Interfaces[ifaceName]
	if !ok {
		t.Fatalf("interface %s not found in stateStore", ifaceName)
	}
	if iface.Status != "down" {
		t.Errorf("expected status down when IsUp is false, got %s", iface.Status)
	}
	if iface.WorkingState != config.WorkingStateNotWorking {
		t.Errorf("expected working state %s, got %s", config.WorkingStateNotWorking, iface.WorkingState)
	}
}

func TestPlanSyncMarksDownInterfaceAsNeedsApply(t *testing.T) {
	tempDir := t.TempDir()
	store := config.NewStore(tempDir)
	pass, err := store.Initialize()
	if err != nil {
		t.Fatalf("Failed to init store: %v", err)
	}

	mgr := NewManager(store)
	if err := mgr.Unlock(pass); err != nil {
		t.Fatalf("Failed to unlock manager: %v", err)
	}

	nodeA := config.Node{Name: "node-a", Host: "10.0.0.1", IP: "172.20.1.1"}
	nodeB := config.Node{Name: "node-b", Host: "10.0.0.2", IP: "172.20.1.2"}
	if err := mgr.AddNode(nodeA); err != nil {
		t.Fatalf("AddNode A failed: %v", err)
	}
	if err := mgr.AddNode(nodeB); err != nil {
		t.Fatalf("AddNode B failed: %v", err)
	}

	link, err := mgr.AddLink("node-a", "node-b", 0, 0, nil)
	if err != nil {
		t.Fatalf("AddLink failed: %v", err)
	}

	// First PlanSync to get the desired config hash for node-a's interface
	actions, err := mgr.PlanSync("node-a")
	if err != nil {
		t.Fatalf("PlanSync failed: %v", err)
	}
	var desiredConf string
	for _, act := range actions {
		if act.Type == config.ActionSyncConfig && act.NodeName == "node-a" && act.Interface == link.From.Interface {
			desiredConf = act.FileContent
			break
		}
	}
	if desiredConf == "" {
		t.Fatalf("expected ActionSyncConfig for %s", link.From.Interface)
	}
	desiredHash := config.HashConfig(compiler.NormalizeConfig(desiredConf))

	// Case 1: ConfigHash matches and Status is "down" -> must need apply
	_ = mgr.StateStore().UpdateInterface("node-a", nodeA.Host, config.StateInterface{
		Name:       link.From.Interface,
		TargetFile: "/etc/wireguard/" + link.From.Interface + ".conf",
		ConfigHash: desiredHash,
		Status:     "down",
	})

	actionsDown, err := mgr.PlanSync("node-a")
	if err != nil {
		t.Fatalf("PlanSync (down) failed: %v", err)
	}
	var downAct *config.SyncAction
	for i := range actionsDown {
		if actionsDown[i].Type == config.ActionSyncConfig && actionsDown[i].NodeName == "node-a" && actionsDown[i].Interface == link.From.Interface {
			downAct = &actionsDown[i]
			break
		}
	}
	if downAct == nil || !downAct.NeedsApply {
		t.Fatalf("expected NeedsApply=true for down interface %s, got %+v", link.From.Interface, downAct)
	}

	// Case 2: ConfigHash matches and Status is "active" -> must be synced
	_ = mgr.StateStore().UpdateInterface("node-a", nodeA.Host, config.StateInterface{
		Name:       link.From.Interface,
		TargetFile: "/etc/wireguard/" + link.From.Interface + ".conf",
		ConfigHash: desiredHash,
		Status:     "active",
	})

	actionsActive, err := mgr.PlanSync("node-a")
	if err != nil {
		t.Fatalf("PlanSync (active) failed: %v", err)
	}
	for _, act := range actionsActive {
		if act.Type == config.ActionSyncConfig && act.NodeName == "node-a" && act.Interface == link.From.Interface {
			if act.NeedsApply {
				t.Fatalf("expected NeedsApply=false for active synced interface %s", link.From.Interface)
			}
			if act.DiffStatus != "synced" {
				t.Fatalf("expected DiffStatus=synced, got %s", act.DiffStatus)
			}
		}
	}
}
