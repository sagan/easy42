import React, { useState, useMemo, useEffect, useCallback } from "react";
import {
  Box,
  Typography,
  Paper,
  Grid,
  TextField,
  InputAdornment,
  Chip,
  IconButton,
  Button,
  ToggleButtonGroup,
  ToggleButton,
  LinearProgress,
  Tooltip,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  TableSortLabel,
  Select,
  MenuItem,
  FormControl,
  FormControlLabel,
  Checkbox,
} from "@mui/material";
import {
  Server,
  Search,
  LayoutGrid,
  List,
  RefreshCw,
  Activity,
  ArrowDown,
  ArrowUp,
  Cpu,
  HardDrive,
  Compass,
  Info,
  Layers,
  X,
  Network,
  Copy,
  Check,
  Radio,
  FileCode,
  Terminal,
  Star,
} from "lucide-react";
import { useMesh } from "../context/MeshContext";
import { api } from "../api/client";
import { Node, NodeLiveStatus } from "../types/api";
import { getLinkWorkingState } from "../components/Topology/TopologyGraph";
import { useNavigate, useSearchParams } from "react-router-dom";
import { isAgentVersionOutdated } from "../utils/version";
import { isFavourite, toggleFavouriteTag } from "../utils/common";

export type SortField =
  | "name"
  | "status"
  | "block"
  | "host"
  | "asn"
  | "ip"
  | "ip6"
  | "external_ip"
  | "external_ip6"
  | "interface"
  | "uptime"
  | "cpu"
  | "memory"
  | "disk"
  | "network";

export const SORT_OPTIONS: { value: SortField; label: string }[] = [
  { value: "name", label: "Name" },
  { value: "status", label: "Status" },
  { value: "block", label: "Block" },
  { value: "host", label: "Host IP" },
  { value: "asn", label: "ASN" },
  { value: "ip", label: "IPv4" },
  { value: "ip6", label: "IPv6" },
  { value: "external_ip", label: "External IPv4" },
  { value: "external_ip6", label: "External IPv6" },
  { value: "interface", label: "Interface" },
  { value: "uptime", label: "Uptime" },
  { value: "cpu", label: "CPU Usage" },
  { value: "memory", label: "Memory Usage" },
  { value: "disk", label: "Disk Usage" },
  { value: "network", label: "Network Traffic" },
];

export const SORT_FIELD_LABELS: Record<SortField, string> = {
  name: "Name",
  status: "Status",
  block: "Block",
  host: "Host IP",
  asn: "ASN",
  ip: "IPv4",
  ip6: "IPv6",
  external_ip: "External IPv4",
  external_ip6: "External IPv6",
  interface: "Interface",
  uptime: "Uptime",
  cpu: "CPU",
  memory: "Memory",
  disk: "Disk",
  network: "Network",
};

interface NodeRoutePrefixItem {
  prefix: string;
  source: "static" | "routes";
  table?: number;
}

function getNodeMergedPrefixes(node: Node): { v4: NodeRoutePrefixItem[]; v6: NodeRoutePrefixItem[] } {
  const v4: NodeRoutePrefixItem[] = [];
  const v6: NodeRoutePrefixItem[] = [];

  for (const sr of node.static_routes || []) {
    const trimmed = sr.trim();
    if (!trimmed) continue;
    const clean = trimmed.startsWith("@") ? trimmed.slice(1).trim() : trimmed;
    if (!clean) continue;
    const item: NodeRoutePrefixItem = { prefix: trimmed, source: "static" };
    if (clean.includes(":")) {
      v6.push(item);
    } else {
      v4.push(item);
    }
  }

  for (const rule of node.routes || []) {
    for (const p of rule.prefixes || []) {
      const trimmed = p.trim();
      if (!trimmed) continue;
      const item: NodeRoutePrefixItem = { prefix: trimmed, source: "routes", table: rule.table };
      if (trimmed.includes(":")) {
        v6.push(item);
      } else {
        v4.push(item);
      }
    }
  }

  return { v4, v6 };
}

interface NetworkIpCellProps {
  nodeName: string;
  ip?: string;
  ipColor: string;
  copyKeyPrefix: string;
  copyTooltip: string;
  prefixes: NodeRoutePrefixItem[];
  copiedId: string | null;
  onCopy: (id: string, text: string) => void;
}

const NetworkIpCell: React.FC<NetworkIpCellProps> = ({
  nodeName,
  ip,
  ipColor,
  copyKeyPrefix,
  copyTooltip,
  prefixes,
  copiedId,
  onCopy,
}) => {
  if (!ip && prefixes.length === 0) {
    return (
      <Typography variant="caption" sx={{ color: "#94A3B8" }}>
        —
      </Typography>
    );
  }

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 0.4 }}>
      {ip && (
        <Box sx={{ display: "flex", alignItems: "center", gap: 0.5, whiteSpace: "nowrap" }}>
          <Typography
            variant="body2"
            className="mono-font"
            sx={{ fontWeight: 600, color: ipColor, fontSize: "0.82rem" }}
          >
            {ip}
          </Typography>
          <Tooltip title={copiedId === `${nodeName}-${copyKeyPrefix}` ? "Copied!" : copyTooltip}>
            <IconButton
              size="small"
              onClick={() => onCopy(`${nodeName}-${copyKeyPrefix}`, ip)}
              sx={{ p: 0.2, color: copiedId === `${nodeName}-${copyKeyPrefix}` ? "#059669" : "#94A3B8" }}
            >
              {copiedId === `${nodeName}-${copyKeyPrefix}` ? <Check size={12} /> : <Copy size={12} />}
            </IconButton>
          </Tooltip>
        </Box>
      )}
      {prefixes.map((item, idx) => {
        const isStatic = item.source === "static";
        const itemCopyId = `${nodeName}-${copyKeyPrefix}-${item.source}-${idx}`;
        const sourceLabel = isStatic ? "static" : item.table !== undefined ? `kernel:${item.table}` : "kernel";
        const sourceTooltip = isStatic
          ? "Static route (unconditionally advertised by Bird)"
          : `Kernel route${item.table !== undefined ? ` (table ${item.table})` : ""} — learned from kernel routing table and advertised`;

        return (
          <Box
            key={`${item.source}-${item.table ?? "static"}-${item.prefix}-${idx}`}
            sx={{ display: "flex", alignItems: "center", gap: 0.5, whiteSpace: "nowrap" }}
          >
            <Tooltip title={sourceTooltip}>
              <Chip
                label={sourceLabel}
                size="small"
                sx={{
                  height: 16,
                  fontSize: "0.6rem",
                  fontWeight: 700,
                  lineHeight: 1,
                  bgcolor: isStatic ? "#EDE9FE" : "#FEF3C7",
                  color: isStatic ? "#6D28D9" : "#B45309",
                  border: isStatic ? "1px solid #DDD6FE" : "1px solid #FDE68A",
                  "& .MuiChip-label": { px: 0.6 },
                }}
              />
            </Tooltip>
            <Typography
              variant="body2"
              className="mono-font"
              sx={{
                fontWeight: 500,
                color: isStatic ? "#5B21B6" : "#92400E",
                fontSize: "0.76rem",
                lineHeight: 1.3,
              }}
            >
              {item.prefix}
            </Typography>
            <Tooltip title={copiedId === itemCopyId ? "Copied!" : "Copy Prefix"}>
              <IconButton
                size="small"
                onClick={() => onCopy(itemCopyId, item.prefix)}
                sx={{ p: 0.2, color: copiedId === itemCopyId ? "#059669" : "#94A3B8" }}
              >
                {copiedId === itemCopyId ? <Check size={11} /> : <Copy size={11} />}
              </IconButton>
            </Tooltip>
          </Box>
        );
      })}
    </Box>
  );
};

export const NodesPage: React.FC = () => {
  const {
    nodes,
    setNodes,
    links,
    nodeStatuses,
    networkState,
    networkSettings,
    fleetLive,
    refreshFleetLive,
    selectedTag,
    setSelectedTag,
    handleUpdateState,
    updatingState,
    blocks,
    serverAgentVersion,
    setStateToast,
  } = useMesh();

  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();

  // Read filter and sort state from URL query parameters
  const urlSearch = searchParams.get("search") || "";
  const urlTag = searchParams.get("tag") || "All";
  const urlBlock = searchParams.get("block") || "All";
  const showAllNodes = searchParams.get("all") === "1";
  const urlView = (searchParams.get("view") === "table" ? "table" : "cards") as "cards" | "table";
  const subView = (searchParams.get("subview") === "network" ? "network" : "general") as "general" | "network";
  const rawSort = searchParams.get("sort");
  const sortField = (SORT_OPTIONS.some((opt) => opt.value === rawSort) ? rawSort : "name") as SortField;
  const sortOrder = (searchParams.get("order") === "desc" ? "desc" : "asc") as "asc" | "desc";

  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const isRefreshing = refreshing || updatingState;

  const handleRefresh = useCallback(async () => {
    setRefreshing(true);
    try {
      await Promise.all([refreshFleetLive(true), handleUpdateState()]);
    } catch {
      // Errors handled internally in refreshFleetLive & handleUpdateState
    } finally {
      setRefreshing(false);
    }
  }, [refreshFleetLive, handleUpdateState]);

  const handleToggleFavourite = useCallback(
    async (node: Node, e: React.MouseEvent) => {
      e.stopPropagation();
      const prevTags = node.tags;
      const nextTags = toggleFavouriteTag(prevTags);
      setNodes((prev) =>
        prev.map((n) => (n.name === node.name ? { ...n, tags: nextTags.length > 0 ? nextTags : undefined } : n)),
      );
      try {
        const updated = await api.updateNode(node.name, {
          ...node,
          tags: nextTags.length > 0 ? nextTags : undefined,
        });
        setNodes((prev) => prev.map((n) => (n.name === node.name ? updated : n)));
      } catch (err: any) {
        setNodes((prev) => prev.map((n) => (n.name === node.name ? { ...n, tags: prevTags } : n)));
        setStateToast({
          message: `Failed to update favourite for ${node.name}: ${err?.message || "Unknown error"}`,
          severity: "error",
        });
      }
    },
    [setNodes, setStateToast],
  );

  const handleCopy = useCallback((id: string, text: string) => {
    if (!text) return;
    navigator.clipboard.writeText(text);
    setCopiedId(id);
    setTimeout(() => setCopiedId(null), 2000);
  }, []);

  const handleSelectSubView = useCallback(
    (newSubView: "general" | "network") => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          if (newSubView === "network") {
            next.set("subview", "network");
          } else {
            next.delete("subview");
          }
          return next;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  const handleRequestSort = useCallback(
    (field: SortField) => {
      const isAsc = sortField === field && sortOrder === "asc";
      const newOrder = isAsc ? "desc" : "asc";
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          next.set("sort", field);
          next.set("order", newOrder);
          return next;
        },
        { replace: true },
      );
    },
    [sortField, sortOrder, setSearchParams],
  );

  const handleSelectSortField = useCallback(
    (field: SortField) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          next.set("sort", field);
          return next;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  const handleToggleSortOrder = useCallback(() => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.set("order", sortOrder === "asc" ? "desc" : "asc");
        return next;
      },
      { replace: true },
    );
  }, [sortOrder, setSearchParams]);

  // Local state for search term with instant UI feedback & URL synchronization
  const [searchTerm, setSearchTerm] = useState(urlSearch);

  // Synchronize local search term if URL search changes externally
  useEffect(() => {
    setSearchTerm(urlSearch);
  }, [urlSearch]);

  // Synchronize selected tag in context if URL tag is provided and not a special tag
  useEffect(() => {
    if (urlTag && urlTag !== selectedTag && !urlTag.startsWith("$")) {
      setSelectedTag(urlTag);
    }
  }, [urlTag, selectedTag, setSelectedTag]);

  // Debounce search term updates to URL
  useEffect(() => {
    const timer = setTimeout(() => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          const trimmed = searchTerm.trim();
          if (trimmed) {
            if (next.get("search") !== trimmed) next.set("search", trimmed);
          } else {
            next.delete("search");
          }
          return next;
        },
        { replace: true },
      );
    }, 250);
    return () => clearTimeout(timer);
  }, [searchTerm, setSearchParams]);

  // Helper to update URL query parameters
  const updateQueryParam = useCallback(
    (updates: { tag?: string; block?: string; view?: "cards" | "table" }) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          if (updates.tag !== undefined) {
            if (updates.tag && updates.tag !== "All") {
              next.set("tag", updates.tag);
            } else {
              next.delete("tag");
            }
          }
          if (updates.block !== undefined) {
            if (updates.block && updates.block !== "All") {
              next.set("block", updates.block);
            } else {
              next.delete("block");
            }
          }
          if (updates.view !== undefined) {
            if (updates.view && updates.view !== "cards") {
              next.set("view", updates.view);
            } else {
              next.delete("view");
            }
          }
          return next;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  const handleSelectTag = (tag: string) => {
    if (!tag.startsWith("$")) {
      setSelectedTag(tag);
    }
    updateQueryParam({ tag });
  };

  const handleSelectBlock = (block: string) => {
    updateQueryParam({ block });
  };

  const handleToggleView = (view: "cards" | "table") => {
    updateQueryParam({ view });
  };

  const handleToggleShowAll = useCallback(
    (checked: boolean) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          if (checked) {
            next.set("all", "1");
          } else {
            next.delete("all");
          }
          return next;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  const handleClearFilters = () => {
    setSearchTerm("");
    setSelectedTag("All");
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.delete("search");
        next.delete("tag");
        next.delete("block");
        return next;
      },
      { replace: true },
    );
  };

  // Exclude external and client nodes by default unless "All" (all=1) is checked
  const managedNodes = useMemo(() => {
    return nodes.filter((n) => !n.is_external && !n.is_client);
  }, [nodes]);

  const visibleNodes = useMemo(() => {
    return showAllNodes ? nodes : managedNodes;
  }, [showAllNodes, nodes, managedNodes]);

  // Map each node to its belonging blocks (excluding external-only blocks or blocks named "external")
  const nodeBlocksMap = useMemo(() => {
    const map = new Map<string, string[]>();
    (blocks || []).forEach((b) => {
      if (b.name && b.name.toLowerCase() !== "external" && b.nodes && Array.isArray(b.nodes)) {
        b.nodes.forEach((nodeName) => {
          const list = map.get(nodeName) || [];
          if (!list.includes(b.name)) {
            list.push(b.name);
          }
          map.set(nodeName, list);
        });
      }
    });
    return map;
  }, [blocks]);

  // Unique block names that belong to at least one visible node, excluding "external"
  const managedBlocks = useMemo(() => {
    const set = new Set<string>();
    const visibleNames = new Set(visibleNodes.map((n) => n.name));
    (blocks || []).forEach((b) => {
      if (
        b.name &&
        b.name.toLowerCase() !== "external" &&
        b.nodes &&
        Array.isArray(b.nodes) &&
        b.nodes.some((name) => visibleNames.has(name))
      ) {
        set.add(b.name);
      }
    });
    return Array.from(set).sort();
  }, [blocks, visibleNodes]);

  // Map node name to live telemetry status
  const liveMap = useMemo(() => {
    const map = new Map<string, NodeLiveStatus>();
    if (fleetLive?.nodes) {
      fleetLive.nodes.forEach((nl) => map.set(nl.name, nl));
    }
    return map;
  }, [fleetLive]);

  const formatNetRate = (bytesPerSec?: number) => {
    if (!bytesPerSec) return "0 B/s";
    if (bytesPerSec >= 1024 * 1024) return `${(bytesPerSec / (1024 * 1024)).toFixed(1)} MB/s`;
    if (bytesPerSec >= 1024) return `${(bytesPerSec / 1024).toFixed(0)} KB/s`;
    return `${bytesPerSec.toFixed(0)} B/s`;
  };

  const formatMemorySize = (bytes?: number) => {
    if (!bytes || bytes <= 0) return "0 GB";
    if (bytes >= 1024 ** 4) return `${(bytes / 1024 ** 4).toFixed(2)} TB`;
    if (bytes >= 1024 ** 3) return `${(bytes / 1024 ** 3).toFixed(1)} GB`;
    if (bytes >= 1024 ** 2) return `${(bytes / 1024 ** 2).toFixed(0)} MB`;
    return `${bytes} B`;
  };

  const formatUptime = (secs?: number) => {
    if (!secs) return "Offline";
    const d = Math.floor(secs / 86400);
    const h = Math.floor((secs % 86400) / 3600);
    const m = Math.floor((secs % 3600) / 60);
    if (d > 0) return `${d}d ${h}h`;
    if (h > 0) return `${h}h ${m}m`;
    return `${m}m`;
  };

  const getCpuColor = (cpu?: number) => {
    if (!cpu || cpu < 60) return "#059669"; // green
    if (cpu < 85) return "#D97706"; // orange
    return "#E11D48"; // red
  };

  // Set of visible nodes where agent is installed but is currently offline
  const offlineNodeNames = useMemo(() => {
    const set = new Set<string>();
    visibleNodes.forEach((n) => {
      const live = liveMap.get(n.name);
      const status = nodeStatuses[n.name];
      const isOnline = Boolean(live?.connected ?? status?.connected);
      const agentInstalled = Boolean(
        live?.agent_installed ??
        (status?.connected ||
          Boolean(status?.agent_version && status.agent_version.length > 0) ||
          Boolean(status?.metrics && status.metrics.memory_total_bytes > 0)),
      );
      if (!isOnline && agentInstalled) {
        set.add(n.name);
      }
    });
    return set;
  }, [visibleNodes, liveMap, nodeStatuses]);

  const nodeLinksCountMap = useMemo(() => {
    const map = new Map<string, number>();
    (links || []).forEach((l) => {
      if (l.from?.name) {
        map.set(l.from.name, (map.get(l.from.name) || 0) + 1);
      }
      if (l.to?.name && l.to.name !== l.from?.name) {
        map.set(l.to.name, (map.get(l.to.name) || 0) + 1);
      }
    });
    return map;
  }, [links]);

  // Map of node name to count of links that are currently down
  const nodeDownLinksCountMap = useMemo(() => {
    const map = new Map<string, number>();
    (links || []).forEach((l) => {
      if (l.disabled) return;
      if (getLinkWorkingState(l, networkState, nodeStatuses) === "not_working") {
        if (l.from?.name) {
          map.set(l.from.name, (map.get(l.from.name) || 0) + 1);
        }
        if (l.to?.name && l.to.name !== l.from?.name) {
          map.set(l.to.name, (map.get(l.to.name) || 0) + 1);
        }
      }
    });
    return map;
  }, [links, networkState, nodeStatuses]);

  // Set of visible nodes which are not healthy (at least 1 link is down)
  const unhealthyNodeNames = useMemo(() => {
    const set = new Set<string>();
    const visibleNames = new Set(visibleNodes.map((n) => n.name));
    nodeDownLinksCountMap.forEach((count, name) => {
      if (count > 0 && visibleNames.has(name)) {
        set.add(name);
      }
    });
    return set;
  }, [visibleNodes, nodeDownLinksCountMap]);

  const noLinkNodeNames = useMemo(() => {
    const set = new Set<string>();
    const visibleNames = new Set(visibleNodes.map((n) => n.name));
    visibleNames.forEach((name) => {
      if (!nodeLinksCountMap.get(name)) {
        set.add(name);
      }
    });
    return set;
  }, [visibleNodes, nodeLinksCountMap]);

  // Unique tags from visible nodes only, excluding "external" and special tags
  const managedTags = useMemo(() => {
    const set = new Set<string>();
    visibleNodes.forEach((n) => {
      n.tags?.forEach((t) => {
        const trimmed = t.trim();
        if (trimmed && trimmed.toLowerCase() !== "external" && !trimmed.startsWith("$")) {
          set.add(trimmed);
        }
      });
    });
    return Array.from(set).sort();
  }, [visibleNodes]);

  // Filter items including All, special state tags ($offline, $unhealthy), and node tags with counts
  const tagFilterItems = useMemo(() => {
    const items: Array<{ id: string; label: string; count: number }> = [
      {
        id: "All",
        label: "All",
        count: visibleNodes.length,
      },
      {
        id: "$offline",
        label: "Offline",
        count: offlineNodeNames.size,
      },
      {
        id: "$unhealthy",
        label: "Unhealthy",
        count: unhealthyNodeNames.size,
      },
      {
        id: "$nolink",
        label: "NoLink",
        count: noLinkNodeNames.size,
      },
    ];

    managedTags.forEach((tag) => {
      const count = visibleNodes.filter((n) => n.tags && n.tags.includes(tag)).length;
      items.push({
        id: tag,
        label: tag,
        count,
      });
    });

    return items;
  }, [visibleNodes, offlineNodeNames, unhealthyNodeNames, noLinkNodeNames, managedTags]);

  // Requirement 3: Filter nodes by tag, block, and search term
  const filteredNodes = useMemo(() => {
    return visibleNodes.filter((n) => {
      let matchTag = true;
      if (urlTag === "$offline") {
        matchTag = offlineNodeNames.has(n.name);
      } else if (urlTag === "$unhealthy") {
        matchTag = unhealthyNodeNames.has(n.name);
      } else if (urlTag === "$nolink") {
        matchTag = noLinkNodeNames.has(n.name);
      } else if (urlTag !== "All" && managedTags.includes(urlTag)) {
        matchTag = Boolean(n.tags && n.tags.includes(urlTag));
      }

      const nBlocks = nodeBlocksMap.get(n.name) || [];
      const matchBlock = urlBlock === "All" || !managedBlocks.includes(urlBlock) || nBlocks.includes(urlBlock);
      const q = searchTerm.toLowerCase().trim();
      const liveForSearch = liveMap.get(n.name);
      const statusForSearch = nodeStatuses[n.name];
      const remoteIpForSearch =
        (liveForSearch?.connected ? liveForSearch.remote_ip : undefined) ||
        (statusForSearch?.connected ? statusForSearch.remote_ip : undefined) ||
        "";
      const matchSearch =
        !q ||
        n.name.toLowerCase().includes(q) ||
        (n.host || "").toLowerCase().includes(q) ||
        remoteIpForSearch.toLowerCase().includes(q) ||
        (n.caption || "").toLowerCase().includes(q) ||
        (n.tags && n.tags.some((t) => t.toLowerCase().includes(q))) ||
        nBlocks.some((b) => b.toLowerCase().includes(q)) ||
        (n.ip || "").toLowerCase().includes(q) ||
        (n.ip6 || "").toLowerCase().includes(q) ||
        (n.external_ip || "").toLowerCase().includes(q) ||
        (n.external_ip6 || "").toLowerCase().includes(q) ||
        (n.interface || "").toLowerCase().includes(q) ||
        String(n.asn || "").includes(q) ||
        (n.static_routes && n.static_routes.some((sr) => sr.toLowerCase().includes(q))) ||
        (n.routes && n.routes.some((r) => r.prefixes?.some((p) => p.toLowerCase().includes(q))));
      return matchTag && matchBlock && matchSearch;
    });
  }, [
    visibleNodes,
    urlTag,
    urlBlock,
    searchTerm,
    nodeBlocksMap,
    liveMap,
    nodeStatuses,
    managedTags,
    managedBlocks,
    offlineNodeNames,
    unhealthyNodeNames,
    noLinkNodeNames,
  ]);

  const activeTag = urlTag.startsWith("$") || managedTags.includes(urlTag) ? urlTag : "All";

  const isSpecialTag = urlTag.startsWith("$");
  const isValidTag = isSpecialTag || (urlTag !== "All" && managedTags.includes(urlTag));

  const isFiltering = Boolean(
    searchTerm.trim() || isValidTag || (urlBlock !== "All" && managedBlocks.includes(urlBlock)),
  );

  // Sort displayed nodes by active column and order
  const sortedNodes = useMemo(() => {
    const list = [...filteredNodes];
    list.sort((a, b) => {
      const favA = isFavourite(a.tags) ? 1 : 0;
      const favB = isFavourite(b.tags) ? 1 : 0;
      if (favA !== favB) {
        return favB - favA;
      }

      const liveA = liveMap.get(a.name);
      const liveB = liveMap.get(b.name);
      const statusA = nodeStatuses[a.name];
      const statusB = nodeStatuses[b.name];

      const isOnlineA = Boolean(liveA?.connected ?? statusA?.connected);
      const isOnlineB = Boolean(liveB?.connected ?? statusB?.connected);
      const agentA = Boolean(
        liveA?.agent_installed ??
        (statusA?.connected ||
          Boolean(statusA?.agent_version) ||
          Boolean(statusA?.metrics && statusA.metrics.memory_total_bytes > 0)),
      );
      const agentB = Boolean(
        liveB?.agent_installed ??
        (statusB?.connected ||
          Boolean(statusB?.agent_version) ||
          Boolean(statusB?.metrics && statusB.metrics.memory_total_bytes > 0)),
      );

      let comparison = 0;

      switch (sortField) {
        case "name":
          comparison = a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: "base" });
          break;

        case "status": {
          const rankA = isOnlineA ? 2 : agentA ? 1 : 0;
          const rankB = isOnlineB ? 2 : agentB ? 1 : 0;
          comparison = rankA - rankB;
          if (comparison === 0) {
            comparison = a.name.localeCompare(b.name, undefined, { numeric: true });
          }
          break;
        }

        case "block": {
          const blockA = (nodeBlocksMap.get(a.name) || [])[0] || "";
          const blockB = (nodeBlocksMap.get(b.name) || [])[0] || "";
          comparison = blockA.localeCompare(blockB, undefined, { numeric: true });
          if (comparison === 0) {
            comparison = a.name.localeCompare(b.name, undefined, { numeric: true });
          }
          break;
        }

        case "host": {
          const hostA = a.host || (isOnlineA ? liveA?.remote_ip || statusA?.remote_ip || "" : "");
          const hostB = b.host || (isOnlineB ? liveB?.remote_ip || statusB?.remote_ip || "" : "");
          comparison = hostA.localeCompare(hostB, undefined, { numeric: true });
          break;
        }

        case "asn":
          comparison = (a.asn || 0) - (b.asn || 0);
          break;

        case "ip":
          comparison = (a.ip || "").localeCompare(b.ip || "", undefined, { numeric: true });
          break;

        case "ip6":
          comparison = (a.ip6 || "").localeCompare(b.ip6 || "");
          break;

        case "external_ip":
          comparison = (a.external_ip || "").localeCompare(b.external_ip || "", undefined, { numeric: true });
          break;

        case "external_ip6":
          comparison = (a.external_ip6 || "").localeCompare(b.external_ip6 || "");
          break;

        case "interface": {
          const ifaceA = a.interface || (liveA?.primary_interface ?? statusA?.primary_interface) || "";
          const ifaceB = b.interface || (liveB?.primary_interface ?? statusB?.primary_interface) || "";
          comparison = ifaceA.localeCompare(ifaceB, undefined, { numeric: true, sensitivity: "base" });
          if (comparison === 0) {
            comparison = a.name.localeCompare(b.name, undefined, { numeric: true });
          }
          break;
        }

        case "uptime": {
          const uptimeA = isOnlineA ? (liveA?.uptime_seconds ?? statusA?.metrics?.uptime_seconds ?? 0) : 0;
          const uptimeB = isOnlineB ? (liveB?.uptime_seconds ?? statusB?.metrics?.uptime_seconds ?? 0) : 0;
          comparison = uptimeA - uptimeB;
          break;
        }

        case "cpu": {
          const cpuA = agentA ? (liveA?.metrics?.cpu_percent ?? statusA?.metrics?.cpu_percent ?? 0) : -1;
          const cpuB = agentB ? (liveB?.metrics?.cpu_percent ?? statusB?.metrics?.cpu_percent ?? 0) : -1;
          comparison = cpuA - cpuB;
          break;
        }

        case "memory": {
          const memA = agentA ? (liveA?.metrics?.memory_used_bytes ?? statusA?.metrics?.memory_used_bytes ?? 0) : -1;
          const memB = agentB ? (liveB?.metrics?.memory_used_bytes ?? statusB?.metrics?.memory_used_bytes ?? 0) : -1;
          comparison = memA - memB;
          break;
        }

        case "disk": {
          const disksA = statusA?.metrics?.disks || statusA?.disks || [];
          const disksB = statusB?.metrics?.disks || statusB?.disks || [];
          const diskA = disksA.find((d) => d.path === "/") || disksA[0];
          const diskB = disksB.find((d) => d.path === "/") || disksB[0];
          const usedA = agentA && diskA ? diskA.used_bytes : -1;
          const usedB = agentB && diskB ? diskB.used_bytes : -1;
          comparison = usedA - usedB;
          break;
        }

        case "network": {
          const netA = agentA ? (liveA?.metrics?.net_rx_rate ?? 0) + (liveA?.metrics?.net_tx_rate ?? 0) : -1;
          const netB = agentB ? (liveB?.metrics?.net_rx_rate ?? 0) + (liveB?.metrics?.net_tx_rate ?? 0) : -1;
          comparison = netA - netB;
          break;
        }

        default:
          comparison = a.name.localeCompare(b.name, undefined, { numeric: true });
      }

      return sortOrder === "asc" ? comparison : -comparison;
    });
    return list;
  }, [filteredNodes, sortField, sortOrder, liveMap, nodeStatuses, nodeBlocksMap]);

  return (
    <Box
      sx={{
        width: "100%",
        boxSizing: "border-box",
        p: 1,
        display: "flex",
        flexDirection: "column",
        gap: 1,
      }}
    >
      {/* Fleet Overview Top Summary Banner */}
      <Grid container spacing={1}>
        <Grid size={{ xs: 6, sm: 6, md: 3 }}>
          <Paper
            elevation={0}
            sx={{
              p: 1,
              borderRadius: 1,
              border: "1px solid #E2E8F0",
              bgcolor: "#FFFFFF",
              display: "flex",
              alignItems: "center",
              gap: 1,
            }}
          >
            <Box
              sx={{
                width: { xs: 38, sm: 44 },
                height: { xs: 38, sm: 44 },
                borderRadius: 1,
                bgcolor: "#EEF2FF",
                color: "#4F46E5",
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
                flexShrink: 0,
              }}
            >
              <Server size={20} />
            </Box>
            <Box sx={{ minWidth: 0, flex: 1 }}>
              <Typography
                variant="caption"
                sx={{ color: "#64748B", fontWeight: 600, fontSize: { xs: "0.65rem", sm: "0.75rem" } }}
              >
                Servers
              </Typography>
              <Box sx={{ display: "flex", alignItems: "baseline", gap: 0.8 }}>
                <Typography
                  variant="h5"
                  sx={{ fontWeight: 800, color: "#0F172A", fontSize: { xs: "1.2rem", sm: "1.5rem" } }}
                >
                  {fleetLive?.summary.online_nodes ?? 0}
                </Typography>
                <Typography variant="body2" sx={{ color: "#64748B", fontSize: { xs: "0.7rem", sm: "0.875rem" } }}>
                  / {managedNodes.length} Online
                </Typography>
              </Box>
              <Box sx={{ display: "flex", gap: 0.8, mt: 0.3, alignItems: "center", flexWrap: "wrap" }}>
                <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600, fontSize: "0.7rem" }}>
                  {fleetLive?.summary.no_agent_nodes ?? 0} No Agent
                </Typography>
              </Box>
            </Box>
          </Paper>
        </Grid>

        <Grid size={{ xs: 6, sm: 6, md: 3 }}>
          <Paper
            elevation={0}
            sx={{
              p: 1,
              borderRadius: 1,
              border: "1px solid #E2E8F0",
              bgcolor: "#FFFFFF",
              display: "flex",
              alignItems: "center",
              gap: 1,
            }}
          >
            <Box
              sx={{
                width: { xs: 38, sm: 44 },
                height: { xs: 38, sm: 44 },
                borderRadius: 1,
                bgcolor: "#ECFDF5",
                color: "#059669",
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
                flexShrink: 0,
              }}
            >
              <Activity size={20} />
            </Box>
            <Box sx={{ minWidth: 0 }}>
              <Typography
                variant="caption"
                title="Realtime Traffic"
                sx={{ color: "#64748B", fontWeight: 600, fontSize: { xs: "0.65rem", sm: "0.75rem" } }}
              >
                Live Traffic
              </Typography>
              <Box
                sx={{
                  display: "flex",
                  flexDirection: { xs: "column", sm: "row" },
                  alignItems: { xs: "flex-start", sm: "center" },
                  gap: 1,
                }}
              >
                <Typography
                  variant="body2"
                  sx={{
                    fontWeight: 700,
                    color: "#059669",
                    display: "flex",
                    alignItems: "center",
                    gap: 1,
                    lineHeight: 2,
                    fontSize: { xs: "0.75rem", sm: "1rem" },
                  }}
                >
                  <ArrowDown size={13} /> {formatNetRate(fleetLive?.summary.total_rx_rate)}
                </Typography>
                <Typography
                  variant="body2"
                  sx={{
                    fontWeight: 700,
                    color: "#0891B2",
                    display: "flex",
                    alignItems: "center",
                    gap: 1,
                    lineHeight: 2,
                    fontSize: { xs: "0.75rem", sm: "1rem" },
                  }}
                >
                  <ArrowUp size={13} /> {formatNetRate(fleetLive?.summary.total_tx_rate)}
                </Typography>
              </Box>
            </Box>
          </Paper>
        </Grid>

        <Grid size={{ xs: 6, sm: 6, md: 3 }}>
          <Paper
            elevation={0}
            sx={{
              p: 1,
              borderRadius: 1,
              border: "1px solid #E2E8F0",
              bgcolor: "#FFFFFF",
              display: "flex",
              alignItems: "center",
              gap: 1,
            }}
          >
            <Box
              sx={{
                width: { xs: 38, sm: 44 },
                height: { xs: 38, sm: 44 },
                borderRadius: 1,
                bgcolor: "#FEF3C7",
                color: "#D97706",
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
                flexShrink: 0,
              }}
            >
              <Cpu size={20} />
            </Box>
            <Box sx={{ minWidth: 0 }}>
              <Typography
                variant="caption"
                title="Weighted Average CPU"
                sx={{ color: "#64748B", fontWeight: 600, fontSize: { xs: "0.65rem", sm: "0.75rem" } }}
              >
                CPU
              </Typography>
              <Typography
                variant="h5"
                sx={{ fontWeight: 800, color: "#0F172A", fontSize: { xs: "1.2rem", sm: "1.5rem" } }}
              >
                {(fleetLive?.summary.average_cpu ?? 0).toFixed(1)}%
              </Typography>
              <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600, fontSize: "0.7rem" }}>
                {fleetLive?.summary.total_cpu_cores ?? 0} Cores
              </Typography>
            </Box>
          </Paper>
        </Grid>

        <Grid size={{ xs: 6, sm: 6, md: 3 }}>
          <Paper
            elevation={0}
            sx={{
              p: 1,
              borderRadius: 1,
              border: "1px solid #E2E8F0",
              bgcolor: "#FFFFFF",
              display: "flex",
              alignItems: "center",
              gap: 1,
            }}
          >
            <Box
              sx={{
                width: { xs: 38, sm: 44 },
                height: { xs: 38, sm: 44 },
                borderRadius: 1,
                bgcolor: "#F0FDF4",
                color: "#16A34A",
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
                flexShrink: 0,
              }}
            >
              <HardDrive size={20} />
            </Box>
            <Box sx={{ minWidth: 0 }}>
              <Typography
                variant="caption"
                title="Weighted Average Memory"
                sx={{ color: "#64748B", fontWeight: 600, fontSize: { xs: "0.65rem", sm: "0.75rem" } }}
              >
                Memory
              </Typography>
              <Typography
                variant="h5"
                sx={{ fontWeight: 800, color: "#0F172A", fontSize: { xs: "1.2rem", sm: "1.5rem" } }}
              >
                {(fleetLive?.summary.average_mem_perc ?? 0).toFixed(1)}%
              </Typography>
              <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600, fontSize: "0.7rem" }}>
                {formatMemorySize(fleetLive?.summary.total_memory_bytes)} Total
              </Typography>
            </Box>
          </Paper>
        </Grid>
      </Grid>

      <Box
        sx={{
          display: "flex",
          flexDirection: "column",
          gap: 1,
          bgcolor: "#FFFFFF",
          p: 1,
          borderRadius: 1,
          border: "1px solid #E2E8F0",
        }}
      >
        {/* Control Bar: Search, Block Filter, Tags, View Mode, Refresh */}
        <Box
          sx={{
            display: "flex",
            flexWrap: "wrap",
            alignItems: "center",
            justifyContent: "space-between",
            gap: 1,
          }}
        >
          {/* Search input */}
          <Box
            sx={{
              display: "flex",
              alignItems: "center",
              gap: 1,
              flex: { xs: "1 1 100%", sm: "1 1 240px" },
            }}
          >
            <TextField
              size="small"
              type="search"
              placeholder="Search servers, IP, tags..."
              value={searchTerm}
              onChange={(e) => setSearchTerm(e.target.value)}
              fullWidth
              slotProps={{ input: {
                startAdornment: (
                  <InputAdornment position="start">
                    <Search size={16} color="#94A3B8" />
                  </InputAdornment>
                ),
                sx: { borderRadius: 1, bgcolor: "#F8FAFC", fontSize: "0.875rem" },
              } }}
            />
          </Box>

          {/* Block Filter Dropdown (rendered only if managed nodes belong to blocks) */}
          {managedBlocks.length > 0 && (
            <FormControl size="small" sx={{ minWidth: 150 }}>
              <Select
                value={managedBlocks.includes(urlBlock) ? urlBlock : "All"}
                onChange={(e) => handleSelectBlock(e.target.value)}
                displayEmpty
                sx={{
                  height: 36,
                  fontSize: "0.85rem",
                  borderRadius: 1,
                  bgcolor: "#F8FAFC",
                }}
                startAdornment={
                  <InputAdornment position="start" sx={{ mr: 0.5 }}>
                    <Layers size={15} color="#64748B" />
                  </InputAdornment>
                }
              >
                <MenuItem value="All">All Blocks</MenuItem>
                {managedBlocks.map((bName) => (
                  <MenuItem key={bName} value={bName}>
                    {bName}
                  </MenuItem>
                ))}
              </Select>
            </FormControl>
          )}

          {/* All checkbox (include external & client nodes) */}
          <Tooltip title="Include external nodes and client nodes">
            <FormControlLabel
              control={
                <Checkbox
                  size="small"
                  checked={showAllNodes}
                  onChange={(e) => handleToggleShowAll(e.target.checked)}
                  sx={{ p: 0.5 }}
                />
              }
              label="All"
              sx={{
                m: 0,
                pl: 0.5,
                pr: 1,
                height: 36,
                borderRadius: 1,
                bgcolor: "#F8FAFC",
                border: "1px solid #E2E8F0",
                "& .MuiFormControlLabel-label": {
                  fontSize: "0.85rem",
                  fontWeight: 500,
                  color: "#334155",
                  userSelect: "none",
                },
              }}
            />
          </Tooltip>

          {/* Clear filter indicator if filtering */}
          <Button
            size="small"
            variant="text"
            disabled={!isFiltering}
            onClick={handleClearFilters}
            startIcon={<X size={14} />}
            sx={{ color: "#64748B", fontSize: "0.75rem", textTransform: "none", py: 0.4 }}
          >
            Clear ({filteredNodes.length}/{visibleNodes.length})
          </Button>

          {/* Actions & View Toggle */}
          <Box sx={{ display: "flex", alignItems: "center", gap: 1, ml: "auto", flexWrap: "wrap" }}>
            {/* Sort field dropdown */}
            <FormControl size="small" sx={{ minWidth: { xs: 110, sm: 130 } }}>
              <Select
                value={sortField}
                onChange={(e) => handleSelectSortField(e.target.value as SortField)}
                size="small"
                renderValue={(val) => SORT_FIELD_LABELS[val as SortField] || val}
                sx={{
                  height: 32,
                  fontSize: "0.8rem",
                  borderRadius: 1,
                  bgcolor: "#F8FAFC",
                  "& .MuiSelect-select": {
                    py: 0,
                    display: "flex",
                    alignItems: "center",
                  },
                }}
                startAdornment={
                  <InputAdornment
                    position="start"
                    sx={{ mr: 0.5, cursor: "pointer" }}
                    onClick={(e) => {
                      e.stopPropagation();
                      handleToggleSortOrder();
                    }}
                    onMouseDown={(e) => e.stopPropagation()}
                  >
                    <Tooltip
                      title={
                        sortOrder === "asc" ? "Sort ascending (click to reverse)" : "Sort descending (click to reverse)"
                      }
                    >
                      <Box sx={{ display: "flex", alignItems: "center" }}>
                        {sortOrder === "asc" ? (
                          <ArrowUp size={14} color="#64748B" />
                        ) : (
                          <ArrowDown size={14} color="#64748B" />
                        )}
                      </Box>
                    </Tooltip>
                  </InputAdornment>
                }
              >
                {SORT_OPTIONS.map((opt) => {
                  const isCurrent = opt.value === sortField;
                  return (
                    <MenuItem
                      key={opt.value}
                      value={opt.value}
                      onClick={() => {
                        if (isCurrent) {
                          handleToggleSortOrder();
                        }
                      }}
                      sx={{
                        fontSize: "0.85rem",
                        display: "flex",
                        justifyContent: "space-between",
                        alignItems: "center",
                      }}
                    >
                      <span>{opt.label}</span>
                      {isCurrent && (
                        <Typography
                          component="span"
                          sx={{
                            fontSize: "0.85rem",
                            color: "#64748B",
                            fontWeight: 700,
                            ml: 1,
                          }}
                        >
                          {sortOrder === "asc" ? "↑" : "↓"}
                        </Typography>
                      )}
                    </MenuItem>
                  );
                })}
              </Select>
            </FormControl>

            <ToggleButtonGroup
              value={urlView}
              exclusive
              onChange={(_, val) => val && handleToggleView(val)}
              size="small"
              sx={{ height: 32 }}
            >
              <ToggleButton value="cards" sx={{ px: 1 }}>
                <LayoutGrid size={16} />
              </ToggleButton>
              <ToggleButton value="table" sx={{ px: 1 }}>
                <List size={16} />
              </ToggleButton>
            </ToggleButtonGroup>

            <Tooltip title="Refresh live telemetry and probe node states">
              <span>
                <Button
                  id="refresh-nodes-btn"
                  size="small"
                  variant="outlined"
                  onClick={handleRefresh}
                  disabled={isRefreshing}
                  startIcon={<RefreshCw size={14} className={isRefreshing ? "spin" : ""} />}
                  sx={{
                    height: 32,
                    fontSize: "0.8rem",
                    borderRadius: 1,
                    bgcolor: "#FFFFFF",
                    color: "#475569",
                    borderColor: "#CBD5E1",
                    textTransform: "none",
                    fontWeight: 600,
                    "&:hover": {
                      bgcolor: "#F8FAFC",
                      borderColor: "#94A3B8",
                    },
                  }}
                >
                  {isRefreshing ? "Refreshing..." : "Refresh"}
                </Button>
              </span>
            </Tooltip>
          </Box>
        </Box>
        {/* Tag Filters (Always displays All, Offline, Unhealthy, plus managed tags) */}
        <Box
          sx={{
            display: "flex",
            flexWrap: "wrap",
            alignItems: "center",
            gap: 0.8,
            overflowX: "auto",
            flex: 1,
            minWidth: 0,
            pb: { xs: 0.5, md: 0 },
            "-webkit-overflow-scrolling": "touch",
          }}
        >
          {tagFilterItems.map((item) => {
            const isSelected = activeTag === item.id;
            const isOfflineTag = item.id === "$offline";
            const isUnhealthyTag = item.id === "$unhealthy";
            const isNolinkTag = item.id === "$nolink";

            let bg = "#F1F5F9";
            let color = "#475569";
            let hoverBg = "#E2E8F0";

            if (isSelected) {
              if (isOfflineTag) {
                bg = "#DC2626";
                color = "#FFFFFF";
                hoverBg = "#B91C1C";
              } else if (isUnhealthyTag) {
                bg = "#D97706";
                color = "#FFFFFF";
                hoverBg = "#B45309";
              } else if (isNolinkTag) {
                bg = "#9b9b08";
                color = "#FFFFFF";
                hoverBg = "#969668";
              } else {
                bg = "#4F46E5";
                color = "#FFFFFF";
                hoverBg = "#4338CA";
              }
            } else {
              if (isOfflineTag && item.count > 0) {
                bg = "#FEF2F2";
                color = "#DC2626";
                hoverBg = "#FEE2E2";
              } else if (isUnhealthyTag && item.count > 0) {
                bg = "#FFFBEB";
                color = "#B45309";
                hoverBg = "#FEF3C7";
              } else if (isNolinkTag && item.count > 0) {
                bg = "#FFFBEB";
                color = "#9b9b08";
                hoverBg = "#FEF3C7";
              }
            }

            return (
              <Chip
                key={item.id}
                label={`${item.label} (${item.count})`}
                size="small"
                onClick={() => handleSelectTag(item.id)}
                sx={{
                  fontWeight: 500,
                  bgcolor: bg,
                  color: color,
                  borderRadius: 1,
                  cursor: "pointer",
                  transition: "all 0.15s ease-in-out",
                  border:
                    !isSelected && ((isOfflineTag && item.count > 0) || (isUnhealthyTag && item.count > 0))
                      ? isOfflineTag
                        ? "1px solid #FECDD3"
                        : "1px solid #FDE68A"
                      : "1px solid transparent",
                  "&:hover": {
                    bgcolor: hoverBg,
                  },
                }}
              />
            );
          })}
        </Box>
      </Box>

      {/* Nodes Cards View */}
      {urlView === "cards" && (
        <Grid container spacing={2}>
          {sortedNodes.length === 0 && (
            <Grid size={{ xs: 12 }}>
              <Paper
                elevation={0}
                sx={{
                  p: 4,
                  textAlign: "center",
                  borderRadius: 1,
                  border: "1px dashed #CBD5E1",
                  bgcolor: "#FFFFFF",
                }}
              >
                <Server size={32} color="#94A3B8" />
                <Typography variant="body1" sx={{ mt: 1, fontWeight: 600, color: "#475569" }}>
                  No servers match the selected filters
                </Typography>
                <Typography variant="caption" sx={{ color: "#94A3B8", display: "block", mt: 0.5 }}>
                  Try resetting tags or changing your search criteria.
                </Typography>
                {isFiltering && (
                  <Button size="small" variant="outlined" onClick={handleClearFilters} sx={{ mt: 1, borderRadius: 2 }}>
                    Reset Filters
                  </Button>
                )}
              </Paper>
            </Grid>
          )}

          {sortedNodes.map((n) => {
            const live = liveMap.get(n.name);
            const status = nodeStatuses[n.name];
            const isOnline = Boolean(live?.connected ?? status?.connected);
            const downLinksCount = nodeDownLinksCountMap.get(n.name) || 0;
            const agentInstalled = Boolean(
              live?.agent_installed ??
              (status?.connected ||
                Boolean(status?.agent_version && status.agent_version.length > 0) ||
                Boolean(status?.metrics && status.metrics.memory_total_bytes > 0)),
            );

            const metrics = live?.metrics ?? status?.metrics;
            const cpuPercent = metrics?.cpu_percent ?? 0;
            const cpuCores = live?.cpu_cores ?? status?.metrics?.cpu_cores ?? 0;
            const memUsedGB = metrics ? metrics.memory_used_bytes / (1024 * 1024 * 1024) : 0;
            const memTotalGB = metrics ? metrics.memory_total_bytes / (1024 * 1024 * 1024) : 0;
            const memPercent = memTotalGB > 0 ? (memUsedGB / memTotalGB) * 100 : 0;
            const disks = status?.metrics?.disks || status?.disks || [];
            const primaryDisk = disks.find((d) => d.path === "/") || disks[0];
            const diskUsedGB = primaryDisk ? primaryDisk.used_bytes / (1024 * 1024 * 1024) : 0;
            const diskTotalGB = primaryDisk ? primaryDisk.total_bytes / (1024 * 1024 * 1024) : 0;
            const diskPercent = diskTotalGB > 0 ? (diskUsedGB / diskTotalGB) * 100 : 0;
            const primaryIface =
              status?.primary_interface ||
              live?.primary_interface ||
              status?.interfaces?.find((i) => ((i.flags ?? 0) & 1) !== 0)?.name;
            const rxRate = live?.metrics?.net_rx_rate ?? 0;
            const txRate = live?.metrics?.net_tx_rate ?? 0;
            const currentAgentVer = live?.agent_version || status?.agent_version || n.agent_version;
            const isOutdated = isAgentVersionOutdated(currentAgentVer, serverAgentVersion);
            const remoteIp = isOnline ? live?.remote_ip || status?.remote_ip : undefined;
            const nodeBlocks = nodeBlocksMap.get(n.name) || [];

            return (
              <Grid size={{ xs: 12, sm: 6, md: 4, lg: 3, xl: 2.4 }} key={n.name}>
                <Paper
                  elevation={0}
                  onClick={() => navigate(`/nodes/${encodeURIComponent(n.name)}`)}
                  sx={{
                    p: 2.2,
                    borderRadius: 1,
                    border: "1px solid #E2E8F0",
                    bgcolor: "#FFFFFF",
                    display: "flex",
                    flexDirection: "column",
                    gap: 1.8,
                    cursor: "pointer",
                    transition: "all 0.2s ease-in-out",
                    "&:hover": {
                      boxShadow: "0 10px 25px -5px rgba(0, 0, 0, 0.08)",
                      borderColor: "#CBD5E1",
                      transform: "translateY(-2px)",
                    },
                  }}
                >
                  {/* Card Header */}
                  <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "flex-start" }}>
                    <Box sx={{ display: "flex", alignItems: "center", gap: 1.2, minWidth: 0, flex: 1, mr: 1 }}>
                      {/* Pulse Status Dot */}
                      <Box
                        sx={{
                          width: 12,
                          height: 12,
                          borderRadius: "50%",
                          bgcolor: isOnline ? "#10B981" : agentInstalled ? "#EF4444" : "#94A3B8",
                          boxShadow: isOnline ? "0 0 0 3px rgba(16, 185, 129, 0.2)" : "none",
                          flexShrink: 0,
                        }}
                      />
                      <Box sx={{ minWidth: 0, flex: 1 }}>
                        <Box sx={{ display: "flex", alignItems: "center", gap: 0.8, flexWrap: "wrap" }}>
                          <Typography variant="subtitle1" sx={{ fontWeight: 700, color: "#0F172A", lineHeight: 1.2 }}>
                            {n.name}
                          </Typography>
                          <Tooltip title={isFavourite(n.tags) ? "Remove from favourites" : "Add to favourites"}>
                            <IconButton
                              size="small"
                              onClick={(e) => handleToggleFavourite(n, e)}
                              sx={{
                                p: 0.25,
                                color: isFavourite(n.tags) ? "#F59E0B" : "#CBD5E1",
                                "&:hover": { color: "#F59E0B", bgcolor: "#FFFBEB" },
                              }}
                            >
                              <Star size={15} fill={isFavourite(n.tags) ? "#F59E0B" : "none"} />
                            </IconButton>
                          </Tooltip>
                          {(n.is_client || n.is_external) && (
                            <Chip
                              label={n.is_client ? "CLIENT" : "EXTERNAL"}
                              size="small"
                              sx={{
                                height: 18,
                                fontSize: "0.62rem",
                                fontWeight: 800,
                                bgcolor: n.is_client ? "#F0FDFA" : "#FEF3C7",
                                color: n.is_client ? "#0F766E" : "#92400E",
                                border: n.is_client ? "1px solid #99F6E4" : "1px solid #FDE68A",
                                "& .MuiChip-label": { px: 0.5 },
                              }}
                            />
                          )}
                          {n.route_reflector && (
                            <Chip
                              icon={<Radio size={10} style={{ color: "#4338CA", marginLeft: 4 }} />}
                              label="BGP RR"
                              size="small"
                              sx={{
                                height: 18,
                                fontSize: "0.62rem",
                                fontWeight: 800,
                                bgcolor: "#EEF2FF",
                                color: "#4338CA",
                                border: "1px solid #A5B4FC",
                                "& .MuiChip-label": { px: 0.5 },
                              }}
                            />
                          )}
                          {n.enable_dynamic_bird_config && (
                            <Chip
                              icon={<FileCode size={10} style={{ color: "#0D9488", marginLeft: 4 }} />}
                              label="Dynamic"
                              title="Dynamic BIRD"
                              size="small"
                              sx={{
                                height: 18,
                                fontSize: "0.62rem",
                                fontWeight: 800,
                                bgcolor: "#F0FDFA",
                                color: "#0F766E",
                                border: "1px solid #99F6E4",
                                "& .MuiChip-label": { px: 0.5 },
                              }}
                            />
                          )}
                          {nodeBlocks.map((bName) => (
                            <Chip
                              key={bName}
                              icon={<Layers size={11} />}
                              label={bName}
                              size="small"
                              sx={{
                                height: 18,
                                fontSize: "0.65rem",
                                fontWeight: 600,
                                bgcolor: "#EEF2FF",
                                color: "#4F46E5",
                                "& .MuiChip-icon": { color: "#4F46E5", ml: 0.5 },
                              }}
                            />
                          ))}
                        </Box>
                        <Box sx={{ display: "flex", alignItems: "center", gap: 0.8, minWidth: 0, flexWrap: "wrap" }}>
                          {n.host && (
                            <Typography variant="caption" sx={{ color: "#64748B", flexShrink: 0 }}>
                              {n.host}
                            </Typography>
                          )}
                          {remoteIp && (
                            <Tooltip title="Live Agent IP">
                              <Typography
                                variant="caption"
                                className="mono-font"
                                sx={{
                                  color: "#0F766E",
                                  bgcolor: "#F0FDFA",
                                  border: "1px solid #CCFBF1",
                                  px: 0.6,
                                  py: 0.05,
                                  borderRadius: 0.75,
                                  fontSize: "0.68rem",
                                  fontWeight: 600,
                                  lineHeight: 1.4,
                                  flexShrink: 0,
                                }}
                              >
                                {remoteIp}
                              </Typography>
                            </Tooltip>
                          )}
                          {n.caption && n.caption.trim() !== "" && (
                            <Typography
                              variant="caption"
                              sx={{
                                color: "#94A3B8",
                                whiteSpace: "nowrap",
                                overflow: "hidden",
                                textOverflow: "ellipsis",
                                minWidth: 0,
                              }}
                              title={n.caption}
                            >
                              {n.caption}
                            </Typography>
                          )}
                        </Box>
                      </Box>
                    </Box>

                    {/* Requirement 2: Differentiated status chip */}
                    <Box sx={{ textAlign: "right", flexShrink: 0 }}>
                      <Box sx={{ display: "flex", alignItems: "center", justifyContent: "flex-end", gap: 0.6 }}>
                        <Chip
                          label={isOnline ? "Online" : agentInstalled ? "Offline" : "No Agent"}
                          size="small"
                          sx={{
                            bgcolor: isOnline ? "#ECFDF5" : agentInstalled ? "#FEF2F2" : "#F1F5F9",
                            color: isOnline ? "#059669" : agentInstalled ? "#E11D48" : "#64748B",
                            fontWeight: 700,
                            fontSize: "0.7rem",
                            height: 22,
                            border: !agentInstalled ? "1px solid #E2E8F0" : "none",
                          }}
                        />
                        {isOnline && downLinksCount > 0 && (
                          <Tooltip
                            title={`${downLinksCount} ${downLinksCount === 1 ? "link is" : "links are"} currently down`}
                          >
                            <Chip
                              label={`${downLinksCount} down`}
                              size="small"
                              sx={{
                                bgcolor: "#FEF2F2",
                                color: "#DC2626",
                                fontWeight: 700,
                                fontSize: "0.7rem",
                                height: 22,
                                border: "1px solid #FECDD3",
                              }}
                            />
                          </Tooltip>
                        )}
                      </Box>
                      <Typography
                        variant="caption"
                        sx={{ display: "block", color: "#94A3B8", mt: 0.3, fontSize: "0.7rem" }}
                      >
                        {isOnline
                          ? formatUptime(live?.uptime_seconds ?? metrics?.uptime_seconds)
                          : agentInstalled
                            ? "Offline"
                            : "Not Monitored"}
                      </Typography>
                    </Box>
                  </Box>

                  {/* Resource Gauges or No Agent notice */}
                  {agentInstalled ? (
                    <>
                      <Box sx={{ display: "flex", flexDirection: "column", gap: 1.2 }}>
                        {/* CPU */}
                        <Box>
                          <Box sx={{ display: "flex", justifyContent: "space-between", mb: 0.5 }}>
                            <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                              CPU
                            </Typography>
                            <Typography variant="caption" sx={{ fontWeight: 700, color: getCpuColor(cpuPercent) }}>
                              {cpuPercent.toFixed(1)}%
                              {cpuCores > 0 ? ` (${cpuCores} ${cpuCores === 1 ? "Core" : "Cores"})` : ""}
                            </Typography>
                          </Box>
                          <LinearProgress
                            variant="determinate"
                            value={Math.min(100, Math.max(0, cpuPercent))}
                            sx={{
                              height: 6,
                              borderRadius: 1,
                              bgcolor: "#F1F5F9",
                              "& .MuiLinearProgress-bar": {
                                bgcolor: getCpuColor(cpuPercent),
                                borderRadius: 1,
                              },
                            }}
                          />
                        </Box>

                        {/* RAM */}
                        <Box>
                          <Box sx={{ display: "flex", justifyContent: "space-between", mb: 0.5 }}>
                            <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                              RAM
                            </Typography>
                            <Typography variant="caption" sx={{ fontWeight: 700, color: "#334155" }}>
                              {memUsedGB.toFixed(1)} / {memTotalGB.toFixed(1)} GB ({memPercent.toFixed(0)}%)
                            </Typography>
                          </Box>
                          <LinearProgress
                            variant="determinate"
                            value={Math.min(100, Math.max(0, memPercent))}
                            sx={{
                              height: 6,
                              borderRadius: 1,
                              bgcolor: "#F1F5F9",
                              "& .MuiLinearProgress-bar": {
                                bgcolor: memPercent > 85 ? "#E11D48" : "#4F46E5",
                                borderRadius: 1,
                              },
                            }}
                          />
                        </Box>

                        {/* Disk */}
                        {primaryDisk && diskTotalGB > 0 && (
                          <Box>
                            <Box sx={{ display: "flex", justifyContent: "space-between", mb: 0.5 }}>
                              <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                                Disk ({primaryDisk.path})
                              </Typography>
                              <Typography
                                variant="caption"
                                sx={{
                                  fontWeight: 700,
                                  color: diskPercent > 85 ? "#E11D48" : diskPercent > 70 ? "#F59E0B" : "#334155",
                                }}
                              >
                                {diskUsedGB.toFixed(1)} / {diskTotalGB.toFixed(1)} GB ({diskPercent.toFixed(0)}%)
                              </Typography>
                            </Box>
                            <LinearProgress
                              variant="determinate"
                              value={Math.min(100, Math.max(0, diskPercent))}
                              sx={{
                                height: 6,
                                borderRadius: 1,
                                bgcolor: "#F1F5F9",
                                "& .MuiLinearProgress-bar": {
                                  bgcolor: diskPercent > 85 ? "#E11D48" : diskPercent > 70 ? "#F59E0B" : "#10B981",
                                  borderRadius: 1,
                                },
                              }}
                            />
                          </Box>
                        )}
                      </Box>

                      {/* Network Transfer & Load */}
                      <Box
                        sx={{
                          p: 1.2,
                          bgcolor: "#F8FAFC",
                          borderRadius: 1,
                          border: "1px solid #F1F5F9",
                          display: "flex",
                          justifyContent: "space-between",
                          alignItems: "center",
                        }}
                      >
                        <Tooltip
                          title={primaryIface ? `Primary Interface: ${primaryIface}` : "Primary Interface Bandwidth"}
                        >
                          <Box sx={{ display: "flex", alignItems: "center", gap: 0.8 }}>
                            {primaryIface && (
                              <Chip
                                label={primaryIface}
                                size="small"
                                sx={{
                                  height: 18,
                                  fontSize: "0.62rem",
                                  bgcolor: "#EFF6FF",
                                  color: "#2563EB",
                                  fontWeight: 700,
                                  borderRadius: 1,
                                  "& .MuiChip-label": { px: 0.6 },
                                }}
                              />
                            )}
                            <Box sx={{ display: "flex", alignItems: "center", gap: 0.3, color: "#059669" }}>
                              <ArrowDown size={14} />
                              <Typography variant="caption" sx={{ fontWeight: 700 }}>
                                {formatNetRate(rxRate)}
                              </Typography>
                            </Box>
                            <Box sx={{ display: "flex", alignItems: "center", gap: 0.3, color: "#0891B2" }}>
                              <ArrowUp size={14} />
                              <Typography variant="caption" sx={{ fontWeight: 700 }}>
                                {formatNetRate(txRate)}
                              </Typography>
                            </Box>
                          </Box>
                        </Tooltip>

                        <Typography variant="caption" sx={{ color: "#64748B", fontSize: "0.75rem" }}>
                          Load:{" "}
                          <strong>
                            {live?.metrics?.load_1m !== undefined
                              ? live.metrics.load_1m.toFixed(2)
                              : status?.metrics?.load_avg?.[0] !== undefined
                                ? status.metrics.load_avg[0].toFixed(2)
                                : "-"}
                          </strong>
                        </Typography>
                      </Box>
                    </>
                  ) : (
                    /* Distinct No Agent banner */
                    <Box
                      sx={{
                        p: 1,
                        bgcolor: "#F8FAFC",
                        borderRadius: 1,
                        border: "1px dashed #CBD5E1",
                        display: "flex",
                        flexDirection: "column",
                        alignItems: "center",
                        justifyContent: "center",
                        textAlign: "center",
                        gap: 0.6,
                        my: 0.5,
                        minHeight: 120,
                      }}
                    >
                      <Server size={22} color="#94A3B8" />
                      <Typography variant="caption" sx={{ fontWeight: 700, color: "#475569" }}>
                        Agent Not Installed
                      </Typography>
                      <Typography variant="caption" sx={{ color: "#94A3B8", fontSize: "0.7rem", maxWidth: 220 }}>
                        Deploy the Easy42 agent to stream realtime CPU, memory, and telemetry.
                      </Typography>
                    </Box>
                  )}

                  {/* OS / Agent Info Footer & Actions */}
                  <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", pt: 0.5 }}>
                    <Box sx={{ display: "flex", alignItems: "center", gap: 0.8, minWidth: 0, flexWrap: "wrap" }}>
                      <Typography variant="caption" sx={{ color: "#94A3B8", fontSize: "0.7rem" }}>
                        {agentInstalled
                          ? `${live?.os_info || "Linux"}${currentAgentVer ? ` • v${currentAgentVer.replace(/^[vV]/, "")}` : ""}`
                          : n.is_client
                            ? "Client Node"
                            : n.is_external
                              ? "External Node"
                              : "Mesh Managed Node"}
                      </Typography>
                      {agentInstalled && isOutdated && (
                        <Tooltip
                          title={`Agent v${currentAgentVer?.replace(/^[vV]/, "")} is outdated. Latest version is v${serverAgentVersion?.replace(/^[vV]/, "")}`}
                        >
                          <Chip
                            label="Outdated"
                            size="small"
                            sx={{
                              height: 18,
                              fontSize: "0.62rem",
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

                    {/* Actions */}
                    <Box sx={{ display: "flex", gap: 0.8 }}>
                      {!!n.ip &&
                        typeof networkSettings?.data?.node_web_terminal_url === "string" &&
                        /^https?:\/\//i.test(networkSettings.data.node_web_terminal_url.trim()) && (
                          <Tooltip title="Web Terminal">
                            <span>
                              <IconButton
                                size="small"
                                href={networkSettings.data.node_web_terminal_url
                                  .trim()
                                  .replace("%i", encodeURIComponent(n.ip))}
                                target="_blank"
                                rel="noopener noreferrer"
                                sx={{
                                  color: "#4F46E5",
                                  bgcolor: "#EEF2FF",
                                  "&:hover": { bgcolor: "#E0E7FF" },
                                  "&.Mui-disabled": { bgcolor: "#F1F5F9", color: "#CBD5E1" },
                                  p: 0.7,
                                }}
                                onClick={(e) => {
                                  e.stopPropagation();
                                }}
                              >
                                <Terminal size={15} />
                              </IconButton>
                            </span>
                          </Tooltip>
                        )}
                      <Tooltip title={agentInstalled ? "Historical Charts & Telemetry" : "Agent not installed"}>
                        <span>
                          <IconButton
                            size="small"
                            onClick={(e) => {
                              e.stopPropagation();
                              e.preventDefault();
                              navigate(`/nodes/${encodeURIComponent(n.name)}?tab=metrics`);
                            }}
                            href={`/nodes/${encodeURIComponent(n.name)}?tab=metrics`}
                            disabled={!agentInstalled}
                            sx={{
                              color: "#4F46E5",
                              bgcolor: "#EEF2FF",
                              "&:hover": { bgcolor: "#E0E7FF" },
                              "&.Mui-disabled": { bgcolor: "#F1F5F9", color: "#CBD5E1" },
                              p: 0.7,
                            }}
                          >
                            <Activity size={15} />
                          </IconButton>
                        </span>
                      </Tooltip>

                      <Tooltip title="Looking Glass">
                        <IconButton
                          size="small"
                          onClick={(e) => {
                            e.stopPropagation();
                            e.preventDefault();
                            navigate(`/looking-glass/presets?node=${encodeURIComponent(n.name)}`);
                          }}
                          href={`/looking-glass/presets?node=${encodeURIComponent(n.name)}`}
                          sx={{
                            color: "#0891B2",
                            bgcolor: "#ECFEFF",
                            "&:hover": { bgcolor: "#CFFAFE" },
                            p: 0.7,
                          }}
                        >
                          <Compass size={15} />
                        </IconButton>
                      </Tooltip>

                      <Tooltip title="Node Details">
                        <IconButton
                          size="small"
                          onClick={(e) => {
                            e.stopPropagation();
                            e.preventDefault();
                            navigate(`/nodes/${encodeURIComponent(n.name)}`);
                          }}
                          href={`/nodes/${encodeURIComponent(n.name)}`}
                          sx={{
                            color: "#64748B",
                            bgcolor: "#F1F5F9",
                            "&:hover": { bgcolor: "#E2E8F0" },
                            p: 0.7,
                          }}
                        >
                          <Info size={15} />
                        </IconButton>
                      </Tooltip>
                    </Box>
                  </Box>
                </Paper>
              </Grid>
            );
          })}
        </Grid>
      )}

      {/* Nodes Table View */}
      {urlView === "table" && (
        <TableContainer
          component={Paper}
          elevation={0}
          sx={{
            borderRadius: 1,
            border: "1px solid #E2E8F0",
            overflowX: "auto",
          }}
        >
          <Table size="small">
            <TableHead sx={{ bgcolor: "#F8FAFC" }}>
              <TableRow>
                <TableCell
                  sortDirection={sortField === "name" ? sortOrder : false}
                  sx={{ fontWeight: 700, color: "#475569", minWidth: 200 }}
                >
                  <Box sx={{ display: "flex", alignItems: "center", justifyContent: "flex-start", gap: 0 }}>
                    <TableSortLabel
                      active={sortField === "name"}
                      direction={sortField === "name" ? sortOrder : "asc"}
                      onClick={() => handleRequestSort("name")}
                    >
                      Node
                    </TableSortLabel>

                    <FormControl size="small" variant="standard" sx={{ m: 0 }}>
                      <Select
                        value={subView}
                        onChange={(e) => handleSelectSubView(e.target.value as "general" | "network")}
                        onClick={(e) => e.stopPropagation()}
                        onMouseDown={(e) => e.stopPropagation()}
                        disableUnderline
                        sx={{
                          fontSize: "0.75rem",
                          fontWeight: 700,
                          color: subView === "network" ? "#0891B2" : "#4F46E5",
                          bgcolor: subView === "network" ? "#ECFEFF" : "#EEF2FF",
                          border: "1px solid",
                          borderColor: subView === "network" ? "#A5F3FC" : "#C7D2FE",
                          borderRadius: 1,
                          px: 1,
                          py: 0.2,
                          "& .MuiSelect-select": {
                            py: 0,
                            pr: "20px !important",
                            display: "flex",
                            alignItems: "center",
                            gap: 0.5,
                          },
                          "& .MuiSelect-icon": {
                            color: subView === "network" ? "#0891B2" : "#4F46E5",
                            fontSize: "1.1rem",
                            right: 2,
                          },
                        }}
                      >
                        <MenuItem title="General View" value="general" sx={{ fontSize: "0.8rem", fontWeight: 600 }}>
                          <Box sx={{ display: "flex", alignItems: "center", gap: 0.8 }}>
                            <Server size={14} color="#4F46E5" />
                            General
                          </Box>
                        </MenuItem>
                        <MenuItem title="Network View" value="network" sx={{ fontSize: "0.8rem", fontWeight: 600 }}>
                          <Box sx={{ display: "flex", alignItems: "center", gap: 0.8 }}>
                            <Network size={14} color="#0891B2" />
                            Network
                          </Box>
                        </MenuItem>
                      </Select>
                    </FormControl>
                  </Box>
                </TableCell>
                <TableCell
                  sortDirection={sortField === "status" ? sortOrder : false}
                  sx={{ fontWeight: 700, color: "#475569" }}
                >
                  <TableSortLabel
                    active={sortField === "status"}
                    direction={sortField === "status" ? sortOrder : "asc"}
                    onClick={() => handleRequestSort("status")}
                  >
                    Status
                  </TableSortLabel>
                </TableCell>

                {subView === "general" ? (
                  <>
                    <TableCell
                      sortDirection={sortField === "block" ? sortOrder : false}
                      sx={{ fontWeight: 700, color: "#475569" }}
                    >
                      <TableSortLabel
                        active={sortField === "block"}
                        direction={sortField === "block" ? sortOrder : "asc"}
                        onClick={() => handleRequestSort("block")}
                      >
                        Block
                      </TableSortLabel>
                    </TableCell>
                    <TableCell
                      sortDirection={sortField === "host" ? sortOrder : false}
                      sx={{ fontWeight: 700, color: "#475569" }}
                    >
                      <TableSortLabel
                        active={sortField === "host"}
                        direction={sortField === "host" ? sortOrder : "asc"}
                        onClick={() => handleRequestSort("host")}
                      >
                        Host IP
                      </TableSortLabel>
                    </TableCell>
                    <TableCell
                      sortDirection={sortField === "uptime" ? sortOrder : false}
                      sx={{ fontWeight: 700, color: "#475569" }}
                    >
                      <TableSortLabel
                        active={sortField === "uptime"}
                        direction={sortField === "uptime" ? sortOrder : "asc"}
                        onClick={() => handleRequestSort("uptime")}
                      >
                        Uptime
                      </TableSortLabel>
                    </TableCell>
                    <TableCell
                      sortDirection={sortField === "cpu" ? sortOrder : false}
                      sx={{ fontWeight: 700, color: "#475569" }}
                    >
                      <TableSortLabel
                        active={sortField === "cpu"}
                        direction={sortField === "cpu" ? sortOrder : "asc"}
                        onClick={() => handleRequestSort("cpu")}
                      >
                        CPU
                      </TableSortLabel>
                    </TableCell>
                    <TableCell
                      sortDirection={sortField === "memory" ? sortOrder : false}
                      sx={{ fontWeight: 700, color: "#475569" }}
                    >
                      <TableSortLabel
                        active={sortField === "memory"}
                        direction={sortField === "memory" ? sortOrder : "asc"}
                        onClick={() => handleRequestSort("memory")}
                      >
                        Memory
                      </TableSortLabel>
                    </TableCell>
                    <TableCell
                      sortDirection={sortField === "disk" ? sortOrder : false}
                      sx={{ fontWeight: 700, color: "#475569" }}
                    >
                      <TableSortLabel
                        active={sortField === "disk"}
                        direction={sortField === "disk" ? sortOrder : "asc"}
                        onClick={() => handleRequestSort("disk")}
                      >
                        Disk
                      </TableSortLabel>
                    </TableCell>
                    <TableCell
                      sortDirection={sortField === "network" ? sortOrder : false}
                      sx={{ fontWeight: 700, color: "#475569" }}
                    >
                      <TableSortLabel
                        active={sortField === "network"}
                        direction={sortField === "network" ? sortOrder : "asc"}
                        onClick={() => handleRequestSort("network")}
                      >
                        Network Rx / Tx
                      </TableSortLabel>
                    </TableCell>
                  </>
                ) : (
                  <>
                    <TableCell
                      sortDirection={sortField === "asn" ? sortOrder : false}
                      sx={{ fontWeight: 700, color: "#475569" }}
                    >
                      <TableSortLabel
                        active={sortField === "asn"}
                        direction={sortField === "asn" ? sortOrder : "asc"}
                        onClick={() => handleRequestSort("asn")}
                      >
                        ASN
                      </TableSortLabel>
                    </TableCell>
                    <TableCell
                      sortDirection={sortField === "ip" ? sortOrder : false}
                      sx={{ fontWeight: 700, color: "#475569" }}
                    >
                      <TableSortLabel
                        active={sortField === "ip"}
                        direction={sortField === "ip" ? sortOrder : "asc"}
                        onClick={() => handleRequestSort("ip")}
                      >
                        IPv4
                      </TableSortLabel>
                    </TableCell>
                    <TableCell
                      sortDirection={sortField === "ip6" ? sortOrder : false}
                      sx={{ fontWeight: 700, color: "#475569" }}
                    >
                      <TableSortLabel
                        active={sortField === "ip6"}
                        direction={sortField === "ip6" ? sortOrder : "asc"}
                        onClick={() => handleRequestSort("ip6")}
                      >
                        IPv6
                      </TableSortLabel>
                    </TableCell>
                    <TableCell
                      sortDirection={sortField === "external_ip" ? sortOrder : false}
                      sx={{ fontWeight: 700, color: "#475569" }}
                    >
                      <TableSortLabel
                        active={sortField === "external_ip"}
                        direction={sortField === "external_ip" ? sortOrder : "asc"}
                        onClick={() => handleRequestSort("external_ip")}
                      >
                        External IPv4
                      </TableSortLabel>
                    </TableCell>
                    <TableCell
                      sortDirection={sortField === "external_ip6" ? sortOrder : false}
                      sx={{ fontWeight: 700, color: "#475569" }}
                    >
                      <TableSortLabel
                        active={sortField === "external_ip6"}
                        direction={sortField === "external_ip6" ? sortOrder : "asc"}
                        onClick={() => handleRequestSort("external_ip6")}
                      >
                        External IPv6
                      </TableSortLabel>
                    </TableCell>
                    <TableCell
                      sortDirection={sortField === "interface" ? sortOrder : false}
                      sx={{ fontWeight: 700, color: "#475569" }}
                    >
                      <TableSortLabel
                        active={sortField === "interface"}
                        direction={sortField === "interface" ? sortOrder : "asc"}
                        onClick={() => handleRequestSort("interface")}
                      >
                        Interface
                      </TableSortLabel>
                    </TableCell>
                  </>
                )}

                <TableCell sx={{ fontWeight: 700, color: "#475569" }} align="right">
                  Actions
                </TableCell>
              </TableRow>
            </TableHead>
            <TableBody>
              {sortedNodes.length === 0 && (
                <TableRow>
                  <TableCell colSpan={subView === "general" ? 10 : 9} align="center" sx={{ py: 4, color: "#64748B" }}>
                    No servers match the selected filters.
                  </TableCell>
                </TableRow>
              )}

              {sortedNodes.map((n) => {
                const live = liveMap.get(n.name);
                const status = nodeStatuses[n.name];
                const isOnline = Boolean(live?.connected ?? status?.connected);
                const downLinksCount = nodeDownLinksCountMap.get(n.name) || 0;
                const agentInstalled = Boolean(
                  live?.agent_installed ??
                  (status?.connected ||
                    Boolean(status?.agent_version && status.agent_version.length > 0) ||
                    Boolean(status?.metrics && status.metrics.memory_total_bytes > 0)),
                );

                const metrics = live?.metrics ?? status?.metrics;
                const cpuPercent = metrics?.cpu_percent ?? 0;
                const cpuCores = live?.cpu_cores ?? status?.metrics?.cpu_cores ?? 0;
                const memUsedGB = metrics ? metrics.memory_used_bytes / (1024 * 1024 * 1024) : 0;
                const memTotalGB = metrics ? metrics.memory_total_bytes / (1024 * 1024 * 1024) : 0;
                const disks = status?.metrics?.disks || status?.disks || [];
                const primaryDisk = disks.find((d) => d.path === "/") || disks[0];
                const diskUsedGB = primaryDisk ? primaryDisk.used_bytes / (1024 * 1024 * 1024) : 0;
                const diskTotalGB = primaryDisk ? primaryDisk.total_bytes / (1024 * 1024 * 1024) : 0;
                const diskPercent = diskTotalGB > 0 ? (diskUsedGB / diskTotalGB) * 100 : 0;
                const primaryIface =
                  status?.primary_interface ||
                  live?.primary_interface ||
                  status?.interfaces?.find((i) => ((i.flags ?? 0) & 1) !== 0)?.name;
                const rxRate = live?.metrics?.net_rx_rate ?? 0;
                const txRate = live?.metrics?.net_tx_rate ?? 0;
                const nodeBlocks = nodeBlocksMap.get(n.name) || [];
                const mergedPrefixes = getNodeMergedPrefixes(n);
                const currentAgentVer = live?.agent_version || status?.agent_version || n.agent_version;
                const isOutdated = isAgentVersionOutdated(currentAgentVer, serverAgentVersion);
                const remoteIp = isOnline ? live?.remote_ip || status?.remote_ip : undefined;

                return (
                  <TableRow key={n.name} hover>
                    <TableCell>
                      <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                        <Box
                          sx={{
                            width: 8,
                            height: 8,
                            borderRadius: "50%",
                            bgcolor: isOnline ? "#10B981" : agentInstalled ? "#EF4444" : "#94A3B8",
                          }}
                        />
                        <Typography
                          variant="body2"
                          onClick={() => navigate(`/nodes/${encodeURIComponent(n.name)}`)}
                          sx={{
                            fontWeight: 700,
                            color: "#0F172A",
                            cursor: "pointer",
                            "&:hover": { color: "#4F46E5", textDecoration: "underline" },
                            display: "inline-flex",
                            alignItems: "center",
                            gap: 0.6,
                          }}
                        >
                          {n.name}
                        </Typography>
                        <Tooltip title={isFavourite(n.tags) ? "Remove from favourites" : "Add to favourites"}>
                          <IconButton
                            size="small"
                            onClick={(e) => handleToggleFavourite(n, e)}
                            sx={{
                              p: 0.25,
                              color: isFavourite(n.tags) ? "#F59E0B" : "#CBD5E1",
                              "&:hover": { color: "#F59E0B", bgcolor: "#FFFBEB" },
                            }}
                          >
                            <Star size={14} fill={isFavourite(n.tags) ? "#F59E0B" : "none"} />
                          </IconButton>
                        </Tooltip>
                        <Box sx={{ display: "inline-flex", alignItems: "center", gap: 0.5, flexWrap: "wrap" }}>
                          {(n.is_client || n.is_external) && (
                            <Chip
                              label={n.is_client ? "CLIENT" : "EXTERNAL"}
                              size="small"
                              sx={{
                                height: 16,
                                fontSize: "0.58rem",
                                fontWeight: 800,
                                bgcolor: n.is_client ? "#F0FDFA" : "#FEF3C7",
                                color: n.is_client ? "#0F766E" : "#92400E",
                                border: n.is_client ? "1px solid #99F6E4" : "1px solid #FDE68A",
                                px: 0,
                                "& .MuiChip-label": { px: 0.4 },
                              }}
                            />
                          )}
                          {n.route_reflector && (
                            <Chip
                              label="RR"
                              size="small"
                              sx={{
                                height: 16,
                                fontSize: "0.58rem",
                                fontWeight: 800,
                                bgcolor: "#EEF2FF",
                                color: "#4338CA",
                                border: "1px solid #C7D2FE",
                                px: 0,
                                "& .MuiChip-label": { px: 0.4 },
                              }}
                            />
                          )}
                          {n.enable_dynamic_bird_config && (
                            <Chip
                              label="Dynamic"
                              title="Dynamic BIRD"
                              size="small"
                              sx={{
                                height: 16,
                                fontSize: "0.58rem",
                                fontWeight: 800,
                                bgcolor: "#F0FDFA",
                                color: "#0F766E",
                                border: "1px solid #99F6E4",
                                px: 0,
                                "& .MuiChip-label": { px: 0.4 },
                              }}
                            />
                          )}
                        </Box>
                      </Box>
                    </TableCell>
                    <TableCell>
                      <Box sx={{ display: "flex", alignItems: "center", gap: 0.6, flexWrap: "wrap" }}>
                        <Chip
                          label={isOnline ? "Online" : agentInstalled ? "Offline" : "No Agent"}
                          size="small"
                          sx={{
                            bgcolor: isOnline ? "#ECFDF5" : agentInstalled ? "#FEF2F2" : "#F1F5F9",
                            color: isOnline ? "#059669" : agentInstalled ? "#E11D48" : "#64748B",
                            fontWeight: 700,
                            fontSize: "0.7rem",
                            height: 20,
                            border: !agentInstalled ? "1px solid #E2E8F0" : "none",
                          }}
                        />
                        {isOnline && downLinksCount > 0 && (
                          <Tooltip
                            title={`${downLinksCount} ${downLinksCount === 1 ? "link is" : "links are"} currently down`}
                          >
                            <Chip
                              label={`${downLinksCount} down`}
                              size="small"
                              sx={{
                                bgcolor: "#FEF2F2",
                                color: "#DC2626",
                                fontWeight: 700,
                                fontSize: "0.7rem",
                                height: 20,
                                border: "1px solid #FECDD3",
                              }}
                            />
                          </Tooltip>
                        )}
                        {agentInstalled && isOutdated && (
                          <Tooltip
                            title={`Agent v${currentAgentVer?.replace(/^[vV]/, "")} is outdated. Latest version is v${serverAgentVersion?.replace(/^[vV]/, "")}`}
                          >
                            <Chip
                              label="Outdated"
                              size="small"
                              sx={{
                                height: 20,
                                fontSize: "0.65rem",
                                fontWeight: 700,
                                bgcolor: "#FEF3C7",
                                color: "#B45309",
                                border: "1px solid #FCD34D",
                                px: 0,
                                "& .MuiChip-label": { px: 0.5 },
                              }}
                            />
                          </Tooltip>
                        )}
                      </Box>
                    </TableCell>

                    {subView === "general" ? (
                      <>
                        <TableCell>
                          {nodeBlocks.length > 0 ? (
                            nodeBlocks.map((b) => (
                              <Chip
                                key={b}
                                label={b}
                                size="small"
                                sx={{
                                  height: 20,
                                  fontSize: "0.65rem",
                                  fontWeight: 600,
                                  bgcolor: "#EEF2FF",
                                  color: "#4F46E5",
                                  mr: 0.5,
                                }}
                              />
                            ))
                          ) : (
                            <Typography variant="caption" sx={{ color: "#94A3B8" }}>
                              —
                            </Typography>
                          )}
                        </TableCell>
                        <TableCell sx={{ color: "#64748B", fontSize: "0.85rem" }}>
                          {n.host || remoteIp ? (
                            <Box sx={{ display: "flex", flexDirection: "column", gap: 0.3 }}>
                              {n.host && (
                                <Typography variant="body2" sx={{ color: "#64748B", fontSize: "0.85rem" }}>
                                  {n.host}
                                </Typography>
                              )}
                              {remoteIp && (
                                <Box sx={{ display: "inline-flex", alignItems: "center", gap: 0.4 }}>
                                  <Tooltip title="Live Agent IP">
                                    <Typography
                                      variant="caption"
                                      className="mono-font"
                                      sx={{
                                        color: "#0F766E",
                                        bgcolor: "#F0FDFA",
                                        border: "1px solid #CCFBF1",
                                        px: 0.5,
                                        py: 0.05,
                                        borderRadius: 0.75,
                                        fontSize: "0.72rem",
                                        fontWeight: 600,
                                      }}
                                    >
                                      {remoteIp}
                                    </Typography>
                                  </Tooltip>
                                  <Tooltip title={copiedId === `${n.name}-remote-ip` ? "Copied!" : "Copy Live Agent IP"}>
                                    <IconButton
                                      size="small"
                                      onClick={() => handleCopy(`${n.name}-remote-ip`, remoteIp)}
                                      sx={{ p: 0.2, color: copiedId === `${n.name}-remote-ip` ? "#059669" : "#94A3B8" }}
                                    >
                                      {copiedId === `${n.name}-remote-ip` ? <Check size={12} /> : <Copy size={12} />}
                                    </IconButton>
                                  </Tooltip>
                                </Box>
                              )}
                            </Box>
                          ) : (
                            <Typography variant="caption" sx={{ color: "#94A3B8" }}>
                              —
                            </Typography>
                          )}
                        </TableCell>
                        <TableCell sx={{ color: "#64748B", fontSize: "0.85rem" }}>
                          {isOnline
                            ? formatUptime(live?.uptime_seconds ?? metrics?.uptime_seconds)
                            : agentInstalled
                              ? "Offline"
                              : "—"}
                        </TableCell>
                        <TableCell>
                          {agentInstalled ? (
                            <Typography variant="body2" sx={{ fontWeight: 700, color: getCpuColor(cpuPercent) }}>
                              {cpuPercent.toFixed(1)}%
                              {cpuCores > 0 && (
                                <Typography
                                  component="span"
                                  variant="caption"
                                  sx={{ color: "#64748B", fontWeight: 500, ml: 0.5 }}
                                >
                                  ({cpuCores}C)
                                </Typography>
                              )}
                            </Typography>
                          ) : (
                            <Typography variant="body2" sx={{ color: "#94A3B8" }}>
                              —
                            </Typography>
                          )}
                        </TableCell>
                        <TableCell sx={{ color: "#334155", fontSize: "0.85rem" }}>
                          {agentInstalled && memTotalGB > 0 ? (
                            `${memUsedGB.toFixed(1)} / ${memTotalGB.toFixed(1)} GB`
                          ) : (
                            <Typography variant="body2" sx={{ color: "#94A3B8" }}>
                              —
                            </Typography>
                          )}
                        </TableCell>
                        <TableCell sx={{ color: "#334155", fontSize: "0.85rem" }}>
                          {agentInstalled && primaryDisk && diskTotalGB > 0 ? (
                            <Box sx={{ display: "flex", flexDirection: "column", gap: 0.3, minWidth: 95 }}>
                              <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "baseline" }}>
                                <Typography
                                  variant="caption"
                                  sx={{ fontWeight: 600, color: "#334155", fontSize: "0.75rem" }}
                                >
                                  {diskUsedGB.toFixed(1)} / {diskTotalGB.toFixed(1)} GB
                                </Typography>
                                <Typography
                                  variant="caption"
                                  sx={{
                                    fontWeight: 700,
                                    fontSize: "0.7rem",
                                    color: diskPercent > 85 ? "#E11D48" : diskPercent > 70 ? "#F59E0B" : "#059669",
                                  }}
                                >
                                  {diskPercent.toFixed(0)}%
                                </Typography>
                              </Box>
                              <LinearProgress
                                variant="determinate"
                                value={Math.min(100, Math.max(0, diskPercent))}
                                sx={{
                                  height: 4,
                                  borderRadius: 1,
                                  bgcolor: "#F1F5F9",
                                  "& .MuiLinearProgress-bar": {
                                    bgcolor: diskPercent > 85 ? "#E11D48" : diskPercent > 70 ? "#F59E0B" : "#10B981",
                                    borderRadius: 1,
                                  },
                                }}
                              />
                            </Box>
                          ) : (
                            <Typography variant="body2" sx={{ color: "#94A3B8" }}>
                              —
                            </Typography>
                          )}
                        </TableCell>
                        <TableCell>
                          {agentInstalled ? (
                            <Box sx={{ display: "flex", flexDirection: "column", gap: 0.3 }}>
                              <Box sx={{ display: "flex", alignItems: "center", gap: 0.8 }}>
                                <Typography variant="caption" sx={{ color: "#059669", fontWeight: 700 }}>
                                  ↓ {formatNetRate(rxRate)}
                                </Typography>
                                <Typography variant="caption" sx={{ color: "#0891B2", fontWeight: 700 }}>
                                  ↑ {formatNetRate(txRate)}
                                </Typography>
                              </Box>
                              {primaryIface && (
                                <Typography
                                  variant="caption"
                                  className="mono-font"
                                  sx={{ color: "#64748B", fontSize: "0.68rem" }}
                                >
                                  {primaryIface} (primary)
                                </Typography>
                              )}
                            </Box>
                          ) : (
                            <Typography variant="body2" sx={{ color: "#94A3B8" }}>
                              —
                            </Typography>
                          )}
                        </TableCell>
                      </>
                    ) : (
                      <>
                        {/* ASN */}
                        <TableCell>
                          {n.asn ? (
                            <Box sx={{ display: "flex", alignItems: "center", gap: 0.5 }}>
                              <Typography
                                variant="body2"
                                className="mono-font"
                                sx={{ fontWeight: 600, color: "#4F46E5", fontSize: "0.82rem" }}
                              >
                                AS{n.asn}
                              </Typography>
                              <Tooltip title={copiedId === `${n.name}-asn` ? "Copied!" : "Copy ASN"}>
                                <IconButton
                                  size="small"
                                  onClick={() => handleCopy(`${n.name}-asn`, String(n.asn))}
                                  sx={{ p: 0.2, color: copiedId === `${n.name}-asn` ? "#059669" : "#94A3B8" }}
                                >
                                  {copiedId === `${n.name}-asn` ? <Check size={12} /> : <Copy size={12} />}
                                </IconButton>
                              </Tooltip>
                            </Box>
                          ) : (
                            <Typography variant="caption" sx={{ color: "#94A3B8" }}>
                              —
                            </Typography>
                          )}
                        </TableCell>

                        {/* IPv4 (ip) + static_routes / routes */}
                        <TableCell>
                          <NetworkIpCell
                            nodeName={n.name}
                            ip={n.ip}
                            ipColor="#0F172A"
                            copyKeyPrefix="ip"
                            copyTooltip="Copy IPv4"
                            prefixes={mergedPrefixes.v4}
                            copiedId={copiedId}
                            onCopy={handleCopy}
                          />
                        </TableCell>

                        {/* IPv6 (ip6) + static_routes / routes */}
                        <TableCell>
                          <NetworkIpCell
                            nodeName={n.name}
                            ip={n.ip6}
                            ipColor="#0891B2"
                            copyKeyPrefix="ip6"
                            copyTooltip="Copy IPv6"
                            prefixes={mergedPrefixes.v6}
                            copiedId={copiedId}
                            onCopy={handleCopy}
                          />
                        </TableCell>

                        {/* External IPv4 (external_ip) */}
                        <TableCell>
                          {n.external_ip ? (
                            <Box sx={{ display: "flex", alignItems: "center", gap: 0.5 }}>
                              <Typography
                                variant="body2"
                                className="mono-font"
                                sx={{ fontWeight: 600, color: "#7C3AED", fontSize: "0.82rem" }}
                              >
                                {n.external_ip}
                              </Typography>
                              <Tooltip title={copiedId === `${n.name}-ext-ip` ? "Copied!" : "Copy External IPv4"}>
                                <IconButton
                                  size="small"
                                  onClick={() => handleCopy(`${n.name}-ext-ip`, n.external_ip!)}
                                  sx={{ p: 0.2, color: copiedId === `${n.name}-ext-ip` ? "#059669" : "#94A3B8" }}
                                >
                                  {copiedId === `${n.name}-ext-ip` ? <Check size={12} /> : <Copy size={12} />}
                                </IconButton>
                              </Tooltip>
                            </Box>
                          ) : (
                            <Typography variant="caption" sx={{ color: "#94A3B8" }}>
                              —
                            </Typography>
                          )}
                        </TableCell>

                        {/* External IPv6 (external_ip6) */}
                        <TableCell>
                          {n.external_ip6 ? (
                            <Box sx={{ display: "flex", alignItems: "center", gap: 0.5 }}>
                              <Typography
                                variant="body2"
                                className="mono-font"
                                sx={{ fontWeight: 600, color: "#7C3AED", fontSize: "0.82rem" }}
                              >
                                {n.external_ip6}
                              </Typography>
                              <Tooltip title={copiedId === `${n.name}-ext-ip6` ? "Copied!" : "Copy External IPv6"}>
                                <IconButton
                                  size="small"
                                  onClick={() => handleCopy(`${n.name}-ext-ip6`, n.external_ip6!)}
                                  sx={{ p: 0.2, color: copiedId === `${n.name}-ext-ip6` ? "#059669" : "#94A3B8" }}
                                >
                                  {copiedId === `${n.name}-ext-ip6` ? <Check size={12} /> : <Copy size={12} />}
                                </IconButton>
                              </Tooltip>
                            </Box>
                          ) : (
                            <Typography variant="caption" sx={{ color: "#94A3B8" }}>
                              —
                            </Typography>
                          )}
                        </TableCell>

                        {/* Interface (interface) */}
                        <TableCell>
                          {n.interface || primaryIface ? (
                            <Box sx={{ display: "flex", alignItems: "center", gap: 0.5 }}>
                              <Typography
                                variant="body2"
                                className="mono-font"
                                sx={{ fontWeight: 600, color: "#0F172A", fontSize: "0.82rem" }}
                              >
                                {n.interface || primaryIface}
                              </Typography>
                              <Tooltip title={copiedId === `${n.name}-iface` ? "Copied!" : "Copy Interface"}>
                                <IconButton
                                  size="small"
                                  onClick={() => handleCopy(`${n.name}-iface`, (n.interface || primaryIface)!)}
                                  sx={{ p: 0.2, color: copiedId === `${n.name}-iface` ? "#059669" : "#94A3B8" }}
                                >
                                  {copiedId === `${n.name}-iface` ? <Check size={12} /> : <Copy size={12} />}
                                </IconButton>
                              </Tooltip>
                            </Box>
                          ) : (
                            <Typography variant="caption" sx={{ color: "#94A3B8" }}>
                              —
                            </Typography>
                          )}
                        </TableCell>
                      </>
                    )}

                    <TableCell align="right">
                      {!!n.ip &&
                        typeof networkSettings?.data?.node_web_terminal_url === "string" &&
                        /^https?:\/\//i.test(networkSettings.data.node_web_terminal_url.trim()) && (
                          <Tooltip title="Web Terminal">
                            <span>
                              <IconButton
                                size="small"
                                href={networkSettings.data.node_web_terminal_url
                                  .trim()
                                  .replace("%i", encodeURIComponent(n.ip))}
                                target="_blank"
                                rel="noopener noreferrer"
                                sx={{
                                  color: "#4F46E5",
                                  "&.Mui-disabled": { color: "#CBD5E1" },
                                }}
                              >
                                <Terminal size={16} />
                              </IconButton>
                            </span>
                          </Tooltip>
                        )}
                      <Tooltip title={agentInstalled ? "Historical Charts & Telemetry" : "Agent not installed"}>
                        <span>
                          <IconButton
                            size="small"
                            href={`/nodes/${encodeURIComponent(n.name)}?tab=metrics`}
                            onClick={(e) => {
                              e.preventDefault();
                              e.stopPropagation();
                              navigate(`/nodes/${encodeURIComponent(n.name)}?tab=metrics`);
                            }}
                            disabled={!agentInstalled}
                            sx={{
                              color: "#4F46E5",
                              "&.Mui-disabled": { color: "#CBD5E1" },
                            }}
                          >
                            <Activity size={16} />
                          </IconButton>
                        </span>
                      </Tooltip>
                      <Tooltip title="Looking Glass">
                        <IconButton
                          size="small"
                          href={`/looking-glass/presets?node=${encodeURIComponent(n.name)}`}
                          onClick={(e) => {
                            e.stopPropagation();
                            e.preventDefault();
                            navigate(`/looking-glass/presets?node=${encodeURIComponent(n.name)}`);
                          }}
                          sx={{ color: "#0891B2" }}
                        >
                          <Compass size={16} />
                        </IconButton>
                      </Tooltip>
                      <Tooltip title="Node Details">
                        <IconButton
                          size="small"
                          href={`/nodes/${encodeURIComponent(n.name)}`}
                          onClick={(e) => {
                            e.preventDefault();
                            e.stopPropagation();
                            navigate(`/nodes/${encodeURIComponent(n.name)}`);
                          }}
                          sx={{ color: "#64748B" }}
                        >
                          <Info size={16} />
                        </IconButton>
                      </Tooltip>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </TableContainer>
      )}
    </Box>
  );
};
