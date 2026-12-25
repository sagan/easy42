import React, { useState } from "react";
import {
  Drawer,
  Box,
  Typography,
  IconButton,
  Button,
  Chip,
  Divider,
  CircularProgress,
  Alert,
  Dialog,
  DialogTitle,
  DialogContent,
  DialogActions,
  TextField,
  LinearProgress,
  Tooltip,
} from "@mui/material";
import {
  X,
  Trash2,
  RefreshCw,
  Server,
  Globe,
  HardDrive,
  Shield,
  Activity,
  Edit2,
  Tag,
  Network,
  FileCode,
  Wrench,
  Radio,
  Compass,
  RotateCcw,
  FileText,
  Check,
  Copy,
  Cpu,
  Camera,
  AlertTriangle,
  Download,
  Laptop,
  QrCode,
} from "lucide-react";
import { api } from "../../api/client";
import { downloadTextFile } from "../../utils/common";
import { Node, NodeStatus } from "../../types/api";
import { useMesh } from "../../context/MeshContext";
import { isAgentVersionOutdated } from "../../utils/version";
import { ClientWgQrModal } from "../Modals/ClientWgQrModal";

const formatBytes = (bytes?: number): string => {
  if (!bytes || isNaN(bytes) || bytes <= 0) return "0B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  const i = Math.floor(Math.log(bytes) / Math.log(1024));
  const val = bytes / Math.pow(1024, i);
  return `${val >= 10 || i === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[i]}`;
};

const formatUptime = (seconds?: number): string => {
  if (!seconds || seconds <= 0) return "Just started";
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${minutes}m`;
  return `${minutes}m`;
};
import { MarkdownView } from "../Common/MarkdownView";
import { Dn42InfoCard } from "../Nodes/Dn42InfoCard";
import { isDn42ExternalNode } from "../../utils/dn42";

interface NodeDetailDrawerProps {
  node: Node | null;
  status?: NodeStatus;
  open: boolean;
  onClose: () => void;
  onEditNode: (node: Node) => void;
  onRenameNode?: (node: Node) => void;
  onNodeDeleted: (name: string) => void;
  onStatusRefreshed: (status: NodeStatus) => void;
  onOpenDetails: (nodeName: string) => void;
  onOpenHelper?: (nodeName: string) => void;
  onOpenLookingGlass?: (nodeName: string) => void;
  onUpdateNodeState?: (nodeName: string) => Promise<void>;
  onSyncNode?: (nodeName: string) => void;
  onNodeUpdated?: (node: Node) => void;
}

export const NodeDetailDrawer: React.FC<NodeDetailDrawerProps> = ({
  node,
  status,
  open,
  onClose,
  onEditNode,
  onRenameNode,
  onNodeDeleted,
  onStatusRefreshed,
  onOpenDetails,
  onOpenHelper,
  onOpenLookingGlass,
  onUpdateNodeState,
  onSyncNode,
  onNodeUpdated,
}) => {
  const { serverAgentVersion, links, loadData, openCreateClientNode } = useMesh();
  const [resettingIPv6, setResettingIPv6] = useState(false);
  const isAgentMode = Boolean(
    node?.mode === "agent" || node?.agent_token || status?.mode === "agent" || status?.connected,
  );
  const [refreshing, setRefreshing] = useState(false);
  const [updatingState, setUpdatingState] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [viewingBird, setViewingBird] = useState(false);
  const [qrModalOpen, setQrModalOpen] = useState(false);
  const [birdConfig, setBirdConfig] = useState<string | null>(null);
  const [loadingBird, setLoadingBird] = useState(false);
  const [viewingNftables, setViewingNftables] = useState(false);
  const [nftablesConfig, setNftablesConfig] = useState<string | null>(null);
  const [loadingNftables, setLoadingNftables] = useState(false);
  const [restartingWg, setRestartingWg] = useState(false);
  const [restartingBird, setRestartingBird] = useState(false);
  const [actionSuccess, setActionSuccess] = useState<string | null>(null);

  const [isEditingNote, setIsEditingNote] = useState(false);
  const [noteDraft, setNoteDraft] = useState("");
  const [savingNote, setSavingNote] = useState(false);
  const [noteTab, setNoteTab] = useState<"write" | "preview">("write");

  // Copied text tooltip state
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  const handleCopy = (key: string, text: string) => {
    navigator.clipboard.writeText(text);
    setCopiedKey(key);
    setTimeout(() => setCopiedKey(null), 2000);
  };

  React.useEffect(() => {
    if (node) {
      setNoteDraft(node.note || "");
      setIsEditingNote(false);
      setNoteTab("write");
    }
  }, [node?.name, node?.note]);

  if (!node) return null;

  const handleRestartAllWg = async () => {
    if (
      !window.confirm(
        `Are you sure you want to restart all WireGuard interfaces on node "${node.name}"? This may temporarily disrupt traffic.`,
      )
    ) {
      return;
    }
    setRestartingWg(true);
    setError(null);
    setActionSuccess(null);
    try {
      const res = await api.restartNodeWg(node.name);
      setActionSuccess(res.message || "WireGuard interfaces restarted successfully");
      const updated = await api.refreshNodeStatus(node.name);
      onStatusRefreshed(updated);
      setTimeout(() => setActionSuccess(null), 4000);
    } catch (err: unknown) {
      const e = err as Error;
      setError(e.message || "Failed to restart WireGuard interfaces");
    } finally {
      setRestartingWg(false);
    }
  };

  const handleSaveNote = async () => {
    if (!node) return;
    setSavingNote(true);
    setError(null);
    try {
      const updated = await api.updateNode(node.name, {
        ...node,
        note: noteDraft.trim() || undefined,
      });
      onNodeUpdated?.(updated);
      setIsEditingNote(false);
      setActionSuccess("Note saved successfully");
      setTimeout(() => setActionSuccess(null), 3000);
    } catch (err: unknown) {
      const e = err as Error;
      setError(e.message || "Failed to save note");
    } finally {
      setSavingNote(false);
    }
  };

  const handleRestartBird = async () => {
    if (
      !window.confirm(
        `Are you sure you want to restart the BIRD routing service on node "${node.name}"? This will restart BGP sessions.`,
      )
    ) {
      return;
    }
    setRestartingBird(true);
    setError(null);
    setActionSuccess(null);
    try {
      const res = await api.restartNodeBird(node.name);
      setActionSuccess(res.message || "BIRD routing service restarted successfully");
      setTimeout(() => setActionSuccess(null), 4000);
    } catch (err: unknown) {
      const e = err as Error;
      setError(e.message || "Failed to restart BIRD");
    } finally {
      setRestartingBird(false);
    }
  };

  const handleOpenBirdConfig = async () => {
    setViewingBird(true);
    setLoadingBird(true);
    try {
      const res = await api.getNodeBirdConfig(node.name);
      setBirdConfig(res.config);
    } catch (err: unknown) {
      const e = err as Error;
      setBirdConfig(`# Failed to load BIRD config: ${e.message}`);
    } finally {
      setLoadingBird(false);
    }
  };

  const handleOpenNftablesConfig = async () => {
    setViewingNftables(true);
    setLoadingNftables(true);
    try {
      const res = await api.getNodeNftablesConfig(node.name);
      setNftablesConfig(res.config);
    } catch (err: unknown) {
      const e = err as Error;
      setNftablesConfig(`# Failed to load nftables config: ${e.message}`);
    } finally {
      setLoadingNftables(false);
    }
  };

  const handleRefresh = async () => {
    setRefreshing(true);
    setError(null);
    try {
      const updated = await api.refreshNodeStatus(node.name);
      onStatusRefreshed(updated);
    } catch (err: unknown) {
      const e = err as Error;
      setError(e.message || "Failed to refresh status");
    } finally {
      setRefreshing(false);
    }
  };

  const handleUpdateNodeState = async () => {
    if (!onUpdateNodeState) return;
    setUpdatingState(true);
    setError(null);
    try {
      await onUpdateNodeState(node.name);
    } catch (err: unknown) {
      const e = err as Error;
      setError(e.message || "Failed to update node state");
    } finally {
      setUpdatingState(false);
    }
  };

  const handleDelete = async () => {
    if (!window.confirm(`Are you sure you want to remove node "${node.name}" and all its connected links?`)) {
      return;
    }
    setDeleting(true);
    try {
      await api.deleteNode(node.name);
      onNodeDeleted(node.name);
      onClose();
    } catch (err: unknown) {
      const e = err as Error;
      setError(e.message || "Failed to delete node");
    } finally {
      setDeleting(false);
    }
  };

  return (
    <Drawer
      anchor="right"
      open={open}
      onClose={onClose}
      slotProps={{ paper: {
        sx: {
          width: { xs: "100%", sm: 420 },
          backgroundColor: "#FFFFFF",
          borderLeft: "1px solid #E2E8F0",
          p: 1,
        },
      } }}
    >
      {/* Header */}
      <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 1 }}>
        <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
          <Box
            sx={{
              width: 38,
              height: 38,
              borderRadius: 1,
              backgroundColor: "rgba(79, 70, 229, 0.1)",
              display: "flex",
              alignItems: "center",
              justifyContent: "center",
              color: "#4F46E5",
            }}
          >
            <Server size={20} />
          </Box>
          <Box>
            <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
              <Typography variant="h6" sx={{ fontWeight: 700, lineHeight: 1.2, color: "#0F172A" }}>
                {node.name}
              </Typography>
              {node.route_reflector && (
                <Chip
                  icon={<Radio size={10} style={{ color: "#4338CA", marginLeft: 4 }} />}
                  label="BGP RR"
                  size="small"
                  sx={{
                    height: 18,
                    fontSize: "0.62rem",
                    fontWeight: 800,
                    backgroundColor: "#EEF2FF",
                    color: "#4338CA",
                    border: "1px solid #A5B4FC",
                    "& .MuiChip-label": { px: 0.5 },
                  }}
                />
              )}
              {node.is_external && (
                <Chip
                  label="Ext"
                  title="External"
                  size="small"
                  sx={{
                    height: 18,
                    fontSize: "0.62rem",
                    fontWeight: 800,
                    bgcolor: "#FEF3C7",
                    color: "#92400E",
                    border: "1px solid #fedb4d",
                    "& .MuiChip-label": { px: 0.5 },
                  }}
                />
              )}
              {node.is_client && (
                <Chip
                  icon={<Laptop size={10} style={{ color: "#0D9488", marginLeft: 4 }} />}
                  label="Client"
                  size="small"
                  sx={{
                    height: 18,
                    fontSize: "0.62rem",
                    fontWeight: 800,
                    backgroundColor: "#F0FDFA",
                    color: "#0F766E",
                    border: "1px solid #99F6E4",
                    "& .MuiChip-label": { px: 0.5 },
                  }}
                />
              )}
              {node.enable_dynamic_bird_config && (
                <Chip
                  icon={<FileCode size={10} style={{ color: "#0D9488", marginLeft: 4 }} />}
                  label="Dynamic"
                  title="Dynamic BIRD"
                  size="small"
                  sx={{
                    height: 18,
                    fontSize: "0.62rem",
                    fontWeight: 800,
                    backgroundColor: "#F0FDFA",
                    color: "#0F766E",
                    border: "1px solid #99F6E4",
                    "& .MuiChip-label": { px: 0.5 },
                  }}
                />
              )}
            </Box>
            <Typography variant="caption" className="mono-font" sx={{ color: "#64748B" }}>
              {node.is_client ? `Gateway: ${node.client_parent || "—"}` : node.host}
            </Typography>
            {node.caption && node.caption.trim() !== "" && (
              <Typography variant="caption" sx={{ color: "#94A3B8", display: "block", mt: 0.2 }}>
                {node.caption}
              </Typography>
            )}
          </Box>
        </Box>

        <Box sx={{ display: "flex", alignItems: "center", gap: 0.5 }}>
          {!node.is_external && !node.is_client && onSyncNode && (
            <IconButton
              id="sync-node-header-btn"
              title="Sync Node"
              size="small"
              onClick={() => onSyncNode(node.name)}
              sx={{ color: "#4F46E5", "&:hover": { backgroundColor: "rgba(79, 70, 229, 0.08)" } }}
            >
              <RefreshCw size={18} />
            </IconButton>
          )}
          {onRenameNode && (
            <IconButton
              id="rename-node-header-btn"
              title="Rename Node"
              size="small"
              onClick={() => onRenameNode(node)}
              sx={{ color: "#4F46E5", "&:hover": { backgroundColor: "rgba(79, 70, 229, 0.08)" } }}
            >
              <Tag size={18} />
            </IconButton>
          )}

          <IconButton
            size="small"
            title="Edit Node"
            onClick={() => onEditNode(node)}
            sx={{ color: "#4F46E5", "&:hover": { backgroundColor: "rgba(79, 70, 229, 0.08)" } }}
          >
            <Edit2 size={18} />
          </IconButton>

          <IconButton size="small" onClick={onClose} sx={{ color: "#94A3B8" }}>
            <X size={20} />
          </IconButton>
        </Box>
      </Box>

      <Divider sx={{ borderColor: "#E2E8F0", mb: 1 }} />

      {/* Quick Specs */}
      <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
        <Typography variant="caption" sx={{ color: "#475569", fontWeight: 700, letterSpacing: "0.5px" }}>
          NODE CONFIGURATION
        </Typography>

        <Box sx={{ display: "grid", gridTemplateColumns: node.ip6 ? "1fr 1fr" : "1fr 1fr", gap: 1 }}>
          <Box sx={{ p: 1, borderRadius: 1, backgroundColor: "#F8FAFC", border: "1px solid #E2E8F0" }}>
            <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
              <Typography variant="caption" sx={{ color: "#64748B", display: "flex", alignItems: "center", gap: 0.5 }}>
                <Globe size={12} /> Main IPv4
              </Typography>
              {node.ip && (
                <Tooltip title={copiedKey === "ip4" ? "Copied!" : "Copy IPv4"}>
                  <IconButton size="small" onClick={() => handleCopy("ip4", node.ip!)} sx={{ p: 0.2 }}>
                    {copiedKey === "ip4" ? <Check size={13} color="#059669" /> : <Copy size={13} />}
                  </IconButton>
                </Tooltip>
              )}
            </Box>
            <Typography variant="body2" className="mono-font" sx={{ fontWeight: 600, color: "#0891B2", mt: 0.5 }}>
              {node.ip}
            </Typography>
          </Box>

          <Box sx={{ p: 1, borderRadius: 1, backgroundColor: "#F8FAFC", border: "1px solid #E2E8F0" }}>
            <Typography variant="caption" sx={{ color: "#64748B", display: "flex", alignItems: "center", gap: 0.5 }}>
              <HardDrive size={12} /> Interface
            </Typography>
            <Typography variant="body2" className="mono-font" sx={{ fontWeight: 600, color: "#0F172A", mt: 0.5 }}>
              {node.interface}
            </Typography>
          </Box>
        </Box>

        {node.ip6 ? (
          <Box sx={{ p: 1, borderRadius: 1, backgroundColor: "#F8FAFC", border: "1px solid #E2E8F0" }}>
            <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
              <Typography variant="caption" sx={{ color: "#64748B", display: "flex", alignItems: "center", gap: 0.5 }}>
                <Globe size={12} /> Main IPv6
              </Typography>
              <Tooltip title={copiedKey === "ip6" ? "Copied!" : "Copy IPv6"}>
                <IconButton size="small" onClick={() => handleCopy("ip6", node.ip6!)} sx={{ p: 0.2 }}>
                  {copiedKey === "ip6" ? <Check size={13} color="#059669" /> : <Copy size={13} />}
                </IconButton>
              </Tooltip>
            </Box>
            <Typography variant="body2" className="mono-font" sx={{ fontWeight: 600, color: "#0891B2", mt: 0.5 }}>
              {node.ip6}
            </Typography>
          </Box>
        ) : null}

        {node.external_ip ? (
          <Box sx={{ p: 1, borderRadius: 1, backgroundColor: "#F8FAFC", border: "1px solid #E2E8F0" }}>
            <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
              <Typography variant="caption" sx={{ color: "#64748B", display: "flex", alignItems: "center", gap: 0.5 }}>
                <Globe size={12} /> External IPv4 (DN42)
              </Typography>
              <Tooltip title={copiedKey === "ext_ip4" ? "Copied!" : "Copy IPv4"}>
                <IconButton size="small" onClick={() => handleCopy("ext_ip4", node.external_ip!)} sx={{ p: 0.2 }}>
                  {copiedKey === "ext_ip4" ? <Check size={13} color="#059669" /> : <Copy size={13} />}
                </IconButton>
              </Tooltip>
            </Box>
            <Typography variant="body2" className="mono-font" sx={{ fontWeight: 600, color: "#7C3AED", mt: 0.5 }}>
              {node.external_ip}
            </Typography>
          </Box>
        ) : null}

        {node.external_ip6 ? (
          <Box sx={{ p: 1, borderRadius: 1, backgroundColor: "#F8FAFC", border: "1px solid #E2E8F0" }}>
            <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
              <Typography variant="caption" sx={{ color: "#64748B", display: "flex", alignItems: "center", gap: 0.5 }}>
                <Globe size={12} /> External IPv6 (DN42)
              </Typography>
              <Tooltip title={copiedKey === "ext_ip6" ? "Copied!" : "Copy IPv6"}>
                <IconButton size="small" onClick={() => handleCopy("ext_ip6", node.external_ip6!)} sx={{ p: 0.2 }}>
                  {copiedKey === "ext_ip6" ? <Check size={13} color="#059669" /> : <Copy size={13} />}
                </IconButton>
              </Tooltip>
            </Box>
            <Typography variant="body2" className="mono-font" sx={{ fontWeight: 600, color: "#7C3AED", mt: 0.5 }}>
              {node.external_ip6}
            </Typography>
          </Box>
        ) : null}

        <Box sx={{ p: 1, borderRadius: 1, backgroundColor: "#F8FAFC", border: "1px solid #E2E8F0" }}>
          <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
            <Typography variant="caption" sx={{ color: "#64748B", display: "flex", alignItems: "center", gap: 0.5 }}>
              <Shield size={12} /> AS Number
            </Typography>
            {node.asn !== undefined && node.asn !== null && (
              <Tooltip title={copiedKey === "asn" ? "Copied!" : "Copy ASN"}>
                <IconButton size="small" onClick={() => handleCopy("asn", String(node.asn))} sx={{ p: 0.2 }}>
                  {copiedKey === "asn" ? <Check size={13} color="#059669" /> : <Copy size={13} />}
                </IconButton>
              </Tooltip>
            )}
          </Box>
          <Typography variant="body2" className="mono-font" sx={{ fontWeight: 700, color: "#4F46E5", mt: 0.5 }}>
            AS{node.asn}
          </Typography>
        </Box>

        {/* Node Tags */}
        <Box sx={{ p: 1, borderRadius: 1, backgroundColor: "#F8FAFC", border: "1px solid #E2E8F0" }}>
          <Typography
            variant="caption"
            sx={{ color: "#64748B", display: "flex", alignItems: "center", gap: 0.5, mb: 0.5 }}
          >
            <Tag size={12} /> Tags
          </Typography>
          {node.tags && node.tags.length > 0 ? (
            <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.5, mt: 0.5 }}>
              {node.tags.map((tag) => (
                <Chip
                  key={tag}
                  label={`#${tag}`}
                  size="small"
                  sx={{
                    height: 22,
                    fontSize: "0.7rem",
                    fontWeight: 600,
                    backgroundColor: "rgba(8, 145, 178, 0.08)",
                    color: "#0891B2",
                    border: "1px solid rgba(8, 145, 178, 0.25)",
                  }}
                />
              ))}
            </Box>
          ) : (
            <Typography variant="caption" sx={{ color: "#94A3B8", fontStyle: "italic", display: "block", mt: 0.5 }}>
              No tags assigned
            </Typography>
          )}
        </Box>

        {/* DN42 Info Card */}
        {isDn42ExternalNode(node) && <Dn42InfoCard asn={node.asn} variant="drawer" />}

        {/* Node Markdown Note Card */}
        <Box sx={{ p: 1, borderRadius: 1, backgroundColor: "#F8FAFC", border: "1px solid #E2E8F0" }}>
          <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 1.2 }}>
            <Typography
              variant="caption"
              sx={{
                color: "#475569",
                fontWeight: 700,
                display: "flex",
                alignItems: "center",
                gap: 0.8,
                letterSpacing: "0.5px",
              }}
            >
              <FileText size={14} color="#4F46E5" /> NODE NOTE (MARKDOWN)
            </Typography>

            {!isEditingNote ? (
              <Button
                id="edit-node-note-btn"
                size="small"
                variant="outlined"
                startIcon={<Edit2 size={12} />}
                onClick={() => {
                  setNoteDraft(node.note || "");
                  setIsEditingNote(true);
                  setNoteTab("write");
                }}
                sx={{
                  fontSize: "0.72rem",
                  py: 0.2,
                  px: 1,
                  textTransform: "none",
                  fontWeight: 600,
                  borderRadius: 1,
                  borderColor: "#CBD5E1",
                  color: "#4F46E5",
                  "&:hover": { borderColor: "#4F46E5", backgroundColor: "rgba(79, 70, 229, 0.04)" },
                }}
              >
                {node.note ? "Edit Note" : "Add Note"}
              </Button>
            ) : (
              <Box sx={{ display: "flex", gap: 0.5, alignItems: "center" }}>
                <Button
                  size="small"
                  variant={noteTab === "write" ? "contained" : "text"}
                  onClick={() => setNoteTab("write")}
                  sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                >
                  Write
                </Button>
                <Button
                  size="small"
                  variant={noteTab === "preview" ? "contained" : "text"}
                  onClick={() => setNoteTab("preview")}
                  sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                >
                  Preview
                </Button>
              </Box>
            )}
          </Box>

          {!isEditingNote ? (
            <Box
              sx={{
                p: 1,
                borderRadius: 1,
                backgroundColor: "#FFFFFF",
                border: "1px solid #E2E8F0",
                maxHeight: 280,
                overflowY: "auto",
              }}
            >
              <MarkdownView
                content={node.note}
                emptyText="No note recorded for this node. Click 'Add Note' to add documentation or notes."
              />
            </Box>
          ) : (
            <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
              {noteTab === "write" ? (
                <TextField
                  fullWidth
                  multiline
                  minRows={3}
                  maxRows={10}
                  size="small"
                  placeholder="Input arbitrary markdown format text, use ```json block to store structured object..."
                  value={noteDraft}
                  onChange={(e) => setNoteDraft(e.target.value)}
                  disabled={savingNote}
                  sx={{
                    backgroundColor: "#FFFFFF",
                    borderRadius: 1,
                    "& .MuiInputBase-root": {
                      fontSize: "0.825rem",
                      fontFamily: "'JetBrains Mono', 'Fira Code', monospace",
                    },
                  }}
                />
              ) : (
                <Box
                  sx={{
                    p: 1,
                    borderRadius: 1,
                    backgroundColor: "#FFFFFF",
                    border: "1px solid #E2E8F0",
                    minHeight: 80,
                    maxHeight: 220,
                    overflowY: "auto",
                  }}
                >
                  <MarkdownView content={noteDraft} emptyText="No markdown content written yet" />
                </Box>
              )}
              <Box sx={{ display: "flex", justifyContent: "flex-end", gap: 1, mt: 0.5 }}>
                <Button
                  size="small"
                  onClick={() => setIsEditingNote(false)}
                  disabled={savingNote}
                  sx={{ fontSize: "0.75rem", textTransform: "none", color: "#64748B" }}
                >
                  Cancel
                </Button>
                <Button
                  id="save-node-note-btn"
                  size="small"
                  variant="contained"
                  color="primary"
                  onClick={handleSaveNote}
                  disabled={savingNote}
                  startIcon={savingNote ? <CircularProgress size={12} color="inherit" /> : <Check size={12} />}
                  sx={{ fontSize: "0.75rem", textTransform: "none", fontWeight: 600, px: 1 }}
                >
                  {savingNote ? "Saving..." : "Save Note"}
                </Button>
              </Box>
            </Box>
          )}
        </Box>

        {/* External Entrypoints */}
        <Box>
          <Typography
            variant="caption"
            sx={{ color: "#475569", fontWeight: 700, mb: 1, display: "block", letterSpacing: "0.5px" }}
          >
            ENTRYPOINTS ({node.entrypoints?.length || 0})
          </Typography>
          <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
            {node.entrypoints && node.entrypoints.length > 0 ? (
              node.entrypoints.map((ep, i) => (
                <Box
                  key={i}
                  sx={{
                    p: 1.2,
                    borderRadius: 1,
                    backgroundColor: "#F8FAFC",
                    border: "1px solid #E2E8F0",
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "space-between",
                  }}
                >
                  <Typography
                    variant="caption"
                    className="mono-font"
                    sx={{ color: ep.ip ? "#0891B2" : "#D97706", fontWeight: 600 }}
                  >
                    {ep.ip || "Strictly NAT (Outbound only)"}
                  </Typography>
                  <Box sx={{ display: "flex", gap: 0.5, alignItems: "center" }}>
                    {ep.ports && ep.ports.length > 0 && (
                      <Chip
                        label={`Port ${ep.ports[0].range || ep.ports[0].external_port || ep.ports[0].port}`}
                        size="small"
                        variant="outlined"
                        sx={{ fontSize: "0.65rem", height: 20 }}
                      />
                    )}
                    {ep.mtu && (
                      <Chip
                        label={`MTU ${ep.mtu}`}
                        size="small"
                        variant="outlined"
                        sx={{ fontSize: "0.65rem", height: 20 }}
                      />
                    )}
                    <Chip label={ep.tags?.join(", ") || "default"} size="small" sx={{ fontSize: "0.65rem" }} />
                  </Box>
                </Box>
              ))
            ) : (
              <Typography variant="caption" sx={{ color: "#94A3B8", fontStyle: "italic" }}>
                No entrypoints configured
              </Typography>
            )}
          </Box>
        </Box>

        {/* BIRD / BGP Routing */}
        <Box>
          <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 1 }}>
            <Typography
              variant="caption"
              sx={{
                color: "#475569",
                fontWeight: 700,
                letterSpacing: "0.5px",
                display: "flex",
                alignItems: "center",
                gap: 0.8,
              }}
            >
              <Network size={14} color="#4F46E5" /> ROUTING (BIRD & BGP)
            </Typography>
            <Button
              size="small"
              variant="text"
              startIcon={<FileCode size={13} />}
              onClick={handleOpenBirdConfig}
              sx={{ fontSize: "0.7rem", py: 0.2, px: 1, color: "#4F46E5", fontWeight: 600 }}
            >
              View Config
            </Button>
          </Box>

          <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
            {/* Kernel Routing Table */}
            <Box
              sx={{
                p: 1.2,
                borderRadius: 1,
                backgroundColor: "#F8FAFC",
                border: "1px solid #E2E8F0",
                display: "flex",
                justifyContent: "space-between",
                alignItems: "center",
              }}
            >
              <Typography variant="caption" sx={{ color: "#64748B" }}>
                Export Table:
              </Typography>
              <Chip
                label={`Table ${node.table ?? 254}`}
                size="small"
                sx={{
                  height: 20,
                  fontSize: "0.7rem",
                  fontWeight: 600,
                  backgroundColor: "rgba(79, 70, 229, 0.08)",
                  color: "#4F46E5",
                }}
              />
            </Box>

            {node.external_table && node.external_table !== (node.table ?? 254) ? (
              <Box
                sx={{
                  p: 1.2,
                  borderRadius: 1,
                  backgroundColor: "#F8FAFC",
                  border: "1px solid #E2E8F0",
                  display: "flex",
                  justifyContent: "space-between",
                  alignItems: "center",
                }}
              >
                <Typography variant="caption" sx={{ color: "#64748B" }}>
                  External Export Table:
                </Typography>
                <Chip
                  label={`Table ${node.external_table}`}
                  size="small"
                  sx={{
                    height: 20,
                    fontSize: "0.7rem",
                    fontWeight: 600,
                    backgroundColor: "rgba(139, 92, 246, 0.1)",
                    color: "#7C3AED",
                  }}
                />
              </Box>
            ) : null}

            {node.internet_table && node.internet_table !== (node.table ?? 254) ? (
              <Box
                sx={{
                  p: 1.2,
                  borderRadius: 1,
                  backgroundColor: "#F8FAFC",
                  border: "1px solid #E2E8F0",
                  display: "flex",
                  justifyContent: "space-between",
                  alignItems: "center",
                }}
              >
                <Typography variant="caption" sx={{ color: "#64748B" }}>
                  Internet Export Table:
                </Typography>
                <Chip
                  label={`Table ${node.internet_table}`}
                  size="small"
                  sx={{
                    height: 20,
                    fontSize: "0.7rem",
                    fontWeight: 600,
                    backgroundColor: "rgba(16, 185, 129, 0.1)",
                    color: "#059669",
                  }}
                />
              </Box>
            ) : null}

            {node.metric !== undefined && node.metric !== null ? (
              <Box
                sx={{
                  p: 1.2,
                  borderRadius: 1,
                  backgroundColor: "#F8FAFC",
                  border: "1px solid #E2E8F0",
                  display: "flex",
                  justifyContent: "space-between",
                  alignItems: "center",
                }}
              >
                <Typography variant="caption" sx={{ color: "#64748B" }}>
                  Kernel Metric:
                </Typography>
                <Chip
                  label={`Metric ${node.metric}`}
                  size="small"
                  sx={{
                    height: 20,
                    fontSize: "0.7rem",
                    fontWeight: 600,
                    backgroundColor: "rgba(59, 130, 246, 0.1)",
                    color: "#2563EB",
                  }}
                />
              </Box>
            ) : null}

            {node.enable_fa ? (
              <Box
                sx={{
                  p: 1.2,
                  borderRadius: 1,
                  backgroundColor: "#F8FAFC",
                  border: "1px solid #E2E8F0",
                  display: "flex",
                  justifyContent: "space-between",
                  alignItems: "center",
                }}
              >
                <Typography variant="caption" sx={{ color: "#64748B" }}>
                  FlapAlerted Peering:
                </Typography>
                <Chip
                  label="Enabled"
                  size="small"
                  sx={{
                    height: 20,
                    fontSize: "0.7rem",
                    fontWeight: 600,
                    backgroundColor: "rgba(79, 70, 229, 0.08)",
                    color: "#4F46E5",
                  }}
                />
              </Box>
            ) : null}

            {node.update_hosts ? (
              <Box
                sx={{
                  p: 1.2,
                  borderRadius: 1,
                  backgroundColor: "#F8FAFC",
                  border: "1px solid #E2E8F0",
                  display: "flex",
                  justifyContent: "space-between",
                  alignItems: "center",
                }}
              >
                <Typography variant="caption" sx={{ color: "#64748B" }}>
                  Update Hosts:
                </Typography>
                <Chip
                  label="Enabled"
                  size="small"
                  sx={{
                    height: 20,
                    fontSize: "0.7rem",
                    fontWeight: 600,
                    backgroundColor: "rgba(79, 70, 229, 0.08)",
                    color: "#4F46E5",
                  }}
                />
              </Box>
            ) : null}

            {node.extra_hosts ? (
              <Box
                sx={{
                  p: 1.2,
                  borderRadius: 1,
                  backgroundColor: "#F8FAFC",
                  border: "1px solid #E2E8F0",
                  display: "flex",
                  flexDirection: "column",
                  gap: 0.5,
                }}
              >
                <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                  <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                    Extra Hosts:
                  </Typography>
                  <Chip
                    label="Configured"
                    size="small"
                    sx={{
                      height: 18,
                      fontSize: "0.65rem",
                      fontWeight: 600,
                      backgroundColor: "rgba(16, 185, 129, 0.08)",
                      color: "#059669",
                    }}
                  />
                </Box>
                <Box
                  component="pre"
                  sx={{
                    m: 0,
                    p: 0.8,
                    borderRadius: 1,
                    backgroundColor: "#0F172A",
                    color: "#38BDF8",
                    fontSize: "0.68rem",
                    fontFamily: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace",
                    overflowX: "auto",
                    maxHeight: 100,
                  }}
                >
                  {node.extra_hosts}
                </Box>
              </Box>
            ) : null}

            {node.route_reflector ? (
              <Box
                sx={{
                  p: 1.2,
                  borderRadius: 1,
                  backgroundColor: "#EEF2FF",
                  border: "1px solid #C7D2FE",
                  display: "flex",
                  justifyContent: "space-between",
                  alignItems: "center",
                }}
              >
                <Box sx={{ display: "flex", alignItems: "center", gap: 0.8 }}>
                  <Radio size={14} color="#4F46E5" />
                  <Typography variant="caption" sx={{ color: "#312E81", fontWeight: 700 }}>
                    BGP Route Reflector:
                  </Typography>
                </Box>
                <Chip
                  label="Enabled (rr client)"
                  size="small"
                  sx={{
                    height: 20,
                    fontSize: "0.7rem",
                    fontWeight: 700,
                    backgroundColor: "#4F46E5",
                    color: "#FFFFFF",
                  }}
                />
              </Box>
            ) : null}

            {node.enable_dynamic_bird_config ? (
              <Box
                sx={{
                  p: 1.2,
                  borderRadius: 1,
                  backgroundColor: "#F0FDFA",
                  border: "1px solid #99F6E4",
                  display: "flex",
                  justifyContent: "space-between",
                  alignItems: "center",
                }}
              >
                <Box sx={{ display: "flex", alignItems: "center", gap: 0.8 }}>
                  <FileCode size={14} color="#0D9488" />
                  <Typography variant="caption" sx={{ color: "#0F766E", fontWeight: 700 }}>
                    Dynamic BIRD Config:
                  </Typography>
                </Box>
                <Chip
                  label="Enabled (/etc/bird_easy42_dynamic.conf)"
                  size="small"
                  sx={{
                    height: 20,
                    fontSize: "0.7rem",
                    fontWeight: 700,
                    backgroundColor: "#0D9488",
                    color: "#FFFFFF",
                  }}
                />
              </Box>
            ) : null}

            {node.custom_network_script ? (
              <Box
                sx={{
                  p: 1.2,
                  borderRadius: 1,
                  backgroundColor: "#F8FAFC",
                  border: "1px solid #E2E8F0",
                  display: "flex",
                  justifyContent: "space-between",
                  alignItems: "center",
                }}
              >
                <Typography variant="caption" sx={{ color: "#64748B" }}>
                  Custom Network Script:
                </Typography>
                <Chip
                  label="Configured"
                  size="small"
                  sx={{
                    height: 20,
                    fontSize: "0.7rem",
                    fontWeight: 600,
                    backgroundColor: "rgba(16, 185, 129, 0.1)",
                    color: "#059669",
                  }}
                />
              </Box>
            ) : null}

            {/* Static Routes */}
            <Box sx={{ p: 1.2, borderRadius: 1, backgroundColor: "#F8FAFC", border: "1px solid #E2E8F0" }}>
              <Typography variant="caption" sx={{ color: "#64748B", display: "block", mb: 0.5 }}>
                Static BGP Prefixes:
              </Typography>
              {node.static_routes && node.static_routes.length > 0 ? (
                <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.5 }}>
                  {node.static_routes.map((sr) => (
                    <Chip
                      key={sr}
                      label={sr}
                      size="small"
                      className="mono-font"
                      sx={{ height: 20, fontSize: "0.65rem", backgroundColor: "#EDE9FE", color: "#6D28D9" }}
                    />
                  ))}
                </Box>
              ) : (
                <Typography variant="caption" sx={{ color: "#94A3B8", fontStyle: "italic" }}>
                  None configured
                </Typography>
              )}
            </Box>

            {/* Kernel Route Imports */}
            <Box sx={{ p: 1.2, borderRadius: 1, backgroundColor: "#F8FAFC", border: "1px solid #E2E8F0" }}>
              <Typography variant="caption" sx={{ color: "#64748B", display: "block", mb: 0.5 }}>
                Kernel Table Imports ({node.routes?.length || 0}):
              </Typography>
              {node.routes && node.routes.length > 0 ? (
                <Box sx={{ display: "flex", flexDirection: "column", gap: 0.8 }}>
                  {node.routes.map((rule, idx) => (
                    <Box
                      key={idx}
                      sx={{ p: 0.8, borderRadius: 1, backgroundColor: "#FFFFFF", border: "1px solid #CBD5E1" }}
                    >
                      <Box sx={{ display: "flex", alignItems: "center", gap: 0.8, mb: 0.4 }}>
                        <Chip
                          label={`Table ${rule.table}`}
                          size="small"
                          sx={{ height: 18, fontSize: "0.65rem", fontWeight: 600 }}
                        />
                      </Box>
                      <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.4 }}>
                        {rule.prefixes?.map((p) => (
                          <Chip
                            key={p}
                            label={p}
                            size="small"
                            variant="outlined"
                            className="mono-font"
                            sx={{ height: 18, fontSize: "0.62rem" }}
                          />
                        ))}
                      </Box>
                    </Box>
                  ))}
                </Box>
              ) : (
                <Typography variant="caption" sx={{ color: "#94A3B8", fontStyle: "italic" }}>
                  None configured
                </Typography>
              )}
            </Box>
          </Box>
        </Box>

        {/* Nftables Firewall & NAT */}
        {!node.is_external && !node.is_client && (
          <Box sx={{ mt: 1 }}>
            <Box
              sx={{
                display: "flex",
                justifyContent: "space-between",
                alignItems: "center",
                mb: 1,
              }}
            >
              <Typography
                variant="caption"
                sx={{
                  color: "#64748B",
                  fontWeight: 700,
                  letterSpacing: "0.05em",
                  display: "flex",
                  alignItems: "center",
                  gap: 0.8,
                }}
              >
                <Shield size={14} color="#E11D48" /> FIREWALL & NAT (NFTABLES)
              </Typography>
              <Button
                size="small"
                variant="text"
                startIcon={<FileCode size={13} />}
                onClick={handleOpenNftablesConfig}
                sx={{ fontSize: "0.7rem", py: 0.2, px: 1, color: "#E11D48", fontWeight: 600 }}
              >
                View Rules
              </Button>
            </Box>

            <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
              <Box
                sx={{
                  p: 1.2,
                  borderRadius: 1,
                  backgroundColor: "#F8FAFC",
                  border: "1px solid #E2E8F0",
                  display: "flex",
                  justifyContent: "space-between",
                  alignItems: "center",
                }}
              >
                <Typography variant="body2" sx={{ color: "#475569", fontSize: "0.78rem" }}>
                  Destination File
                </Typography>
                <Typography
                  variant="body2"
                  className="mono-font"
                  sx={{ fontWeight: 600, color: "#0F172A", fontSize: "0.78rem" }}
                >
                  /etc/easy42.nft
                </Typography>
              </Box>
            </Box>
          </Box>
        )}

        {/* Runtime Status */}

        {status && (
          <Box sx={{ mt: 1 }}>
            <Typography
              variant="caption"
              sx={{ color: "#475569", fontWeight: 700, mb: 1, display: "block", letterSpacing: "0.5px" }}
            >
              RUNTIME STATUS
            </Typography>
            <Box
              sx={{
                p: 1,
                borderRadius: 1,
                backgroundColor: isAgentMode && !status.connected ? "#FEF2F2" : "#F8FAFC",
                border: "1px solid",
                borderColor: isAgentMode && !status.connected ? "#FECDD3" : "#E2E8F0",
                display: "flex",
                flexDirection: "column",
                gap: 1,
              }}
            >
              <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
                <Typography
                  variant="caption"
                  sx={{ color: isAgentMode && !status.connected ? "#991B1B" : "#64748B", fontWeight: 600 }}
                >
                  Connectivity:
                </Typography>
                {isAgentMode ? (
                  <Chip
                    icon={<Activity size={12} />}
                    label={status.connected ? "Online" : "Unreachable"}
                    size="small"
                    color={status.connected ? "success" : "error"}
                    sx={{ height: 20, fontSize: "0.7rem", fontWeight: 700 }}
                  />
                ) : (
                  <Chip
                    label="SSH Standard"
                    size="small"
                    sx={{
                      height: 20,
                      fontSize: "0.7rem",
                      fontWeight: 600,
                      backgroundColor: "#F1F5F9",
                      color: "#475569",
                      border: "1px solid #E2E8F0",
                    }}
                  />
                )}
              </Box>

              {/* Monitoring Mode Row */}
              <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
                <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                  Mode:
                </Typography>
                {isAgentMode ? (
                  <Chip
                    icon={
                      status.connected ? (
                        <Box
                          sx={{
                            width: 6,
                            height: 6,
                            borderRadius: "50%",
                            backgroundColor: "#10B981",
                            ml: 0.5,
                            boxShadow: "0 0 4px #10B981",
                          }}
                        />
                      ) : (
                        <AlertTriangle size={11} style={{ color: "#DC2626", marginLeft: 4 }} />
                      )
                    }
                    label={status.connected ? "Agent Live" : "Agent Offline"}
                    size="small"
                    sx={{
                      height: 20,
                      fontSize: "0.7rem",
                      fontWeight: 700,
                      backgroundColor: status.connected ? "#ECFDF5" : "#FEE2E2",
                      color: status.connected ? "#059669" : "#DC2626",
                      border: status.connected ? "1px solid #A7F3D0" : "1px solid #FECDD3",
                    }}
                  />
                ) : (
                  <Chip
                    icon={<Camera size={11} style={{ color: "#64748B", marginLeft: 4 }} />}
                    label="SSH Snapshot"
                    size="small"
                    sx={{
                      height: 20,
                      fontSize: "0.7rem",
                      fontWeight: 600,
                      backgroundColor: "#F1F5F9",
                      color: "#475569",
                      border: "1px solid #E2E8F0",
                    }}
                  />
                )}
              </Box>

              {/* Informational note when in SSH Snapshot mode */}
              {!isAgentMode && !node.is_external && !node.is_client && (
                <Box
                  sx={{
                    p: 1,
                    backgroundColor: "rgba(241, 245, 249, 0.7)",
                    borderRadius: 1,
                    border: "1px dashed #CBD5E1",
                  }}
                >
                  <Typography
                    variant="caption"
                    sx={{ color: "#475569", display: "block", fontSize: "0.7rem", lineHeight: 1.35 }}
                  >
                    <strong>Note:</strong> Status was fetched from last manual refresh (SSH snapshot). For continuous
                    live telemetry and automatic status updates, install the Easy42 Agent.
                  </Typography>
                </Box>
              )}

              {/* Agent Version if present */}
              {status.agent_version && (
                <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
                  <Typography variant="caption" sx={{ color: "#64748B" }}>
                    Agent Version:
                  </Typography>
                  <Box sx={{ display: "flex", alignItems: "center", gap: 0.8 }}>
                    <Typography variant="caption" className="mono-font" sx={{ color: "#0F172A", fontWeight: 600 }}>
                      {status.agent_version.startsWith("v") ? status.agent_version : `v${status.agent_version}`}
                    </Typography>
                    {isAgentVersionOutdated(status.agent_version, serverAgentVersion) && (
                      <Tooltip
                        title={`Agent v${status.agent_version.replace(/^[vV]/, "")} is outdated. Latest version is v${serverAgentVersion?.replace(/^[vV]/, "")}`}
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
                            "& .MuiChip-label": { px: 0.5 },
                          }}
                        />
                      </Tooltip>
                    )}
                  </Box>
                </Box>
              )}

              {/* Live Telemetry Metrics Card (when agent is working and metrics are present) */}
              {status.metrics && (
                <Box
                  sx={{
                    mt: 0.5,
                    p: 1.25,
                    backgroundColor: "#FFFFFF",
                    borderRadius: 1,
                    border: "1px solid #A7F3D0",
                    display: "flex",
                    flexDirection: "column",
                    gap: 1,
                  }}
                >
                  <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
                    <Box sx={{ display: "flex", alignItems: "center", gap: 0.5 }}>
                      <Cpu size={13} color="#059669" />
                      <Typography variant="caption" sx={{ fontWeight: 700, color: "#065F46" }}>
                        Live System Metrics
                      </Typography>
                    </Box>
                    {status.metrics.uptime_seconds ? (
                      <Typography variant="caption" sx={{ fontSize: "0.68rem", color: "#64748B" }}>
                        Up: {formatUptime(status.metrics.uptime_seconds)}
                      </Typography>
                    ) : null}
                  </Box>

                  {/* CPU Usage Bar */}
                  <Box>
                    <Box sx={{ display: "flex", justifyContent: "space-between", mb: 0.25 }}>
                      <Typography variant="caption" sx={{ fontSize: "0.7rem", color: "#64748B" }}>
                        CPU Usage:
                      </Typography>
                      <Typography
                        variant="caption"
                        className="mono-font"
                        sx={{
                          fontSize: "0.72rem",
                          fontWeight: 700,
                          color:
                            status.metrics.cpu_percent > 85
                              ? "#DC2626"
                              : status.metrics.cpu_percent > 60
                                ? "#D97706"
                                : "#059669",
                        }}
                      >
                        {status.metrics.cpu_percent.toFixed(1)}%
                        {status.metrics.cpu_cores
                          ? ` (${status.metrics.cpu_cores} ${status.metrics.cpu_cores === 1 ? "Core" : "Cores"})`
                          : ""}
                      </Typography>
                    </Box>
                    <LinearProgress
                      variant="determinate"
                      value={Math.min(100, Math.max(0, status.metrics.cpu_percent))}
                      sx={{
                        height: 6,
                        borderRadius: 1,
                        backgroundColor: "#E2E8F0",
                        "& .MuiLinearProgress-bar": {
                          backgroundColor:
                            status.metrics.cpu_percent > 85
                              ? "#DC2626"
                              : status.metrics.cpu_percent > 60
                                ? "#D97706"
                                : "#10B981",
                        },
                      }}
                    />
                  </Box>

                  {/* Memory Usage Bar */}
                  {status.metrics.memory_total_bytes > 0 && (
                    <Box>
                      <Box sx={{ display: "flex", justifyContent: "space-between", mb: 0.25 }}>
                        <Typography variant="caption" sx={{ fontSize: "0.7rem", color: "#64748B" }}>
                          Memory Usage:
                        </Typography>
                        <Typography
                          variant="caption"
                          className="mono-font"
                          sx={{ fontSize: "0.72rem", fontWeight: 700, color: "#0F172A" }}
                        >
                          {formatBytes(status.metrics.memory_used_bytes)} /{" "}
                          {formatBytes(status.metrics.memory_total_bytes)} (
                          {Math.round((status.metrics.memory_used_bytes / status.metrics.memory_total_bytes) * 100)}%)
                        </Typography>
                      </Box>
                      <LinearProgress
                        variant="determinate"
                        value={Math.min(
                          100,
                          Math.max(0, (status.metrics.memory_used_bytes / status.metrics.memory_total_bytes) * 100),
                        )}
                        sx={{
                          height: 6,
                          borderRadius: 1,
                          backgroundColor: "#E2E8F0",
                          "& .MuiLinearProgress-bar": { backgroundColor: "#0284C7" },
                        }}
                      />
                    </Box>
                  )}

                  {/* Disk Usage */}
                  {(status.metrics.disks || status.disks)?.map((disk) => {
                    const pct = disk.total_bytes > 0 ? (disk.used_bytes / disk.total_bytes) * 100 : 0;
                    return (
                      <Box key={disk.path} sx={{ mb: 1 }}>
                        <Box sx={{ display: "flex", justifyContent: "space-between", mb: 0.25 }}>
                          <Typography variant="caption" sx={{ fontSize: "0.7rem", color: "#64748B" }}>
                            Disk Usage ({disk.path}):
                          </Typography>
                          <Typography
                            variant="caption"
                            className="mono-font"
                            sx={{ fontSize: "0.72rem", fontWeight: 700, color: "#0F172A" }}
                          >
                            {formatBytes(disk.used_bytes)} / {formatBytes(disk.total_bytes)} ({Math.round(pct)}%)
                          </Typography>
                        </Box>
                        <LinearProgress
                          variant="determinate"
                          value={Math.min(100, Math.max(0, pct))}
                          sx={{
                            height: 6,
                            borderRadius: 1,
                            backgroundColor: "#E2E8F0",
                            "& .MuiLinearProgress-bar": {
                              backgroundColor: pct > 85 ? "#E11D48" : pct > 70 ? "#F59E0B" : "#10B981",
                            },
                          }}
                        />
                      </Box>
                    );
                  })}

                  {/* Load Average */}
                  {status.metrics.load_avg && status.metrics.load_avg.length > 0 && (
                    <Box sx={{ display: "flex", justifyContent: "space-between", pt: 0.25 }}>
                      <Typography variant="caption" sx={{ fontSize: "0.7rem", color: "#64748B" }}>
                        Load Average (1/5/15m):
                      </Typography>
                      <Typography
                        variant="caption"
                        className="mono-font"
                        sx={{ fontSize: "0.72rem", fontWeight: 600, color: "#334155" }}
                      >
                        {status.metrics.load_avg.map((v) => v.toFixed(2)).join(", ")}
                      </Typography>
                    </Box>
                  )}
                </Box>
              )}

              {!status.connected && status.error && (
                <Box sx={{ mt: 0.5, p: 1, backgroundColor: "#FFFFFF", borderRadius: 1, border: "1px solid #FECDD3" }}>
                  <Typography variant="caption" sx={{ color: "#991B1B", fontWeight: 700, display: "block", mb: 0.25 }}>
                    SSH Connection Error:
                  </Typography>
                  <Typography
                    variant="caption"
                    className="mono-font"
                    sx={{ color: "#DC2626", display: "block", wordBreak: "break-all", fontSize: "0.68rem" }}
                  >
                    {status.error}
                  </Typography>
                </Box>
              )}

              {status.hostname && (
                <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
                  <Typography variant="caption" sx={{ color: "#64748B" }}>
                    Remote Hostname:
                  </Typography>
                  <Typography variant="caption" className="mono-font" sx={{ color: "#0F172A" }}>
                    {status.hostname}
                  </Typography>
                </Box>
              )}
              {status.wg_interfaces && status.wg_interfaces.length > 0 && (
                <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
                  <Typography variant="caption" sx={{ color: "#64748B" }}>
                    WireGuard Interfaces:
                  </Typography>
                  <Typography variant="caption" className="mono-font" sx={{ color: "#059669", fontWeight: 600 }}>
                    {[...status.wg_interfaces]
                      .sort((a, b) =>
                        (a.name || "").localeCompare(b.name || "", undefined, { numeric: true, sensitivity: "base" }),
                      )
                      .map((w) => w.name)
                      .join(", ")}
                  </Typography>
                </Box>
              )}
              {status.interfaces && status.interfaces.length > 0 && (
                <Box sx={{ mt: 1, pt: 1, borderTop: "1px dashed #E2E8F0" }}>
                  <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 700, display: "block", mb: 0.5 }}>
                    Network Interfaces:
                  </Typography>
                  <Box sx={{ display: "flex", flexDirection: "column", gap: 0.5 }}>
                    {[...status.interfaces]
                      .sort((a, b) =>
                        (a.name || "").localeCompare(b.name || "", undefined, { numeric: true, sensitivity: "base" }),
                      )
                      .map((inf) => {
                        const isPrimary = ((inf.flags ?? 0) & 1) !== 0;
                        const isPhysical = ((inf.flags ?? 0) & 2) !== 0;
                        return (
                          <Box
                            key={inf.name}
                            sx={{
                              display: "flex",
                              alignItems: "center",
                              justifyContent: "space-between",
                              p: 0.5,
                              borderRadius: 1,
                              bgcolor: isPrimary ? "#EFF6FF" : "#F8FAFC",
                            }}
                          >
                            <Box sx={{ display: "flex", alignItems: "center", gap: 0.8 }}>
                              <Typography
                                variant="caption"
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
                            <Typography
                              variant="caption"
                              sx={{ color: inf.up ? "#059669" : "#94A3B8", fontWeight: 600 }}
                            >
                              {inf.up ? "UP" : "DOWN"}
                            </Typography>
                          </Box>
                        );
                      })}
                  </Box>
                </Box>
              )}
            </Box>
          </Box>
        )}

        {node.is_client &&
          (() => {
            const clientLink = links.find(
              (l) =>
                (l.from.name === node.name && l.to.name === node.client_parent) ||
                (l.to.name === node.name && l.from.name === node.client_parent),
            );
            const clientEnd = clientLink
              ? clientLink.from.name === node.name
                ? clientLink.from
                : clientLink.to
              : undefined;
            const parentEnd = clientLink
              ? clientLink.from.name === node.name
                ? clientLink.to
                : clientLink.from
              : undefined;
            if (!clientLink || !clientEnd || !parentEnd) return null;
            return (
              <Box
                sx={{
                  p: 1.5,
                  borderRadius: 2,
                  border: "1px solid #99F6E4",
                  backgroundColor: "#F0FDFA",
                  display: "flex",
                  flexDirection: "column",
                  gap: 1,
                }}
              >
                <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
                  <Typography variant="caption" sx={{ fontWeight: 700, color: "#0F766E", textTransform: "uppercase" }}>
                    WireGuard Tunnel Addresses
                  </Typography>
                  <Button
                    size="small"
                    variant="outlined"
                    disabled={resettingIPv6}
                    startIcon={resettingIPv6 ? <CircularProgress size={12} /> : <RotateCcw size={12} />}
                    onClick={async () => {
                      setResettingIPv6(true);
                      setError(null);
                      try {
                        await api.resetClientNodeIPv6(node.name);
                        await loadData();
                        setActionSuccess("Assigned new random IPv6 ULA /127 to client link");
                      } catch (err: any) {
                        setError(err?.message || "Failed to reset IPv6");
                      } finally {
                        setResettingIPv6(false);
                      }
                    }}
                    sx={{
                      textTransform: "none",
                      fontSize: "0.72rem",
                      fontWeight: 600,
                      py: 0.25,
                      px: 1,
                      color: "#0F766E",
                      borderColor: "#5EEAD4",
                      "&:hover": { borderColor: "#0D9488", backgroundColor: "rgba(13, 148, 136, 0.08)" },
                    }}
                  >
                    Reset IPv6 (/127)
                  </Button>
                </Box>
                <Box sx={{ display: "flex", flexDirection: "column", gap: 0.5 }}>
                  <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: 1 }}>
                    <Typography variant="caption" sx={{ color: "#475569" }}>
                      Client IPv6:
                    </Typography>
                    <Typography variant="caption" className="mono-font" sx={{ fontWeight: 600, color: "#0F172A" }}>
                      {clientEnd.address || "—"}
                    </Typography>
                  </Box>
                  <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: 1 }}>
                    <Typography variant="caption" sx={{ color: "#475569" }}>
                      Gateway IPv6:
                    </Typography>
                    <Typography variant="caption" className="mono-font" sx={{ fontWeight: 600, color: "#0F172A" }}>
                      {parentEnd.address || "—"}
                    </Typography>
                  </Box>
                  {(clientEnd.address4 || parentEnd.address4) && (
                    <>
                      <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: 1 }}>
                        <Typography variant="caption" sx={{ color: "#475569" }}>
                          Client IPv4:
                        </Typography>
                        <Typography variant="caption" className="mono-font" sx={{ fontWeight: 600, color: "#0F172A" }}>
                          {clientEnd.address4 || "—"}
                        </Typography>
                      </Box>
                      <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: 1 }}>
                        <Typography variant="caption" sx={{ color: "#475569" }}>
                          Gateway IPv4:
                        </Typography>
                        <Typography variant="caption" className="mono-font" sx={{ fontWeight: 600, color: "#0F172A" }}>
                          {parentEnd.address4 || "—"}
                        </Typography>
                      </Box>
                    </>
                  )}
                </Box>
              </Box>
            );
          })()}

        {actionSuccess && (
          <Alert severity="success" sx={{ borderRadius: 2 }}>
            {actionSuccess}
          </Alert>
        )}

        {error && (
          <Alert severity="error" sx={{ borderRadius: 2 }}>
            {error}
          </Alert>
        )}
      </Box>

      {/* Footer Actions */}
      <Box sx={{ mt: "auto", pt: 3, display: "flex", flexDirection: "column", gap: 1 }}>
        {node.is_client && (
          <Box sx={{ display: "flex", gap: 1 }}>
            <Button
              id="download-client-wg-btn"
              fullWidth
              variant="contained"
              startIcon={<Download size={16} />}
              onClick={async () => {
                try {
                  const res = await api.getClientWgConfig(node.name);
                  downloadTextFile(res.filename || `wgc-${node.name}.conf`, res.config);
                } catch (err: any) {
                  alert(err?.message || "Failed to download wg.conf");
                }
              }}
              sx={{
                background: "linear-gradient(135deg, #0D9488 0%, #0F766E 100%)",
                color: "#FFFFFF",
                fontWeight: 700,
                textTransform: "none",
                py: 1,
                boxShadow: "0 2px 6px rgba(13, 148, 136, 0.25)",
                "&:hover": {
                  background: "linear-gradient(135deg, #0F766E 0%, #115E59 100%)",
                  boxShadow: "0 4px 10px rgba(13, 148, 136, 0.35)",
                },
              }}
            >
              Download wg.conf
            </Button>
            <Button
              id="qr-client-wg-btn"
              variant="outlined"
              startIcon={<QrCode size={16} />}
              onClick={() => setQrModalOpen(true)}
              sx={{
                color: "#0D9488",
                borderColor: "#99F6E4",
                fontWeight: 700,
                textTransform: "none",
                py: 1,
                flexShrink: 0,
                "&:hover": {
                  borderColor: "#0D9488",
                  backgroundColor: "rgba(13, 148, 136, 0.06)",
                },
              }}
            >
              QR Code
            </Button>
          </Box>
        )}
        {!node.is_external && !node.is_client && (
          <Button
            id="create-client-node-btn"
            fullWidth
            variant="outlined"
            startIcon={<Laptop size={16} />}
            onClick={() => openCreateClientNode(node.name)}
            disabled={updatingState || refreshing || deleting}
            sx={{
              color: "#0D9488",
              borderColor: "#99F6E4",
              fontWeight: 700,
              textTransform: "none",
              py: 0.9,
              "&:hover": {
                borderColor: "#0D9488",
                backgroundColor: "rgba(13, 148, 136, 0.06)",
              },
            }}
          >
            Create Client Node
          </Button>
        )}
        {!node.is_external && !node.is_client && onSyncNode && (
          <Button
            id="sync-node-btn"
            fullWidth
            variant="contained"
            startIcon={<RefreshCw size={16} />}
            onClick={() => onSyncNode(node.name)}
            disabled={updatingState || refreshing || deleting}
            sx={{
              background: "linear-gradient(135deg, #4F46E5 0%, #3730A3 100%)",
              color: "#FFFFFF",
              fontWeight: 700,
              textTransform: "none",
              py: 1,
              boxShadow: "0 2px 6px rgba(79, 70, 229, 0.25)",
              "&:hover": {
                background: "linear-gradient(135deg, #4338CA 0%, #312E81 100%)",
                boxShadow: "0 4px 10px rgba(79, 70, 229, 0.35)",
              },
            }}
          >
            Sync Node
          </Button>
        )}

        {!node.is_external && !node.is_client && onUpdateNodeState && (
          <Button
            fullWidth
            variant="contained"
            startIcon={updatingState ? <CircularProgress size={16} color="inherit" /> : <Radio size={16} />}
            onClick={handleUpdateNodeState}
            disabled={updatingState || refreshing || deleting}
            sx={{
              backgroundColor: "#0284C7",
              color: "#FFFFFF",
              fontWeight: 700,
              textTransform: "none",
              py: 1,
              "&:hover": {
                backgroundColor: "#0369A1",
              },
            }}
          >
            {updatingState ? "Updating State & Links..." : "Update State & Links"}
          </Button>
        )}

        <Button
          fullWidth
          variant="outlined"
          startIcon={<Server size={16} />}
          onClick={() => onOpenDetails(node.name)}
          sx={{
            borderColor: "#CBD5E1",
            color: "#334155",
            fontWeight: 600,
            "&:hover": {
              borderColor: "#4F46E5",
              backgroundColor: "rgba(79, 70, 229, 0.05)",
              color: "#4F46E5",
            },
          }}
        >
          Node Details
        </Button>

        {onOpenHelper && !node.is_external && !node.is_client && (
          <Button
            fullWidth
            variant="outlined"
            startIcon={<Wrench size={16} />}
            onClick={() => onOpenHelper(node.name)}
            disabled={updatingState || refreshing || deleting}
            sx={{
              borderColor: "#CBD5E1",
              color: "#334155",
              fontWeight: 600,
              "&:hover": {
                borderColor: "#0284C7",
                backgroundColor: "rgba(2, 132, 199, 0.05)",
                color: "#0284C7",
              },
            }}
          >
            Device Config Helper
          </Button>
        )}

        {onOpenLookingGlass && !node.is_external && !node.is_client && (
          <Button
            fullWidth
            variant="outlined"
            startIcon={<Compass size={16} />}
            onClick={() => onOpenLookingGlass(node.name)}
            disabled={updatingState || refreshing || deleting}
            sx={{
              borderColor: "#CBD5E1",
              color: "#334155",
              fontWeight: 600,
              "&:hover": {
                borderColor: "#4F46E5",
                backgroundColor: "rgba(79, 70, 229, 0.05)",
                color: "#4F46E5",
              },
            }}
          >
            Looking Glass
          </Button>
        )}

        {!node.is_external && !node.is_client && (
          <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1 }}>
            <Button
              id="restart-all-wg-btn"
              title="Restart all wg interfaces using wg-quick"
              fullWidth
              variant="outlined"
              startIcon={restartingWg ? <CircularProgress size={15} color="inherit" /> : <RotateCcw size={15} />}
              onClick={handleRestartAllWg}
              disabled={restartingWg || restartingBird || updatingState || refreshing || deleting}
              sx={{
                borderColor: "#0284C7",
                color: "#0284C7",
                fontWeight: 600,
                fontSize: "0.75rem",
                lineHeight: 1.2,
                textTransform: "none",
                py: 0.9,
                "&:hover": {
                  borderColor: "#0369A1",
                  backgroundColor: "rgba(2, 132, 199, 0.06)",
                },
              }}
            >
              {restartingWg ? "Restarting..." : "Restart all wg interfaces"}
            </Button>
            <Button
              id="restart-bird-btn"
              title='Restart bird routing service ("service bird restart")'
              fullWidth
              variant="outlined"
              startIcon={restartingBird ? <CircularProgress size={15} color="inherit" /> : <RotateCcw size={15} />}
              onClick={handleRestartBird}
              disabled={restartingWg || restartingBird || updatingState || refreshing || deleting}
              sx={{
                borderColor: "#D97706",
                color: "#D97706",
                fontWeight: 600,
                fontSize: "0.75rem",
                lineHeight: 1.2,
                textTransform: "none",
                py: 0.9,
                "&:hover": {
                  borderColor: "#B45309",
                  backgroundColor: "rgba(217, 119, 6, 0.06)",
                },
              }}
            >
              {restartingBird ? "Restarting..." : "Restart bird"}
            </Button>
          </Box>
        )}
        <Box sx={{ display: "grid", gridTemplateColumns: onRenameNode ? "1fr 1fr" : "1fr", gap: 1 }}>
          {onRenameNode && (
            <Button
              id="rename-node-footer-btn"
              fullWidth
              variant="outlined"
              startIcon={<Tag size={16} />}
              onClick={() => onRenameNode(node)}
              disabled={refreshing || deleting}
              sx={{
                borderColor: "#4F46E5",
                color: "#4F46E5",
                fontWeight: 600,
                "&:hover": {
                  borderColor: "#3730A3",
                  backgroundColor: "rgba(79, 70, 229, 0.06)",
                },
              }}
            >
              Rename
            </Button>
          )}
          <Button
            fullWidth
            variant="contained"
            color="primary"
            startIcon={<Edit2 size={16} />}
            onClick={() => onEditNode(node)}
            disabled={refreshing || deleting}
          >
            Edit Node
          </Button>
        </Box>
        <Box sx={{ display: "flex", gap: 1 }}>
          <Button
            fullWidth
            variant="outlined"
            startIcon={refreshing ? <CircularProgress size={16} color="inherit" /> : <RefreshCw size={16} />}
            onClick={handleRefresh}
            disabled={refreshing || deleting}
          >
            {refreshing ? "Probing..." : "Probe Live"}
          </Button>
          <Button
            fullWidth
            variant="outlined"
            color="error"
            startIcon={deleting ? <CircularProgress size={16} color="inherit" /> : <Trash2 size={16} />}
            onClick={handleDelete}
            disabled={refreshing || deleting}
          >
            {deleting ? "Removing..." : "Delete Node"}
          </Button>
        </Box>
      </Box>

      {/* BIRD Config Dialog */}
      <Dialog open={viewingBird} onClose={() => setViewingBird(false)} maxWidth="md" fullWidth>
        <DialogTitle
          sx={{
            display: "flex",
            alignItems: "center",
            justifyContent: "space-between",
            pb: 1,
            borderBottom: "1px solid #E2E8F0",
          }}
        >
          <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
            <FileCode size={20} color="#4F46E5" />
            <Typography variant="h6" sx={{ fontWeight: 700, fontSize: "1.05rem" }}>
              BIRD Configuration: {node.name}
            </Typography>
          </Box>
          <IconButton size="small" onClick={() => setViewingBird(false)}>
            <X size={18} />
          </IconButton>
        </DialogTitle>
        <DialogContent sx={{ pt: 2, pb: 1 }}>
          <Alert severity="info" sx={{ mb: 1, fontSize: "0.8rem", borderRadius: 2 }}>
            <Typography variant="subtitle2" sx={{ fontWeight: 700, mb: 0.5 }}>
              Standard Device Path: <code>/etc/bird_easy42.conf</code>
            </Typography>
            <Typography variant="body2" sx={{ fontSize: "0.78rem", color: "#334155", mb: 0.5 }}>
              Easy42 automatically deploys this configuration to <code>/etc/bird_easy42.conf</code> and executes{" "}
              <code>birdc configure</code> on the node during synchronization.
            </Typography>
            <Typography variant="body2" sx={{ fontSize: "0.78rem", color: "#334155" }}>
              Ensure your main BIRD config (<code>/etc/bird/bird.conf</code> or <code>/etc/bird.conf</code>) removes any
              conflicting default skeleton protocols and includes:
            </Typography>
            <Box
              component="code"
              sx={{
                display: "block",
                mt: 0.5,
                p: 0.8,
                bgcolor: "#EEF2FF",
                borderRadius: 1,
                fontFamily: "monospace",
                color: "#4338CA",
                fontSize: "0.75rem",
                fontWeight: 600,
              }}
            >
              include "/etc/bird_easy42.conf";
            </Box>
          </Alert>

          {loadingBird ? (
            <Box sx={{ display: "flex", justifyContent: "center", py: 6 }}>
              <CircularProgress size={32} />
            </Box>
          ) : (
            <Box
              component="pre"
              className="mono-font"
              sx={{
                m: 0,
                p: 1,
                borderRadius: 1,
                backgroundColor: "#0F172A",
                color: "#38BDF8",
                fontSize: "0.78rem",
                lineHeight: 1.5,
                maxHeight: "60vh",
                overflow: "auto",
                border: "1px solid #334155",
              }}
            >
              {birdConfig || "# No config generated"}
            </Box>
          )}
        </DialogContent>
        <DialogActions sx={{ px: 3, py: 1, borderTop: "1px solid #E2E8F0", backgroundColor: "#F8FAFC" }}>
          <Button
            size="small"
            variant="outlined"
            onClick={() => {
              if (birdConfig) {
                navigator.clipboard.writeText(birdConfig);
              }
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
            pb: 1,
          }}
        >
          <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
            <Shield size={20} color="#E11D48" />
            <Typography variant="subtitle1" sx={{ fontWeight: 700, color: "#0F172A" }}>
              Nftables Firewall Rules — {node.name}
            </Typography>
          </Box>
          <IconButton size="small" onClick={() => setViewingNftables(false)}>
            <X size={18} />
          </IconButton>
        </DialogTitle>
        <DialogContent sx={{ pt: 2, pb: 1 }}>
          <Alert severity="info" sx={{ mb: 1, fontSize: "0.8rem", borderRadius: 2 }}>
            <Typography variant="subtitle2" sx={{ fontWeight: 700, mb: 0.5 }}>
              Standard Device Path: <code>/etc/easy42.nft</code>
            </Typography>
            <Typography variant="body2" sx={{ fontSize: "0.78rem", color: "#334155", mb: 0.5 }}>
              Easy42 automatically generates and synchronizes this file to <code>/etc/easy42.nft</code> on the node and
              executes it to apply the firewall and NAT rules.
            </Typography>
            <Typography variant="body2" sx={{ fontSize: "0.78rem", color: "#334155" }}>
              To ensure persistent autostart across reboots, use the <strong>Configure Nftables Autostart</strong> task
              in Device Config Helper, or add to <code>/etc/nftables.conf</code>:
            </Typography>
            <Box
              component="code"
              sx={{
                display: "block",
                mt: 0.5,
                p: 0.8,
                bgcolor: "#FFF1F2",
                borderRadius: 1,
                fontFamily: "monospace",
                color: "#BE123C",
                fontSize: "0.75rem",
                fontWeight: 600,
              }}
            >
              include "/etc/easy42.nft"
            </Box>
          </Alert>

          {loadingNftables ? (
            <Box sx={{ display: "flex", justifyContent: "center", py: 6 }}>
              <CircularProgress size={32} />
            </Box>
          ) : (
            <Box
              component="pre"
              className="mono-font"
              sx={{
                m: 0,
                p: 1,
                borderRadius: 1,
                backgroundColor: "#0F172A",
                color: "#38BDF8",
                fontSize: "0.78rem",
                lineHeight: 1.5,
                maxHeight: "60vh",
                overflow: "auto",
                border: "1px solid #334155",
              }}
            >
              {nftablesConfig || "# No config generated"}
            </Box>
          )}
        </DialogContent>
        <DialogActions sx={{ px: 3, py: 1, borderTop: "1px solid #E2E8F0", backgroundColor: "#F8FAFC" }}>
          <Button
            size="small"
            variant="outlined"
            onClick={() => {
              if (nftablesConfig) {
                navigator.clipboard.writeText(nftablesConfig);
              }
            }}
            disabled={!nftablesConfig || loadingNftables}
          >
            Copy Rules
          </Button>
          <Button size="small" variant="contained" onClick={() => setViewingNftables(false)}>
            Close
          </Button>
        </DialogActions>
      </Dialog>

      <ClientWgQrModal open={qrModalOpen} onClose={() => setQrModalOpen(false)} nodeName={node?.name ?? null} />
    </Drawer>
  );
};
