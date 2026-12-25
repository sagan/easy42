import React, { useState, useEffect, useMemo, useCallback } from "react";
import { useParams, useNavigate, useSearchParams } from "react-router-dom";
import {
  Box,
  Paper,
  Typography,
  Button,
  IconButton,
  Chip,
  Divider,
  Tabs,
  Tab,
  Grid,
  TextField,
  Tooltip,
  CircularProgress,
  Alert,
  Dialog,
  DialogTitle,
  DialogContent,
  DialogActions,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  LinearProgress,
  useTheme,
  useMediaQuery,
  Drawer,
  Menu,
  MenuItem,
  InputAdornment,
  ButtonGroup,
  Checkbox,
  FormControlLabel,
  Autocomplete,
} from "@mui/material";
import {
  Server,
  ArrowLeft,
  RefreshCw,
  Activity,
  Info,
  Network,
  Shield,
  FileText,
  Globe,
  Cpu,
  Radio,
  Wrench,
  Compass,
  Edit2,
  Tag,
  Trash2,
  RotateCcw,
  Copy,
  Check,
  Layers,
  Search,
  ArrowUp,
  ArrowDown,
  FileCode,
  Menu as MenuIcon,
  X,
  MoreVertical,
  Sliders,
  ArrowRightLeft,
  Zap,
  Terminal,
  Clock,
  Key,
  ChevronDown,
  FileCode2,
  Download,
  QrCode,
} from "lucide-react";
import { useMesh } from "../context/MeshContext";
import { downloadTextFile } from "../utils/common";
import { api } from "../api/client";
import { ClientWgQrModal } from "../components/Modals/ClientWgQrModal";
import { Node, NodeMetricPoint, GraphBlock, Link, NetworkPolicy } from "../types/api";
import { MetricAreaChart } from "../components/Nodes/MetricAreaChart";
import { MarkdownView } from "../components/Common/MarkdownView";
import { NodeCronTasksTab } from "../components/Nodes/NodeCronTasksTab";
import { NodeAppsTab } from "../components/Nodes/NodeAppsTab";
import { NodeScriptsTab } from "../components/Nodes/NodeScriptsTab";
import { NodeNoteDataView } from "../components/Nodes/NodeNoteDataView";
import { parseNoteData } from "../utils/taskSelector";
import { Dn42InfoCard } from "../components/Nodes/Dn42InfoCard";
import { isDn42ExternalNode } from "../utils/dn42";
import { getLinkWorkingState, isManualLink, isVirtualLink } from "../components/Topology/TopologyGraph";
import { extractPort } from "../utils/endpoint";
import { ViewNetworkPolicyModal } from "../components/Modals/ViewNetworkPolicyModal";
import { LinkKeyActionModal, LinkKeyActionMode } from "../components/Modals/LinkKeyActionModal";
import { generateNodeApplySnippet } from "../components/Modals/ApplyConfigModal";
import { isAgentVersionOutdated } from "../utils/version";

const getHandshakeRelativeLabel = (dateStr?: string): { text: string; isHealthy: boolean } => {
  if (!dateStr || dateStr === "None" || dateStr.trim() === "") {
    return { text: "Never", isHealthy: false };
  }
  const date = new Date(dateStr);
  const time = date.getTime();
  if (isNaN(time) || time <= 0 || date.getFullYear() < 2020) {
    return { text: "Never", isHealthy: false };
  }

  const diffSec = Math.floor((Date.now() - time) / 1000);

  // WireGuard re-keys every ~3 minutes; allow slightly longer timespan (~5 minutes / 300s)
  // and clock skew
  if (diffSec <= 300 && diffSec >= -300) {
    return { text: "Recent", isHealthy: true };
  }
  if (diffSec < -300) {
    return { text: "Recent", isHealthy: true };
  }

  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) {
    return { text: `${diffMin}min ago`, isHealthy: false };
  }
  const diffHours = Math.floor(diffMin / 60);
  if (diffHours < 24) {
    return { text: `${diffHours}h ago`, isHealthy: false };
  }
  const diffDays = Math.floor(diffHours / 24);
  return { text: `${diffDays}d ago`, isHealthy: false };
};

const formatBytes = (bytes?: number): string => {
  if (!bytes || isNaN(bytes) || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  const i = Math.floor(Math.log(bytes) / Math.log(1024));
  const val = bytes / Math.pow(1024, i);
  return `${val >= 10 || i === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[i]}`;
};

const formatNetRate = (bytesPerSec?: number): string => {
  if (!bytesPerSec || isNaN(bytesPerSec) || bytesPerSec <= 0) return "0 B/s";
  if (bytesPerSec >= 1024 * 1024) return `${(bytesPerSec / (1024 * 1024)).toFixed(2)} MB/s`;
  if (bytesPerSec >= 1024) return `${(bytesPerSec / 1024).toFixed(1)} KB/s`;
  return `${bytesPerSec.toFixed(0)} B/s`;
};

const formatUptime = (seconds?: number): string => {
  if (!seconds || seconds <= 0) return "Unknown";
  const d = Math.floor(seconds / 86400);
  const h = Math.floor((seconds % 86400) / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  if (d > 0) return `${d}d ${h}h ${m}m`;
  if (h > 0) return `${h}h ${m}m`;
  return `${m}m`;
};

export const NodeDetailPage: React.FC = () => {
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("md"));
  const navigate = useNavigate();
  const { nodeName } = useParams<{ nodeName: string }>();
  const [searchParams, setSearchParams] = useSearchParams();

  const {
    nodes,
    blocks,
    links,
    nodeStatuses,
    networkState,
    networkSettings,
    networkPolicies,
    fleetLive,
    loadData,
    refreshFleetLive,
    handleUpdateState,
    updatingState,
    setNodeToEdit,
    setAddNodeOpen,
    setNodeToRename,
    setRenameModalOpen,
    setLinkToEdit,
    setAddLinkOpen,
    openSyncModal,
    openApplyModal,
    setStateToast,
    serverAgentVersion,
  } = useMesh();

  const decodedNodeName = useMemo(() => {
    return nodeName ? decodeURIComponent(nodeName) : "";
  }, [nodeName]);

  const node = useMemo(() => {
    return nodes.find((n) => n.name === decodedNodeName) || null;
  }, [nodes, decodedNodeName]);

  const status = nodeStatuses[decodedNodeName];
  const live = fleetLive?.nodes?.find((n) => n.name === decodedNodeName);

  const isOnline = live?.connected ?? status?.connected ?? false;
  // A node is managed by the agent only if it is configured for agent mode or
  // an agent is actually connected/reporting. Nodes without an installed agent
  // fall back to SSH management.
  const isAgentMode = Boolean(
    node?.mode === "agent" || node?.agent_token || status?.mode === "agent" || live?.connected,
  );
  const agentInstalled = Boolean(
    live?.agent_installed ??
    (isAgentMode && (status?.agent_version != null || status?.mode === "agent" || node?.mode === "agent")),
  );
  const currentAgentVer = live?.agent_version || status?.agent_version || node?.agent_version;
  const isOutdated = isAgentVersionOutdated(currentAgentVer, serverAgentVersion);
  const remoteIp = isOnline ? live?.remote_ip || status?.remote_ip : undefined;

  // Tabs state synced with query params
  const tabParam = searchParams.get("tab") || "overview";
  const validTabs =
    node?.is_external || node?.is_client
      ? ["overview", "networking"]
      : [
          "overview",
          "metrics",
          "telemetry",
          "networking",
          "routing",
          "firewall",
          "agent",
          "apps",
          "scripts",
          "cron_tasks",
        ];
  const currentTab = validTabs.includes(tabParam) ? (tabParam === "telemetry" ? "metrics" : tabParam) : "overview";

  useEffect(() => {
    if ((node?.is_external || node?.is_client) && tabParam !== "overview" && tabParam !== "networking") {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          next.set("tab", "overview");
          next.delete("task");
          next.delete("taskId");
          return next;
        },
        { replace: true },
      );
    }
  }, [node?.is_external, tabParam, setSearchParams]);

  const handleTabChange = (_: React.SyntheticEvent, newValue: string) => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.set("tab", newValue);
        if (newValue !== "cron_tasks") {
          next.delete("task");
          next.delete("taskId");
        }
        return next;
      },
      { replace: true },
    );
  };

  // Sidebar states
  const [mobileDrawerOpen, setMobileDrawerOpen] = useState(false);
  const [sidebarSearch, setSidebarSearch] = useState("");
  const [qrModalOpen, setQrModalOpen] = useState(false);

  // Telemetry state
  const [range, setRange] = useState<string>("24h");
  const [metricsLoading, setMetricsLoading] = useState(false);
  const [metricsFetchTime, setMetricsFetchTime] = useState<number>(() => Math.floor(Date.now() / 1000));
  const [points, setPoints] = useState<NodeMetricPoint[]>([]);
  const [selectedInterface, setSelectedInterface] = useState<string>("");
  const [metricsInterfaces, setMetricsInterfaces] = useState<string[]>([]);

  // Action states
  const [probing, setProbing] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [restartingWg, setRestartingWg] = useState(false);
  const [restartingBird, setRestartingBird] = useState(false);
  const [moreMenuAnchor, setMoreMenuAnchor] = useState<null | HTMLElement>(null);

  // Notes state
  const [isEditingNote, setIsEditingNote] = useState(false);
  const [noteDraft, setNoteDraft] = useState("");
  const [savingNote, setSavingNote] = useState(false);
  const [noteTab, setNoteTab] = useState<"write" | "preview">("write");

  // Config Viewers
  const [viewingBird, setViewingBird] = useState(false);
  const [birdConfig, setBirdConfig] = useState<string | null>(null);
  const [loadingBird, setLoadingBird] = useState(false);

  const [viewingNftables, setViewingNftables] = useState(false);
  const [nftablesConfig, setNftablesConfig] = useState<string | null>(null);
  const [loadingNftables, setLoadingNftables] = useState(false);

  // Copied text tooltip state
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  const handleCopy = (key: string, text: string) => {
    navigator.clipboard.writeText(text);
    setCopiedKey(key);
    setTimeout(() => setCopiedKey(null), 2000);
  };

  // Reset & load notes
  useEffect(() => {
    if (node) {
      setNoteDraft(node.note || "");
      setIsEditingNote(false);
      setNoteTab("write");
    }
  }, [node?.name, node?.note]);

  // Agent tab state
  const [overwriteConfig, setOverwriteConfig] = useState(false);
  const [disableApps, setDisableApps] = useState(false);
  const [agentToken, setAgentToken] = useState<string>("");
  const [generatingToken, setGeneratingToken] = useState(false);
  const [uninstallModalOpen, setUninstallModalOpen] = useState(false);
  const [uninstallingAgent, setUninstallingAgent] = useState(false);

  // Extract agent options configured in node Note data
  const nodeNoteData = useMemo(() => parseNoteData(node?.note), [node?.note]);
  const preSyncParam = useMemo(() => {
    const v = nodeNoteData?.["agent_pre_sync"] ?? nodeNoteData?.["pre_sync"];
    return typeof v === "string" ? v : v ? String(v) : "";
  }, [nodeNoteData]);
  const postSyncParam = useMemo(() => {
    const v = nodeNoteData?.["agent_post_sync"] ?? nodeNoteData?.["post_sync"];
    return typeof v === "string" ? v : v ? String(v) : "";
  }, [nodeNoteData]);

  useEffect(() => {
    if (nodeNoteData?.["agent_disable_apps"] === true || nodeNoteData?.["disable_apps"] === true) {
      setDisableApps(true);
    }
  }, [nodeNoteData]);

  // View Policy Modal
  const [viewPolicyModalOpen, setViewPolicyModalOpen] = useState(false);
  const [policyToView, setPolicyToView] = useState<NetworkPolicy | null>(null);

  // Link Actions Dropdown Menu
  const [linkMenuAnchor, setLinkMenuAnchor] = useState<{
    el: HTMLElement;
    link: Link;
    isWireGuard: boolean;
    localKey: string;
    peerKey: string;
  } | null>(null);

  const [linkKeyModalOpen, setLinkKeyModalOpen] = useState(false);
  const [linkKeyModalMode, setLinkKeyModalMode] = useState<LinkKeyActionMode>("reveal_psk");
  const [linkKeyModalLink, setLinkKeyModalLink] = useState<Link | null>(null);
  const [linkKeyModalNode, setLinkKeyModalNode] = useState<string | undefined>(undefined);

  useEffect(() => {
    if (node?.agent_token) {
      setAgentToken(node.agent_token);
    }
  }, [node?.agent_token]);

  // When visiting the agent tab, query existing token from server if not yet loaded
  useEffect(() => {
    if (currentTab === "agent" && node && !node.is_external && !node.is_client && !node.agent_token && !agentToken) {
      api
        .getNodeAgent(node.name)
        .then((res) => {
          if (res?.token) {
            setAgentToken(res.token);
          }
        })
        .catch(() => {});
    }
  }, [currentTab, node?.name, node?.agent_token, node?.is_external, agentToken]);

  const handleRotateAgentToken = async () => {
    if (!node) return;
    const isRotating = Boolean(agentToken || node.agent_token);
    setGeneratingToken(true);
    try {
      const res = await api.generateAgentToken(node.name);
      setAgentToken(res.token);
      await loadData();
      setStateToast({
        message: `Agent token ${isRotating ? "rotated" : "generated"} successfully for ${node.name}`,
        severity: "success",
      });
    } catch (err: any) {
      setStateToast({
        message: `Failed to ${isRotating ? "rotate" : "generate"} token: ${err.message || err}`,
        severity: "error",
      });
    } finally {
      setGeneratingToken(false);
    }
  };

  const handleUninstallAgent = async () => {
    if (!node) return;
    setUninstallingAgent(true);
    try {
      await api.uninstallAgent(node.name);
      setUninstallModalOpen(false);
      setAgentToken("");
      setStateToast({
        message: `Agent uninstalled successfully for ${node.name}. Background cleanup initiated.`,
        severity: "success",
      });
      await loadData();
      await refreshFleetLive();
      try {
        await api.refreshNodeStatus(node.name);
      } catch (_) {}
    } catch (err: any) {
      setStateToast({
        message: `Failed to uninstall agent: ${err.message || err}`,
        severity: "error",
      });
    } finally {
      setUninstallingAgent(false);
    }
  };

  const serverUrl = window.location.origin;
  const currentToken = agentToken || node?.agent_token || "";
  const escapeShellArg = (val: string) => val.replace(/(["\\$`])/g, "\\$1");
  const installSnippet = useMemo(() => {
    if (!currentToken) {
      return `# No agent token generated yet. Click "Generate Token" above.`;
    }
    let cmd = `curl ${serverUrl}/api/agent/install.sh | sh -s -- --token "${escapeShellArg(currentToken)}"`;
    if (overwriteConfig) {
      cmd += " --overwrite-config";
    }
    if (disableApps) {
      cmd += " --disable-apps";
    }
    if (preSyncParam) {
      cmd += ` --pre-sync "${escapeShellArg(preSyncParam)}"`;
    }
    if (postSyncParam) {
      cmd += ` --post-sync "${escapeShellArg(postSyncParam)}"`;
    }
    return cmd;
  }, [currentToken, serverUrl, overwriteConfig, disableApps, preSyncParam, postSyncParam]);

  // Fetch telemetry
  const fetchMetrics = useCallback(
    async (flush = false, ifaceOverride?: string) => {
      if (!decodedNodeName) return;
      setMetricsLoading(true);
      try {
        const targetIface = ifaceOverride !== undefined ? ifaceOverride : selectedInterface;
        const res = await api.getNodeMetrics(decodedNodeName, range, flush, targetIface);
        setPoints(res.points || []);
        setMetricsFetchTime(Math.floor(Date.now() / 1000));
        if (res.interfaces && res.interfaces.length > 0) {
          setMetricsInterfaces(res.interfaces);
        }
        if (res.interface && !selectedInterface && ifaceOverride === undefined) {
          setSelectedInterface(res.interface);
        }
      } catch {
        setPoints([]);
      } finally {
        setMetricsLoading(false);
      }
    },
    [decodedNodeName, range, selectedInterface],
  );

  useEffect(() => {
    if (decodedNodeName) {
      fetchMetrics();
    }
  }, [decodedNodeName, range, fetchMetrics]);

  // Node interface list for the metrics interface selector
  const availableInterfaces = useMemo(() => {
    const set = new Set<string>();
    if (live?.primary_interface) set.add(live.primary_interface);
    if (status?.primary_interface) set.add(status.primary_interface);
    (status?.interfaces || []).forEach((i) => {
      if (i.name) set.add(i.name);
    });
    (status?.wg_interfaces || []).forEach((w) => {
      if (w.name) set.add(w.name);
    });
    (metricsInterfaces || []).forEach((i) => {
      if (i) set.add(i);
    });
    return Array.from(set).sort((a, b) => {
      const pri = live?.primary_interface || status?.primary_interface;
      if (a === pri) return -1;
      if (b === pri) return 1;
      return a.localeCompare(b);
    });
  }, [
    live?.primary_interface,
    status?.primary_interface,
    status?.interfaces,
    status?.wg_interfaces,
    metricsInterfaces,
  ]);

  const currentDisplayInterface = useMemo(() => {
    if (selectedInterface) return selectedInterface;
    if (live?.primary_interface) return live.primary_interface;
    if (status?.primary_interface) return status.primary_interface;
    return availableInterfaces.length > 0 ? availableInterfaces[0] : "";
  }, [selectedInterface, live?.primary_interface, status?.primary_interface, availableInterfaces]);

  // Grouped nodes for the sidebar
  // Grouped by node belonging block and ordered by name inside each block
  const groupedSidebarNodes = useMemo(() => {
    const q = sidebarSearch.trim().toLowerCase();

    // Set of node names attached to any block
    const assignedNodeNames = new Set<string>();

    const blockGroups: Array<{
      block: GraphBlock | { id: string; name: string; color: string };
      nodes: Node[];
    }> = [];

    (blocks || []).forEach((b) => {
      if (!b.name || b.name.toLowerCase() === "external") return;
      const bNodeNames = b.nodes || [];
      const matchingNodes = nodes
        .filter((n) => bNodeNames.includes(n.name))
        .filter((n) => {
          if (!q) return true;
          return n.name.toLowerCase().includes(q) || (n.host && n.host.toLowerCase().includes(q));
        })
        .sort((a, b) => a.name.localeCompare(b.name));

      bNodeNames.forEach((name) => assignedNodeNames.add(name));

      if (matchingNodes.length > 0) {
        blockGroups.push({
          block: b,
          nodes: matchingNodes,
        });
      }
    });

    // Ungrouped / Other Nodes
    const ungroupedNodes = nodes
      .filter((n) => !assignedNodeNames.has(n.name))
      .filter((n) => {
        if (!q) return true;
        return n.name.toLowerCase().includes(q) || (n.host && n.host.toLowerCase().includes(q));
      })
      .sort((a, b) => a.name.localeCompare(b.name));

    if (ungroupedNodes.length > 0) {
      blockGroups.push({
        block: { id: "ungrouped", name: "Ungrouped", color: "#64748B" },
        nodes: ungroupedNodes,
      });
    }

    return blockGroups;
  }, [blocks, nodes, sidebarSearch]);

  // Belonging blocks for current node
  const currentNodeBlocks = useMemo(() => {
    if (!node) return [];
    return (blocks || []).filter(
      (b) => b.name && b.name.toLowerCase() !== "external" && b.nodes && b.nodes.includes(node.name),
    );
  }, [blocks, node]);

  // Links connected to this node, sorted by interface name order
  const nodeLinks = useMemo(() => {
    if (!node) return [];
    return links
      .filter((l) => l.from.name === node.name || l.to.name === node.name)
      .sort((a, b) => {
        const ifaceA = (a.from.name === node.name ? a.from.interface : a.to.interface) || "";
        const ifaceB = (b.from.name === node.name ? b.from.interface : b.to.interface) || "";
        const cmp = ifaceA.localeCompare(ifaceB, undefined, { numeric: true, sensitivity: "base" });
        if (cmp !== 0) return cmp;
        const peerA = (a.from.name === node.name ? a.to.name : a.from.name) || "";
        const peerB = (b.from.name === node.name ? b.to.name : b.from.name) || "";
        return peerA.localeCompare(peerB, undefined, { numeric: true, sensitivity: "base" });
      });
  }, [links, node]);

  // WireGuard kernel interfaces, sorted by interface name order
  const sortedWgInterfaces = useMemo(() => {
    if (!status?.wg_interfaces) return [];
    return [...status.wg_interfaces].sort((a, b) =>
      (a.name || "").localeCompare(b.name || "", undefined, { numeric: true, sensitivity: "base" }),
    );
  }, [status?.wg_interfaces]);

  // Host physical & virtual interfaces, sorted by interface name order
  const sortedHostInterfaces = useMemo(() => {
    if (!status?.interfaces) return [];
    return [...status.interfaces].sort((a, b) =>
      (a.name || "").localeCompare(b.name || "", undefined, { numeric: true, sensitivity: "base" }),
    );
  }, [status?.interfaces]);

  // Actions
  const handleProbe = async () => {
    if (!node) return;
    setProbing(true);
    try {
      await api.refreshNodeStatus(node.name);
      await loadData();
      await refreshFleetLive();
      setStateToast({ message: `Node "${node.name}" status refreshed.`, severity: "success" });
    } catch (e: any) {
      setStateToast({ message: e.message || "Failed to probe node.", severity: "error" });
    } finally {
      setProbing(false);
    }
  };

  const handleDelete = async () => {
    if (!node) return;
    if (!window.confirm(`Are you sure you want to delete node "${node.name}"? This cannot be undone.`)) {
      return;
    }
    setDeleting(true);
    try {
      await api.deleteNode(node.name);
      await loadData();
      await refreshFleetLive();
      setStateToast({ message: `Node "${node.name}" deleted.`, severity: "info" });
      navigate("/nodes");
    } catch (e: any) {
      setStateToast({ message: e.message || "Failed to delete node.", severity: "error" });
      setDeleting(false);
    }
  };

  const handleRestartAllWg = async () => {
    if (!node) return;
    if (
      !window.confirm(`Restart all WireGuard interfaces on node "${node.name}"? This may temporarily disrupt traffic.`)
    ) {
      return;
    }
    setRestartingWg(true);
    try {
      const res = await api.restartNodeWg(node.name);
      setStateToast({
        message: res.message || "WireGuard interfaces restarted successfully.",
        severity: "success",
      });
      await api.refreshNodeStatus(node.name);
      await loadData();
    } catch (e: any) {
      setStateToast({ message: e.message || "Failed to restart WireGuard.", severity: "error" });
    } finally {
      setRestartingWg(false);
    }
  };

  const handleRestartBird = async () => {
    if (!node) return;
    if (!window.confirm(`Restart BIRD routing daemon on node "${node.name}"?`)) {
      return;
    }
    setRestartingBird(true);
    try {
      const res = await api.restartNodeBird(node.name);
      setStateToast({ message: res.message || "BIRD service restarted successfully.", severity: "success" });
      await api.refreshNodeStatus(node.name);
      await loadData();
    } catch (e: any) {
      setStateToast({ message: e.message || "Failed to restart BIRD.", severity: "error" });
    } finally {
      setRestartingBird(false);
    }
  };

  const handleSaveNote = async () => {
    if (!node) return;
    setSavingNote(true);
    try {
      const updated = { ...node, note: noteDraft };
      await api.updateNode(node.name, updated);
      await loadData();
      setIsEditingNote(false);
      setStateToast({ message: "Note saved successfully.", severity: "success" });
    } catch (e: any) {
      setStateToast({ message: e.message || "Failed to save note.", severity: "error" });
    } finally {
      setSavingNote(false);
    }
  };

  const handleOpenBirdConfig = async () => {
    if (!node) return;
    setViewingBird(true);
    setLoadingBird(true);
    try {
      const res = await api.getNodeBirdConfig(node.name);
      setBirdConfig(res.config);
    } catch {
      setBirdConfig("# Failed to load BIRD configuration from node");
    } finally {
      setLoadingBird(false);
    }
  };

  const handleOpenNftablesConfig = async () => {
    if (!node) return;
    setViewingNftables(true);
    setLoadingNftables(true);
    try {
      const res = await api.getNodeNftablesConfig(node.name);
      setNftablesConfig(res.config);
    } catch {
      setNftablesConfig("# Failed to load Nftables configuration from node");
    } finally {
      setLoadingNftables(false);
    }
  };

  // Transform metrics data for charts
  const cpuData = useMemo(() => points.map((p) => ({ timestamp: p.timestamp, value: p.cpu_percent })), [points]);
  const memData = useMemo(
    () =>
      points.map((p) => ({
        timestamp: p.timestamp,
        value: p.memory_used_bytes / (1024 * 1024 * 1024),
        value2: p.memory_total_bytes / (1024 * 1024 * 1024),
      })),
    [points],
  );
  const netData = useMemo(
    () =>
      points.map((p) => ({
        timestamp: p.timestamp,
        value: p.net_rx_rate,
        value2: p.net_tx_rate,
      })),
    [points],
  );
  const trafficData = useMemo(
    () =>
      points.map((p) => ({
        timestamp: p.timestamp,
        value: p.traffic_rx_bytes || 0,
        value2: p.traffic_tx_bytes || 0,
      })),
    [points],
  );
  const loadDataPoints = useMemo(
    () =>
      points.map((p) => ({
        timestamp: p.timestamp,
        value: p.load_1m,
        value2: p.load_5m,
      })),
    [points],
  );

  // Live quick metrics stats
  const metrics = live?.metrics || status?.metrics;
  const cpuPercent = metrics?.cpu_percent ?? 0;
  const cpuCores = live?.cpu_cores ?? status?.metrics?.cpu_cores ?? 0;
  const memUsedGB = metrics ? metrics.memory_used_bytes / (1024 * 1024 * 1024) : 0;
  const memTotalGB = metrics ? metrics.memory_total_bytes / (1024 * 1024 * 1024) : 0;
  const memPercent = memTotalGB > 0 ? (memUsedGB / memTotalGB) * 100 : 0;
  const rxRate = live?.metrics?.net_rx_rate ?? 0;
  const txRate = live?.metrics?.net_tx_rate ?? 0;
  const disks = status?.metrics?.disks || status?.disks || [];
  const primaryDisk = disks.find((d) => d.path === "/") || disks[0];
  const diskUsedGB = primaryDisk ? primaryDisk.used_bytes / (1024 * 1024 * 1024) : 0;
  const diskTotalGB = primaryDisk ? primaryDisk.total_bytes / (1024 * 1024 * 1024) : 0;
  const diskPercent = diskTotalGB > 0 ? (diskUsedGB / diskTotalGB) * 100 : 0;

  // Sidebar list JSX component (shared between desktop sticky bar and mobile drawer)
  const sidebarContent = (
    <Box sx={{ display: "flex", flexDirection: "column", height: "100%", width: "100%" }}>
      {/* Sidebar Header & Search */}
      <Box sx={{ p: 1, borderBottom: "1px solid #E2E8F0" }}>
        <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 1 }}>
          <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
            <Server size={18} color="#4F46E5" />
            <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#0F172A" }}>
              Nodes List
            </Typography>
          </Box>
          <Chip
            label={`${nodes.length} nodes`}
            size="small"
            sx={{ height: 20, fontSize: "0.7rem", fontWeight: 700, bgcolor: "#EEF2FF", color: "#4F46E5" }}
          />
        </Box>
        <TextField
          size="small"
          fullWidth
          placeholder="Filter nodes..."
          value={sidebarSearch}
          onChange={(e) => setSidebarSearch(e.target.value)}
          slotProps={{ input: {
            startAdornment: (
              <InputAdornment position="start">
                <Search size={15} color="#94A3B8" />
              </InputAdornment>
            ),
            sx: { height: 34, fontSize: "0.8rem", bgcolor: "#F8FAFC" },
          } }}
        />
      </Box>

      {/* Grouped Nodes List */}
      <Box sx={{ flex: 1, overflowY: "auto", p: 1, display: "flex", flexDirection: "column", gap: 1 }}>
        {groupedSidebarNodes.length === 0 ? (
          <Box sx={{ p: 1, textAlign: "center" }}>
            <Typography variant="caption" sx={{ color: "#94A3B8" }}>
              No nodes match search
            </Typography>
          </Box>
        ) : (
          groupedSidebarNodes.map((group) => {
            const blockColor = (group.block as any).color || "#4F46E5";
            return (
              <Box key={group.block.id || group.block.name}>
                {/* Block Group Header */}
                <Box
                  sx={{
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "space-between",
                    px: 1,
                    py: 0.6,
                    mb: 0.6,
                    borderRadius: 1,
                    bgcolor: "rgba(241, 245, 249, 0.6)",
                  }}
                >
                  <Box sx={{ display: "flex", alignItems: "center", gap: 0.8 }}>
                    <Box
                      sx={{
                        width: 8,
                        height: 8,
                        borderRadius: "50%",
                        bgcolor: blockColor,
                        boxShadow: `0 0 0 2px ${blockColor}22`,
                      }}
                    />
                    <Typography
                      variant="caption"
                      sx={{
                        fontWeight: 700,
                        color: "#334155",
                        letterSpacing: "0.3px",
                        fontSize: "0.72rem",
                        textTransform: "uppercase",
                      }}
                    >
                      {group.block.name}
                    </Typography>
                  </Box>
                  <Typography variant="caption" sx={{ color: "#94A3B8", fontSize: "0.7rem", fontWeight: 600 }}>
                    {group.nodes.length}
                  </Typography>
                </Box>

                {/* Node Items in this block */}
                <Box sx={{ display: "flex", flexDirection: "column", gap: 0.4 }}>
                  {group.nodes.map((n) => {
                    const isSelected = n.name === decodedNodeName;
                    const nLive = fleetLive?.nodes?.find((item) => item.name === n.name);
                    const nStatus = nodeStatuses[n.name];
                    const nOnline = nLive?.connected ?? nStatus?.connected ?? false;
                    const nHasAgent = Boolean(
                      nLive?.agent_installed ?? (nStatus?.agent_version != null || nStatus?.mode === "agent"),
                    );

                    return (
                      <Paper
                        key={n.name}
                        elevation={0}
                        onClick={() => {
                          navigate(`/nodes/${encodeURIComponent(n.name)}${location.search}`);
                          if (isMobile) setMobileDrawerOpen(false);
                        }}
                        sx={{
                          p: 1.2,
                          px: 1.4,
                          borderRadius: 1,
                          cursor: "pointer",
                          transition: "all 0.15s ease",
                          display: "flex",
                          alignItems: "center",
                          justifyContent: "space-between",
                          bgcolor: isSelected ? "#EEF2FF" : "#FFFFFF",
                          border: "1px solid",
                          borderColor: isSelected ? "#C7D2FE" : "#E2E8F0",
                          borderLeft: isSelected ? `4px solid ${blockColor}` : "1px solid #E2E8F0",
                          "&:hover": {
                            bgcolor: isSelected ? "#EEF2FF" : "#F8FAFC",
                            borderColor: isSelected ? "#A5B4FC" : "#CBD5E1",
                            transform: "translateX(2px)",
                          },
                        }}
                      >
                        <Box sx={{ display: "flex", alignItems: "center", gap: 1.2, minWidth: 0 }}>
                          {/* Dot indicator */}
                          <Box
                            sx={{
                              width: 8,
                              height: 8,
                              borderRadius: "50%",
                              flexShrink: 0,
                              bgcolor: nOnline ? "#10B981" : nHasAgent ? "#EF4444" : "#94A3B8",
                              boxShadow: nOnline ? "0 0 0 2px rgba(16, 185, 129, 0.25)" : "none",
                            }}
                          />
                          <Box sx={{ minWidth: 0 }}>
                            <Typography
                              variant="body2"
                              sx={{
                                fontWeight: isSelected ? 700 : 600,
                                color: isSelected ? "#3730A3" : "#0F172A",
                                fontSize: "0.82rem",
                                overflow: "hidden",
                                textOverflow: "ellipsis",
                                whiteSpace: "nowrap",
                              }}
                            >
                              {n.name}
                            </Typography>
                            <Typography
                              variant="caption"
                              className="mono-font"
                              sx={{
                                color: isSelected ? "#6366F1" : "#64748B",
                                fontSize: "0.68rem",
                                display: "block",
                                overflow: "hidden",
                                textOverflow: "ellipsis",
                                whiteSpace: "nowrap",
                              }}
                            >
                              {n.host || n.ip || "No IP"}
                            </Typography>
                          </Box>
                        </Box>

                        {/* Badges / indicators */}
                        <Box sx={{ display: "flex", alignItems: "center", gap: 0.5, flexShrink: 0 }}>
                          {n.is_external && (
                            <Chip
                              label="Ext"
                              title="External"
                              size="small"
                              sx={{ height: 16, fontSize: "0.6rem", bgcolor: "#FEF3C7", color: "#B45309" }}
                            />
                          )}
                          {n.is_client && (
                            <Chip
                              label="Client"
                              title="Client"
                              size="small"
                              sx={{ height: 16, fontSize: "0.6rem", backgroundColor: "#F1F5F9", color: "#475569" }}
                            />
                          )}
                        </Box>
                      </Paper>
                    );
                  })}
                </Box>
              </Box>
            );
          })
        )}
      </Box>

      {/* Sidebar Footer Link */}
      <Box sx={{ p: 1, borderTop: "1px solid #E2E8F0", bgcolor: "#F8FAFC" }}>
        <Button
          fullWidth
          size="small"
          variant="outlined"
          startIcon={<ArrowLeft size={14} />}
          onClick={(e) => {
            e.stopPropagation();
            e.preventDefault();
            navigate("/nodes");
          }}
          href="/nodes"
          sx={{
            py: 0.7,
            fontSize: "0.78rem",
            fontWeight: 600,
            borderColor: "#CBD5E1",
            color: "#475569",
            bgcolor: "#FFFFFF",
          }}
        >
          All Nodes
        </Button>
      </Box>
    </Box>
  );

  // If node not found
  if (!node && nodes.length > 0) {
    return (
      <Box sx={{ display: "flex", height: "calc(100dvh - 64px)", bgcolor: "#F8FAFC" }}>
        {/* Desktop Sidebar */}
        {!isMobile && (
          <Box
            sx={{
              width: 200,
              flexShrink: 0,
              borderRight: "1px solid #E2E8F0",
              bgcolor: "#FFFFFF",
              display: "flex",
              flexDirection: "column",
            }}
          >
            {sidebarContent}
          </Box>
        )}

        <Box sx={{ flex: 1, p: 4, display: "flex", alignItems: "center", justifyContent: "center" }}>
          <Paper
            elevation={0}
            sx={{
              p: 5,
              textAlign: "center",
              maxWidth: 480,
              borderRadius: 4,
              border: "1px dashed #CBD5E1",
              bgcolor: "#FFFFFF",
            }}
          >
            <Server size={42} color="#94A3B8" style={{ marginBottom: 16 }} />
            <Typography variant="h5" sx={{ fontWeight: 700, mb: 1, color: "#0F172A" }}>
              Node Not Found
            </Typography>
            <Typography variant="body2" sx={{ color: "#64748B", mb: 3 }}>
              Node <strong>"{decodedNodeName}"</strong> was not found in the current Easy42 mesh topology.
            </Typography>
            <Button
              variant="contained"
              startIcon={<ArrowLeft size={16} />}
              href="/nodes"
              onClick={(e) => {
                e.preventDefault();
                e.stopPropagation();
                navigate("/nodes");
              }}
            >
              Return to Nodes List
            </Button>
          </Paper>
        </Box>
      </Box>
    );
  }

  return (
    <Box sx={{ display: "flex", height: "calc(100dvh - 64px)", overflow: "hidden", bgcolor: "#F8FAFC" }}>
      {/* 1. Desktop Persistent Sidebar */}
      {!isMobile && (
        <Box
          sx={{
            width: 200,
            flexShrink: 0,
            borderRight: "1px solid #E2E8F0",
            bgcolor: "#FFFFFF",
            display: "flex",
            flexDirection: "column",
            height: "100%",
          }}
        >
          {sidebarContent}
        </Box>
      )}

      {/* 2. Mobile Collapsible Drawer */}
      <Drawer
        anchor="left"
        open={mobileDrawerOpen}
        onClose={() => setMobileDrawerOpen(false)}
        slotProps={{ paper: { sx: { width: 210, bgcolor: "#FFFFFF" } } }}
      >
        {sidebarContent}
      </Drawer>

      {/* 3. Main Details Area */}
      <Box
        sx={{
          flex: 1,
          display: "flex",
          flexDirection: "column",
          overflowY: "auto",
          p: 1,
          gap: 1,
        }}
      >
        {/* Navigation Breadcrumbs & Mobile Bar */}
        <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: 1 }}>
          <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
            {isMobile && (
              <Button
                size="small"
                variant="outlined"
                startIcon={<MenuIcon size={16} />}
                onClick={() => setMobileDrawerOpen(true)}
                sx={{
                  mr: 1,
                  px: 1.2,
                  py: 0.5,
                  fontSize: "0.75rem",
                  borderColor: "#CBD5E1",
                  bgcolor: "#FFFFFF",
                }}
              >
                Nodes List
              </Button>
            )}
            <Button
              size="small"
              variant="text"
              startIcon={<ArrowLeft size={15} />}
              onClick={(e) => {
                e.preventDefault();
                e.stopPropagation();
                navigate("/nodes");
              }}
              href="/nodes"
              sx={{ color: "#64748B", fontWeight: 600, fontSize: "0.8rem", px: 1 }}
            >
              Back to Nodes
            </Button>
            <Typography variant="body2" sx={{ color: "#CBD5E1" }}>
              /
            </Typography>
            <Typography variant="body2" sx={{ fontWeight: 700, color: "#334155" }}>
              {node?.name}
            </Typography>
          </Box>

          <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
            <Tooltip title="Refresh node runtime telemetry & status">
              <Button
                size="small"
                variant="outlined"
                startIcon={<RefreshCw size={14} className={probing || metricsLoading ? "spin" : ""} />}
                onClick={() => {
                  handleProbe();
                  fetchMetrics(true);
                }}
                disabled={probing || metricsLoading}
                sx={{
                  bgcolor: "#FFFFFF",
                  color: "#475569",
                  borderColor: "#CBD5E1",
                  fontSize: "0.78rem",
                  py: 0.5,
                  px: 1.4,
                }}
              >
                {probing || metricsLoading ? "Refreshing..." : "Refresh Live"}
              </Button>
            </Tooltip>

            {!node?.is_external && !node?.is_client && (
              <Button
                size="small"
                variant="contained"
                startIcon={<Zap size={14} />}
                onClick={() => {
                  if (node) {
                    openSyncModal(node.name);
                  }
                }}
                sx={{
                  fontSize: "0.78rem",
                  py: 0.5,
                  px: 1.6,
                  bgcolor: "#4F46E5",
                  "&:hover": { bgcolor: "#4338CA" },
                }}
              >
                Sync Device
              </Button>
            )}

            <IconButton
              size="small"
              onClick={(e) => setMoreMenuAnchor(e.currentTarget)}
              sx={{ color: "#64748B", bgcolor: "#FFFFFF", border: "1px solid #CBD5E1", p: 0.7 }}
            >
              <MoreVertical size={16} />
            </IconButton>

            {/* More Actions Dropdown Menu */}
            <Menu
              anchorEl={moreMenuAnchor}
              open={Boolean(moreMenuAnchor)}
              onClose={() => setMoreMenuAnchor(null)}
              slotProps={{ paper: { sx: { minWidth: 200, borderRadius: 1, p: 0.5, boxShadow: "0 10px 25px rgba(0,0,0,0.1)" } } }}
            >
              <MenuItem
                onClick={() => {
                  setMoreMenuAnchor(null);
                  if (node) {
                    setNodeToEdit(node);
                    setAddNodeOpen(true);
                  }
                }}
                sx={{ fontSize: "0.82rem", gap: 1.2, py: 1 }}
              >
                <Edit2 size={16} color="#4F46E5" /> Edit Configuration
              </MenuItem>
              <MenuItem
                onClick={() => {
                  setMoreMenuAnchor(null);
                  if (node) {
                    openApplyModal(generateNodeApplySnippet(node));
                  }
                }}
                sx={{ fontSize: "0.82rem", gap: 1.2, py: 1 }}
              >
                <FileCode2 size={16} color="#0891B2" /> Apply Config Snippet
              </MenuItem>
              <MenuItem
                onClick={() => {
                  setMoreMenuAnchor(null);
                  if (node) {
                    setNodeToRename(node);
                    setRenameModalOpen(true);
                  }
                }}
                sx={{ fontSize: "0.82rem", gap: 1.2, py: 1 }}
              >
                <Tag size={16} color="#4F46E5" /> Rename Node
              </MenuItem>
              {!node?.is_external && !node?.is_client && (
                <MenuItem
                  onClick={() => {
                    setMoreMenuAnchor(null);
                    if (node) handleUpdateState(node.name);
                  }}
                  disabled={updatingState}
                  sx={{ fontSize: "0.82rem", gap: 1.2, py: 1 }}
                >
                  <Radio size={16} color="#0284C7" /> Update State & WireGuard
                </MenuItem>
              )}
              {!node?.is_external && !node?.is_client && (
                <MenuItem
                  onClick={() => {
                    setMoreMenuAnchor(null);
                    handleRestartAllWg();
                  }}
                  disabled={restartingWg}
                  sx={{ fontSize: "0.82rem", gap: 1.2, py: 1 }}
                >
                  <RotateCcw size={16} color="#0284C7" /> Restart All WireGuard
                </MenuItem>
              )}
              {!node?.is_external && !node?.is_client && (
                <MenuItem
                  onClick={() => {
                    setMoreMenuAnchor(null);
                    handleRestartBird();
                  }}
                  disabled={restartingBird}
                  sx={{ fontSize: "0.82rem", gap: 1.2, py: 1 }}
                >
                  <RotateCcw size={16} color="#D97706" /> Restart BIRD Service
                </MenuItem>
              )}
              {!node?.is_external && !node?.is_client && (
                <MenuItem
                  href={`/looking-glass/presets?node=${encodeURIComponent(node?.name || "")}`}
                  onClick={(e) => {
                    e.preventDefault();
                    e.stopPropagation();
                    setMoreMenuAnchor(null);
                    navigate(`/looking-glass/presets?node=${encodeURIComponent(node?.name || "")}`);
                  }}
                  sx={{ fontSize: "0.82rem", gap: 1.2, py: 1 }}
                >
                  <Compass size={16} color="#0891B2" /> Looking Glass
                </MenuItem>
              )}
              {!node?.is_external && !node?.is_client && (
                <MenuItem
                  onClick={(e) => {
                    e.preventDefault();
                    e.stopPropagation();
                    setMoreMenuAnchor(null);
                    navigate(`/helper?node=${encodeURIComponent(node?.name || "")}`);
                  }}
                  href={`/helper?node=${encodeURIComponent(node?.name || "")}`}
                  sx={{ fontSize: "0.82rem", gap: 1.2, py: 1 }}
                >
                  <Wrench size={16} color="#475569" /> Device Config Helper
                </MenuItem>
              )}
              <Divider sx={{ my: 0.5 }} />
              <MenuItem
                onClick={() => {
                  setMoreMenuAnchor(null);
                  handleDelete();
                }}
                disabled={deleting}
                sx={{ fontSize: "0.82rem", gap: 1.2, py: 1, color: "#E11D48" }}
              >
                <Trash2 size={16} /> Delete Node
              </MenuItem>
            </Menu>
          </Box>
        </Box>

        {/* Hero Node Profile Card */}
        <Paper
          elevation={0}
          sx={{
            p: 1,
            borderRadius: 1,
            bgcolor: "#FFFFFF",
            border: "1px solid #E2E8F0",
            display: "flex",
            flexDirection: "column",
            gap: 1,
            boxShadow: "0 4px 20px -2px rgba(15, 23, 42, 0.04)",
          }}
        >
          <Box
            sx={{
              display: "flex",
              justifyContent: "space-between",
              alignItems: "flex-start",
              flexWrap: "wrap",
              gap: 1,
            }}
          >
            {/* Identity and Badges */}
            <Box sx={{ display: "flex", alignItems: "flex-start", gap: 1 }}>
              <Box
                sx={{
                  p: 1.8,
                  borderRadius: 1,
                  bgcolor: "#EEF2FF",
                  color: "#4F46E5",
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "center",
                  border: "1px solid #C7D2FE",
                  boxShadow: "0 4px 12px rgba(79, 70, 229, 0.12)",
                }}
              >
                <Server size={32} />
              </Box>

              <Box>
                <Box sx={{ display: "flex", alignItems: "center", gap: 1.2, flexWrap: "wrap", mb: 0.5 }}>
                  <Typography variant="h5" sx={{ fontWeight: 800, color: "#0F172A", letterSpacing: "-0.5px" }}>
                    {node?.name}
                  </Typography>

                  {/* Status chip */}
                  {!node?.is_external && !node?.is_client && (
                    <Chip
                      label={isOnline ? "Online" : agentInstalled ? "Offline" : "No Agent"}
                      size="small"
                      sx={{
                        bgcolor: isOnline ? "#ECFDF5" : agentInstalled ? "#FEF2F2" : "#F1F5F9",
                        color: isOnline ? "#059669" : agentInstalled ? "#E11D48" : "#64748B",
                        fontWeight: 700,
                        fontSize: "0.75rem",
                        height: 24,
                        px: 0.5,
                        border: !agentInstalled ? "1px solid #E2E8F0" : "none",
                      }}
                    />
                  )}

                  {/* Belonging block chips */}
                  {currentNodeBlocks.map((b) => (
                    <Chip
                      key={b.id || b.name}
                      icon={<Layers size={13} style={{ color: b.color || "#4F46E5" }} />}
                      label={b.name}
                      size="small"
                      component="a"
                      href={`/nodes?block=${encodeURIComponent(b.name)}`}
                      onClick={(e) => {
                        e.preventDefault();
                        navigate(`/nodes?block=${encodeURIComponent(b.name)}`);
                      }}
                      sx={{
                        height: 24,
                        fontSize: "0.72rem",
                        fontWeight: 700,
                        bgcolor: `${b.color || "#4F46E5"}15`,
                        color: b.color || "#4F46E5",
                        border: `1px solid ${b.color || "#4F46E5"}30`,
                      }}
                    />
                  ))}

                  {node?.is_external && (
                    <Chip
                      label="External"
                      title="External Node"
                      size="small"
                      sx={{
                        height: 24,
                        fontSize: "0.72rem",
                        fontWeight: 700,
                        bgcolor: "#FEF3C7",
                        color: "#92400E",
                      }}
                    />
                  )}

                  {node?.is_client && (
                    <Chip
                      label="Client"
                      title="Client Node"
                      size="small"
                      sx={{
                        height: 24,
                        fontSize: "0.72rem",
                        fontWeight: 700,
                        backgroundColor: "#F1F5F9",
                        color: "#475569",
                      }}
                    />
                  )}

                  {node?.route_reflector && (
                    <Chip
                      icon={<Radio size={12} style={{ color: "#4338CA" }} />}
                      label="BGP Route Reflector"
                      size="small"
                      sx={{
                        height: 24,
                        fontSize: "0.72rem",
                        fontWeight: 700,
                        bgcolor: "#EEF2FF",
                        color: "#4338CA",
                        border: "1px solid #C7D2FE",
                      }}
                    />
                  )}

                  {node?.enable_dynamic_bird_config && (
                    <Chip
                      icon={<FileCode size={12} style={{ color: "#0D9488" }} />}
                      label="Dynamic"
                      title="Dynamic BIRD"
                      size="small"
                      sx={{
                        height: 24,
                        fontSize: "0.72rem",
                        fontWeight: 700,
                        bgcolor: "#F0FDFA",
                        color: "#0F766E",
                        border: "1px solid #99F6E4",
                      }}
                    />
                  )}
                </Box>

                <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
                  <Typography
                    variant="body2"
                    className="mono-font"
                    sx={{ color: "#64748B", display: "flex", alignItems: "center", gap: 0.6 }}
                  >
                    <Globe size={14} color="#94A3B8" /> {node?.host || "No host set"}
                  </Typography>
                  {remoteIp && (
                    <>
                      <Typography variant="caption" sx={{ color: "#CBD5E1" }}>
                        •
                      </Typography>
                      <Tooltip title="Live Agent IP (server-detected, in-memory)">
                        <Box sx={{ display: "inline-flex", alignItems: "center", gap: 0.4 }}>
                          <Typography variant="body2" sx={{ color: "#64748B" }}>
                            Agent IP:{" "}
                            <strong className="mono-font" style={{ color: "#0F766E" }}>
                              {remoteIp}
                            </strong>
                          </Typography>
                          <IconButton
                            size="small"
                            onClick={() => handleCopy("header_remote_ip", remoteIp)}
                            sx={{ p: 0.25, color: copiedKey === "header_remote_ip" ? "#059669" : "#94A3B8" }}
                          >
                            {copiedKey === "header_remote_ip" ? <Check size={13} /> : <Copy size={13} />}
                          </IconButton>
                        </Box>
                      </Tooltip>
                    </>
                  )}
                  <Typography variant="caption" sx={{ color: "#CBD5E1" }}>
                    •
                  </Typography>
                  <Typography variant="body2" sx={{ color: "#64748B" }}>
                    ASN: <strong style={{ color: "#0F172A" }}>{node?.asn || 0}</strong>
                  </Typography>
                  {!node?.is_external && !node?.is_client && (
                    <>
                      <Typography variant="caption" sx={{ color: "#CBD5E1" }}>
                        •
                      </Typography>
                      <Typography variant="body2" sx={{ color: "#64748B" }}>
                        Uptime:{" "}
                        <strong style={{ color: isOnline ? "#059669" : "#64748B" }}>
                          {formatUptime(live?.uptime_seconds ?? status?.metrics?.uptime_seconds)}
                        </strong>
                      </Typography>
                    </>
                  )}
                </Box>
              </Box>
            </Box>

            {/* Client Node wg.conf download & QR code buttons */}
            {node?.is_client && (
              <Box sx={{ display: "flex", gap: 1 }}>
                <Button
                  variant="contained"
                  size="small"
                  startIcon={<Download size={15} />}
                  onClick={async () => {
                    try {
                      const res = await api.getClientWgConfig(node.name);
                      downloadTextFile(res.filename || `wgc-${node.name}.conf`, res.config);
                    } catch (err: any) {
                      alert(err?.message || "Failed to download wg.conf");
                    }
                  }}
                  sx={{
                    backgroundColor: "#0D9488",
                    color: "#FFFFFF",
                    fontWeight: 700,
                    textTransform: "none",
                    borderRadius: 1.5,
                    "&:hover": { backgroundColor: "#0F766E" },
                  }}
                >
                  Download wg.conf
                </Button>
                <Button
                  variant="outlined"
                  size="small"
                  startIcon={<QrCode size={15} />}
                  onClick={() => setQrModalOpen(true)}
                  sx={{
                    color: "#0D9488",
                    borderColor: "#99F6E4",
                    fontWeight: 700,
                    textTransform: "none",
                    borderRadius: 1.5,
                    "&:hover": {
                      borderColor: "#0D9488",
                      backgroundColor: "rgba(13, 148, 136, 0.06)",
                    },
                  }}
                >
                  QR Code
                </Button>
                <ClientWgQrModal
                  open={qrModalOpen}
                  onClose={() => setQrModalOpen(false)}
                  nodeName={node?.name ?? null}
                />
              </Box>
            )}

            {/* Quick action buttons row */}
            {!node?.is_external && !node?.is_client && (
              <Box sx={{ display: "flex", gap: 1 }}>
                {!!node?.ip &&
                  typeof networkSettings?.data?.node_web_terminal_url === "string" &&
                  /^https?:\/\//i.test(networkSettings.data.node_web_terminal_url.trim()) && (
                    <Button
                      variant="outlined"
                      size="small"
                      title="Web Terminal"
                      startIcon={<Terminal size={15} />}
                      href={networkSettings.data.node_web_terminal_url
                        .trim()
                        .replace("%i", encodeURIComponent(node.ip))}
                      target="_blank"
                      rel="noopener noreferrer"
                      sx={{
                        color: "#0891B2",
                        borderColor: "#CFFAFE",
                        bgcolor: "#ECFEFF",
                        fontWeight: 600,
                        fontSize: "0.78rem",
                        "&:hover": { bgcolor: "#CFFAFE", borderColor: "#A5F3FC" },
                      }}
                    >
                      Shell
                    </Button>
                  )}
                <Button
                  variant="outlined"
                  size="small"
                  title="Looking Glass"
                  startIcon={<Compass size={15} />}
                  onClick={(e) => {
                    e.preventDefault();
                    e.stopPropagation();
                    navigate(`/looking-glass/presets?node=${encodeURIComponent(node?.name || "")}`);
                  }}
                  href={`/looking-glass/presets?node=${encodeURIComponent(node?.name || "")}`}
                  sx={{
                    color: "#0891B2",
                    borderColor: "#CFFAFE",
                    bgcolor: "#ECFEFF",
                    fontWeight: 600,
                    fontSize: "0.78rem",
                    "&:hover": { bgcolor: "#CFFAFE", borderColor: "#A5F3FC" },
                  }}
                >
                  {isMobile ? "LG" : "Looking Glass"}
                </Button>
                <Button
                  variant="outlined"
                  size="small"
                  title="Device Helper"
                  startIcon={<Wrench size={15} />}
                  onClick={(e) => {
                    e.preventDefault();
                    e.stopPropagation();
                    navigate(`/helper?node=${encodeURIComponent(node?.name || "")}`);
                  }}
                  href={`/helper?node=${encodeURIComponent(node?.name || "")}`}
                  sx={{
                    color: "#475569",
                    borderColor: "#E2E8F0",
                    bgcolor: "#F8FAFC",
                    fontWeight: 600,
                    fontSize: "0.78rem",
                    "&:hover": { bgcolor: "#F1F5F9", borderColor: "#CBD5E1" },
                  }}
                >
                  {isMobile ? "Helper" : "Device Helper"}
                </Button>
              </Box>
            )}
          </Box>

          {/* Quick Realtime Metrics Bar */}
          {!node?.is_external && !node?.is_client && agentInstalled && (
            <Box
              sx={{
                display: "grid",
                gridTemplateColumns: { xs: "1fr 1fr", sm: "repeat(4, 1fr)" },
                gap: 1,
                pt: 1,
                borderTop: "1px dashed #E2E8F0",
              }}
            >
              <Box sx={{ p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 0.5 }}>
                  <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                    CPU Load
                  </Typography>
                  <Cpu size={14} color="#4F46E5" />
                </Box>
                <Typography variant="h6" sx={{ fontWeight: 800, color: "#0F172A", fontSize: "1.15rem" }}>
                  {cpuPercent.toFixed(1)}%
                  {cpuCores > 0 && (
                    <span style={{ fontSize: "0.8rem", color: "#64748B", fontWeight: 500 }}>
                      {" "}
                      ({cpuCores} {cpuCores === 1 ? "Core" : "Cores"})
                    </span>
                  )}
                </Typography>
                <LinearProgress
                  variant="determinate"
                  value={Math.min(100, Math.max(0, cpuPercent))}
                  sx={{
                    height: 5,
                    borderRadius: 1,
                    mt: 1,
                    bgcolor: "#E2E8F0",
                    "& .MuiLinearProgress-bar": {
                      bgcolor: cpuPercent > 80 ? "#E11D48" : cpuPercent > 50 ? "#D97706" : "#4F46E5",
                    },
                  }}
                />
              </Box>

              <Box sx={{ p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 0.5 }}>
                  <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                    RAM Usage
                  </Typography>
                  <Activity size={14} color="#059669" />
                </Box>
                <Typography variant="h6" sx={{ fontWeight: 800, color: "#0F172A", fontSize: "1.15rem" }}>
                  {memUsedGB.toFixed(1)}{" "}
                  <span style={{ fontSize: "0.8rem", color: "#64748B", fontWeight: 500 }}>
                    / {memTotalGB.toFixed(1)} GB
                  </span>
                </Typography>
                <LinearProgress
                  variant="determinate"
                  value={Math.min(100, Math.max(0, memPercent))}
                  sx={{
                    height: 5,
                    borderRadius: 1,
                    mt: 1,
                    bgcolor: "#E2E8F0",
                    "& .MuiLinearProgress-bar": {
                      bgcolor: memPercent > 85 ? "#E11D48" : memPercent > 70 ? "#D97706" : "#059669",
                    },
                  }}
                />
              </Box>

              <Box sx={{ p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 0.5 }}>
                  <Typography
                    variant="caption"
                    sx={{ color: "#64748B", fontWeight: 600, display: "flex", alignItems: "center", gap: 0.4 }}
                  >
                    <ArrowDown size={13} color="#059669" /> Inbound Rx
                  </Typography>
                </Box>
                <Typography variant="h6" sx={{ fontWeight: 800, color: "#059669", fontSize: "1.15rem" }}>
                  {formatNetRate(rxRate)}
                </Typography>
                <Typography variant="caption" sx={{ color: "#94A3B8", fontSize: "0.7rem", mt: 0.5, display: "block" }}>
                  {live?.primary_interface ? `via ${live.primary_interface}` : "Primary iface"}
                </Typography>
              </Box>

              <Box sx={{ p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 0.5 }}>
                  <Typography
                    variant="caption"
                    sx={{ color: "#64748B", fontWeight: 600, display: "flex", alignItems: "center", gap: 0.4 }}
                  >
                    <ArrowUp size={13} color="#0891B2" /> Outbound Tx
                  </Typography>
                </Box>
                <Typography variant="h6" sx={{ fontWeight: 800, color: "#0891B2", fontSize: "1.15rem" }}>
                  {formatNetRate(txRate)}
                </Typography>
                <Typography variant="caption" sx={{ color: "#94A3B8", fontSize: "0.7rem", mt: 0.5, display: "block" }}>
                  {live?.primary_interface ? `via ${live.primary_interface}` : "Primary iface"}
                </Typography>
              </Box>
            </Box>
          )}
        </Paper>

        {/* Tab Controls */}
        <Box sx={{ borderBottom: "1px solid #E2E8F0", bgcolor: "#FFFFFF", borderRadius: 1, px: 1 }}>
          <Tabs
            value={currentTab}
            onChange={handleTabChange}
            variant="scrollable"
            scrollButtons="auto"
            sx={{
              minHeight: 48,
              "& .MuiTab-root": {
                fontWeight: 600,
                fontSize: "0.85rem",
                textTransform: "none",
                minHeight: 48,
                color: "#64748B",
                gap: 1,
                "&.Mui-selected": {
                  color: "#4F46E5",
                  fontWeight: 700,
                },
              },
              "& .MuiTabs-indicator": {
                bgcolor: "#4F46E5",
                height: 3,
                borderRadius: "3px 3px 0 0",
              },
            }}
          >
            <Tab
              value="overview"
              icon={<Sliders size={16} />}
              iconPosition="start"
              label="Overview"
              title="Overview & Specs"
            />
            {!node?.is_external && !node?.is_client && (
              <Tab
                value="metrics"
                icon={<Activity size={16} />}
                iconPosition="start"
                label="Metrics"
                title="Telemetry & Historical Charts"
              />
            )}
            <Tab
              value="networking"
              icon={<Network size={16} />}
              iconPosition="start"
              label="Network"
              title={`Network & Links (${nodeLinks.length})`}
            />
            {!node?.is_external && !node?.is_client && (
              <Tab
                value="routing"
                icon={<Radio size={16} />}
                iconPosition="start"
                label="Routing"
                title="Routing & BIRD"
              />
            )}
            {!node?.is_external && !node?.is_client && (
              <Tab
                value="firewall"
                icon={<Shield size={16} />}
                iconPosition="start"
                label="Firewall"
                title="Firewall & Security"
              />
            )}
            {!node?.is_external && !node?.is_client && (
              <Tab value="agent" icon={<Zap size={16} />} iconPosition="start" label="Agent" title="Agent" />
            )}
            {!node?.is_external && !node?.is_client && (
              <Tab
                value="apps"
                icon={<Layers size={16} />}
                iconPosition="start"
                label="Apps"
                title="Workloads & Apps"
              />
            )}
            {!node?.is_external && !node?.is_client && (
              <Tab value="scripts" icon={<Terminal size={16} />} iconPosition="start" label="Scripts" title="Scripts" />
            )}
            {!node?.is_external && !node?.is_client && (
              <Tab
                value="cron_tasks"
                icon={<Clock size={16} />}
                iconPosition="start"
                label="Tasks"
                title="Cron Tasks"
              />
            )}
          </Tabs>
        </Box>

        {/* Tab 1: Overview & Specs */}
        {currentTab === "overview" && node && (
          <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
            {node.caption && node.caption.trim() !== "" && (
              <Paper
                elevation={0}
                sx={{
                  p: 1,
                  px: 1,
                  borderRadius: 1,
                  bgcolor: "#FFFFFF",
                  border: "1px solid #E2E8F0",
                  borderLeft: "4px solid #4F46E5",
                  display: "flex",
                  alignItems: "center",
                  gap: 1,
                }}
              >
                <Info size={18} color="#4F46E5" style={{ flexShrink: 0 }} />
                <Box sx={{ minWidth: 0 }}>
                  <Typography
                    variant="caption"
                    sx={{
                      color: "#64748B",
                      fontWeight: 700,
                      textTransform: "uppercase",
                      letterSpacing: "0.5px",
                      display: "block",
                      fontSize: "0.68rem",
                    }}
                  >
                    Node Caption
                  </Typography>
                  <Typography variant="body2" sx={{ color: "#0F172A", fontWeight: 600, mt: 0.2 }}>
                    {node.caption}
                  </Typography>
                </Box>
              </Paper>
            )}

            <Grid container spacing={3}>
              {/* Configuration Specifications */}
              <Grid size={{ xs: 12, md: 7 }}>
                <Paper
                  elevation={0}
                  sx={{ p: 1, borderRadius: 1, bgcolor: "#FFFFFF", border: "1px solid #E2E8F0", height: "100%" }}
                >
                  <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#0F172A", mb: 1 }}>
                    Network Addressing & Routing Tables
                  </Typography>

                  <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr", sm: "1fr 1fr" }, gap: 1 }}>
                    <Box sx={{ p: 1.8, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                      <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                        <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                          Main IPv4
                        </Typography>
                        {node.ip && (
                          <Tooltip title={copiedKey === "ip4" ? "Copied!" : "Copy IP"}>
                            <IconButton size="small" onClick={() => handleCopy("ip4", node.ip!)}>
                              {copiedKey === "ip4" ? <Check size={14} color="#059669" /> : <Copy size={14} />}
                            </IconButton>
                          </Tooltip>
                        )}
                      </Box>
                      <Typography
                        variant="body1"
                        className="mono-font"
                        sx={{ fontWeight: 700, color: "#0891B2", mt: 0.5 }}
                      >
                        {node.ip || "—"}
                      </Typography>
                    </Box>

                    <Box sx={{ p: 1.8, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                      <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                        <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                          Main IPv6
                        </Typography>
                        {node.ip6 && (
                          <Tooltip title={copiedKey === "ip6" ? "Copied!" : "Copy IP"}>
                            <IconButton size="small" onClick={() => handleCopy("ip6", node.ip6!)}>
                              {copiedKey === "ip6" ? <Check size={14} color="#059669" /> : <Copy size={14} />}
                            </IconButton>
                          </Tooltip>
                        )}
                      </Box>
                      <Typography
                        variant="body1"
                        className="mono-font"
                        sx={{
                          fontWeight: 700,
                          color: "#7C3AED",
                          mt: 0.5,
                          fontSize: "0.88rem",
                          overflow: "hidden",
                          textOverflow: "ellipsis",
                        }}
                      >
                        {node.ip6 || "—"}
                      </Typography>
                    </Box>

                    <Box sx={{ p: 1.8, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                      <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                        <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                          ASN
                        </Typography>
                        {node.asn !== undefined && node.asn !== null && (
                          <Tooltip title={copiedKey === "asn" ? "Copied!" : "Copy ASN"}>
                            <IconButton size="small" onClick={() => handleCopy("asn", String(node.asn))}>
                              {copiedKey === "asn" ? <Check size={14} color="#059669" /> : <Copy size={14} />}
                            </IconButton>
                          </Tooltip>
                        )}
                      </Box>
                      <Typography
                        variant="body1"
                        className="mono-font"
                        sx={{ fontWeight: 700, color: "#4F46E5", mt: 0.5 }}
                      >
                        AS{node.asn}
                      </Typography>
                    </Box>

                    <Box sx={{ p: 1.8, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                      <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                        Kernel Export Table
                      </Typography>
                      <Typography
                        variant="body1"
                        className="mono-font"
                        sx={{ fontWeight: 700, color: "#0F172A", mt: 0.5 }}
                      >
                        Table {node.table ?? 254}
                      </Typography>
                    </Box>
                  </Box>

                  {/* External IPs if configured */}
                  {(node.external_ip || node.external_ip6) && (
                    <Box sx={{ mt: 1, p: 1, bgcolor: "#FFFBEB", borderRadius: 1, border: "1px solid #FDE68A" }}>
                      <Typography variant="caption" sx={{ color: "#B45309", fontWeight: 700, display: "block", mb: 1 }}>
                        EXTERNAL CLEARED IPS (PUBLIC INTERNET)
                      </Typography>
                      <Box sx={{ display: "flex", gap: 1, flexWrap: "wrap", alignItems: "center" }}>
                        {node.external_ip && (
                          <Box sx={{ display: "flex", alignItems: "center", gap: 0.5 }}>
                            <Typography variant="body2" className="mono-font" sx={{ color: "#92400E" }}>
                              v4: <strong>{node.external_ip}</strong>
                            </Typography>
                            <Tooltip title={copiedKey === "ext_ip4" ? "Copied!" : "Copy IPv4"}>
                              <IconButton
                                size="small"
                                onClick={() => handleCopy("ext_ip4", node.external_ip!)}
                                sx={{
                                  p: 0.3,
                                  color: "#B45309",
                                  "&:hover": { color: "#78350F", bgcolor: "rgba(180, 83, 9, 0.08)" },
                                }}
                              >
                                {copiedKey === "ext_ip4" ? <Check size={14} color="#059669" /> : <Copy size={14} />}
                              </IconButton>
                            </Tooltip>
                          </Box>
                        )}
                        {node.external_ip6 && (
                          <Box sx={{ display: "flex", alignItems: "center", gap: 0.5 }}>
                            <Typography variant="body2" className="mono-font" sx={{ color: "#92400E" }}>
                              v6: <strong>{node.external_ip6}</strong>
                            </Typography>
                            <Tooltip title={copiedKey === "ext_ip6" ? "Copied!" : "Copy IPv6"}>
                              <IconButton
                                size="small"
                                onClick={() => handleCopy("ext_ip6", node.external_ip6!)}
                                sx={{
                                  p: 0.3,
                                  color: "#B45309",
                                  "&:hover": { color: "#78350F", bgcolor: "rgba(180, 83, 9, 0.08)" },
                                }}
                              >
                                {copiedKey === "ext_ip6" ? <Check size={14} color="#059669" /> : <Copy size={14} />}
                              </IconButton>
                            </Tooltip>
                          </Box>
                        )}
                      </Box>
                    </Box>
                  )}
                  {/* Custom Network Script */}
                  {node.custom_network_script && (
                    <Box sx={{ mt: 1, p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                      <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 1 }}>
                        <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                          <Typography variant="caption" sx={{ color: "#475569", fontWeight: 700 }}>
                            CUSTOM NETWORK SCRIPT (POLICY ROUTING)
                          </Typography>
                          <Chip
                            label="Auto-executes on routable"
                            size="small"
                            sx={{
                              height: 18,
                              fontSize: "0.65rem",
                              fontWeight: 600,
                              bgcolor: "#EEF2FF",
                              color: "#4F46E5",
                            }}
                          />
                        </Box>
                        <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                          <Tooltip title={copiedKey === "custom_net_script" ? "Copied!" : "Copy Script"}>
                            <IconButton
                              size="small"
                              onClick={() => handleCopy("custom_net_script", node.custom_network_script!)}
                              sx={{ p: 0.3, color: "#64748B" }}
                            >
                              {copiedKey === "custom_net_script" ? (
                                <Check size={14} color="#059669" />
                              ) : (
                                <Copy size={14} />
                              )}
                            </IconButton>
                          </Tooltip>
                          {!node.is_external && !node.is_client && (
                            <Button
                              size="small"
                              variant="outlined"
                              startIcon={<Wrench size={13} />}
                              onClick={(e) => {
                                e.preventDefault();
                                e.stopPropagation();
                                navigate(`/helper?node=${encodeURIComponent(node.name)}&task=config_network`);
                              }}
                              href={`/helper?node=${encodeURIComponent(node.name)}&task=config_network`}
                              sx={{ fontSize: "0.72rem", py: 0.2, px: 1, borderColor: "#CBD5E1", color: "#334155" }}
                            >
                              Configure
                            </Button>
                          )}
                        </Box>
                      </Box>
                      <Box
                        component="pre"
                        sx={{
                          m: 0,
                          p: 1,
                          borderRadius: 1,
                          bgcolor: "#0F172A",
                          color: "#F8FAFC",
                          fontSize: "0.75rem",
                          fontFamily: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace",
                          overflowX: "auto",
                          maxHeight: 180,
                        }}
                      >
                        {node.custom_network_script}
                      </Box>
                    </Box>
                  )}

                  {/* Node Extra Hosts */}
                  {node.extra_hosts && node.extra_hosts.trim() !== "" && (
                    <Box sx={{ mt: 1, p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                      <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 1 }}>
                        <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                          <Typography variant="caption" sx={{ color: "#475569", fontWeight: 700 }}>
                            EXTRA HOSTS (/etc/hosts)
                          </Typography>
                          <Chip
                            label="Node Scope"
                            size="small"
                            sx={{
                              height: 18,
                              fontSize: "0.65rem",
                              fontWeight: 600,
                              bgcolor: "#EEF2FF",
                              color: "#4F46E5",
                            }}
                          />
                        </Box>
                        <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                          <Tooltip title={copiedKey === "overview_extra_hosts" ? "Copied!" : "Copy Records"}>
                            <IconButton
                              size="small"
                              onClick={() => handleCopy("overview_extra_hosts", node.extra_hosts!)}
                              sx={{ p: 0.3, color: "#64748B" }}
                            >
                              {copiedKey === "overview_extra_hosts" ? (
                                <Check size={14} color="#059669" />
                              ) : (
                                <Copy size={14} />
                              )}
                            </IconButton>
                          </Tooltip>
                          <Button
                            size="small"
                            variant="outlined"
                            startIcon={<Edit2 size={13} />}
                            onClick={() => {
                              setNodeToEdit(node);
                              setAddNodeOpen(true);
                            }}
                            sx={{ fontSize: "0.72rem", py: 0.2, px: 1, borderColor: "#CBD5E1", color: "#334155" }}
                          >
                            Edit
                          </Button>
                        </Box>
                      </Box>
                      <Box
                        component="pre"
                        sx={{
                          m: 0,
                          p: 1,
                          borderRadius: 1,
                          bgcolor: "#0F172A",
                          color: "#38BDF8",
                          fontSize: "0.75rem",
                          fontFamily: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace",
                          overflowX: "auto",
                          maxHeight: 180,
                        }}
                      >
                        {node.extra_hosts}
                      </Box>
                    </Box>
                  )}

                  {/* Node Endpoints */}
                  <Box sx={{ mt: 3 }}>
                    <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 1 }}>
                      <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 700, display: "block" }}>
                        ENDPOINTS ({node.entrypoints?.length || 0})
                      </Typography>
                      <Button
                        size="small"
                        variant="outlined"
                        startIcon={<Edit2 size={13} />}
                        onClick={() => {
                          setNodeToEdit(node);
                          setAddNodeOpen(true);
                        }}
                        sx={{ fontSize: "0.72rem", py: 0.2, px: 1, borderColor: "#CBD5E1", color: "#334155" }}
                      >
                        Edit
                      </Button>
                    </Box>
                    {node.entrypoints && node.entrypoints.length > 0 ? (
                      <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                        {node.entrypoints.map((ep, idx) => (
                          <Box
                            key={idx}
                            sx={{
                              p: 1.2,
                              borderRadius: 1,
                              bgcolor: "#F8FAFC",
                              border: "1px solid #E2E8F0",
                              display: "flex",
                              justifyContent: "space-between",
                              alignItems: "center",
                              flexWrap: "wrap",
                              gap: 1,
                            }}
                          >
                            <Box sx={{ display: "flex", alignItems: "center", gap: 0.5, minWidth: 0 }}>
                              <Typography
                                variant="body2"
                                className="mono-font"
                                sx={{
                                  fontWeight: 700,
                                  color: ep.ip ? "#0891B2" : "#D97706",
                                  wordBreak: "break-all",
                                }}
                              >
                                {ep.ip || (node.is_external ? "No endpoint" : "Outbound SNAT (Strict)")}
                              </Typography>
                              {ep.ip && (
                                <Tooltip title={copiedKey === `overview_ep_${idx}` ? "Copied!" : "Copy Endpoint"}>
                                  <IconButton
                                    size="small"
                                    onClick={() => handleCopy(`overview_ep_${idx}`, ep.ip!)}
                                    sx={{ p: 0.3, color: "#64748B" }}
                                  >
                                    {copiedKey === `overview_ep_${idx}` ? (
                                      <Check size={14} color="#059669" />
                                    ) : (
                                      <Copy size={14} />
                                    )}
                                  </IconButton>
                                </Tooltip>
                              )}
                            </Box>
                            <Box sx={{ display: "flex", gap: 0.6, alignItems: "center", flexWrap: "wrap" }}>
                              {ep.ports?.map((p, pIdx) => {
                                const portLabel = p.range
                                  ? `Port ${p.range}`
                                  : p.external_port && p.port && p.external_port !== p.port
                                    ? `Port ${p.port} → ${p.external_port}`
                                    : `Port ${p.external_port || p.port}`;
                                return (
                                  <Chip
                                    key={pIdx}
                                    label={portLabel}
                                    size="small"
                                    variant="outlined"
                                    sx={{ height: 20, fontSize: "0.68rem", borderColor: "#CBD5E1", color: "#334155" }}
                                  />
                                );
                              })}
                              {ep.mtu && (
                                <Chip
                                  label={`MTU ${ep.mtu}`}
                                  size="small"
                                  variant="outlined"
                                  sx={{ height: 20, fontSize: "0.68rem", borderColor: "#CBD5E1", color: "#334155" }}
                                />
                              )}
                              {ep.tags && ep.tags.length > 0 ? (
                                ep.tags.map((tag) => (
                                  <Chip
                                    key={tag}
                                    label={tag}
                                    size="small"
                                    sx={{
                                      height: 20,
                                      fontSize: "0.68rem",
                                      fontWeight: 600,
                                      bgcolor: "#EEF2FF",
                                      color: "#4F46E5",
                                    }}
                                  />
                                ))
                              ) : (
                                <Chip
                                  label="default"
                                  size="small"
                                  sx={{
                                    height: 20,
                                    fontSize: "0.68rem",
                                    fontWeight: 600,
                                    bgcolor: "#EEF2FF",
                                    color: "#4F46E5",
                                  }}
                                />
                              )}
                            </Box>
                          </Box>
                        ))}
                      </Box>
                    ) : (
                      <Typography variant="caption" sx={{ color: "#94A3B8", fontStyle: "italic" }}>
                        No endpoints configured
                      </Typography>
                    )}
                  </Box>

                  {/* Node Tags */}
                  <Box sx={{ mt: 3 }}>
                    <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 700, display: "block", mb: 1 }}>
                      NODE TAGS
                    </Typography>
                    <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.8 }}>
                      {node.tags && node.tags.length > 0 ? (
                        node.tags.map((t) => (
                          <Chip
                            key={t}
                            label={t}
                            size="small"
                            component="a"
                            href={`/nodes?tag=${encodeURIComponent(t)}`}
                            onClick={(e) => {
                              e.preventDefault();
                              e.stopPropagation();
                              navigate(`/nodes?tag=${encodeURIComponent(t)}`);
                            }}
                            sx={{
                              bgcolor: "#F1F5F9",
                              color: "#334155",
                              fontWeight: 600,
                              fontSize: "0.75rem",
                              cursor: "pointer",
                              textDecoration: "none",
                              transition: "all 0.15s ease-in-out",
                              "&:hover": {
                                bgcolor: "#E2E8F0",
                                color: "#0F172A",
                              },
                            }}
                          />
                        ))
                      ) : (
                        <Typography variant="caption" sx={{ color: "#94A3B8", fontStyle: "italic" }}>
                          No tags assigned
                        </Typography>
                      )}
                    </Box>
                  </Box>
                </Paper>
              </Grid>

              {/* Host & Agent Details */}
              <Grid size={{ xs: 12, md: 5 }} sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                <Paper
                  elevation={0}
                  sx={{
                    p: 1,
                    borderRadius: 1,
                    bgcolor: "#FFFFFF",
                    border: "1px solid #E2E8F0",
                    height: isDn42ExternalNode(node) ? "auto" : "100%",
                  }}
                >
                  <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#0F172A", mb: 1 }}>
                    Host & Management Details
                  </Typography>

                  <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                    {node.caption && node.caption.trim() !== "" && (
                      <>
                        <Box
                          sx={{ display: "flex", justifyContent: "space-between", alignItems: "flex-start", gap: 1 }}
                        >
                          <Typography variant="body2" sx={{ color: "#64748B", flexShrink: 0 }}>
                            Caption:
                          </Typography>
                          <Typography variant="body2" sx={{ fontWeight: 600, color: "#0F172A", textAlign: "right" }}>
                            {node.caption}
                          </Typography>
                        </Box>
                        <Divider />
                      </>
                    )}

                    <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                      <Typography variant="body2" sx={{ color: "#64748B" }}>
                        Node Hostname:
                      </Typography>
                      <Typography variant="body2" className="mono-font" sx={{ fontWeight: 600, color: "#0F172A" }}>
                        {live?.hostname || status?.hostname || "—"}
                      </Typography>
                    </Box>
                    <Divider />

                    <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                      <Typography variant="body2" sx={{ color: "#64748B" }}>
                        Operating System:
                      </Typography>
                      <Typography variant="body2" sx={{ fontWeight: 600, color: "#0F172A" }}>
                        {live?.os_info || "Linux"}
                      </Typography>
                    </Box>
                    <Divider />

                    <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                      <Typography variant="body2" sx={{ color: "#64748B" }}>
                        Management Mode:
                      </Typography>
                      <Chip
                        label={
                          node.is_client ? "CLIENT" : node.is_external ? "EXTERNAL" : isAgentMode ? "AGENT" : "SSH"
                        }
                        size="small"
                        sx={{
                          height: 20,
                          fontSize: "0.68rem",
                          fontWeight: 700,
                          bgcolor: node.is_client
                            ? "#F0FDFA"
                            : node.is_external
                              ? "#FEF3C7"
                              : isAgentMode
                                ? "#EEF2FF"
                                : "#F1F5F9",
                          color: node.is_client
                            ? "#0F766E"
                            : node.is_external
                              ? "#92400E"
                              : isAgentMode
                                ? "#4F46E5"
                                : "#475569",
                        }}
                      />
                    </Box>
                    <Divider />

                    {!node.is_external && !node.is_client && (
                      <>
                        <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                          <Typography variant="body2" sx={{ color: "#64748B" }}>
                            Easy42 Agent Version:
                          </Typography>
                          <Box sx={{ display: "flex", alignItems: "center", gap: 0.8 }}>
                            <Typography
                              variant="body2"
                              className="mono-font"
                              sx={{ fontWeight: 600, color: "#0F172A" }}
                            >
                              {currentAgentVer ? `v${currentAgentVer.replace(/^[vV]/, "")}` : "Not reported"}
                            </Typography>
                            {isOutdated && (
                              <Tooltip
                                title={`Agent v${currentAgentVer?.replace(/^[vV]/, "")} is outdated. Latest version is v${serverAgentVersion?.replace(/^[vV]/, "")}`}
                              >
                                <Chip
                                  label="Outdated"
                                  size="small"
                                  sx={{
                                    height: 20,
                                    fontSize: "0.68rem",
                                    fontWeight: 700,
                                    bgcolor: "#FEF3C7",
                                    color: "#B45309",
                                    border: "1px solid #FCD34D",
                                    px: 0,
                                    "& .MuiChip-label": { px: 0.6 },
                                  }}
                                />
                              </Tooltip>
                            )}
                          </Box>
                        </Box>
                        <Divider />

                        <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                          <Typography variant="body2" sx={{ color: "#64748B" }}>
                            Agent Live IP:
                          </Typography>
                          {remoteIp ? (
                            <Box sx={{ display: "flex", alignItems: "center", gap: 0.4 }}>
                              <Typography
                                variant="body2"
                                className="mono-font"
                                sx={{ fontWeight: 600, color: "#0F766E" }}
                              >
                                {remoteIp}
                              </Typography>
                              <Tooltip title={copiedKey === "overview_remote_ip" ? "Copied!" : "Copy Agent IP"}>
                                <IconButton
                                  size="small"
                                  onClick={() => handleCopy("overview_remote_ip", remoteIp)}
                                  sx={{ p: 0.3, color: copiedKey === "overview_remote_ip" ? "#059669" : "#64748B" }}
                                >
                                  {copiedKey === "overview_remote_ip" ? <Check size={14} /> : <Copy size={14} />}
                                </IconButton>
                              </Tooltip>
                            </Box>
                          ) : (
                            <Typography variant="body2" sx={{ color: "#94A3B8" }}>
                              —
                            </Typography>
                          )}
                        </Box>
                        <Divider />

                        <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                          <Typography variant="body2" sx={{ color: "#64748B" }}>
                            Last Communication:
                          </Typography>
                          <Typography variant="body2" sx={{ color: "#64748B", fontSize: "0.8rem" }}>
                            {live?.last_seen || status?.last_seen || "Unknown"}
                          </Typography>
                        </Box>
                      </>
                    )}
                  </Box>

                  {/* Primary Disk info */}
                  {primaryDisk && (
                    <Box sx={{ mt: 3, p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                      <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 0.5 }}>
                        <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 700 }}>
                          ROOT STORAGE (/)
                        </Typography>
                        <Typography variant="caption" className="mono-font" sx={{ color: "#0F172A", fontWeight: 700 }}>
                          {diskPercent.toFixed(1)}% Used
                        </Typography>
                      </Box>
                      <LinearProgress
                        variant="determinate"
                        value={diskPercent}
                        sx={{
                          height: 6,
                          borderRadius: 1,
                          my: 1,
                          bgcolor: "#E2E8F0",
                          "& .MuiLinearProgress-bar": {
                            bgcolor: diskPercent > 90 ? "#E11D48" : diskPercent > 75 ? "#D97706" : "#4F46E5",
                          },
                        }}
                      />
                      <Box sx={{ display: "flex", justifyContent: "space-between", mt: 0.5 }}>
                        <Typography variant="caption" sx={{ color: "#64748B" }}>
                          Used: {diskUsedGB.toFixed(1)} GB
                        </Typography>
                        <Typography variant="caption" sx={{ color: "#64748B" }}>
                          Total: {diskTotalGB.toFixed(1)} GB
                        </Typography>
                      </Box>
                    </Box>
                  )}
                </Paper>

                {/* DN42 Info Card for External DN42 Nodes */}
                {isDn42ExternalNode(node) && <Dn42InfoCard asn={node.asn} variant="page" />}
              </Grid>
            </Grid>

            {/* Node Documentation & Notes */}
            <Paper elevation={0} sx={{ p: 1, borderRadius: 1, bgcolor: "#FFFFFF", border: "1px solid #E2E8F0" }}>
              <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 1 }}>
                <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                  <FileText size={18} color="#4F46E5" />
                  <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#0F172A" }}>
                    Node Notes & Documentation
                  </Typography>
                </Box>

                {!isEditingNote ? (
                  <Button
                    size="small"
                    variant="outlined"
                    startIcon={<Edit2 size={13} />}
                    onClick={() => {
                      setNoteDraft(node.note || "");
                      setIsEditingNote(true);
                      setNoteTab("write");
                    }}
                    sx={{ fontSize: "0.78rem", py: 0.4, px: 1, borderColor: "#CBD5E1", color: "#4F46E5" }}
                  >
                    {node.note ? "Edit Notes" : "Add Notes"}
                  </Button>
                ) : (
                  <Box sx={{ display: "flex", gap: 1 }}>
                    <ButtonGroup size="small" variant="outlined">
                      <Button
                        variant={noteTab === "write" ? "contained" : "outlined"}
                        onClick={() => setNoteTab("write")}
                        sx={{ fontSize: "0.75rem", py: 0.3 }}
                      >
                        Write
                      </Button>
                      <Button
                        variant={noteTab === "preview" ? "contained" : "outlined"}
                        onClick={() => setNoteTab("preview")}
                        sx={{ fontSize: "0.75rem", py: 0.3 }}
                      >
                        Preview
                      </Button>
                    </ButtonGroup>
                  </Box>
                )}
              </Box>

              {!isEditingNote ? (
                <>
                  <Box
                    sx={{
                      p: 1,
                      borderRadius: 1,
                      bgcolor: "#F8FAFC",
                      border: "1px solid #E2E8F0",
                      minHeight: 100,
                    }}
                  >
                    <MarkdownView
                      content={node.note}
                      emptyText="No documentation recorded for this node yet. Click 'Add Notes' to add network notes or maintenance instructions."
                    />
                  </Box>
                  <NodeNoteDataView note={node.note} />
                </>
              ) : (
                <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                  {noteTab === "write" ? (
                    <TextField
                      fullWidth
                      multiline
                      minRows={4}
                      maxRows={12}
                      placeholder="Write markdown documentation, contact info, IP plans, maintenance notes..."
                      value={noteDraft}
                      onChange={(e) => setNoteDraft(e.target.value)}
                      disabled={savingNote}
                      sx={{
                        bgcolor: "#F8FAFC",
                        "& .MuiInputBase-root": {
                          fontFamily: "monospace",
                          fontSize: "0.85rem",
                        },
                      }}
                    />
                  ) : (
                    <Box
                      sx={{
                        p: 1,
                        borderRadius: 1,
                        bgcolor: "#F8FAFC",
                        border: "1px solid #E2E8F0",
                        minHeight: 120,
                      }}
                    >
                      <MarkdownView content={noteDraft} emptyText="No content written yet." />
                    </Box>
                  )}
                  <Box sx={{ display: "flex", justifyContent: "flex-end", gap: 1 }}>
                    <Button
                      size="small"
                      onClick={() => setIsEditingNote(false)}
                      disabled={savingNote}
                      sx={{ color: "#64748B" }}
                    >
                      Cancel
                    </Button>
                    <Button
                      size="small"
                      variant="contained"
                      onClick={handleSaveNote}
                      disabled={savingNote}
                      startIcon={savingNote ? <CircularProgress size={14} color="inherit" /> : <Check size={14} />}
                    >
                      {savingNote ? "Saving..." : "Save Documentation"}
                    </Button>
                  </Box>
                </Box>
              )}
            </Paper>
          </Box>
        )}

        {/* Tab 2: Telemetry & Historical Charts */}
        {currentTab === "metrics" && !node?.is_external && !node?.is_client && (
          <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
            {/* Range and controls */}
            <Paper
              elevation={0}
              sx={{
                p: 1,
                borderRadius: 1,
                bgcolor: "#FFFFFF",
                border: "1px solid #E2E8F0",
                display: "flex",
                justifyContent: "space-between",
                alignItems: "center",
                flexWrap: "wrap",
                gap: 1,
              }}
            >
              <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                <Activity size={20} color="#4F46E5" />
                <Box>
                  <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#0F172A" }}>
                    Telemetry History ({points.length} samples collected)
                  </Typography>
                  <Typography variant="caption" sx={{ color: "#64748B" }}>
                    Realtime metrics aggregated and stored by Easy42 time-series storage
                  </Typography>
                </Box>
              </Box>

              <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
                {availableInterfaces.length > 0 && (
                  <Autocomplete
                    size="small"
                    options={availableInterfaces}
                    value={selectedInterface || currentDisplayInterface}
                    onChange={(_, val) => {
                      if (val) {
                        setSelectedInterface(val);
                        fetchMetrics(false, val);
                      }
                    }}
                    disableClearable
                    sx={{ width: 175, bgcolor: "#F8FAFC" }}
                    renderInput={(params) => (
                      <TextField
                        {...params}
                        label="Interface"
                        size="small"
                        slotProps={{
                          ...params.slotProps,
                          input: {
                            ...params.slotProps.input,
                            startAdornment: (
                              <InputAdornment position="start">
                                <Network size={15} color="#4F46E5" />
                              </InputAdornment>
                            ),
                          },
                        }}
                      />
                    )}
                  />
                )}

                <ButtonGroup size="small" variant="outlined" sx={{ bgcolor: "#F8FAFC" }}>
                  {["1h", "6h", "24h", "7d", "30d"].map((r) => (
                    <Button
                      key={r}
                      onClick={() => setRange(r)}
                      sx={{
                        fontWeight: range === r ? 700 : 500,
                        bgcolor: range === r ? "#4F46E5" : "transparent",
                        color: range === r ? "#FFFFFF" : "#64748B",
                        borderColor: "#CBD5E1",
                        "&:hover": { bgcolor: range === r ? "#4338CA" : "#F1F5F9" },
                      }}
                    >
                      {r.toUpperCase()}
                    </Button>
                  ))}
                </ButtonGroup>

                <Tooltip title="Flush cached samples and refresh telemetry immediately">
                  <Button
                    size="small"
                    variant="outlined"
                    startIcon={<RefreshCw size={14} className={metricsLoading ? "spin" : ""} />}
                    onClick={() => fetchMetrics(true)}
                    disabled={metricsLoading}
                    sx={{ borderColor: "#CBD5E1", color: "#475569" }}
                  >
                    Flush & Refresh
                  </Button>
                </Tooltip>
              </Box>
            </Paper>

            {metricsLoading && points.length === 0 ? (
              <Box sx={{ display: "flex", justifyContent: "center", py: 12 }}>
                <CircularProgress size={36} />
              </Box>
            ) : points.length === 0 ? (
              <Paper
                elevation={0}
                sx={{
                  p: 6,
                  textAlign: "center",
                  borderRadius: 1,
                  bgcolor: "#FFFFFF",
                  border: "1px dashed #CBD5E1",
                }}
              >
                <Activity size={36} color="#94A3B8" style={{ marginBottom: 12 }} />
                <Typography variant="subtitle1" sx={{ fontWeight: 700, color: "#334155" }}>
                  No Historical Telemetry Recorded Yet
                </Typography>
                <Typography variant="body2" sx={{ color: "#64748B", mt: 0.5, maxWidth: 450, mx: "auto" }}>
                  Telemetry points are pushed periodically by the Easy42 background agent. Once the agent runs for a few
                  minutes, historical charts will populate here.
                </Typography>
              </Paper>
            ) : (
              <Grid container spacing={2.5}>
                {/* 1. CPU Utilization */}
                <Grid size={{ xs: 12, lg: 6 }}>
                  <MetricAreaChart
                    title="CPU Utilization"
                    data={cpuData}
                    range={range}
                    endTime={metricsFetchTime}
                    color="#4F46E5"
                    unit="%"
                    height={210}
                    formatValue={(v) => `${v.toFixed(1)}%`}
                  />
                </Grid>

                {/* 2. Memory Utilization */}
                <Grid size={{ xs: 12, lg: 6 }}>
                  <MetricAreaChart
                    title="Memory Utilization (Used / Total)"
                    data={memData}
                    range={range}
                    endTime={metricsFetchTime}
                    color="#059669"
                    color2="#94A3B8"
                    label1="Used RAM"
                    label2="Total RAM"
                    height={210}
                    formatValue={(v) => `${v.toFixed(2)} GB`}
                  />
                </Grid>

                {/* 3. Network Bandwidth (Traffic Rates) */}
                <Grid size={{ xs: 12, lg: 6 }}>
                  <MetricAreaChart
                    title={
                      selectedInterface || currentDisplayInterface
                        ? `Network Bandwidth (${selectedInterface || currentDisplayInterface})`
                        : "Network Bandwidth"
                    }
                    data={netData}
                    range={range}
                    endTime={metricsFetchTime}
                    color="#059669"
                    color2="#0891B2"
                    label1="Inbound (Rx)"
                    label2="Outbound (Tx)"
                    height={210}
                    formatValue={formatNetRate}
                  />
                </Grid>

                {/* 4. Network Traffics (Accumulated Usage) */}
                <Grid size={{ xs: 12, lg: 6 }}>
                  <MetricAreaChart
                    title={
                      selectedInterface || currentDisplayInterface
                        ? `Network Traffics (${selectedInterface || currentDisplayInterface})`
                        : "Network Traffics"
                    }
                    data={trafficData}
                    range={range}
                    endTime={metricsFetchTime}
                    color="#2563EB"
                    color2="#7C3AED"
                    label1="Inbound (Rx)"
                    label2="Outbound (Tx)"
                    height={210}
                    formatValue={formatBytes}
                  />
                </Grid>

                {/* 5. System Load Average */}
                <Grid size={{ xs: 12, lg: 12 }}>
                  <MetricAreaChart
                    title="System Load Average"
                    data={loadDataPoints}
                    range={range}
                    endTime={metricsFetchTime}
                    color="#D97706"
                    color2="#64748B"
                    label1="Load 1 min"
                    label2="Load 5 min"
                    height={210}
                    formatValue={(v) => v.toFixed(2)}
                  />
                </Grid>
              </Grid>
            )}
          </Box>
        )}

        {/* Tab 3: Network & Links */}
        {currentTab === "networking" && (
          <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
            {/* Connected Links Table */}
            <Paper elevation={0} sx={{ p: 1, borderRadius: 1, bgcolor: "#FFFFFF", border: "1px solid #E2E8F0" }}>
              <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 1 }}>
                <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                  <Network size={18} color="#4F46E5" />
                  <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#0F172A" }}>
                    Connected Peer Links ({nodeLinks.length})
                  </Typography>
                </Box>
              </Box>

              {nodeLinks.length === 0 ? (
                <Box sx={{ p: 4, textAlign: "center", bgcolor: "#F8FAFC", borderRadius: 2 }}>
                  <Typography variant="body2" sx={{ color: "#94A3B8" }}>
                    No mesh links connected to this node yet. Connect nodes via the Topology Canvas or Add Link modal.
                  </Typography>
                </Box>
              ) : (
                <TableContainer sx={{ overflowX: "auto" }}>
                  <Table size="small" sx={{ minWidth: 900 }}>
                    <TableHead sx={{ bgcolor: "#F8FAFC" }}>
                      <TableRow>
                        <TableCell sx={{ fontWeight: 700, color: "#475569" }}>Peer Node</TableCell>
                        <TableCell sx={{ fontWeight: 700, color: "#475569" }}>Link Type</TableCell>
                        <TableCell sx={{ fontWeight: 700, color: "#475569" }}>State</TableCell>
                        <TableCell sx={{ fontWeight: 700, color: "#475569" }}>Interface</TableCell>
                        <TableCell sx={{ fontWeight: 700, color: "#475569" }}>Tunnel Address</TableCell>
                        <TableCell sx={{ fontWeight: 700, color: "#475569" }}>Listen Port</TableCell>
                        <TableCell sx={{ fontWeight: 700, color: "#475569" }}>Peer Address</TableCell>
                        <TableCell sx={{ fontWeight: 700, color: "#475569" }}>Peer Port</TableCell>
                        <TableCell sx={{ fontWeight: 700, color: "#475569" }}>Keepalive</TableCell>
                        <TableCell sx={{ fontWeight: 700, color: "#475569" }}>Cost / Policy</TableCell>
                        <TableCell align="right" sx={{ fontWeight: 700, color: "#475569" }}>
                          Actions
                        </TableCell>
                      </TableRow>
                    </TableHead>
                    <TableBody>
                      {nodeLinks.map((link, idx) => {
                        const isFrom = link.from.name === node?.name;
                        const peerEnd = isFrom ? link.to : link.from;
                        const selfEnd = isFrom ? link.from : link.to;

                        const workingState = getLinkWorkingState(link, networkState, nodeStatuses);
                        const isUp = workingState === "working";
                        const isDown = workingState === "not_working";

                        const rawPeerAddress = peerEnd.address || peerEnd.address4 || "";
                        const cleanPeerAddress = rawPeerAddress ? rawPeerAddress.replace(/\/64$/, "") : "—";
                        const peerPort =
                          link.type === "virtual"
                            ? "-"
                            : peerEnd.listen_port ||
                              extractPort(peerEnd.endpoint) ||
                              extractPort(peerEnd.resolved_endpoint) ||
                              "—";

                        const policyId = selfEnd.policy || "default";
                        const matchedPolicy =
                          networkPolicies?.find((p) => p.id === policyId || p.name === policyId) || null;
                        const fallbackPolicy: NetworkPolicy = {
                          id: policyId,
                          name: selfEnd.policy ? selfEnd.policy : "Default (Internal)",
                          description: "Standard mesh policy",
                          cost: selfEnd.cost ?? 100,
                        };

                        const isVirt = isVirtualLink(link);
                        const isMan = isManualLink(link);
                        const isWg = !isMan && !isVirt;
                        const localKey =
                          selfEnd.public_key ||
                          sortedWgInterfaces.find((w) => w.name === selfEnd.interface)?.public_key ||
                          "";
                        const peerKey = peerEnd.public_key || "";

                        return (
                          <TableRow key={idx} hover>
                            <TableCell>
                              <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                                <ArrowRightLeft size={14} color="#64748B" />
                                <Typography
                                  variant="body2"
                                  onClick={() => navigate(`/nodes/${encodeURIComponent(peerEnd.name)}`)}
                                  sx={{
                                    fontWeight: 700,
                                    color: "#4F46E5",
                                    cursor: "pointer",
                                    "&:hover": { textDecoration: "underline" },
                                  }}
                                >
                                  {peerEnd.name}
                                </Typography>
                                {link.note && (
                                  <Tooltip
                                    title={
                                      <Box sx={{ p: 0.5, maxWidth: 300 }}>
                                        <Typography
                                          variant="caption"
                                          sx={{ fontWeight: 700, display: "block", color: "#99F6E4", mb: 0.5 }}
                                        >
                                          Link Note
                                        </Typography>
                                        <Typography variant="caption" sx={{ whiteSpace: "pre-wrap", color: "#F1F5F9" }}>
                                          {link.note.length > 200 ? link.note.slice(0, 200) + "..." : link.note}
                                        </Typography>
                                      </Box>
                                    }
                                    arrow
                                  >
                                    <Chip
                                      icon={<FileText size={10} color="#0D9488" />}
                                      label="Note"
                                      size="small"
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        setLinkToEdit(link);
                                      }}
                                      sx={{
                                        height: 18,
                                        fontSize: "0.62rem",
                                        fontWeight: 700,
                                        bgcolor: "rgba(13, 148, 136, 0.12)",
                                        color: "#0F766E",
                                        border: "1px solid rgba(13, 148, 136, 0.25)",
                                        cursor: "pointer",
                                        "&:hover": {
                                          bgcolor: "rgba(13, 148, 136, 0.2)",
                                        },
                                      }}
                                    />
                                  </Tooltip>
                                )}
                              </Box>
                            </TableCell>
                            <TableCell>{link.type || "wireguard"}</TableCell>
                            <TableCell>
                              {link.disabled ? (
                                <Chip
                                  label="Disabled"
                                  size="small"
                                  sx={{
                                    fontWeight: 700,
                                    fontSize: "0.7rem",
                                    height: 20,
                                    bgcolor: "#F1F5F9",
                                    color: "#64748B",
                                    border: "1px solid #CBD5E1",
                                  }}
                                />
                              ) : (
                                <Chip
                                  label={isUp ? "Up" : isDown ? "Down" : "Unknown"}
                                  size="small"
                                  sx={{
                                    fontWeight: 700,
                                    fontSize: "0.7rem",
                                    height: 20,
                                    bgcolor: isUp ? "#ECFDF5" : isDown ? "#FEF2F2" : "#F1F5F9",
                                    color: isUp ? "#059669" : isDown ? "#DC2626" : "#64748B",
                                    border: "1px solid",
                                    borderColor: isUp ? "#A7F3D0" : isDown ? "#FECDD3" : "#CBD5E1",
                                  }}
                                />
                              )}
                            </TableCell>
                            <TableCell>
                              <Typography variant="body2" className="mono-font" sx={{ color: "#334155" }}>
                                {selfEnd.interface || "—"}
                              </Typography>
                            </TableCell>
                            <TableCell>
                              <Typography variant="body2" className="mono-font" sx={{ color: "#0891B2" }}>
                                {selfEnd.address || selfEnd.address4 || "—"}
                              </Typography>
                            </TableCell>
                            <TableCell>
                              <Typography variant="body2" className="mono-font">
                                {selfEnd.listen_port || "—"}
                              </Typography>
                            </TableCell>
                            <TableCell>
                              <Typography variant="body2" className="mono-font" sx={{ color: "#0891B2" }}>
                                {cleanPeerAddress}
                              </Typography>
                            </TableCell>
                            <TableCell>
                              <Typography variant="body2" className="mono-font">
                                {peerPort}
                              </Typography>
                            </TableCell>
                            <TableCell>
                              <Typography variant="body2">
                                {link.type !== "manual" && selfEnd.persistent_keepalive
                                  ? `${selfEnd.persistent_keepalive}s`
                                  : "-"}
                              </Typography>
                            </TableCell>
                            <TableCell>
                              {link.type === "virtual" ? (
                                "-"
                              ) : (
                                <Box sx={{ display: "flex", alignItems: "center", gap: 0.8 }}>
                                  {selfEnd.cost !== undefined && selfEnd.cost !== null ? (
                                    <Typography
                                      variant="caption"
                                      className="mono-font"
                                      sx={{ color: "#475569", fontWeight: 700 }}
                                    >
                                      {selfEnd.cost}
                                    </Typography>
                                  ) : matchedPolicy?.cost !== undefined ? (
                                    <Typography variant="caption" className="mono-font" sx={{ color: "#94A3B8" }}>
                                      {matchedPolicy.cost}
                                    </Typography>
                                  ) : null}
                                  <Tooltip title="Click to view network policy details">
                                    <Chip
                                      icon={<Shield size={12} color="#4F46E5" />}
                                      label={matchedPolicy?.name || selfEnd.policy || "Default (Internal)"}
                                      size="small"
                                      onClick={() => {
                                        setPolicyToView(matchedPolicy || fallbackPolicy);
                                        setViewPolicyModalOpen(true);
                                      }}
                                      clickable
                                      sx={{
                                        height: 22,
                                        fontSize: "0.72rem",
                                        fontWeight: 600,
                                        bgcolor: "#EEF2FF",
                                        color: "#4F46E5",
                                        border: "1px solid #C7D2FE",
                                        cursor: "pointer",
                                        "&:hover": {
                                          bgcolor: "#E0E7FF",
                                          borderColor: "#818CF8",
                                        },
                                      }}
                                    />
                                  </Tooltip>
                                </Box>
                              )}
                            </TableCell>
                            <TableCell align="right">
                              <Box sx={{ display: "flex", justifyContent: "flex-end", alignItems: "center", gap: 0.8 }}>
                                <Button
                                  size="small"
                                  variant="text"
                                  onClick={(e) => {
                                    e.preventDefault();
                                    e.stopPropagation();
                                    navigate(`/nodes/${encodeURIComponent(peerEnd.name)}?tab=networking`);
                                  }}
                                  href={`/nodes/${encodeURIComponent(peerEnd.name)}?tab=networking`}
                                  sx={{ fontSize: "0.75rem", p: 0.5 }}
                                >
                                  View Peer
                                </Button>
                                <Button
                                  size="small"
                                  variant="outlined"
                                  endIcon={<ChevronDown size={14} />}
                                  onClick={(e) => {
                                    setLinkMenuAnchor({
                                      el: e.currentTarget,
                                      link,
                                      isWireGuard: isWg,
                                      localKey,
                                      peerKey,
                                    });
                                  }}
                                  sx={{
                                    fontSize: "0.75rem",
                                    py: 0.3,
                                    px: 1,
                                    borderColor: "#CBD5E1",
                                    color: "#475569",
                                    textTransform: "none",
                                    "&:hover": { borderColor: "#94A3B8", bgcolor: "#F8FAFC" },
                                  }}
                                >
                                  More
                                </Button>
                              </Box>
                            </TableCell>
                          </TableRow>
                        );
                      })}
                    </TableBody>
                  </Table>
                </TableContainer>
              )}
            </Paper>

            {/* WireGuard Interfaces & Handshake Status */}
            {sortedWgInterfaces.length > 0 && (
              <Paper elevation={0} sx={{ p: 1, borderRadius: 1, bgcolor: "#FFFFFF", border: "1px solid #E2E8F0" }}>
                <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 1 }}>
                  <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#0F172A" }}>
                    WireGuard Kernel Interfaces Status
                  </Typography>
                  {!node?.is_external && !node?.is_client && (
                    <Button
                      size="small"
                      variant="outlined"
                      startIcon={<RotateCcw size={13} />}
                      onClick={handleRestartAllWg}
                      disabled={restartingWg}
                      sx={{ fontSize: "0.75rem", color: "#0284C7", borderColor: "#BAE6FD" }}
                    >
                      Restart WireGuard
                    </Button>
                  )}
                </Box>

                <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                  {sortedWgInterfaces.map((wg) => (
                    <Box key={wg.name} sx={{ p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                      <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 1 }}>
                        <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                          <Chip
                            label={wg.name}
                            size="small"
                            sx={{ fontWeight: 700, bgcolor: "#EEF2FF", color: "#4F46E5" }}
                          />
                          <Typography variant="caption" className="mono-font" sx={{ color: "#64748B" }}>
                            Listen Port: {wg.listen_port}
                          </Typography>
                        </Box>
                        <Typography variant="caption" className="mono-font" sx={{ color: "#64748B" }}>
                          Pubkey: {wg.public_key ? `${wg.public_key.substring(0, 14)}...` : "—"}
                        </Typography>
                      </Box>

                      {wg.peers && wg.peers.length > 0 && (
                        <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                          {wg.peers.map((p, pIdx) => (
                            <Box
                              key={pIdx}
                              sx={{
                                p: 1.2,
                                bgcolor: "#FFFFFF",
                                borderRadius: 1,
                                border: "1px solid #E2E8F0",
                                display: "flex",
                                justifyContent: "space-between",
                                alignItems: "center",
                                flexWrap: "wrap",
                                gap: 1,
                              }}
                            >
                              <Box>
                                <Typography
                                  variant="caption"
                                  className="mono-font"
                                  sx={{ fontWeight: 700, color: "#0F172A" }}
                                >
                                  Peer: {p.public_key ? `${p.public_key.substring(0, 16)}...` : "—"}
                                </Typography>
                                <Typography variant="caption" sx={{ color: "#64748B", display: "block" }}>
                                  Endpoint: {p.endpoint || "Roaming"}
                                </Typography>
                              </Box>
                              <Box sx={{ textAlign: "right" }}>
                                <Typography
                                  variant="caption"
                                  sx={{ color: "#059669", fontWeight: 600, display: "block" }}
                                >
                                  Rx: {formatBytes(p.transfer_rx_bytes)} • Tx: {formatBytes(p.transfer_tx_bytes)}
                                </Typography>
                                <Box
                                  sx={{
                                    display: "flex",
                                    alignItems: "center",
                                    justifyContent: "flex-end",
                                    gap: 0.8,
                                    mt: 0.4,
                                  }}
                                >
                                  {(() => {
                                    const hsRelative = getHandshakeRelativeLabel(p.latest_handshake);
                                    return (
                                      <Chip
                                        label={hsRelative.text}
                                        size="small"
                                        sx={{
                                          height: 18,
                                          fontSize: "0.65rem",
                                          fontWeight: 700,
                                          bgcolor: hsRelative.isHealthy ? "#ECFDF5" : "#FEF2F2",
                                          color: hsRelative.isHealthy ? "#059669" : "#DC2626",
                                          border: `1px solid ${hsRelative.isHealthy ? "#A7F3D0" : "#FECDD3"}`,
                                          px: 0.5,
                                        }}
                                      />
                                    );
                                  })()}
                                  <Typography variant="caption" sx={{ color: "#64748B" }}>
                                    Handshake: {p.latest_handshake || "None"}
                                  </Typography>
                                </Box>
                              </Box>
                            </Box>
                          ))}
                        </Box>
                      )}
                    </Box>
                  ))}
                </Box>
              </Paper>
            )}

            {/* Network Interfaces on Host */}
            {sortedHostInterfaces.length > 0 && (
              <Paper elevation={0} sx={{ p: 1, borderRadius: 1, bgcolor: "#FFFFFF", border: "1px solid #E2E8F0" }}>
                <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#0F172A", mb: 1 }}>
                  Host Physical & Virtual Interfaces ({sortedHostInterfaces.length})
                </Typography>
                <Grid container spacing={1.5}>
                  {sortedHostInterfaces.map((inf) => {
                    const isPrimary = ((inf.flags ?? 0) & 1) !== 0;
                    const isPhysical = ((inf.flags ?? 0) & 2) !== 0;

                    return (
                      <Grid size={{ xs: 12, sm: 6, md: 4 }} key={inf.name}>
                        <Box
                          sx={{
                            p: 1,
                            borderRadius: 1,
                            bgcolor: isPrimary ? "#EFF6FF" : "#F8FAFC",
                            border: "1px solid",
                            borderColor: isPrimary ? "#BFDBFE" : "#E2E8F0",
                          }}
                        >
                          <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 0.8 }}>
                            <Box sx={{ display: "flex", alignItems: "center", gap: 0.8 }}>
                              <Typography
                                variant="body2"
                                className="mono-font"
                                sx={{ fontWeight: 700, color: "#0F172A" }}
                              >
                                {inf.name}
                              </Typography>
                              {isPrimary && (
                                <Chip
                                  label="Primary"
                                  size="small"
                                  sx={{
                                    height: 16,
                                    fontSize: "0.6rem",
                                    bgcolor: "#DBEAFE",
                                    color: "#1D4ED8",
                                    fontWeight: 700,
                                  }}
                                />
                              )}
                              {isPhysical && (
                                <Chip
                                  label="Physical"
                                  size="small"
                                  sx={{
                                    height: 16,
                                    fontSize: "0.6rem",
                                    bgcolor: "#E0E7FF",
                                    color: "#4338CA",
                                    fontWeight: 600,
                                  }}
                                />
                              )}
                            </Box>
                            <Chip
                              label={inf.up ? "UP" : "DOWN"}
                              size="small"
                              sx={{
                                height: 18,
                                fontSize: "0.65rem",
                                fontWeight: 700,
                                bgcolor: inf.up ? "#ECFDF5" : "#FEF2F2",
                                color: inf.up ? "#059669" : "#E11D48",
                              }}
                            />
                          </Box>
                          <Box sx={{ display: "flex", flexDirection: "column", gap: 0.2 }}>
                            {inf.addresses?.map((addr, aIdx) => (
                              <Typography
                                key={aIdx}
                                variant="caption"
                                className="mono-font"
                                sx={{ color: "#64748B", fontSize: "0.7rem" }}
                              >
                                {addr}
                              </Typography>
                            ))}
                          </Box>
                        </Box>
                      </Grid>
                    );
                  })}
                </Grid>
              </Paper>
            )}
          </Box>
        )}

        {/* Tab 4: Routing & BIRD */}
        {currentTab === "routing" && node && !node.is_external && !node.is_client && (
          <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
            <Paper elevation={0} sx={{ p: 1, borderRadius: 1, bgcolor: "#FFFFFF", border: "1px solid #E2E8F0" }}>
              <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 1 }}>
                <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                  <Radio size={18} color="#4F46E5" />
                  <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#0F172A" }}>
                    BIRD Internet Routing Daemon
                  </Typography>
                </Box>
                <Box sx={{ display: "flex", gap: 1 }}>
                  <Button
                    size="small"
                    variant="outlined"
                    startIcon={<FileCode size={14} />}
                    onClick={handleOpenBirdConfig}
                    sx={{ fontSize: "0.78rem", color: "#4F46E5", borderColor: "#C7D2FE" }}
                  >
                    View Generated BIRD Config
                  </Button>
                  {!node.is_external && !node.is_client && (
                    <Button
                      size="small"
                      variant="outlined"
                      startIcon={<RotateCcw size={14} />}
                      onClick={handleRestartBird}
                      disabled={restartingBird}
                      sx={{ fontSize: "0.78rem", color: "#D97706", borderColor: "#FDE68A" }}
                    >
                      Restart BIRD
                    </Button>
                  )}
                </Box>
              </Box>

              <Grid container spacing={2}>
                <Grid size={{ xs: 12, sm: 3 }}>
                  <Box sx={{ p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                    <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                      Export Table
                    </Typography>
                    <Typography variant="h6" className="mono-font" sx={{ fontWeight: 700, color: "#0F172A", mt: 0.5 }}>
                      Table {node.table ?? 254}
                    </Typography>
                  </Box>
                </Grid>

                <Grid size={{ xs: 12, sm: 3 }}>
                  <Box sx={{ p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                    <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                      External Export Table
                    </Typography>
                    <Typography variant="h6" className="mono-font" sx={{ fontWeight: 700, color: "#7C3AED", mt: 0.5 }}>
                      {node.external_table ? `Table ${node.external_table}` : "None (uses main)"}
                    </Typography>
                  </Box>
                </Grid>

                <Grid size={{ xs: 12, sm: 3 }}>
                  <Box sx={{ p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                    <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                      Target Config Path
                    </Typography>
                    <Typography variant="h6" className="mono-font" sx={{ fontWeight: 700, color: "#0891B2", mt: 0.5 }}>
                      /etc/bird_easy42.conf
                    </Typography>
                  </Box>
                </Grid>

                <Grid size={{ xs: 12, sm: 3 }}>
                  <Box sx={{ p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                    <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                      FlapAlerted Peering
                    </Typography>
                    <Box sx={{ mt: 0.8 }}>
                      <Chip
                        label={node.enable_fa ? "Enabled" : "Disabled"}
                        size="small"
                        sx={{
                          fontWeight: 700,
                          fontSize: "0.75rem",
                          bgcolor: node.enable_fa ? "#EEF2FF" : "#F1F5F9",
                          color: node.enable_fa ? "#4F46E5" : "#64748B",
                          border: node.enable_fa ? "1px solid rgba(79, 70, 229, 0.25)" : "1px solid #E2E8F0",
                        }}
                      />
                    </Box>
                  </Box>
                </Grid>

                <Grid size={{ xs: 12, sm: 3 }}>
                  <Box sx={{ p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                    <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                      Manage /etc/hosts
                    </Typography>
                    <Box sx={{ mt: 0.8, display: "flex", alignItems: "center", gap: 0.8, flexWrap: "wrap" }}>
                      <Chip
                        label={node.update_hosts ? "Enabled" : "Disabled"}
                        size="small"
                        sx={{
                          fontWeight: 700,
                          fontSize: "0.75rem",
                          bgcolor: node.update_hosts ? "#EEF2FF" : "#F1F5F9",
                          color: node.update_hosts ? "#4F46E5" : "#64748B",
                          border: node.update_hosts ? "1px solid rgba(79, 70, 229, 0.25)" : "1px solid #E2E8F0",
                        }}
                      />
                      {node.extra_hosts && (
                        <Chip
                          label="Custom Extra Hosts"
                          size="small"
                          sx={{
                            fontWeight: 600,
                            fontSize: "0.7rem",
                            bgcolor: "#F0FDF4",
                            color: "#16A34A",
                            border: "1px solid rgba(22, 163, 74, 0.25)",
                          }}
                        />
                      )}
                    </Box>
                  </Box>
                </Grid>

                <Grid size={{ xs: 12, sm: 3 }}>
                  <Box
                    sx={{
                      p: 1,
                      bgcolor: node.route_reflector ? "#EEF2FF" : "#F8FAFC",
                      borderRadius: 1,
                      border: node.route_reflector ? "1px solid #C7D2FE" : "1px solid #E2E8F0",
                    }}
                  >
                    <Typography
                      variant="caption"
                      sx={{ color: node.route_reflector ? "#312E81" : "#64748B", fontWeight: 600 }}
                    >
                      BGP Route Reflector
                    </Typography>
                    <Box sx={{ mt: 0.8 }}>
                      <Chip
                        label={node.route_reflector ? "Enabled (rr client)" : "Disabled"}
                        size="small"
                        sx={{
                          fontWeight: 700,
                          fontSize: "0.75rem",
                          bgcolor: node.route_reflector ? "#4F46E5" : "#F1F5F9",
                          color: node.route_reflector ? "#FFFFFF" : "#64748B",
                          border: node.route_reflector ? "none" : "1px solid #E2E8F0",
                        }}
                      />
                    </Box>
                  </Box>
                </Grid>

                <Grid size={{ xs: 12, sm: 3 }}>
                  <Box
                    sx={{
                      p: 1,
                      bgcolor: node.enable_dynamic_bird_config ? "#F0FDFA" : "#F8FAFC",
                      borderRadius: 1,
                      border: node.enable_dynamic_bird_config ? "1px solid #99F6E4" : "1px solid #E2E8F0",
                    }}
                  >
                    <Typography
                      variant="caption"
                      sx={{ color: node.enable_dynamic_bird_config ? "#0F766E" : "#64748B", fontWeight: 600 }}
                    >
                      Dynamic BIRD Config
                    </Typography>
                    <Box sx={{ mt: 0.8 }}>
                      <Chip
                        label={node.enable_dynamic_bird_config ? "Enabled" : "Disabled"}
                        size="small"
                        sx={{
                          fontWeight: 700,
                          fontSize: "0.75rem",
                          bgcolor: node.enable_dynamic_bird_config ? "#0D9488" : "#F1F5F9",
                          color: node.enable_dynamic_bird_config ? "#FFFFFF" : "#64748B",
                          border: node.enable_dynamic_bird_config ? "none" : "1px solid #E2E8F0",
                        }}
                      />
                    </Box>
                  </Box>
                </Grid>
              </Grid>

              {/* Node Extra Hosts */}
              {node.extra_hosts && (
                <Box sx={{ mt: 3, p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                  <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 1 }}>
                    <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                      <Typography variant="caption" sx={{ color: "#475569", fontWeight: 700 }}>
                        EXTRA HOSTS (/etc/hosts)
                      </Typography>
                      <Chip
                        label="Node Scope"
                        size="small"
                        sx={{
                          height: 18,
                          fontSize: "0.65rem",
                          fontWeight: 600,
                          bgcolor: "#EEF2FF",
                          color: "#4F46E5",
                        }}
                      />
                    </Box>
                    <Tooltip title={copiedKey === "node_extra_hosts" ? "Copied!" : "Copy Records"}>
                      <IconButton
                        size="small"
                        onClick={() => handleCopy("node_extra_hosts", node.extra_hosts!)}
                        sx={{ p: 0.3, color: "#64748B" }}
                      >
                        {copiedKey === "node_extra_hosts" ? <Check size={14} color="#059669" /> : <Copy size={14} />}
                      </IconButton>
                    </Tooltip>
                  </Box>
                  <Box
                    component="pre"
                    sx={{
                      m: 0,
                      p: 1,
                      borderRadius: 1,
                      bgcolor: "#0F172A",
                      color: "#38BDF8",
                      fontSize: "0.75rem",
                      fontFamily: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace",
                      overflowX: "auto",
                      maxHeight: 180,
                    }}
                  >
                    {node.extra_hosts}
                  </Box>
                </Box>
              )}

              {/* Kernel Route Imports */}
              <Box sx={{ mt: 3 }}>
                <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 700, display: "block", mb: 1 }}>
                  KERNEL ROUTE IMPORTS ({node.routes?.length || 0})
                </Typography>
                {node.routes && node.routes.length > 0 ? (
                  <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                    {node.routes.map((rule, idx) => (
                      <Box
                        key={idx}
                        sx={{
                          p: 1,
                          borderRadius: 1,
                          bgcolor: "#F8FAFC",
                          border: "1px solid #E2E8F0",
                          display: "flex",
                          alignItems: "center",
                          justifyContent: "space-between",
                        }}
                      >
                        <Chip
                          label={`Table ${rule.table}`}
                          size="small"
                          sx={{ fontWeight: 700, bgcolor: "#EEF2FF", color: "#4F46E5" }}
                        />
                        <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.5 }}>
                          {rule.prefixes?.map((p) => (
                            <Chip
                              key={p}
                              label={p}
                              size="small"
                              variant="outlined"
                              className="mono-font"
                              sx={{ height: 22, fontSize: "0.7rem" }}
                            />
                          ))}
                        </Box>
                      </Box>
                    ))}
                  </Box>
                ) : (
                  <Typography variant="caption" sx={{ color: "#94A3B8", fontStyle: "italic" }}>
                    No kernel table imports configured for this node.
                  </Typography>
                )}
              </Box>

              {/* Static routes */}
              <Box sx={{ mt: 3 }}>
                <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 700, display: "block", mb: 1 }}>
                  STATIC ROUTES ({node.static_routes?.length || 0})
                </Typography>
                {node.static_routes && node.static_routes.length > 0 ? (
                  <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.8 }}>
                    {node.static_routes.map((sr) => (
                      <Chip
                        key={sr}
                        label={sr}
                        size="small"
                        className="mono-font"
                        sx={{ bgcolor: "#EDE9FE", color: "#6D28D9", fontWeight: 600 }}
                      />
                    ))}
                  </Box>
                ) : (
                  <Typography variant="caption" sx={{ color: "#94A3B8", fontStyle: "italic" }}>
                    No static routes configured.
                  </Typography>
                )}
              </Box>
            </Paper>
          </Box>
        )}

        {/* Tab 5: Firewall & Security */}
        {currentTab === "firewall" && node && !node.is_external && !node.is_client && (
          <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
            <Paper elevation={0} sx={{ p: 1, borderRadius: 1, bgcolor: "#FFFFFF", border: "1px solid #E2E8F0" }}>
              <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 1 }}>
                <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                  <Shield size={18} color="#E11D48" />
                  <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#0F172A" }}>
                    Nftables Firewall & NAT Engine
                  </Typography>
                </Box>
                <Button
                  size="small"
                  variant="outlined"
                  startIcon={<FileCode size={14} />}
                  onClick={handleOpenNftablesConfig}
                  sx={{ fontSize: "0.78rem", color: "#E11D48", borderColor: "#FECDD3" }}
                >
                  View Nftables Rules
                </Button>
              </Box>

              <Grid container spacing={2}>
                <Grid size={{ xs: 12, sm: 6 }}>
                  <Box sx={{ p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                    <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                      Target Rules File
                    </Typography>
                    <Typography variant="h6" className="mono-font" sx={{ fontWeight: 700, color: "#0F172A", mt: 0.5 }}>
                      /etc/easy42.nft
                    </Typography>
                  </Box>
                </Grid>

                <Grid size={{ xs: 12, sm: 6 }}>
                  <Box sx={{ p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                    <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                      Firewall Backend Status
                    </Typography>
                    <Typography variant="h6" sx={{ fontWeight: 700, color: "#059669", mt: 0.5 }}>
                      Active (nftables Linux kernel)
                    </Typography>
                  </Box>
                </Grid>
              </Grid>

              {/* Entrypoints & NAT summary */}
              <Box sx={{ mt: 3 }}>
                <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 700, display: "block", mb: 1 }}>
                  PORT FORWARDING & NAT ENTRYPOINTS ({node.entrypoints?.length || 0})
                </Typography>
                {node.entrypoints && node.entrypoints.length > 0 ? (
                  <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                    {node.entrypoints.map((ep, idx) => (
                      <Box
                        key={idx}
                        sx={{
                          p: 1,
                          borderRadius: 1,
                          bgcolor: "#F8FAFC",
                          border: "1px solid #E2E8F0",
                          display: "flex",
                          justifyContent: "space-between",
                          alignItems: "center",
                          flexWrap: "wrap",
                          gap: 1,
                        }}
                      >
                        <Typography variant="body2" className="mono-font" sx={{ fontWeight: 700, color: "#0891B2" }}>
                          {ep.ip || (node.is_external ? "No endpoint" : "Outbound SNAT (Strict)")}
                        </Typography>
                        <Box sx={{ display: "flex", gap: 0.8, alignItems: "center" }}>
                          {ep.ports?.map((p, pIdx) => (
                            <Chip
                              key={pIdx}
                              label={`Port ${p.range || p.external_port || p.port}`}
                              size="small"
                              sx={{ height: 20, fontSize: "0.68rem" }}
                            />
                          ))}
                          {ep.mtu && (
                            <Chip label={`MTU ${ep.mtu}`} size="small" sx={{ height: 20, fontSize: "0.68rem" }} />
                          )}
                          <Chip
                            label={ep.tags?.join(", ") || "default"}
                            size="small"
                            sx={{ height: 20, fontSize: "0.68rem", bgcolor: "#EEF2FF", color: "#4F46E5" }}
                          />
                        </Box>
                      </Box>
                    ))}
                  </Box>
                ) : (
                  <Typography variant="caption" sx={{ color: "#94A3B8", fontStyle: "italic" }}>
                    No external entrypoints or port redirects configured.
                  </Typography>
                )}
              </Box>
            </Paper>
          </Box>
        )}

        {/* Tab 6: Agent Management */}
        {currentTab === "agent" && node && !node.is_external && !node.is_client && (
          <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
            {/* Status Hero Card */}
            <Paper
              elevation={0}
              sx={{
                p: 1,
                borderRadius: 1,
                bgcolor: "#FFFFFF",
                border: "1px solid #E2E8F0",
                display: "flex",
                flexDirection: "column",
                gap: 1,
              }}
            >
              <Box
                sx={{
                  display: "flex",
                  justifyContent: "space-between",
                  alignItems: "center",
                  flexWrap: "wrap",
                  gap: 1,
                }}
              >
                <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                  <Box
                    sx={{
                      p: 1.2,
                      borderRadius: 1,
                      bgcolor: agentInstalled && isOnline ? "#ECFDF5" : agentInstalled ? "#FEF3C7" : "#F1F5F9",
                      color: agentInstalled && isOnline ? "#059669" : agentInstalled ? "#D97706" : "#64748B",
                      display: "flex",
                      alignItems: "center",
                      justifyContent: "center",
                    }}
                  >
                    <Zap size={22} />
                  </Box>
                  <Box>
                    <Typography variant="h6" sx={{ fontWeight: 700, color: "#0F172A", lineHeight: 1.2 }}>
                      Node Agent Management
                    </Typography>
                    <Typography variant="body2" sx={{ color: "#64748B", mt: 0.2 }}>
                      Lightweight background daemon for zero-touch interface sync, real-time telemetry & execution
                    </Typography>
                  </Box>
                </Box>

                <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                  {agentInstalled && (
                    <Chip
                      size="small"
                      icon={
                        <Box
                          sx={{
                            width: 8,
                            height: 8,
                            borderRadius: "50%",
                            bgcolor: isOnline ? "#10B981" : "#EF4444",
                            boxShadow: isOnline ? "0 0 8px #10B981" : "none",
                            mr: -0.5,
                          }}
                        />
                      }
                      label={isOnline ? "Online & Connected" : "Disconnected"}
                      sx={{
                        fontWeight: 700,
                        fontSize: "0.8rem",
                        bgcolor: isOnline ? "#ECFDF5" : "#FEF2F2",
                        color: isOnline ? "#059669" : "#DC2626",
                        border: "1px solid",
                        borderColor: isOnline ? "#A7F3D0" : "#FECDD3",
                      }}
                    />
                  )}
                  {remoteIp && (
                    <Tooltip title={copiedKey === "agent_tab_remote_ip" ? "Copied!" : "Click to copy Live Agent IP"}>
                      <Chip
                        size="small"
                        onClick={() => handleCopy("agent_tab_remote_ip", remoteIp)}
                        label={`IP: ${remoteIp}`}
                        className="mono-font"
                        sx={{
                          fontWeight: 700,
                          fontSize: "0.78rem",
                          bgcolor: "#F0FDFA",
                          color: "#0F766E",
                          border: "1px solid #99F6E4",
                          cursor: "pointer",
                        }}
                      />
                    </Tooltip>
                  )}
                  <Chip
                    size="small"
                    label={agentInstalled ? "Agent Installed" : "Not Installed (SSH Mode)"}
                    sx={{
                      fontWeight: 700,
                      fontSize: "0.8rem",
                      bgcolor: agentInstalled ? "#EEF2FF" : "#F8FAFC",
                      color: agentInstalled ? "#4F46E5" : "#64748B",
                      border: "1px solid",
                      borderColor: agentInstalled ? "#C7D2FE" : "#E2E8F0",
                    }}
                  />
                </Box>
              </Box>

              <Divider />

              {/* Status Details Grid */}
              <Grid container spacing={2}>
                <Grid size={{ xs: 12, sm: 6, md: 3 }}>
                  <Box sx={{ p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                    <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                      Installation Status
                    </Typography>
                    <Typography
                      variant="body1"
                      sx={{ fontWeight: 700, color: agentInstalled ? "#059669" : "#64748B", mt: 0.5 }}
                    >
                      {agentInstalled ? "Installed & Configured" : "Not Installed"}
                    </Typography>
                  </Box>
                </Grid>

                <Grid size={{ xs: 12, sm: 6, md: 3 }}>
                  <Box sx={{ p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                    <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                      Agent Version
                    </Typography>
                    <Box sx={{ display: "flex", alignItems: "center", gap: 0.8, mt: 0.5 }}>
                      <Typography variant="body1" className="mono-font" sx={{ fontWeight: 700, color: "#0F172A" }}>
                        {currentAgentVer ? `v${currentAgentVer.replace(/^[vV]/, "")}` : "Not Reported"}
                      </Typography>
                      {isOutdated && (
                        <Tooltip
                          title={`Agent v${currentAgentVer?.replace(/^[vV]/, "")} is outdated. Latest version is v${serverAgentVersion?.replace(/^[vV]/, "")}`}
                        >
                          <Chip
                            label="Outdated"
                            size="small"
                            sx={{
                              height: 20,
                              fontSize: "0.68rem",
                              fontWeight: 700,
                              bgcolor: "#FEF3C7",
                              color: "#B45309",
                              border: "1px solid #FCD34D",
                              px: 0,
                              "& .MuiChip-label": { px: 0.6 },
                            }}
                          />
                        </Tooltip>
                      )}
                    </Box>
                  </Box>
                </Grid>

                <Grid size={{ xs: 12, sm: 6, md: 3 }}>
                  <Box sx={{ p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                    <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                      Operating Mode
                    </Typography>
                    <Typography variant="body1" sx={{ fontWeight: 700, color: "#4F46E5", mt: 0.5 }}>
                      {isAgentMode ? "Agent (WebSocket)" : "SSH Standard"}
                    </Typography>
                  </Box>
                </Grid>

                <Grid size={{ xs: 12, sm: 6, md: 3 }}>
                  <Box sx={{ p: 1, bgcolor: "#F8FAFC", borderRadius: 1, border: "1px solid #E2E8F0" }}>
                    <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                      Last Communication
                    </Typography>
                    <Typography variant="body2" sx={{ fontWeight: 600, color: "#0F172A", mt: 0.5 }}>
                      {live?.last_seen || status?.last_seen || node.agent_last_seen
                        ? new Date((live?.last_seen || status?.last_seen || node.agent_last_seen)!).toISOString()
                        : "Never"}
                    </Typography>
                  </Box>
                </Grid>
              </Grid>
            </Paper>

            {/* Install / Re-install Shell Snippet Card */}
            <Paper elevation={0} sx={{ p: 1, borderRadius: 1, bgcolor: "#FFFFFF", border: "1px solid #E2E8F0" }}>
              <Box
                sx={{
                  display: "flex",
                  justifyContent: "space-between",
                  alignItems: "center",
                  mb: 1,
                  flexWrap: "wrap",
                  gap: 1,
                }}
              >
                <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                  <Terminal size={18} color="#4F46E5" />
                  <Typography variant="subtitle1" sx={{ fontWeight: 700, color: "#0F172A" }}>
                    Install / Re-install Agent via Curl
                  </Typography>
                </Box>
                <Button
                  size="small"
                  variant="outlined"
                  startIcon={generatingToken ? <CircularProgress size={14} /> : <RotateCcw size={14} />}
                  onClick={handleRotateAgentToken}
                  disabled={generatingToken}
                  sx={{ fontSize: "0.78rem", textTransform: "none", color: "#4F46E5", borderColor: "#C7D2FE" }}
                >
                  {generatingToken
                    ? currentToken
                      ? "Rotating..."
                      : "Generating..."
                    : currentToken
                      ? "Rotate Token"
                      : "Generate Token"}
                </Button>
              </Box>

              <Typography variant="body2" sx={{ color: "#64748B", mb: 1 }}>
                Run the command below directly on the node via console or SSH. The installer script detects the CPU
                architecture (<code>x86_64</code>, <code>aarch64</code>, <code>armv7</code>, <code>mipsel</code>) and
                system service manager (<code>systemd</code>, <code>openrc</code>, <code>procd</code>) automatically.
              </Typography>

              {/* Overwrite config & Disable apps options */}
              <Box
                sx={{
                  mb: 1,
                  p: 1,
                  bgcolor: "#F8FAFC",
                  borderRadius: 1,
                  border: "1px solid #E2E8F0",
                  display: "flex",
                  flexDirection: "column",
                  gap: 1,
                }}
              >
                <FormControlLabel
                  control={
                    <Checkbox
                      checked={overwriteConfig}
                      onChange={(e) => setOverwriteConfig(e.target.checked)}
                      sx={{
                        color: "#94A3B8",
                        "&.Mui-checked": {
                          color: "#4F46E5",
                        },
                      }}
                    />
                  }
                  label={
                    <Box>
                      <Typography variant="body2" sx={{ fontWeight: 600, color: "#0F172A" }}>
                        Overwrite existing agent config
                      </Typography>
                      <Typography variant="caption" sx={{ color: "#64748B" }}>
                        When unchecked (default), existing <code>/etc/easy42/agent.json</code> on the node is preserved.
                      </Typography>
                    </Box>
                  }
                />
                <FormControlLabel
                  control={
                    <Checkbox
                      checked={disableApps}
                      onChange={(e) => setDisableApps(e.target.checked)}
                      sx={{
                        color: "#94A3B8",
                        "&.Mui-checked": {
                          color: "#4F46E5",
                        },
                      }}
                    />
                  }
                  label={
                    <Box>
                      <Typography variant="body2" sx={{ fontWeight: 600, color: "#0F172A" }}>
                        Disable Apps
                      </Typography>
                      <Typography variant="caption" sx={{ color: "#64748B" }}>
                        When checked, configures <code>disable_apps: true</code> on the node so the agent refuses app
                        deployments and server skips syncing apps to it.
                      </Typography>
                    </Box>
                  }
                />
                {(preSyncParam || postSyncParam) && (
                  <Box
                    sx={{
                      pt: 1,
                      mt: 0.5,
                      borderTop: "1px dashed #CBD5E1",
                      display: "flex",
                      flexDirection: "column",
                      gap: 0.5,
                    }}
                  >
                    {preSyncParam && (
                      <Typography variant="caption" sx={{ color: "#334155" }}>
                        <strong>Pre-sync hook</strong> (from Note): <code>{preSyncParam}</code>
                      </Typography>
                    )}
                    {postSyncParam && (
                      <Typography variant="caption" sx={{ color: "#334155" }}>
                        <strong>Post-sync hook</strong> (from Note): <code>{postSyncParam}</code>
                      </Typography>
                    )}
                  </Box>
                )}
              </Box>

              {/* Code Snippet Box */}
              <Box
                sx={{
                  p: 1,
                  borderRadius: 1,
                  bgcolor: "#0F172A",
                  color: "#F8FAFC",
                  border: "1px solid #1E293B",
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "space-between",
                  gap: 1,
                  flexWrap: { xs: "wrap", md: "nowrap" },
                }}
              >
                <Box
                  component="code"
                  className="mono-font"
                  sx={{
                    wordBreak: "break-all",
                    whiteSpace: "pre-wrap",
                    color: "#38BDF8",
                    fontSize: "0.85rem",
                    flex: 1,
                  }}
                >
                  {installSnippet}
                </Box>
                <Tooltip title={copiedKey === "agent_install" ? "Copied!" : "Copy Command"}>
                  <Button
                    size="small"
                    variant="contained"
                    startIcon={copiedKey === "agent_install" ? <Check size={14} /> : <Copy size={14} />}
                    onClick={() => handleCopy("agent_install", installSnippet)}
                    sx={{
                      flexShrink: 0,
                      bgcolor: copiedKey === "agent_install" ? "#059669" : "#4F46E5",
                      "&:hover": {
                        bgcolor: copiedKey === "agent_install" ? "#047857" : "#4338CA",
                      },
                      fontSize: "0.78rem",
                      textTransform: "none",
                      fontWeight: 600,
                    }}
                  >
                    {copiedKey === "agent_install" ? "Copied" : "Copy Command"}
                  </Button>
                </Tooltip>
              </Box>
            </Paper>

            {/* Uninstall Card */}
            <Paper
              elevation={0}
              sx={{
                p: 1,
                borderRadius: 1,
                bgcolor: "#FFFFFF",
                border: "1px solid #FEE2E2",
                display: "flex",
                flexDirection: "column",
                gap: 1,
              }}
            >
              <Box
                sx={{
                  display: "flex",
                  justifyContent: "space-between",
                  alignItems: "center",
                  flexWrap: "wrap",
                  gap: 1,
                }}
              >
                <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                  <Trash2 size={18} color="#DC2626" />
                  <Typography variant="subtitle1" sx={{ fontWeight: 700, color: "#991B1B" }}>
                    Uninstall Agent
                  </Typography>
                </Box>
                <Button
                  size="small"
                  variant="outlined"
                  color="error"
                  startIcon={<Trash2 size={15} />}
                  onClick={() => setUninstallModalOpen(true)}
                  sx={{
                    fontWeight: 600,
                    textTransform: "none",
                    borderColor: "#FCA5A5",
                    color: "#DC2626",
                    "&:hover": {
                      borderColor: "#DC2626",
                      bgcolor: "#FEF2F2",
                    },
                  }}
                >
                  Uninstall agent
                </Button>
              </Box>

              <Typography variant="body2" sx={{ color: "#64748B" }}>
                Uninstalling removes the node's agent credentials and records from the Easy42 backend and resets the
                node mode to standard SSH. Easy42 will also attempt to SSH to the node in the background (best effort)
                to stop the agent service, delete init units, and remove <code>/usr/local/bin/easy42-agent</code> and{" "}
                <code>/etc/easy42/agent.json</code>.
              </Typography>
            </Paper>
          </Box>
        )}

        {/* Tab: Workload Apps */}
        {currentTab === "apps" && node && !node.is_external && !node.is_client && <NodeAppsTab nodeName={node.name} />}

        {/* Tab: Scripts */}
        {currentTab === "scripts" && node && !node.is_external && !node.is_client && (
          <NodeScriptsTab nodeName={node.name} />
        )}

        {/* Tab 7: Cron Tasks */}
        {currentTab === "cron_tasks" && node && !node.is_external && !node.is_client && (
          <NodeCronTasksTab nodeName={node.name} />
        )}
      </Box>

      {/* BIRD Config Dialog */}
      <Dialog open={viewingBird} onClose={() => setViewingBird(false)} maxWidth="md" fullWidth>
        <DialogTitle
          sx={{
            display: "flex",
            justifyContent: "space-between",
            alignItems: "center",
            borderBottom: "1px solid #E2E8F0",
          }}
        >
          <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
            <FileCode size={20} color="#4F46E5" />
            <Typography variant="h6" sx={{ fontWeight: 700 }}>
              BIRD Configuration: {node?.name}
            </Typography>
          </Box>
          <IconButton size="small" onClick={() => setViewingBird(false)}>
            <X size={18} />
          </IconButton>
        </DialogTitle>
        <DialogContent sx={{ pt: 1 }}>
          <Alert severity="info" sx={{ mb: 1, borderRadius: 2 }}>
            Deployed to <code>/etc/bird_easy42.conf</code>. Ensure your main BIRD config includes:
            <Box
              component="pre"
              sx={{
                m: 0.5,
                p: 0.8,
                bgcolor: "#EEF2FF",
                color: "#4338CA",
                borderRadius: 1,
                fontFamily: "monospace",
                fontSize: "0.75rem",
              }}
            >
              include "/etc/bird_easy42.conf";
            </Box>
          </Alert>
          {loadingBird ? (
            <Box sx={{ display: "flex", justifyContent: "center", py: 8 }}>
              <CircularProgress size={32} />
            </Box>
          ) : (
            <Box
              component="pre"
              className="mono-font"
              sx={{
                p: 1,
                borderRadius: 1,
                bgcolor: "#0F172A",
                color: "#38BDF8",
                fontSize: "0.8rem",
                maxHeight: "55vh",
                overflow: "auto",
              }}
            >
              {birdConfig || "# No config available"}
            </Box>
          )}
        </DialogContent>
        <DialogActions sx={{ px: 3, py: 1, borderTop: "1px solid #E2E8F0", bgcolor: "#F8FAFC" }}>
          <Button
            size="small"
            variant="outlined"
            onClick={() => {
              if (birdConfig) navigator.clipboard.writeText(birdConfig);
            }}
            disabled={!birdConfig || loadingBird}
          >
            Copy Config
          </Button>
          <Button size="small" variant="contained" onClick={() => setViewingBird(false)}>
            Close
          </Button>
        </DialogActions>
      </Dialog>

      {/* Nftables Config Dialog */}
      <Dialog open={viewingNftables} onClose={() => setViewingNftables(false)} maxWidth="md" fullWidth>
        <DialogTitle
          sx={{
            display: "flex",
            justifyContent: "space-between",
            alignItems: "center",
            borderBottom: "1px solid #E2E8F0",
          }}
        >
          <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
            <Shield size={20} color="#E11D48" />
            <Typography variant="h6" sx={{ fontWeight: 700 }}>
              Nftables Firewall Rules: {node?.name}
            </Typography>
          </Box>
          <IconButton size="small" onClick={() => setViewingNftables(false)}>
            <X size={18} />
          </IconButton>
        </DialogTitle>
        <DialogContent sx={{ pt: 1 }}>
          <Alert severity="info" sx={{ mb: 1, borderRadius: 2 }}>
            Deployed to <code>/etc/easy42.nft</code> during sync. Executed via <code>nft -f /etc/easy42.nft</code>.
          </Alert>
          {loadingNftables ? (
            <Box sx={{ display: "flex", justifyContent: "center", py: 8 }}>
              <CircularProgress size={32} />
            </Box>
          ) : (
            <Box
              component="pre"
              className="mono-font"
              sx={{
                p: 1,
                borderRadius: 1,
                bgcolor: "#0F172A",
                color: "#F43F5E",
                fontSize: "0.8rem",
                maxHeight: "55vh",
                overflow: "auto",
              }}
            >
              {nftablesConfig || "# No config available"}
            </Box>
          )}
        </DialogContent>
        <DialogActions sx={{ px: 3, py: 1, borderTop: "1px solid #E2E8F0", bgcolor: "#F8FAFC" }}>
          <Button
            size="small"
            variant="outlined"
            onClick={() => {
              if (nftablesConfig) navigator.clipboard.writeText(nftablesConfig);
            }}
            disabled={!nftablesConfig || loadingNftables}
          >
            Copy Config
          </Button>
          <Button size="small" variant="contained" onClick={() => setViewingNftables(false)}>
            Close
          </Button>
        </DialogActions>
      </Dialog>

      {/* Uninstall Agent Dialog */}
      <Dialog
        open={uninstallModalOpen}
        onClose={() => !uninstallingAgent && setUninstallModalOpen(false)}
        maxWidth="md"
        fullWidth
      >
        <DialogTitle
          sx={{
            display: "flex",
            alignItems: "center",
            gap: 1,
            borderBottom: "1px solid #E2E8F0",
          }}
        >
          <Trash2 size={20} color="#DC2626" />
          <Typography variant="h6" sx={{ fontWeight: 700, color: "#991B1B" }}>
            Uninstall Agent: {node?.name}
          </Typography>
        </DialogTitle>
        <DialogContent sx={{ pt: 1 }}>
          <Alert severity="warning" sx={{ mb: 1, borderRadius: 2 }}>
            This will immediately remove the agent token and mode records for <strong>{node?.name}</strong> from Easy42.
            If SSH is configured on this node, Easy42 will also execute a background best-effort cleanup to stop the
            service and remove agent files.
          </Alert>
          <Typography variant="body2" sx={{ color: "#475569" }}>
            Are you sure you want to uninstall the agent from this node?
          </Typography>
        </DialogContent>
        <DialogActions sx={{ px: 3, py: 1, borderTop: "1px solid #E2E8F0", bgcolor: "#F8FAFC" }}>
          <Button
            size="small"
            variant="outlined"
            onClick={() => setUninstallModalOpen(false)}
            disabled={uninstallingAgent}
          >
            Cancel
          </Button>
          <Button
            size="small"
            variant="contained"
            color="error"
            onClick={handleUninstallAgent}
            disabled={uninstallingAgent}
            startIcon={uninstallingAgent ? <CircularProgress size={14} color="inherit" /> : <Trash2 size={14} />}
          >
            {uninstallingAgent ? "Uninstalling..." : "Uninstall Agent"}
          </Button>
        </DialogActions>
      </Dialog>

      {/* Link Actions Dropdown Menu */}
      <Menu
        anchorEl={linkMenuAnchor?.el}
        open={Boolean(linkMenuAnchor)}
        onClose={() => setLinkMenuAnchor(null)}
        slotProps={{ paper: {
          sx: {
            borderRadius: 1,
            boxShadow: "0 10px 25px -5px rgba(0, 0, 0, 0.1), 0 8px 10px -6px rgba(0, 0, 0, 0.1)",
            border: "1px solid #E2E8F0",
            minWidth: 200,
          },
        } }}
      >
        <MenuItem
          onClick={() => {
            if (linkMenuAnchor) {
              setLinkToEdit(linkMenuAnchor.link);
              setAddLinkOpen(true);
            }
            setLinkMenuAnchor(null);
          }}
          sx={{ fontSize: "0.85rem", gap: 1.2, py: 1 }}
        >
          <Edit2 size={15} color="#4F46E5" />
          Edit Link
        </MenuItem>

        {linkMenuAnchor?.isWireGuard && (
          <MenuItem
            onClick={() => {
              if (linkMenuAnchor?.localKey) {
                navigator.clipboard.writeText(linkMenuAnchor.localKey);
                setStateToast({ message: "Copied local WireGuard public key to clipboard", severity: "success" });
              } else {
                setStateToast({ message: "No local WireGuard public key available", severity: "warning" });
              }
              setLinkMenuAnchor(null);
            }}
            sx={{ fontSize: "0.85rem", gap: 1.2, py: 1 }}
          >
            <Key size={15} color="#0891B2" />
            Copy Local wg public key
          </MenuItem>
        )}

        <MenuItem
          onClick={() => {
            if (linkMenuAnchor?.peerKey) {
              navigator.clipboard.writeText(linkMenuAnchor.peerKey);
              setStateToast({ message: "Copied peer WireGuard public key to clipboard", severity: "success" });
            } else {
              setStateToast({ message: "No peer WireGuard public key available", severity: "warning" });
            }
            setLinkMenuAnchor(null);
          }}
          sx={{ fontSize: "0.85rem", gap: 1.2, py: 1 }}
        >
          <Key size={15} color="#64748B" />
          Copy Peer wg public key
        </MenuItem>

        {linkMenuAnchor?.isWireGuard && (
          <>
            <Divider sx={{ my: 0.5 }} />
            <MenuItem
              id="menu-reveal-psk"
              onClick={() => {
                if (linkMenuAnchor) {
                  setLinkKeyModalLink(linkMenuAnchor.link);
                  setLinkKeyModalMode("reveal_psk");
                  setLinkKeyModalNode(undefined);
                  setLinkKeyModalOpen(true);
                }
                setLinkMenuAnchor(null);
              }}
              sx={{ fontSize: "0.85rem", gap: 1.2, py: 1 }}
            >
              <Shield size={15} color="#4F46E5" />
              Reveal WireGuard PSK
            </MenuItem>
            <MenuItem
              id="menu-reset-psk"
              onClick={() => {
                if (linkMenuAnchor) {
                  setLinkKeyModalLink(linkMenuAnchor.link);
                  setLinkKeyModalMode("reset_psk");
                  setLinkKeyModalNode(undefined);
                  setLinkKeyModalOpen(true);
                }
                setLinkMenuAnchor(null);
              }}
              sx={{ fontSize: "0.85rem", gap: 1.2, py: 1 }}
            >
              <RefreshCw size={15} color="#D97706" />
              Reset WireGuard PSK
            </MenuItem>

            {!node?.is_external && !node?.is_client && (
              <>
                <Divider sx={{ my: 0.5 }} />
                <MenuItem
                  id="menu-reveal-privkey"
                  onClick={() => {
                    if (linkMenuAnchor) {
                      setLinkKeyModalLink(linkMenuAnchor.link);
                      setLinkKeyModalMode("reveal_private_key");
                      setLinkKeyModalNode(nodeName);
                      setLinkKeyModalOpen(true);
                    }
                    setLinkMenuAnchor(null);
                  }}
                  sx={{ fontSize: "0.85rem", gap: 1.2, py: 1 }}
                >
                  <Key size={15} color="#4F46E5" />
                  Reveal Local Private Key
                </MenuItem>
                <MenuItem
                  id="menu-reset-privkey"
                  onClick={() => {
                    if (linkMenuAnchor) {
                      setLinkKeyModalLink(linkMenuAnchor.link);
                      setLinkKeyModalMode("reset_private_key");
                      setLinkKeyModalNode(nodeName);
                      setLinkKeyModalOpen(true);
                    }
                    setLinkMenuAnchor(null);
                  }}
                  sx={{ fontSize: "0.85rem", gap: 1.2, py: 1 }}
                >
                  <RefreshCw size={15} color="#D97706" />
                  Reset Local Private Key
                </MenuItem>
              </>
            )}
          </>
        )}
      </Menu>

      {/* View Network Policy Modal */}
      <ViewNetworkPolicyModal
        open={viewPolicyModalOpen}
        onClose={() => setViewPolicyModalOpen(false)}
        policy={policyToView}
      />

      {/* Link Key Action Modal */}
      <LinkKeyActionModal
        open={linkKeyModalOpen}
        onClose={() => setLinkKeyModalOpen(false)}
        mode={linkKeyModalMode}
        link={linkKeyModalLink}
        nodeName={linkKeyModalNode}
        onSuccess={() => {
          loadData();
        }}
      />
    </Box>
  );
};
