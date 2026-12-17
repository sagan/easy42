import React, { useState } from "react";
import {
  Dialog,
  DialogTitle,
  DialogContent,
  DialogActions,
  Button,
  TextField,
  Box,
  Typography,
  CircularProgress,
  Alert,
  MenuItem,
  IconButton,
  Tooltip,
  Chip,
  useTheme,
  useMediaQuery,
  Switch,
  FormControlLabel,
  Checkbox,
} from "@mui/material";
import {
  Search,
  Plus,
  Trash2,
  Server,
  Globe,
  Shield,
  Edit2,
  Tag,
  Network,
  Code,
  FileText,
  FileCode,
  ArrowUp,
  ArrowDown,
  Laptop,
} from "lucide-react";
import { api } from "../../api/client";
import { Node, Entrypoint, KernelRouteRule, ConfigHook, ConfigTemplate, GraphBlock } from "../../types/api";
import { MarkdownView } from "../Common/MarkdownView";
import { getInterfaceName } from "../../utils/interface";
import TextFieldWithCopy from "../Common/TextFieldWithCopy";
import { findInitialNodePosition } from "../../utils/nodePlacement";
import { useMesh } from "../../context/MeshContext";
import FreeTextField from "../Common/FreeTextField";
import { guardDirtyClose } from "../../utils/dialog";
import DirtyChip from "../Common/DirtyChip";

const HOOK_TYPES = [
  { value: "bird", label: "BIRD: Global / Post (e.g. protocol direct)" },
  { value: "bird.pre", label: "BIRD: Pre / Defines (constants, includes)" },
  { value: "wg.interface", label: "WireGuard: [Interface] (PostUp, DNS, FwMark)" },
  { value: "wg.peer", label: "WireGuard: [Peer] (AllowedIPs, Keepalive)" },
  { value: "wg.post", label: "WireGuard: Post (extra [Peer] blocks)" },
  { value: "nft.table", label: "nftables: Table inet easy42 (custom chains/sets)" },
  { value: "nft.pre", label: "nftables: Pre (top of file defines)" },
  { value: "nft.post", label: "nftables: Global (post table)" },
];

interface AddNodeModalProps {
  open: boolean;
  nodeToEdit?: Node | null;
  initialClientParent?: string | null;
  existingNodes?: Node[];
  blocks?: GraphBlock[];
  onClose: () => void;
  onNodeAdded?: (node: Node) => void;
  onNodeUpdated?: (node: Node) => void;
}

interface EditableEntrypoint {
  id: string;
  ip: string;
  portStr: string;
  tagStr: string;
  mtuStr: string;
  isNone: boolean;
}

export const ensureFallbackLast = (eps: EditableEntrypoint[]): EditableEntrypoint[] => {
  const nonFallback = eps.filter((e) => !e.isNone);
  const fallback = eps.filter((e) => e.isNone);
  return [...nonFallback, ...fallback];
};

interface EditableConfigHook {
  id: string;
  type: string;
  target: string;
  content: string;
}

export const isNonLinkLocalIPv6 = (addrStr: string): boolean => {
  if (!addrStr) return false;
  const ip = addrStr.split("/")[0].split("%")[0].trim().toLowerCase();
  // Must contain ':' to be IPv6
  if (!ip.includes(":")) return false;
  // Exclude loopback (::1) and unspecified (::)
  if (ip === "::" || ip === "::1" || ip.startsWith("::ffff:")) return false;
  // Exclude link-local unicast: fe80::/10 (fe8x, fe9x, feax, febx)
  if (/^fe[89ab][0-9a-f]:/i.test(ip)) return false;
  // Exclude multicast: ff00::/8
  if (/^ff[0-9a-f]{2}:/i.test(ip)) return false;
  return true;
};

export const AddNodeModal: React.FC<AddNodeModalProps> = ({
  open,
  nodeToEdit,
  initialClientParent,
  existingNodes = [],
  blocks,
  onClose,
  onNodeAdded,
  onNodeUpdated,
}) => {
  const mesh = useMesh();
  const effectiveNodes = existingNodes && existingNodes.length > 0 ? existingNodes : (mesh?.nodes ?? []);
  const effectiveBlocks = blocks && blocks.length > 0 ? blocks : (mesh?.blocks ?? []);

  const [sshHost, setSshHost] = useState("");
  const [probing, setProb] = useState(false);
  const [probeError, setProbeError] = useState<string | null>(null);

  // Form state
  const [name, setName] = useState("");
  const [ip, setIp] = useState("");
  const [ip6, setIp6] = useState("");
  const [iface, setIface] = useState("lo");
  const [asn, setAsn] = useState<number>(4224420001);
  const [nodeTags, setNodeTags] = useState("");
  const [isExternal, setIsExternal] = useState(false);
  const [isClient, setIsClient] = useState(false);
  const [clientParent, setClientParent] = useState("");
  const [clientAllowedIPsStr, setClientAllowedIPsStr] = useState("0.0.0.0/1, 128.0.0.0/1, ::/1, 8000::/1");
  const [clientAdvertiseMainIp, setClientAdvertiseMainIp] = useState(false);
  const [caption, setCaption] = useState("");
  const [description, setDescription] = useState("");
  const [note, setNote] = useState("");
  const [noteTab, setNoteTab] = useState<"write" | "preview">("write");
  // BIRD / BGP state
  const [table, setTable] = useState<number>(254);
  const [externalTable, setExternalTable] = useState<number | "">("");
  const [internetTable, setInternetTable] = useState<number | "">("");
  const [metric, setMetric] = useState<number | "">("");
  const [externalIp, setExternalIp] = useState("");
  const [externalIp6, setExternalIp6] = useState("");
  const [staticRoutesStr, setStaticRoutesStr] = useState("");
  interface EditableKernelRoute {
    id: string;
    table: number | "";
    prefixesStr: string;
  }
  const [kernelRoutes, setKernelRoutes] = useState<EditableKernelRoute[]>([]);
  const [configHooks, setConfigHooks] = useState<EditableConfigHook[]>([]);

  const [entrypoints, setEntrypoints] = useState<EditableEntrypoint[]>([
    { id: "nat-fallback", ip: "", portStr: "", tagStr: "nat", mtuStr: "", isNone: true },
  ]);
  const [discoveredIps, setDiscoveredIps] = useState<{ ip: string; iface: string }[]>([]);
  const [availableTemplates, setAvailableTemplates] = useState<ConfigTemplate[]>([]);
  const [wgTemplate, setWgTemplate] = useState<string>("");
  const [birdTemplate, setBirdTemplate] = useState<string>("");
  const [nftTemplate, setNftTemplate] = useState<string>("");
  const [enableFa, setEnableFa] = useState(false);
  const [updateHosts, setUpdateHosts] = useState(false);
  const [extraHosts, setExtraHosts] = useState("");
  const [routeReflector, setRouteReflector] = useState(false);
  const [enableDynamicBirdConfig, setEnableDynamicBirdConfig] = useState(false);
  const [customNetworkScript, setCustomNetworkScript] = useState("");
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<string | null>(null);
  const [initialSnapshot, setInitialSnapshot] = useState("");
  const [initTick, setInitTick] = useState(0);

  const currentFormSnapshot = JSON.stringify({
    sshHost,
    name,
    ip,
    ip6,
    iface,
    asn,
    nodeTags,
    isExternal,
    isClient,
    clientParent,
    clientAllowedIPsStr,
    clientAdvertiseMainIp,
    caption,
    description,
    note,
    table,
    externalTable,
    internetTable,
    metric,
    externalIp,
    externalIp6,
    staticRoutesStr,
    kernelRoutes,
    configHooks,
    entrypoints,
    wgTemplate,
    birdTemplate,
    nftTemplate,
    enableFa,
    updateHosts,
    extraHosts,
    routeReflector,
    enableDynamicBirdConfig,
    customNetworkScript,
  });

  React.useEffect(() => {
    if (!open) {
      setInitialSnapshot("");
      return;
    }

    api
      .getTemplates()
      .then((tmpls) => {
        setAvailableTemplates(tmpls || []);
      })
      .catch((err) => {
        console.error("Failed to load templates:", err);
      });

    if (nodeToEdit) {
      setName(nodeToEdit.name);
      setSshHost(nodeToEdit.host || "");
      setIp(nodeToEdit.ip || "");
      setIp6(nodeToEdit.ip6 || "");
      setIface(nodeToEdit.interface || "lo");
      setAsn(nodeToEdit.asn);
      setIsExternal(Boolean(nodeToEdit.is_external));
      setIsClient(Boolean(nodeToEdit.is_client));
      setClientParent(nodeToEdit.client_parent || "");
      setClientAllowedIPsStr(
        nodeToEdit.client_allowed_ips
          ? nodeToEdit.client_allowed_ips.join(", ")
          : "0.0.0.0/1, 128.0.0.0/1, ::/1, 8000::/1",
      );
      setClientAdvertiseMainIp(Boolean(nodeToEdit.client_advertise_main_ip));
      setCaption(nodeToEdit.caption || "");
      setDescription(nodeToEdit.description || "");
      setNote(nodeToEdit.note || "");
      setNodeTags(nodeToEdit.tags?.join(", ") || "");
      setTable(nodeToEdit.table ?? 254);
      setExternalTable(nodeToEdit.external_table ?? "");
      setInternetTable(nodeToEdit.internet_table ?? "");
      setMetric(nodeToEdit.metric !== undefined && nodeToEdit.metric !== null ? nodeToEdit.metric : "");
      setExternalIp(nodeToEdit.external_ip || "");
      setExternalIp6(nodeToEdit.external_ip6 || "");
      setStaticRoutesStr(nodeToEdit.static_routes?.join(", ") || "");
      setWgTemplate(nodeToEdit.wg_template || "");
      setBirdTemplate(nodeToEdit.bird_template || "");
      setNftTemplate(nodeToEdit.nft_template || "");
      setEnableFa(Boolean(nodeToEdit.enable_fa));
      setUpdateHosts(Boolean(nodeToEdit.update_hosts));
      setExtraHosts(nodeToEdit.extra_hosts || "");
      setRouteReflector(Boolean(nodeToEdit.route_reflector));
      setEnableDynamicBirdConfig(Boolean(nodeToEdit.enable_dynamic_bird_config));
      setCustomNetworkScript(nodeToEdit.custom_network_script || "");
      if (nodeToEdit.routes && nodeToEdit.routes.length > 0) {
        setKernelRoutes(
          nodeToEdit.routes.map((r, idx) => ({
            id: `kr-${idx}-${Date.now()}`,
            table: r.table,
            prefixesStr: r.prefixes?.join(", ") || "",
          })),
        );
      } else {
        setKernelRoutes([]);
      }
      if (nodeToEdit.config_hooks && nodeToEdit.config_hooks.length > 0) {
        setConfigHooks(
          nodeToEdit.config_hooks.map((h, idx) => ({
            id: `hook-${idx}-${Date.now()}`,
            type: h.type || "bird",
            target: h.target || "",
            content: h.content || "",
          })),
        );
      } else {
        setConfigHooks([]);
      }
      setDiscoveredIps([]);
      setProbeError(null);
      setSaveError(null);

      if (nodeToEdit.entrypoints && nodeToEdit.entrypoints.length > 0) {
        let hasNone = false;
        const mapped: EditableEntrypoint[] = nodeToEdit.entrypoints.map((ep, idx) => {
          const isNone = !nodeToEdit.is_external && (!ep.ip || ep.ip.trim() === "");
          if (isNone) hasNone = true;
          let portStr = "";
          if (ep.ports && ep.ports.length > 0) {
            const p = ep.ports[0];
            if (p.range) portStr = p.range;
            else if (p.external_port && p.port && p.external_port !== p.port) {
              portStr = `${p.port}:${p.external_port}`;
            } else if (p.port) {
              portStr = String(p.port);
            }
          }
          return {
            id: `ep-${idx}-${Date.now()}`,
            ip: ep.ip || "",
            portStr,
            tagStr: ep.tags?.join(", ") || (isNone ? "nat" : nodeToEdit.is_external ? "external" : "direct"),
            mtuStr: ep.mtu ? String(ep.mtu) : isNone || nodeToEdit.is_external ? "" : "1500",
            isNone,
          };
        });
        if (!hasNone && !nodeToEdit.is_external) {
          mapped.push({ id: "nat-fallback", ip: "", portStr: "", tagStr: "nat", mtuStr: "", isNone: true });
        }
        setEntrypoints(ensureFallbackLast(mapped));
      } else {
        if (nodeToEdit.is_external) {
          setEntrypoints([
            { id: `ep-0-${Date.now()}`, ip: "", portStr: "", tagStr: "external", mtuStr: "", isNone: false },
          ]);
        } else {
          setEntrypoints([{ id: "nat-fallback", ip: "", portStr: "", tagStr: "nat", mtuStr: "", isNone: true }]);
        }
      }
    } else {
      setName("");
      setSshHost("");
      setIp("");
      setIp6("");
      setIface("lo");
      setAsn(4224420001);
      setIsExternal(false);
      setIsClient(Boolean(initialClientParent));
      setClientParent(initialClientParent || "");
      setClientAllowedIPsStr("0.0.0.0/1, 128.0.0.0/1, ::/1, 8000::/1");
      setClientAdvertiseMainIp(false);
      setCaption("");
      setDescription("");
      setNote("");
      setNodeTags("");
      setTable(254);
      setExternalTable("");
      setInternetTable("");
      setMetric("");
      setExternalIp("");
      setExternalIp6("");
      setStaticRoutesStr("");
      setKernelRoutes([]);
      setConfigHooks([]);
      setWgTemplate("");
      setBirdTemplate("");
      setNftTemplate("");
      setEnableFa(false);
      setUpdateHosts(false);
      setExtraHosts("");
      setRouteReflector(false);
      setEnableDynamicBirdConfig(false);
      setCustomNetworkScript("");
      setEntrypoints([{ id: "nat-fallback", ip: "", portStr: "", tagStr: "nat", mtuStr: "", isNone: true }]);
      setDiscoveredIps([]);
      setProbeError(null);
      setSaveError(null);
    }
    const timer = window.setTimeout(() => {
      setInitTick((t) => t + 1);
    }, 0);
    return () => window.clearTimeout(timer);
  }, [open, nodeToEdit, initialClientParent]);

  React.useEffect(() => {
    if (open && initTick > 0) {
      setInitialSnapshot(currentFormSnapshot);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [initTick]);

  const isDirty = open && initialSnapshot !== "" && currentFormSnapshot !== initialSnapshot;

  const handleProbe = async () => {
    if (!sshHost.trim()) return;
    setProb(true);
    setProbeError(null);

    try {
      const res = await api.probeNode(sshHost.trim(), nodeToEdit?.name);
      if (!nodeToEdit) {
        setName(res.suggested_name);
        setAsn(res.suggested_asn);
      }
      setIp(res.suggested_ip || "");
      const detectedIface = res.suggested_interface || "lo";
      setIface(detectedIface);

      // If the automatically detected node interface has a non link-local ipv6 address, fill it as Main IPV6 address field
      let detectedIp6 = res.suggested_ip6 || "";
      if (!detectedIp6 && res.interfaces) {
        const targetIface = res.interfaces.find((inf) => inf.name === (res.suggested_interface || detectedIface));
        if (targetIface && targetIface.addresses) {
          const validV6 = targetIface.addresses
            .map((addr) => addr.split("/")[0].split("%")[0].trim())
            .filter((clean) => isNonLinkLocalIPv6(clean));
          if (validV6.length > 0) {
            const ula = validV6.find((a) => /^f[cd][0-9a-f]{2}:/i.test(a));
            detectedIp6 = ula || validV6[0];
          }
        }
      }
      if (detectedIp6) {
        setIp6(detectedIp6);
      }

      if (res.detected_entrypoints && res.detected_entrypoints.length > 0) {
        const mapped: EditableEntrypoint[] = res.detected_entrypoints.map((ep, idx) => {
          const isNone = !ep.ip || ep.ip.trim() === "";
          let portStr = "";
          if (ep.ports && ep.ports.length > 0) {
            const p = ep.ports[0];
            if (p.range) portStr = p.range;
            else if (p.external_port && p.port && p.external_port !== p.port) {
              portStr = `${p.port}:${p.external_port}`;
            } else if (p.port) {
              portStr = String(p.port);
            }
          }
          return {
            id: `ep-${idx}-${Date.now()}`,
            ip: ep.ip || "",
            portStr,
            tagStr: ep.tags?.join(", ") || "",
            mtuStr: ep.mtu ? String(ep.mtu) : "",
            isNone,
          };
        });

        // Ensure "none" fallback exists
        const hasNone = mapped.some((e) => e.isNone);
        if (!hasNone) {
          mapped.push({ id: `ep-none-${Date.now()}`, ip: "", portStr: "", tagStr: "nat", mtuStr: "", isNone: true });
        }
        setEntrypoints(ensureFallbackLast(mapped));
      }

      // Collect all discovered interface IPs
      const ips: { ip: string; iface: string }[] = [];
      res.interfaces.forEach((inf) => {
        inf.addresses.forEach((addr) => {
          if (addr.includes(".")) {
            ips.push({ ip: addr.split("/")[0], iface: inf.name });
          }
        });
      });
      setDiscoveredIps(ips);
    } catch (err: unknown) {
      const e = err as Error;
      setProbeError(e.message || "Failed to probe host. Make sure SSH access is configured.");
    } finally {
      setProb(false);
    }
  };

  const handleAddEntrypoint = () => {
    const newEp: EditableEntrypoint = {
      id: `ep-${Date.now()}`,
      ip: "",
      portStr: "",
      tagStr: isExternal ? "external" : "",
      mtuStr: "",
      isNone: false,
    };
    setEntrypoints((prev) => ensureFallbackLast([...prev, newEp]));
  };

  const handleRemoveEntrypoint = (id: string) => {
    setEntrypoints((prev) => {
      if (prev.length <= 1) return prev;
      return ensureFallbackLast(prev.filter((e) => e.id !== id));
    });
  };

  const handleMoveEntrypoint = (id: string, direction: "up" | "down") => {
    setEntrypoints((prev) => {
      // The fixed NAT fallback entrypoint is always kept last and cannot be
      // reordered; only shuffle the direct (non-fallback) entrypoints around it.
      const index = prev.findIndex((e) => e.id === id);
      if (index < 0 || prev[index].isNone) return prev;
      const target = direction === "up" ? index - 1 : index + 1;
      if (target < 0 || target >= prev.length || prev[target].isNone) return prev;
      const next = [...prev];
      const [moved] = next.splice(index, 1);
      next.splice(target, 0, moved);
      return ensureFallbackLast(next);
    });
  };

  const handleUpdateEntrypoint = (id: string, field: keyof EditableEntrypoint, value: string) => {
    setEntrypoints((prev) => prev.map((e) => (e.id === id ? { ...e, [field]: value } : e)));
  };

  const handleAddKernelRoute = () => {
    setKernelRoutes([
      ...kernelRoutes,
      {
        id: `kr-${Date.now()}`,
        table: "",
        prefixesStr: "",
      },
    ]);
  };

  const handleRemoveKernelRoute = (id: string) => {
    setKernelRoutes(kernelRoutes.filter((r) => r.id !== id));
  };

  const handleUpdateKernelRoute = (id: string, field: "table" | "prefixesStr", value: any) => {
    setKernelRoutes(kernelRoutes.map((r) => (r.id === id ? { ...r, [field]: value } : r)));
  };

  const handleAddConfigHook = () => {
    setConfigHooks([
      ...configHooks,
      {
        id: `hook-${Date.now()}-${Math.random().toString(36).substring(2, 7)}`,
        type: "bird",
        target: "",
        content: "",
      },
    ]);
  };

  const handleRemoveConfigHook = (id: string) => {
    setConfigHooks(configHooks.filter((h) => h.id !== id));
  };

  const handleUpdateConfigHook = (id: string, field: "type" | "target" | "content", value: string) => {
    setConfigHooks(configHooks.map((h) => (h.id === id ? { ...h, [field]: value } : h)));
  };

  const cleanName = name.trim();
  const generatedIface = cleanName ? getInterfaceName(cleanName, isExternal) : "";
  const duplicateNameNode = existingNodes.find(
    (n) =>
      (!nodeToEdit || n.name.toLowerCase() !== nodeToEdit.name.toLowerCase()) &&
      n.name.toLowerCase() === cleanName.toLowerCase(),
  );
  const conflictingIfaceNode = existingNodes.find(
    (n) =>
      (!nodeToEdit || n.name.toLowerCase() !== nodeToEdit.name.toLowerCase()) &&
      getInterfaceName(n.name, Boolean(n.is_external)).toLowerCase() === generatedIface.toLowerCase(),
  );

  const stripCidr = (v?: string) => (v || "").trim().split("/")[0].trim().toLowerCase();
  const cleanIp = stripCidr(ip);
  const cleanIp6 = stripCidr(ip6);
  const checkClusterIpUniqueness = !isExternal && (!isClient || clientAdvertiseMainIp);
  const duplicateIpNode =
    checkClusterIpUniqueness && cleanIp
      ? effectiveNodes.find(
          (n) =>
            (!nodeToEdit || n.name.toLowerCase() !== nodeToEdit.name.toLowerCase()) &&
            !n.is_external &&
            (!n.is_client || n.client_advertise_main_ip) &&
            stripCidr(n.ip) === cleanIp,
        )
      : undefined;
  const duplicateIp6Node =
    checkClusterIpUniqueness && cleanIp6
      ? effectiveNodes.find(
          (n) =>
            (!nodeToEdit || n.name.toLowerCase() !== nodeToEdit.name.toLowerCase()) &&
            !n.is_external &&
            (!n.is_client || n.client_advertise_main_ip) &&
            stripCidr(n.ip6) === cleanIp6,
        )
      : undefined;

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (isClient) {
      if (!name.trim() || !clientParent.trim()) {
        setSaveError("Client Name and Parent Internal Node are required");
        return;
      }
      if (clientAdvertiseMainIp && !ip.trim()) {
        setSaveError("Main IPv4 is required when Use & Advertise Main IP is enabled");
        return;
      }
    } else if (isExternal) {
      if (!name.trim() || !asn) {
        setSaveError("Node Name and ASN are required for external peer");
        return;
      }
    } else {
      if (!name.trim() || !sshHost.trim() || !ip.trim()) {
        setSaveError("Name, SSH Host, and Main IP are required");
        return;
      }
    }

    if (duplicateNameNode) {
      setSaveError(`Node with name "${cleanName}" already exists`);
      return;
    }
    if (conflictingIfaceNode) {
      setSaveError(
        `Generated WireGuard interface "${generatedIface}" conflicts with existing node "${conflictingIfaceNode.name}"`,
      );
      return;
    }
    if (duplicateIpNode) {
      setSaveError(`IPv4 address "${cleanIp}" already exists on node "${duplicateIpNode.name}"`);
      return;
    }
    if (duplicateIp6Node) {
      setSaveError(`IPv6 address "${cleanIp6}" already exists on node "${duplicateIp6Node.name}"`);
      return;
    }

    setSaving(true);
    setSaveError(null);

    const parsedTags = nodeTags
      .split(",")
      .map((t) => t.trim())
      .filter(Boolean);

    let newNode: Node;

    const buildFinalEntrypoints = (eps: EditableEntrypoint[], forExternal: boolean): Entrypoint[] => {
      return ensureFallbackLast(eps)
        .filter((ep) => {
          if (forExternal) {
            if (ep.isNone || ep.id === "nat-fallback") return false;
            // If there are multiple endpoints and this one is completely blank (no IP, no port, no tag, no MTU), filter it out
            const hasData =
              ep.ip.trim() !== "" || ep.portStr.trim() !== "" || ep.mtuStr.trim() !== "" || ep.tagStr.trim() !== "";
            if (!hasData && eps.filter((e) => !e.isNone && e.id !== "nat-fallback").length > 1) {
              return false;
            }
            return true;
          }
          return true;
        })
        .map((ep) => {
          const tags = ep.tagStr
            .split(",")
            .map((t) => t.trim())
            .filter(Boolean);

          if (ep.isNone) {
            return {
              ip: "",
              tags: tags.length > 0 ? tags : ["nat"],
            };
          }

          const entry: Entrypoint = {
            ip: ep.ip.trim(),
            tags: tags.length > 0 ? tags : forExternal ? ["external"] : ["direct"],
          };

          if (ep.mtuStr && !isNaN(parseInt(ep.mtuStr, 10)) && parseInt(ep.mtuStr, 10) > 0) {
            entry.mtu = parseInt(ep.mtuStr, 10);
          }

          if (ep.portStr.trim()) {
            const pStr = ep.portStr.trim();
            if (pStr.includes("-")) {
              entry.ports = [{ range: pStr }];
            } else if (pStr.includes(":")) {
              const parts = pStr.split(":");
              const p = parseInt(parts[0], 10);
              const ext = parseInt(parts[1], 10);
              if (!isNaN(p)) {
                entry.ports = [{ port: p, external_port: isNaN(ext) ? p : ext }];
              }
            } else {
              const num = parseInt(pStr, 10);
              if (!isNaN(num)) {
                entry.ports = [{ port: num, external_port: num }];
              }
            }
          }

          return entry;
        });
    };

    const parsedHooks: ConfigHook[] = configHooks
      .filter((h) => h.content.trim() !== "")
      .map((h) => ({
        type: h.type.trim() || "bird",
        target: h.target.trim() || undefined,
        content: h.content.trim(),
      }));

    let posX = nodeToEdit?.x;
    let posY = nodeToEdit?.y;
    if (!nodeToEdit) {
      const initialPos = findInitialNodePosition(effectiveNodes, effectiveBlocks);
      posX = initialPos.x;
      posY = initialPos.y;
    }

    if (isClient) {
      const finalEntrypoints = buildFinalEntrypoints(entrypoints, false);
      const parsedAllowedIPs = clientAllowedIPsStr
        .split(/[\n,]+/)
        .map((s) => s.trim())
        .filter(Boolean);
      newNode = {
        name: name.trim(),
        asn: 0,
        ip: ip.trim() || undefined,
        ip6: ip6.trim() || undefined,
        is_client: true,
        client_parent: clientParent.trim(),
        client_allowed_ips: parsedAllowedIPs,
        client_advertise_main_ip: clientAdvertiseMainIp,
        entrypoints: finalEntrypoints.length > 0 ? finalEntrypoints : undefined,
        caption: caption.trim() || undefined,
        description: description.trim() || undefined,
        note: note.trim() || undefined,
        tags: parsedTags.length > 0 ? parsedTags : undefined,
        x: posX,
        y: posY,
      };
    } else if (isExternal) {
      const finalEntrypoints = buildFinalEntrypoints(entrypoints, true);
      newNode = {
        name: name.trim(),
        asn: Number(asn),
        ip: ip.trim() || undefined,
        ip6: ip6.trim() || undefined,
        is_external: true,
        entrypoints: finalEntrypoints.length > 0 ? finalEntrypoints : undefined,
        caption: caption.trim() || undefined,
        description: description.trim() || undefined,
        note: note.trim() || undefined,
        tags: parsedTags.length > 0 ? parsedTags : undefined,
        config_hooks: parsedHooks.length > 0 ? parsedHooks : undefined,
        x: posX,
        y: posY,
      };
    } else {
      // Convert editable entrypoints to API format
      const finalEntrypoints = buildFinalEntrypoints(entrypoints, false);

      const parsedStaticRoutes = staticRoutesStr
        .split(/[\n,]+/)
        .map((s) => s.trim())
        .filter(Boolean);

      const parsedRoutes: KernelRouteRule[] = kernelRoutes
        .filter((kr) => typeof kr.table === "number" && !isNaN(kr.table) && kr.prefixesStr.trim())
        .map((kr) => ({
          table: Number(kr.table),
          prefixes: kr.prefixesStr
            .split(/[\n,]+/)
            .map((p) => p.trim())
            .filter(Boolean),
        }))
        .filter((kr) => kr.prefixes.length > 0);

      newNode = {
        name: name.trim(),
        host: sshHost.trim(),
        ip: ip.trim(),
        ip6: ip6.trim() ? ip6.trim() : undefined,
        interface: iface.trim(),
        asn: Number(asn),
        entrypoints: finalEntrypoints,
        tags: parsedTags.length > 0 ? parsedTags : undefined,
        table: Number(table) || 254,
        external_table:
          externalTable !== "" && !isNaN(Number(externalTable)) && Number(externalTable) > 0
            ? Number(externalTable)
            : undefined,
        internet_table:
          internetTable !== "" && !isNaN(Number(internetTable)) && Number(internetTable) > 0
            ? Number(internetTable)
            : undefined,
        metric: metric !== "" && !isNaN(Number(metric)) && Number(metric) >= 0 ? Number(metric) : undefined,
        external_ip: externalIp.trim() ? externalIp.trim() : undefined,
        external_ip6: externalIp6.trim() ? externalIp6.trim() : undefined,
        static_routes: parsedStaticRoutes.length > 0 ? parsedStaticRoutes : undefined,
        routes: parsedRoutes.length > 0 ? parsedRoutes : undefined,
        config_hooks: parsedHooks.length > 0 ? parsedHooks : undefined,
        wg_template: wgTemplate.trim() || undefined,
        bird_template: birdTemplate.trim() || undefined,
        nft_template: nftTemplate.trim() || undefined,
        enable_fa: enableFa,
        update_hosts: updateHosts,
        extra_hosts: extraHosts.trim() || undefined,
        route_reflector: routeReflector,
        enable_dynamic_bird_config: enableDynamicBirdConfig,
        custom_network_script: customNetworkScript.trim() || undefined,
        caption: caption.trim() || undefined,
        description: description.trim() || undefined,
        note: note.trim() || undefined,
        x: posX,
        y: posY,
        mode: nodeToEdit?.mode,
        agent_token: nodeToEdit?.agent_token,
        agent_version: nodeToEdit?.agent_version,
        agent_last_seen: nodeToEdit?.agent_last_seen,
      };
    }

    try {
      if (nodeToEdit) {
        newNode.modified_at = nodeToEdit.modified_at;
        const saved = await api.updateNode(nodeToEdit.name, newNode);
        onNodeUpdated?.(saved);
      } else {
        const saved = await api.addNode(newNode);
        mesh?.setLocateNodeName(saved.name);
        onNodeAdded?.(saved);
      }
      onClose();
    } catch (err: unknown) {
      const e = err as Error;
      setSaveError(e.message || (nodeToEdit ? "Failed to update node" : "Failed to add node"));
    } finally {
      setSaving(false);
    }
  };

  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));

  return (
    <Dialog
      open={open}
      onClose={saving ? undefined : guardDirtyClose(isDirty, onClose)}
      disableEscapeKeyDown={isDirty || saving}
      maxWidth="md"
      fullWidth
      fullScreen={isMobile}
    >
      <DialogTitle sx={{ display: "flex", alignItems: "center", gap: 1, pb: 1, borderBottom: "1px solid #E2E8F0" }}>
        <Box
          sx={{
            width: 34,
            height: 34,
            borderRadius: isMobile ? 0 : 1,
            backgroundColor: isClient
              ? "rgba(13, 148, 136, 0.1)"
              : isExternal
                ? "rgba(139, 92, 246, 0.1)"
                : "rgba(79, 70, 229, 0.1)",
            display: "flex",
            alignItems: "center",
            justifyContent: "center",
            color: isClient ? "#0D9488" : isExternal ? "#8B5CF6" : "#4F46E5",
          }}
        >
          {isClient ? (
            <Laptop size={18} />
          ) : isExternal ? (
            <Globe size={18} />
          ) : nodeToEdit ? (
            <Edit2 size={18} />
          ) : (
            <Server size={18} />
          )}
        </Box>
        <Typography variant="h6" sx={{ fontWeight: 700, color: "#0F172A", flex: 1 }}>
          {nodeToEdit
            ? isClient
              ? `Edit Client Node: ${nodeToEdit.name}`
              : isExternal
                ? `Edit External Peer: ${nodeToEdit.name}`
                : `Edit Node: ${nodeToEdit.name}`
            : isClient
              ? "Add Client Node"
              : isExternal
                ? "Add External Peer (DN42)"
                : "Add New Mesh Node"}
        </Typography>
        <DirtyChip isDirty={isDirty} />
      </DialogTitle>

      <form onSubmit={handleSubmit}>
        <DialogContent sx={{ display: "flex", flexDirection: "column", gap: 1, pt: 1 }}>
          {/* Node Type Selector */}
          {!nodeToEdit && (
            <Box sx={{ display: "flex", gap: 1 }}>
              <Button
                variant={!isExternal && !isClient ? "contained" : "outlined"}
                size="small"
                onClick={() => {
                  setIsExternal(false);
                  setIsClient(false);
                  setEntrypoints((prev) => {
                    // Filter out any default unconfigured external entrypoint
                    const nonExternalDefault = prev.filter(
                      (e) => e.isNone || e.ip.trim() !== "" || e.portStr.trim() !== "" || e.mtuStr.trim() !== "",
                    );
                    const hasNone = nonExternalDefault.some((e) => e.isNone);
                    if (!hasNone) {
                      return ensureFallbackLast([
                        ...nonExternalDefault,
                        { id: "nat-fallback", ip: "", portStr: "", tagStr: "nat", mtuStr: "", isNone: true },
                      ]);
                    }
                    return ensureFallbackLast(nonExternalDefault);
                  });
                }}
                startIcon={<Server size={16} />}
                sx={{ flex: 1, textTransform: "none", fontWeight: 600 }}
              >
                Managed Node
              </Button>
              <Button
                variant={isClient ? "contained" : "outlined"}
                size="small"
                onClick={() => {
                  setIsClient(true);
                  setIsExternal(false);
                  if (!clientParent) {
                    const firstInternal = effectiveNodes.find((n) => !n.is_external && !n.is_client);
                    if (firstInternal) {
                      setClientParent(firstInternal.name);
                    }
                  }
                }}
                startIcon={<Laptop size={16} />}
                sx={{ flex: 1, textTransform: "none", fontWeight: 600 }}
              >
                Client Node
              </Button>
              <Button
                variant={isExternal ? "contained" : "outlined"}
                size="small"
                onClick={() => {
                  setIsExternal(true);
                  setIsClient(false);
                  setEntrypoints((prev) => {
                    // Remove internal nat-fallback endpoints for external peers
                    const filtered = prev.filter((e) => !e.isNone && e.id !== "nat-fallback");
                    if (filtered.length === 0) {
                      return [
                        {
                          id: `ep-0-${Date.now()}`,
                          ip: "",
                          portStr: "",
                          tagStr: "external",
                          mtuStr: "",
                          isNone: false,
                        },
                      ];
                    }
                    return filtered;
                  });
                }}
                startIcon={<Globe size={16} />}
                sx={{ flex: 1, textTransform: "none", fontWeight: 600 }}
              >
                External Peer (DN42)
              </Button>
            </Box>
          )}

          {isClient ? (
            <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
              <Alert severity="info" sx={{ borderRadius: 2 }}>
                Client nodes are unmanaged devices (e.g. laptops, phones) that connect to a single internal node via
                WireGuard only (no BGP, no SSH/agent). The internal node acts as its gateway to Easy42 and/or the
                Internet.
              </Alert>

              <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1 }}>
                <TextFieldWithCopy
                  label="Client Name"
                  size="small"
                  value={name}
                  onChange={(e) => setName(e.target.value.toLowerCase().replace(/[^a-z0-9-_]/g, ""))}
                  error={Boolean(name && (duplicateNameNode || conflictingIfaceNode))}
                  helperText={
                    duplicateNameNode ? (
                      <span style={{ color: "#DC2626" }}>Node name &quot;{cleanName}&quot; already exists!</span>
                    ) : conflictingIfaceNode ? (
                      <span style={{ color: "#DC2626" }}>
                        Interface &quot;{generatedIface}&quot; conflicts with node &quot;{conflictingIfaceNode.name}
                        &quot;!
                      </span>
                    ) : generatedIface ? (
                      `Interface on parent: ${generatedIface}`
                    ) : (
                      "Unique client node identifier"
                    )
                  }
                  placeholder="e.g. my-laptop"
                  required
                  fullWidth
                />

                <TextField
                  select
                  label="Parent Internal Node"
                  size="small"
                  value={clientParent}
                  onChange={(e) => setClientParent(e.target.value)}
                  disabled={Boolean(nodeToEdit)}
                  required
                  fullWidth
                  helperText={
                    nodeToEdit
                      ? "Parent internal node cannot be changed after creation"
                      : "Internal node that serves as gateway/ISP"
                  }
                >
                  {effectiveNodes
                    .filter((n) => !n.is_external && !n.is_client)
                    .map((n) => (
                      <MenuItem key={n.name} value={n.name}>
                        {n.name} ({n.ip || "no IP"})
                      </MenuItem>
                    ))}
                </TextField>
              </Box>

              <TextField
                label="Extra Peer AllowedIPs (CIDRs)"
                size="small"
                multiline
                minRows={2}
                value={clientAllowedIPsStr}
                onChange={(e) => setClientAllowedIPsStr(e.target.value)}
                placeholder="0.0.0.0/1, 128.0.0.0/1, ::/1, 8000::/1"
                helperText="Comma or newline separated CIDRs added to [Peer] AllowedIPs in downloaded wg.conf (in addition to the peer's link-local IPs)"
                fullWidth
              />

              <TextFieldWithCopy
                label="Caption (Optional)"
                size="small"
                value={caption}
                onChange={(e) => setCaption(e.target.value)}
                placeholder="Short one-line description"
                fullWidth
              />

              <TextField
                label="Description (Optional)"
                size="small"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
                placeholder="Device info or notes"
                fullWidth
              />

              <TextField
                label="Tags (comma-separated, optional)"
                size="small"
                value={nodeTags}
                onChange={(e) => setNodeTags(e.target.value)}
                placeholder="e.g. mobile, laptop"
                fullWidth
              />

              <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1 }}>
                <TextFieldWithCopy
                  label={clientAdvertiseMainIp ? "Main IPv4" : "Main IPv4 (Optional)"}
                  size="small"
                  value={ip}
                  onChange={(e) => setIp(e.target.value)}
                  placeholder="e.g. 192.168.100.50"
                  required={clientAdvertiseMainIp}
                  error={Boolean(duplicateIpNode)}
                  helperText={
                    duplicateIpNode ? (
                      <span style={{ color: "#DC2626" }}>
                        IPv4 &quot;{cleanIp}&quot; already exists on &quot;{duplicateIpNode.name}&quot;!
                      </span>
                    ) : (
                      "Optional display / advertised IPv4"
                    )
                  }
                  disabled={saving}
                />
                <TextFieldWithCopy
                  label="Main IPv6 (Optional)"
                  size="small"
                  value={ip6}
                  onChange={(e) => setIp6(e.target.value)}
                  placeholder="e.g. fd42::50"
                  error={Boolean(duplicateIp6Node)}
                  helperText={
                    duplicateIp6Node ? (
                      <span style={{ color: "#DC2626" }}>
                        IPv6 &quot;{cleanIp6}&quot; already exists on &quot;{duplicateIp6Node.name}&quot;!
                      </span>
                    ) : (
                      "Optional display / advertised IPv6"
                    )
                  }
                  disabled={saving}
                />
              </Box>

              <Box sx={{ p: 1.2, borderRadius: 1, backgroundColor: "#F8FAFC", border: "1px solid #E2E8F0" }}>
                <FormControlLabel
                  control={
                    <Switch
                      size="small"
                      checked={clientAdvertiseMainIp}
                      onChange={(e) => setClientAdvertiseMainIp(e.target.checked)}
                      disabled={saving}
                    />
                  }
                  label={
                    <Box>
                      <Typography variant="body2" sx={{ fontSize: "0.85rem", fontWeight: 600, color: "#0F172A" }}>
                        Use &amp; Advertise Main IP
                      </Typography>
                      <Typography variant="caption" sx={{ color: "#64748B", display: "block" }}>
                        Use Main IP (/32) and IPv6 (/128) as the client WireGuard tunnel addresses (when set), advertise
                        them via the parent node&apos;s BGP, and toggle parent link policy between &quot;access&quot;
                        (NAT) and &quot;default&quot; (no NAT).
                      </Typography>
                    </Box>
                  }
                  sx={{ alignItems: "flex-start", ml: 0 }}
                />
              </Box>

              {/* Client Node Markdown Note */}
              <Box sx={{ p: 1, borderRadius: 1, backgroundColor: "#F8FAFC", border: "1px solid #E2E8F0" }}>
                <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 1 }}>
                  <Typography
                    variant="caption"
                    sx={{ color: "#475569", fontWeight: 700, display: "flex", alignItems: "center", gap: 0.8 }}
                  >
                    <FileText size={14} color="#0D9488" /> NOTE (MARKDOWN)
                  </Typography>
                  <Box sx={{ display: "flex", gap: 0.5 }}>
                    <Button
                      size="small"
                      variant={noteTab === "write" ? "contained" : "text"}
                      onClick={() => setNoteTab("write")}
                      sx={{ minWidth: "auto", px: 1.2, py: 0.2, fontSize: "0.72rem", textTransform: "none" }}
                    >
                      Write
                    </Button>
                    <Button
                      size="small"
                      variant={noteTab === "preview" ? "contained" : "text"}
                      onClick={() => setNoteTab("preview")}
                      sx={{ minWidth: "auto", px: 1.2, py: 0.2, fontSize: "0.72rem", textTransform: "none" }}
                    >
                      Preview
                    </Button>
                  </Box>
                </Box>
                {noteTab === "write" ? (
                  <TextField
                    fullWidth
                    multiline
                    minRows={3}
                    maxRows={8}
                    size="small"
                    placeholder="Arbitrary markdown text..."
                    value={note}
                    onChange={(e) => setNote(e.target.value)}
                    disabled={saving}
                    sx={{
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
                      minHeight: 75,
                      maxHeight: 200,
                      overflowY: "auto",
                      backgroundColor: "#FFFFFF",
                      borderRadius: 1,
                      border: "1px solid #E2E8F0",
                    }}
                  >
                    <MarkdownView content={note} emptyText="No markdown note written yet" />
                  </Box>
                )}
              </Box>

              {/* Client Node Entrypoints */}
              <Box sx={{ mt: 0.5 }}>
                <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 1.2 }}>
                  <Typography variant="caption" sx={{ color: "#475569", fontWeight: 700, letterSpacing: "0.5px" }}>
                    ENTRYPOINTS
                  </Typography>
                  <Button
                    size="small"
                    variant="outlined"
                    startIcon={<Plus size={14} />}
                    onClick={handleAddEntrypoint}
                    sx={{ fontSize: "0.75rem", py: 0.3 }}
                  >
                    Add Entrypoint
                  </Button>
                </Box>

                <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                  {entrypoints.map((ep, idx) => (
                    <Box
                      key={ep.id}
                      sx={{
                        p: 1,
                        borderRadius: 1,
                        backgroundColor: ep.isNone ? "#F8FAFC" : "#F0FDFA",
                        border: ep.isNone ? "1px solid #E2E8F0" : "1px solid #99F6E4",
                        display: "flex",
                        flexDirection: "column",
                        gap: 1,
                      }}
                    >
                      <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                        <Typography
                          variant="caption"
                          sx={{
                            color: ep.isNone ? "#64748B" : "#0F766E",
                            fontWeight: 700,
                            textTransform: "uppercase",
                          }}
                        >
                          {ep.isNone
                            ? "NAT / Dynamic IP (Fallback)"
                            : `Endpoint ${entrypoints.length > 1 ? `#${idx + 1}` : ""}`}
                        </Typography>
                        <Box sx={{ display: "flex", alignItems: "center", gap: 0.3 }}>
                          {!ep.isNone && (
                            <>
                              <Tooltip title="Move up">
                                <span>
                                  <IconButton
                                    size="small"
                                    disabled={idx === 0 || saving}
                                    onClick={() => handleMoveEntrypoint(ep.id, "up")}
                                    sx={{ color: "#94A3B8", p: 0.5 }}
                                  >
                                    <ArrowUp size={14} />
                                  </IconButton>
                                </span>
                              </Tooltip>
                              <Tooltip title="Move down">
                                <span>
                                  <IconButton
                                    size="small"
                                    disabled={idx >= entrypoints.length - 2 || saving}
                                    onClick={() => handleMoveEntrypoint(ep.id, "down")}
                                    sx={{ color: "#94A3B8", p: 0.5 }}
                                  >
                                    <ArrowDown size={14} />
                                  </IconButton>
                                </span>
                              </Tooltip>
                            </>
                          )}
                          {!ep.isNone && entrypoints.length > 1 && (
                            <Tooltip title="Remove endpoint">
                              <IconButton
                                size="small"
                                onClick={() => handleRemoveEntrypoint(ep.id)}
                                sx={{ color: "#94A3B8", p: 0.5 }}
                              >
                                <Trash2 size={14} />
                              </IconButton>
                            </Tooltip>
                          )}
                        </Box>
                      </Box>

                      {ep.isNone ? (
                        <TextFieldWithCopy
                          label="Tags"
                          size="small"
                          placeholder="e.g. nat, dynamic"
                          value={ep.tagStr}
                          onChange={(e) => handleUpdateEntrypoint(ep.id, "tagStr", e.target.value)}
                          helperText="Entrypoint tags for matching"
                          disabled={saving}
                          fullWidth
                        />
                      ) : (
                        <Box sx={{ display: "grid", gridTemplateColumns: "1.2fr 1fr", gap: 1 }}>
                          <TextFieldWithCopy
                            label="Endpoint Host / IP"
                            size="small"
                            placeholder="e.g. client.example.com or 198.51.100.1"
                            value={ep.ip}
                            onChange={(e) => handleUpdateEntrypoint(ep.id, "ip", e.target.value)}
                            helperText="Public IP or DDNS hostname"
                            disabled={saving}
                          />
                          <TextFieldWithCopy
                            label="Tags"
                            size="small"
                            placeholder="e.g. direct, nat"
                            value={ep.tagStr}
                            onChange={(e) => handleUpdateEntrypoint(ep.id, "tagStr", e.target.value)}
                            helperText="Entrypoint tags for matching"
                            disabled={saving}
                          />
                        </Box>
                      )}
                    </Box>
                  ))}
                </Box>
              </Box>
            </Box>
          ) : isExternal ? (
            <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
              <Alert severity="info" sx={{ borderRadius: 2 }}>
                External peers represent unmanaged private or DN42 network nodes. Easy42 does not connect via SSH to
                this node; it is only used to configure WireGuard and BGP peering on your managed nodes.
              </Alert>

              <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1 }}>
                <TextFieldWithCopy
                  label="Peer Name"
                  size="small"
                  value={name}
                  onChange={(e) => setName(e.target.value.toLowerCase().replace(/[^a-z0-9-_]/g, ""))}
                  error={Boolean(name && (duplicateNameNode || conflictingIfaceNode))}
                  helperText={
                    duplicateNameNode ? (
                      <span style={{ color: "#DC2626" }}>Node name &quot;{cleanName}&quot; already exists!</span>
                    ) : conflictingIfaceNode ? (
                      <span style={{ color: "#DC2626" }}>
                        Interface &quot;{generatedIface}&quot; conflicts with node &quot;{conflictingIfaceNode.name}
                        &quot;!
                      </span>
                    ) : generatedIface ? (
                      `Interface: ${generatedIface}`
                    ) : (
                      "Unique identifier, e.g. dn42-peer1"
                    )
                  }
                  required
                  disabled={saving || Boolean(nodeToEdit)}
                />

                <TextFieldWithCopy
                  label="Peer AS Number (ASN)"
                  type="number"
                  size="small"
                  value={asn}
                  onChange={(e) => setAsn(Number(e.target.value))}
                  helperText="Remote peer's DN42 or public ASN"
                  required
                  disabled={saving}
                />
              </Box>

              <TextFieldWithCopy
                fullWidth
                size="small"
                label="Caption"
                placeholder="e.g. Frankfurt edge gateway router"
                value={caption}
                onChange={(e) => setCaption(e.target.value)}
                helperText="Optional short description (one short sentence) of the node"
                disabled={saving}
              />

              {/* External Peer Markdown Note */}
              <Box sx={{ p: 1, borderRadius: 1, backgroundColor: "#F8FAFC", border: "1px solid #E2E8F0" }}>
                <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 1 }}>
                  <Typography
                    variant="caption"
                    sx={{ color: "#475569", fontWeight: 700, display: "flex", alignItems: "center", gap: 0.8 }}
                  >
                    <FileText size={14} color="#4F46E5" /> NOTE (MARKDOWN)
                  </Typography>
                  <Box sx={{ display: "flex", gap: 0.5 }}>
                    <Button
                      size="small"
                      variant={noteTab === "write" ? "contained" : "text"}
                      onClick={() => setNoteTab("write")}
                      sx={{ minWidth: "auto", px: 1.2, py: 0.2, fontSize: "0.72rem", textTransform: "none" }}
                    >
                      Write
                    </Button>
                    <Button
                      size="small"
                      variant={noteTab === "preview" ? "contained" : "text"}
                      onClick={() => setNoteTab("preview")}
                      sx={{ minWidth: "auto", px: 1.2, py: 0.2, fontSize: "0.72rem", textTransform: "none" }}
                    >
                      Preview
                    </Button>
                  </Box>
                </Box>
                {noteTab === "write" ? (
                  <TextField
                    fullWidth
                    multiline
                    minRows={3}
                    maxRows={8}
                    size="small"
                    placeholder="Arbitrary markdown text (e.g. peering agreements, contact handles, prefixes)..."
                    value={note}
                    onChange={(e) => setNote(e.target.value)}
                    disabled={saving}
                    sx={{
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
                      minHeight: 75,
                      maxHeight: 200,
                      overflowY: "auto",
                      backgroundColor: "#FFFFFF",
                      borderRadius: 1,
                      border: "1px solid #E2E8F0",
                    }}
                  >
                    <MarkdownView content={note} emptyText="No markdown note written yet" />
                  </Box>
                )}
              </Box>

              <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1 }}>
                <TextFieldWithCopy
                  label="Router IPv4 (Optional)"
                  size="small"
                  value={ip}
                  onChange={(e) => setIp(e.target.value)}
                  placeholder="e.g. 172.20.0.53"
                  helperText="Remote peer router or loopback IPv4"
                  disabled={saving}
                />

                <TextFieldWithCopy
                  label="Router IPv6 (Optional)"
                  size="small"
                  value={ip6}
                  onChange={(e) => setIp6(e.target.value)}
                  placeholder="e.g. fd42:1::1"
                  helperText="Remote peer router or loopback IPv6"
                  disabled={saving}
                />
              </Box>

              <Box>
                <TextFieldWithCopy
                  fullWidth
                  label="Tags (comma-separated)"
                  size="small"
                  value={nodeTags}
                  onChange={(e) => setNodeTags(e.target.value)}
                  placeholder="e.g. dn42, external, frankfurt"
                  helperText="Tags for filtering & visualization"
                  disabled={saving}
                />
              </Box>

              {/* External Peer Entrypoints */}
              <Box sx={{ mt: 0.5 }}>
                <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 1.2 }}>
                  <Typography variant="caption" sx={{ color: "#475569", fontWeight: 700, letterSpacing: "0.5px" }}>
                    ENTRYPOINTS
                  </Typography>
                  <Button
                    size="small"
                    variant="outlined"
                    startIcon={<Plus size={14} />}
                    onClick={handleAddEntrypoint}
                    sx={{ fontSize: "0.75rem", py: 0.3 }}
                  >
                    Add Entrypoint
                  </Button>
                </Box>

                <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                  {entrypoints.map((ep, idx) => (
                    <Box
                      key={ep.id}
                      sx={{
                        p: 1,
                        borderRadius: 1,
                        backgroundColor: "#FAF5FF",
                        border: "1px solid #DDD6FE",
                        display: "flex",
                        flexDirection: "column",
                        gap: 1,
                      }}
                    >
                      <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                        <Typography
                          variant="caption"
                          sx={{ color: "#6D28D9", fontWeight: 700, textTransform: "uppercase" }}
                        >
                          Endpoint {entrypoints.length > 1 ? `#${idx + 1}` : ""}
                        </Typography>
                        <Box sx={{ display: "flex", alignItems: "center", gap: 0.3 }}>
                          {!ep.isNone && (
                            <>
                              <Tooltip title="Move up">
                                <span>
                                  <IconButton
                                    size="small"
                                    disabled={idx === 0 || saving}
                                    onClick={() => handleMoveEntrypoint(ep.id, "up")}
                                    sx={{ color: "#94A3B8", p: 0.5 }}
                                  >
                                    <ArrowUp size={14} />
                                  </IconButton>
                                </span>
                              </Tooltip>
                              <Tooltip title="Move down">
                                <span>
                                  <IconButton
                                    size="small"
                                    disabled={idx >= entrypoints.length - 2 || saving}
                                    onClick={() => handleMoveEntrypoint(ep.id, "down")}
                                    sx={{ color: "#94A3B8", p: 0.5 }}
                                  >
                                    <ArrowDown size={14} />
                                  </IconButton>
                                </span>
                              </Tooltip>
                            </>
                          )}
                          {entrypoints.length > 1 && (
                            <Tooltip title="Remove endpoint">
                              <IconButton
                                size="small"
                                onClick={() => handleRemoveEntrypoint(ep.id)}
                                sx={{ color: "#94A3B8", p: 0.5 }}
                              >
                                <Trash2 size={14} />
                              </IconButton>
                            </Tooltip>
                          )}
                        </Box>
                      </Box>

                      <Box sx={{ display: "grid", gridTemplateColumns: "1.2fr 1fr", gap: 1 }}>
                        <TextFieldWithCopy
                          label="Endpoint Host / IP"
                          size="small"
                          placeholder="e.g. peer.example.com or 198.51.100.1"
                          value={ep.ip}
                          onChange={(e) => handleUpdateEntrypoint(ep.id, "ip", e.target.value)}
                          helperText="Public IP or DDNS hostname"
                          disabled={saving}
                        />
                        <TextFieldWithCopy
                          label="Listen Port (Optional)"
                          size="small"
                          placeholder="e.g. 51820"
                          value={ep.portStr}
                          onChange={(e) => handleUpdateEntrypoint(ep.id, "portStr", e.target.value)}
                          helperText="WireGuard listen port"
                          disabled={saving}
                        />
                      </Box>

                      <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1 }}>
                        <TextFieldWithCopy
                          label="Tags"
                          size="small"
                          placeholder="external"
                          value={ep.tagStr}
                          onChange={(e) => handleUpdateEntrypoint(ep.id, "tagStr", e.target.value)}
                          helperText="Default: external (used to match internal endpoints)"
                          disabled={saving}
                        />
                        <TextFieldWithCopy
                          label="MTU (Optional)"
                          size="small"
                          placeholder="1420"
                          value={ep.mtuStr}
                          onChange={(e) => handleUpdateEntrypoint(ep.id, "mtuStr", e.target.value)}
                          helperText="Leave empty to use link default"
                          disabled={saving}
                        />
                      </Box>
                    </Box>
                  ))}
                </Box>
              </Box>
            </Box>
          ) : (
            <>
              {/* Step 1: SSH Host & Probe */}
              <Box>
                <Typography
                  variant="caption"
                  sx={{ color: "#475569", fontWeight: 700, mb: 0.8, display: "block", letterSpacing: "0.5px" }}
                >
                  STEP 1: SSH CONNECTION
                </Typography>
                <Box sx={{ display: "flex", gap: 1 }}>
                  <TextFieldWithCopy
                    fullWidth
                    size="small"
                    placeholder="e.g. router-gw1, 192.168.1.1:22, or user@host:22"
                    value={sshHost}
                    onChange={(e) => setSshHost(e.target.value)}
                    disabled={probing || saving}
                  />
                  <Button
                    variant="contained"
                    color="primary"
                    size="small"
                    onClick={handleProbe}
                    disabled={probing || !sshHost.trim() || saving}
                    startIcon={probing ? <CircularProgress size={16} color="inherit" /> : <Search size={16} />}
                    sx={{ whiteSpace: "nowrap", px: 1 }}
                  >
                    {probing ? "Probing..." : "Probe"}
                  </Button>
                </Box>
                {probeError && (
                  <Alert severity="error" sx={{ mt: 1, borderRadius: 2 }}>
                    {probeError}
                  </Alert>
                )}
              </Box>

              {/* Step 2: Node Properties */}
              <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                <Typography
                  variant="caption"
                  sx={{ color: "#475569", fontWeight: 700, display: "block", letterSpacing: "0.5px" }}
                >
                  STEP 2: NODE SPECIFICATION
                </Typography>

                <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1 }}>
                  <TextFieldWithCopy
                    label="Node Name"
                    size="small"
                    value={name}
                    onChange={(e) => setName(e.target.value.toLowerCase().replace(/[^a-z0-9-_]/g, ""))}
                    error={Boolean(name && (duplicateNameNode || conflictingIfaceNode))}
                    helperText={
                      duplicateNameNode ? (
                        <span style={{ color: "#DC2626" }}>Node name &quot;{cleanName}&quot; already exists!</span>
                      ) : conflictingIfaceNode ? (
                        <span style={{ color: "#DC2626" }}>
                          Interface &quot;{generatedIface}&quot; conflicts with node &quot;{conflictingIfaceNode.name}
                          &quot;!
                        </span>
                      ) : generatedIface ? (
                        `Interface: ${generatedIface}`
                      ) : (
                        "Unique hostname in mesh"
                      )
                    }
                    required
                    disabled={saving}
                  />

                  <TextFieldWithCopy
                    label="AS Number (ASN)"
                    type="number"
                    size="small"
                    value={asn}
                    onChange={(e) => setAsn(Number(e.target.value))}
                    helperText="e.g. 4224420001 or DN42 ASN"
                    required
                    disabled={saving}
                  />
                </Box>

                <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1 }}>
                  {discoveredIps.length > 0 ? (
                    <TextFieldWithCopy
                      select
                      label="Main IPv4 Address"
                      size="small"
                      value={ip}
                      onChange={(e) => {
                        setIp(e.target.value);
                        const match = discoveredIps.find((item) => item.ip === e.target.value);
                        if (match) setIface(match.iface);
                      }}
                      required
                      disabled={saving}
                    >
                      {discoveredIps.map((item) => (
                        <MenuItem key={item.ip} value={item.ip}>
                          {item.ip} ({item.iface})
                        </MenuItem>
                      ))}
                    </TextFieldWithCopy>
                  ) : (
                    <TextFieldWithCopy
                      label="Main IPv4 Address"
                      size="small"
                      value={ip}
                      onChange={(e) => setIp(e.target.value)}
                      placeholder="e.g. 192.168.100.1"
                      required
                      disabled={saving}
                    />
                  )}

                  <TextFieldWithCopy
                    label="Main IPv6 Address (Optional)"
                    size="small"
                    value={ip6}
                    onChange={(e) => setIp6(e.target.value)}
                    placeholder="e.g. fd42:1::1"
                    helperText="Advertised as /128 via BGP"
                    disabled={saving}
                  />
                </Box>

                <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1 }}>
                  <FreeTextField
                    label="Interface Name"
                    size="small"
                    value={iface}
                    onChange={(value) => setIface(value)}
                    placeholder="e.g. lo, dummy0, eth0"
                    options={["lo", "dummy0", "eth0"]}
                    required
                    disabled={saving}
                  />

                  <TextFieldWithCopy
                    label="Node Tags (comma-separated)"
                    size="small"
                    value={nodeTags}
                    onChange={(e) => setNodeTags(e.target.value)}
                    placeholder="e.g. core, eu, gateway"
                    helperText="Categorize this node for grouping and filtering"
                    disabled={saving}
                  />
                </Box>
                {nodeTags
                  .split(",")
                  .map((t) => t.trim())
                  .filter(Boolean).length > 0 && (
                  <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.5, mt: 0.75, alignItems: "center" }}>
                    <Tag size={13} color="#64748B" />
                    {nodeTags
                      .split(",")
                      .map((t) => t.trim())
                      .filter(Boolean)
                      .map((tag) => (
                        <Chip
                          key={tag}
                          label={`#${tag}`}
                          size="small"
                          sx={{
                            height: 20,
                            fontSize: "0.65rem",
                            fontWeight: 600,
                            backgroundColor: "rgba(8, 145, 178, 0.08)",
                            color: "#0891B2",
                            border: "1px solid rgba(8, 145, 178, 0.25)",
                          }}
                        />
                      ))}
                  </Box>
                )}

                <TextFieldWithCopy
                  fullWidth
                  size="small"
                  label="Caption"
                  placeholder="e.g. Frankfurt edge gateway router"
                  value={caption}
                  onChange={(e) => setCaption(e.target.value)}
                  helperText="Optional short description (one short sentence) of the node"
                  disabled={saving}
                />

                {/* Managed Node Markdown Note */}
                <Box sx={{ p: 1, borderRadius: 1, backgroundColor: "#F8FAFC", border: "1px solid #E2E8F0" }}>
                  <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 1 }}>
                    <Typography
                      variant="caption"
                      sx={{ color: "#475569", fontWeight: 700, display: "flex", alignItems: "center", gap: 0.8 }}
                    >
                      <FileText size={14} color="#4F46E5" /> NOTE (MARKDOWN)
                    </Typography>
                    <Box sx={{ display: "flex", gap: 0.5 }}>
                      <Button
                        size="small"
                        variant={noteTab === "write" ? "contained" : "text"}
                        onClick={() => setNoteTab("write")}
                        sx={{ minWidth: "auto", px: 1.2, py: 0.2, fontSize: "0.72rem", textTransform: "none" }}
                      >
                        Write
                      </Button>
                      <Button
                        size="small"
                        variant={noteTab === "preview" ? "contained" : "text"}
                        onClick={() => setNoteTab("preview")}
                        sx={{ minWidth: "auto", px: 1.2, py: 0.2, fontSize: "0.72rem", textTransform: "none" }}
                      >
                        Preview
                      </Button>
                    </Box>
                  </Box>
                  {noteTab === "write" ? (
                    <TextField
                      fullWidth
                      multiline
                      minRows={3}
                      maxRows={8}
                      size="small"
                      placeholder="Arbitrary markdown text, use ```json block to store structured object..."
                      value={note}
                      onChange={(e) => setNote(e.target.value)}
                      disabled={saving}
                      sx={{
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
                        minHeight: 75,
                        maxHeight: 200,
                        overflowY: "auto",
                        backgroundColor: "#FFFFFF",
                        borderRadius: 1,
                        border: "1px solid #E2E8F0",
                      }}
                    >
                      <MarkdownView content={note} emptyText="No markdown note written yet" />
                    </Box>
                  )}
                </Box>
              </Box>

              {/* Step 3: Entrypoints */}
              <Box>
                <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 1.2 }}>
                  <Typography variant="caption" sx={{ color: "#475569", fontWeight: 700, letterSpacing: "0.5px" }}>
                    STEP 3: EXTERNAL ENTRYPOINTS
                  </Typography>
                  <Button
                    size="small"
                    variant="outlined"
                    startIcon={<Plus size={14} />}
                    onClick={handleAddEntrypoint}
                    sx={{ fontSize: "0.75rem", py: 0.3 }}
                  >
                    Add Entrypoint
                  </Button>
                </Box>

                <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                  {entrypoints.map((ep, idx) => {
                    if (ep.isNone) {
                      return (
                        <Box
                          key={ep.id}
                          sx={{
                            display: "flex",
                            flexDirection: { xs: "column", sm: "row" },
                            alignItems: { xs: "flex-start", sm: "center" },
                            justifyContent: "space-between",
                            gap: 1,
                            p: 1,
                            borderRadius: 1,
                            backgroundColor: "#FFFBEB",
                            border: "1px solid #FDE68A",
                          }}
                        >
                          <Box sx={{ display: "flex", alignItems: "flex-start", gap: 1, flex: 1, minWidth: 0 }}>
                            <Shield size={16} color="#D97706" style={{ marginTop: 2, flexShrink: 0 }} />
                            <Box>
                              <Typography
                                variant="body2"
                                sx={{ color: "#B45309", fontWeight: 700, fontSize: "0.8rem" }}
                              >
                                Strictly NAT / Firewall Fallback (Outbound only)
                              </Typography>
                              <Typography variant="caption" sx={{ color: "#D97706", fontSize: "0.7rem" }}>
                                For nodes behind NAT that cannot accept inbound WireGuard connections.
                              </Typography>
                            </Box>
                          </Box>

                          <Box sx={{ width: { xs: "100%", sm: 180 }, flexShrink: 0 }}>
                            <TextFieldWithCopy
                              label="Tags"
                              size="small"
                              placeholder="nat"
                              value={ep.tagStr}
                              onChange={(e) => handleUpdateEntrypoint(ep.id, "tagStr", e.target.value)}
                              helperText="Default: nat"
                              fullWidth
                              sx={{
                                backgroundColor: "#FFFFFF",
                                borderRadius: 1,
                                "& .MuiInputBase-input": {
                                  fontSize: "0.8rem",
                                  py: 0.8,
                                },
                                "& .MuiInputLabel-root": {
                                  fontSize: "0.8rem",
                                },
                                "& .MuiFormHelperText-root": {
                                  fontSize: "0.65rem",
                                  color: "#B45309",
                                },
                              }}
                            />
                          </Box>
                        </Box>
                      );
                    }

                    return (
                      <Box
                        key={ep.id}
                        sx={{
                          p: 1,
                          borderRadius: 1,
                          backgroundColor: "#F8FAFC",
                          border: "1px solid #E2E8F0",
                          display: "flex",
                          flexDirection: "column",
                          gap: 1.2,
                        }}
                      >
                        <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
                          <Box sx={{ display: "flex", alignItems: "center", gap: 0.8 }}>
                            <Globe size={15} color="#0891B2" />
                            <Typography
                              variant="subtitle2"
                              sx={{ fontWeight: 700, fontSize: "0.8rem", color: "#0F172A" }}
                            >
                              Direct Entrypoint
                            </Typography>
                          </Box>
                          <Box sx={{ display: "flex", alignItems: "center" }}>
                            <Tooltip title="Move up">
                              <span>
                                <IconButton
                                  size="small"
                                  disabled={idx === 0 || saving}
                                  onClick={() => handleMoveEntrypoint(ep.id, "up")}
                                  sx={{ color: "#94A3B8", "&:hover": { color: "#0891B2" } }}
                                >
                                  <ArrowUp size={15} />
                                </IconButton>
                              </span>
                            </Tooltip>
                            <Tooltip title="Move down">
                              <span>
                                <IconButton
                                  size="small"
                                  disabled={idx >= entrypoints.length - 2 || saving}
                                  onClick={() => handleMoveEntrypoint(ep.id, "down")}
                                  sx={{ color: "#94A3B8", "&:hover": { color: "#0891B2" } }}
                                >
                                  <ArrowDown size={15} />
                                </IconButton>
                              </span>
                            </Tooltip>
                            <Tooltip title="Remove entrypoint">
                              <IconButton
                                size="small"
                                onClick={() => handleRemoveEntrypoint(ep.id)}
                                sx={{ color: "#94A3B8", "&:hover": { color: "#E11D48" } }}
                              >
                                <Trash2 size={15} />
                              </IconButton>
                            </Tooltip>
                          </Box>
                        </Box>

                        <Box sx={{ display: "grid", gridTemplateColumns: "1.2fr 0.9fr 1fr 0.7fr", gap: 1.2 }}>
                          <TextFieldWithCopy
                            label="Public IP or Domain"
                            size="small"
                            placeholder="e.g. 1.2.3.4 or gw.domain.com"
                            value={ep.ip}
                            onChange={(e) => handleUpdateEntrypoint(ep.id, "ip", e.target.value)}
                            required
                          />

                          <TextFieldWithCopy
                            label="Port(s) (Optional)"
                            size="small"
                            placeholder="e.g. 51820, 2000-2999"
                            value={ep.portStr}
                            onChange={(e) => handleUpdateEntrypoint(ep.id, "portStr", e.target.value)}
                            helperText="Blank for auto port"
                          />

                          <TextFieldWithCopy
                            label="Tags"
                            size="small"
                            placeholder="e.g. direct, wan1"
                            value={ep.tagStr}
                            onChange={(e) => handleUpdateEntrypoint(ep.id, "tagStr", e.target.value)}
                            helperText="Comma separated"
                          />

                          <TextFieldWithCopy
                            label="MTU"
                            type="number"
                            size="small"
                            placeholder="1500"
                            value={ep.mtuStr}
                            onChange={(e) => handleUpdateEntrypoint(ep.id, "mtuStr", e.target.value)}
                            helperText="Default: 1500"
                          />
                        </Box>
                      </Box>
                    );
                  })}
                </Box>
              </Box>

              {/* Step 4: BIRD / BGP Routing */}
              <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                  <Network size={16} color="#4F46E5" />
                  <Typography variant="caption" sx={{ color: "#475569", fontWeight: 700, letterSpacing: "0.5px" }}>
                    STEP 4: BIRD & BGP ROUTING
                  </Typography>
                </Box>

                <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr", sm: "1fr 1fr 1fr" }, gap: 1 }}>
                  <TextFieldWithCopy
                    label="Kernel Routing Table ID"
                    type="number"
                    size="small"
                    value={table}
                    onChange={(e) => setTable(Number(e.target.value))}
                    helperText="Default export table (default 254)"
                    disabled={saving}
                  />

                  <TextFieldWithCopy
                    label="External Routing Table ID"
                    type="number"
                    size="small"
                    value={externalTable}
                    onChange={(e) => setExternalTable(e.target.value === "" ? "" : Number(e.target.value))}
                    placeholder="e.g. 100"
                    helperText="Export external BGP routes here (optional)"
                    disabled={saving}
                  />

                  <TextFieldWithCopy
                    label="Internet Routing Table ID"
                    type="number"
                    size="small"
                    value={internetTable}
                    onChange={(e) => setInternetTable(e.target.value === "" ? "" : Number(e.target.value))}
                    placeholder="e.g. 102"
                    helperText="Export Internet routes learned from peers here (optional)"
                    disabled={saving}
                  />

                  <TextFieldWithCopy
                    label="Kernel Route Metric"
                    type="number"
                    size="small"
                    value={metric}
                    onChange={(e) => {
                      const val = e.target.value;
                      if (val === "") {
                        setMetric("");
                      } else {
                        const num = Number(val);
                        setMetric(num >= 0 ? num : "");
                      }
                    }}
                    placeholder="e.g. 100"
                    helperText="Global metric when BIRD exports routes to kernel (optional)"
                    disabled={saving}
                  />

                  <TextFieldWithCopy
                    label="External IPv4 Address (DN42)"
                    size="small"
                    value={externalIp}
                    onChange={(e) => setExternalIp(e.target.value)}
                    placeholder="e.g. 172.20.100.1"
                    helperText="Source IP for external routes in external table (optional)"
                    disabled={saving}
                  />

                  <TextFieldWithCopy
                    label="External IPv6 Address (DN42)"
                    size="small"
                    value={externalIp6}
                    onChange={(e) => setExternalIp6(e.target.value)}
                    placeholder="e.g. fd42:a159:f9f0::1"
                    helperText="Source IPv6 for external peering SNAT rules (optional)"
                    disabled={saving}
                  />

                  <TextFieldWithCopy
                    label="Static BGP Prefixes"
                    size="small"
                    value={staticRoutesStr}
                    onChange={(e) => setStaticRoutesStr(e.target.value)}
                    placeholder="e.g. 192.168.100.0/24"
                    helperText="Unconditionally advertised via BGP (comma-separated, prefix with @ to omit unreachable route from kernel)"
                    disabled={saving}
                    sx={{ gridColumn: "1 / -1" }}
                  />
                </Box>

                {staticRoutesStr
                  .split(/[\n,]+/)
                  .map((s) => s.trim())
                  .filter(Boolean).length > 0 && (
                  <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.5 }}>
                    {staticRoutesStr
                      .split(/[\n,]+/)
                      .map((s) => s.trim())
                      .filter(Boolean)
                      .map((prefix) => (
                        <Chip
                          key={prefix}
                          label={prefix}
                          size="small"
                          sx={{
                            height: 22,
                            fontSize: "0.7rem",
                            fontWeight: 600,
                            backgroundColor: "rgba(79, 70, 229, 0.08)",
                            color: "#4F46E5",
                            border: "1px solid rgba(79, 70, 229, 0.25)",
                          }}
                        />
                      ))}
                  </Box>
                )}

                {/* Custom Network Script (Policy Routing) */}
                <Box sx={{ mt: 1 }}>
                  <Box sx={{ display: "flex", alignItems: "center", gap: 1, mb: 0.8 }}>
                    <Typography variant="body2" sx={{ fontWeight: 600, color: "#1E293B" }}>
                      Custom Network Script
                    </Typography>
                    <Chip
                      label="Policy Routing & Rules"
                      size="small"
                      sx={{
                        height: 20,
                        fontSize: "0.68rem",
                        fontWeight: 600,
                        bgcolor: "#F1F5F9",
                        color: "#475569",
                      }}
                    />
                  </Box>
                  <TextField
                    label="Custom Shell Script"
                    multiline
                    rows={4}
                    size="small"
                    fullWidth
                    value={customNetworkScript}
                    onChange={(e) => setCustomNetworkScript(e.target.value)}
                    placeholder={
                      "# Example idempotent policy routing rules:\nip rule del table 42 2>/dev/null || true\nip rule add table 42 prio 100"
                    }
                    helperText="Idempotent custom network script executed by the system network manager when the interface becomes routable (networkd-dispatcher on systemd, /etc/network/interfaces on Alpine, or /etc/hotplug.d/iface/99-easy42 on OpenWrt). Use 'Configure Network' Device Helper task to apply this config to nodes."
                    disabled={saving}
                    InputProps={{
                      sx: {
                        fontFamily: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace",
                        fontSize: "0.82rem",
                        bgcolor: "#F8FAFC",
                      },
                    }}
                  />
                </Box>

                {/* FlapAlerted BGP Peering Switch */}
                <Box
                  sx={{
                    p: 1,
                    borderRadius: 1,
                    bgcolor: enableFa ? "rgba(79, 70, 229, 0.04)" : "#F8FAFC",
                    border: enableFa ? "1px solid rgba(79, 70, 229, 0.3)" : "1px solid #E2E8F0",
                    transition: "all 0.2s ease",
                  }}
                >
                  <FormControlLabel
                    control={
                      <Switch
                        checked={enableFa}
                        onChange={(e) => setEnableFa(e.target.checked)}
                        color="primary"
                        disabled={saving}
                      />
                    }
                    label={
                      <Box>
                        <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                          <Typography variant="body2" sx={{ fontWeight: 600, color: "#1E293B" }}>
                            Enable FlapAlerted Peering (enable_fa)
                          </Typography>
                          <Chip
                            label="FlapAlerted"
                            size="small"
                            sx={{
                              height: 20,
                              fontSize: "0.68rem",
                              fontWeight: 600,
                              bgcolor: enableFa ? "#EEF2FF" : "#F1F5F9",
                              color: enableFa ? "#4F46E5" : "#64748B",
                            }}
                          />
                        </Box>
                        <Typography variant="caption" sx={{ color: "#64748B" }}>
                          When enabled, adds the FlapAlerted BGP peering session to this node's generated bird.conf to
                          report route flapping.
                        </Typography>
                      </Box>
                    }
                  />
                </Box>

                {/* Manage /etc/hosts Checkbox */}
                <Box
                  sx={{
                    p: 1,
                    borderRadius: 1,
                    bgcolor: updateHosts ? "rgba(79, 70, 229, 0.04)" : "#F8FAFC",
                    border: updateHosts ? "1px solid rgba(79, 70, 229, 0.3)" : "1px solid #E2E8F0",
                    transition: "all 0.2s ease",
                    mt: 1,
                  }}
                >
                  <FormControlLabel
                    control={
                      <Checkbox
                        id="update-hosts-checkbox"
                        checked={updateHosts}
                        onChange={(e) => setUpdateHosts(e.target.checked)}
                        color="primary"
                        disabled={saving}
                      />
                    }
                    label={
                      <Box>
                        <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                          <Typography variant="body2" sx={{ fontWeight: 600, color: "#1E293B" }}>
                            Update Hosts
                          </Typography>
                          <Chip
                            label="Agent"
                            size="small"
                            sx={{
                              height: 20,
                              fontSize: "0.68rem",
                              fontWeight: 600,
                              bgcolor: updateHosts ? "#EEF2FF" : "#F1F5F9",
                              color: updateHosts ? "#4F46E5" : "#64748B",
                            }}
                          />
                        </Box>
                        <Typography variant="caption" sx={{ color: "#64748B" }}>
                          Dynamically manage node /etc/hosts file with cluster node name and IP mappings (only works in
                          agent mode).
                        </Typography>
                      </Box>
                    }
                  />
                </Box>

                {/* Node Extra Hosts Field */}
                <Box sx={{ mt: 1 }}>
                  <TextField
                    id="node-extra-hosts-input"
                    label="Extra Hosts"
                    multiline
                    rows={3}
                    size="small"
                    fullWidth
                    value={extraHosts}
                    onChange={(e) => setExtraHosts(e.target.value)}
                    placeholder={
                      "# Custom hosts records for this node (IP hostname [aliases...]):\n192.168.1.10 db.internal db\n10.0.0.5 gitlab.lan\n- example.com"
                    }
                    helperText="Custom /etc/hosts records for this node. Merged with global extra hosts and cluster node IP hosts (priority: node extra hosts > global extra hosts > Easy42 node IP hosts). Use '-' as IP to unset host(s)."
                    disabled={saving}
                    InputProps={{
                      sx: {
                        fontFamily: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace",
                        fontSize: "0.82rem",
                        bgcolor: "#F8FAFC",
                      },
                    }}
                  />
                </Box>

                {/* BGP Route Reflector Checkbox */}
                <Box
                  sx={{
                    p: 1,
                    borderRadius: 1,
                    bgcolor: routeReflector ? "rgba(79, 70, 229, 0.05)" : "#F8FAFC",
                    border: routeReflector ? "1px solid rgba(79, 70, 229, 0.35)" : "1px solid #E2E8F0",
                    transition: "all 0.2s ease",
                    mt: 1,
                  }}
                >
                  <FormControlLabel
                    control={
                      <Checkbox
                        id="route-reflector-checkbox"
                        checked={routeReflector}
                        onChange={(e) => setRouteReflector(e.target.checked)}
                        color="primary"
                        disabled={saving}
                      />
                    }
                    label={
                      <Box>
                        <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                          <Typography variant="body2" sx={{ fontWeight: 600, color: "#1E293B" }}>
                            BGP Route Reflector (route_reflector)
                          </Typography>
                          <Chip
                            label="BGP RR"
                            size="small"
                            sx={{
                              height: 20,
                              fontSize: "0.68rem",
                              fontWeight: 700,
                              bgcolor: routeReflector ? "#EEF2FF" : "#F1F5F9",
                              color: routeReflector ? "#4F46E5" : "#64748B",
                              border: routeReflector ? "1px solid rgba(79, 70, 229, 0.3)" : "1px solid #CBD5E1",
                            }}
                          />
                        </Box>
                        <Typography variant="caption" sx={{ color: "#64748B" }}>
                          When enabled, appends &quot;rr client;&quot; to internal iBGP peer blocks that share the same
                          ASN in bird.conf, allowing this node to act as a Route Reflector without needing full mesh
                          peering.
                        </Typography>
                      </Box>
                    }
                  />
                </Box>

                {/* Dynamic BIRD Config Checkbox */}
                <Box
                  sx={{
                    p: 1,
                    borderRadius: 1,
                    bgcolor: enableDynamicBirdConfig ? "rgba(79, 70, 229, 0.05)" : "#F8FAFC",
                    border: enableDynamicBirdConfig ? "1px solid rgba(79, 70, 229, 0.35)" : "1px solid #E2E8F0",
                    transition: "all 0.2s ease",
                    mt: 1,
                  }}
                >
                  <FormControlLabel
                    control={
                      <Checkbox
                        id="enable-dynamic-bird-config-checkbox"
                        checked={enableDynamicBirdConfig}
                        onChange={(e) => setEnableDynamicBirdConfig(e.target.checked)}
                        color="primary"
                        disabled={saving}
                      />
                    }
                    label={
                      <Box>
                        <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                          <Typography variant="body2" sx={{ fontWeight: 600, color: "#1E293B" }}>
                            Dynamic BIRD Config (enable_dynamic_bird_config)
                          </Typography>
                          <Chip
                            label="Dynamic"
                            title="Dynamic BIRD"
                            size="small"
                            sx={{
                              height: 20,
                              fontSize: "0.68rem",
                              fontWeight: 700,
                              bgcolor: enableDynamicBirdConfig ? "#EEF2FF" : "#F1F5F9",
                              color: enableDynamicBirdConfig ? "#4F46E5" : "#64748B",
                              border: enableDynamicBirdConfig
                                ? "1px solid rgba(79, 70, 229, 0.3)"
                                : "1px solid #CBD5E1",
                            }}
                          />
                        </Box>
                        <Typography variant="caption" sx={{ color: "#64748B" }}>
                          When enabled, includes /etc/bird_easy42_dynamic.conf and injects dynamic import/export filter
                          functions into peer filters for 3rd-party runtime modifications.
                        </Typography>
                      </Box>
                    }
                  />
                </Box>

                {/* Imported Kernel Route Rules */}
                <Box sx={{ mt: 1 }}>
                  <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 1.2 }}>
                    <Box>
                      <Typography variant="caption" sx={{ color: "#475569", fontWeight: 700, display: "block" }}>
                        KERNEL ROUTE IMPORTS ({kernelRoutes.length})
                      </Typography>
                      <Typography variant="caption" sx={{ color: "#94A3B8", fontSize: "0.7rem" }}>
                        Broadcast routes learned from specific kernel routing tables if they match prefixes.
                      </Typography>
                    </Box>
                    <Button
                      size="small"
                      variant="outlined"
                      startIcon={<Plus size={14} />}
                      onClick={handleAddKernelRoute}
                      sx={{ fontSize: "0.75rem", py: 0.3 }}
                    >
                      Add Table Import
                    </Button>
                  </Box>

                  {kernelRoutes.length === 0 ? (
                    <Box
                      sx={{
                        p: 1,
                        borderRadius: 1,
                        backgroundColor: "#F8FAFC",
                        border: "1px dashed #CBD5E1",
                        textAlign: "center",
                      }}
                    >
                      <Typography variant="caption" sx={{ color: "#94A3B8", fontStyle: "italic" }}>
                        No kernel table imports configured. Click &quot;Add Table Import&quot; to import LAN subnets.
                      </Typography>
                    </Box>
                  ) : (
                    <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                      {kernelRoutes.map((kr) => (
                        <Box
                          key={kr.id}
                          sx={{
                            p: 1,
                            borderRadius: 1,
                            backgroundColor: "#F8FAFC",
                            border: "1px solid #E2E8F0",
                            display: "flex",
                            flexDirection: { xs: "column", sm: "row" },
                            alignItems: { xs: "stretch", sm: "center" },
                            gap: 1,
                          }}
                        >
                          <Box sx={{ width: { xs: "100%", sm: 130 }, flexShrink: 0 }}>
                            <TextFieldWithCopy
                              label="Kernel Table"
                              type="number"
                              size="small"
                              placeholder="e.g. 100"
                              value={kr.table}
                              onChange={(e) =>
                                handleUpdateKernelRoute(
                                  kr.id,
                                  "table",
                                  e.target.value === "" ? "" : Number(e.target.value),
                                )
                              }
                              fullWidth
                              helperText="Table ID"
                            />
                          </Box>
                          <Box sx={{ flex: 1 }}>
                            <TextFieldWithCopy
                              label="Prefixes (BIRD syntax)"
                              size="small"
                              placeholder="e.g. 10.0.0.0/8+, 192.168.0.0/16+"
                              value={kr.prefixesStr}
                              onChange={(e) => handleUpdateKernelRoute(kr.id, "prefixesStr", e.target.value)}
                              fullWidth
                              helperText="e.g. 10.0.0.0/8+, 192.168.0.0/16+"
                            />
                          </Box>
                          <IconButton
                            size="small"
                            color="error"
                            onClick={() => handleRemoveKernelRoute(kr.id)}
                            sx={{ alignSelf: { xs: "flex-end", sm: "center" }, mt: { xs: -1, sm: 0 } }}
                          >
                            <Trash2 size={16} />
                          </IconButton>
                        </Box>
                      ))}
                    </Box>
                  )}
                </Box>

                {/* Custom Config Hooks */}
                <Box sx={{ mt: 1 }}>
                  <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 1.2 }}>
                    <Box>
                      <Typography
                        variant="caption"
                        sx={{ color: "#475569", fontWeight: 700, display: "flex", alignItems: "center", gap: 0.8 }}
                      >
                        <Code size={14} /> CUSTOM CONFIG HOOKS ({configHooks.length})
                      </Typography>
                      <Typography variant="caption" sx={{ color: "#94A3B8", fontSize: "0.7rem" }}>
                        Inject custom configuration snippets into generated BIRD, WireGuard, or nftables config files.
                      </Typography>
                    </Box>
                    <Button
                      size="small"
                      variant="outlined"
                      startIcon={<Plus size={14} />}
                      onClick={handleAddConfigHook}
                      sx={{ fontSize: "0.75rem", py: 0.3 }}
                    >
                      Add Hook
                    </Button>
                  </Box>

                  {configHooks.length === 0 ? (
                    <Box
                      sx={{
                        p: 1,
                        borderRadius: 1,
                        backgroundColor: "#F8FAFC",
                        border: "1px dashed #CBD5E1",
                        textAlign: "center",
                      }}
                    >
                      <Typography variant="caption" sx={{ color: "#94A3B8", fontStyle: "italic" }}>
                        No custom config hooks defined. Click &quot;Add Hook&quot; to inject custom BIRD, WireGuard, or
                        nftables directives. Hook content supports Go template syntax (e.g. {"{{ .ip }}"}).
                      </Typography>
                    </Box>
                  ) : (
                    <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                      {configHooks.map((hook) => {
                        const isWg = hook.type.startsWith("wg.");
                        return (
                          <Box
                            key={hook.id}
                            sx={{
                              p: 1,
                              borderRadius: 1,
                              backgroundColor: "#F8FAFC",
                              border: "1px solid #E2E8F0",
                              display: "flex",
                              flexDirection: "column",
                              gap: 1.2,
                            }}
                          >
                            <Box
                              sx={{
                                display: "flex",
                                flexDirection: { xs: "column", sm: "row" },
                                alignItems: { xs: "stretch", sm: "center" },
                                gap: 1,
                              }}
                            >
                              <Box sx={{ width: { xs: "100%", sm: 260 }, flexShrink: 0 }}>
                                <TextFieldWithCopy
                                  select
                                  label="Hook Type"
                                  size="small"
                                  value={hook.type}
                                  onChange={(e) => handleUpdateConfigHook(hook.id, "type", e.target.value)}
                                  fullWidth
                                >
                                  {HOOK_TYPES.map((opt) => (
                                    <MenuItem key={opt.value} value={opt.value} sx={{ fontSize: "0.8rem" }}>
                                      {opt.label}
                                    </MenuItem>
                                  ))}
                                </TextFieldWithCopy>
                              </Box>
                              {isWg && (
                                <Box sx={{ flex: 1 }}>
                                  <TextFieldWithCopy
                                    label="Target (optional)"
                                    size="small"
                                    placeholder="e.g. wg42* or peer name (empty for all)"
                                    value={hook.target}
                                    onChange={(e) => handleUpdateConfigHook(hook.id, "target", e.target.value)}
                                    fullWidth
                                    helperText="Target link or peer"
                                  />
                                </Box>
                              )}
                              <Box sx={{ ml: "auto" }}>
                                <IconButton size="small" color="error" onClick={() => handleRemoveConfigHook(hook.id)}>
                                  <Trash2 size={16} />
                                </IconButton>
                              </Box>
                            </Box>
                            <TextField
                              label="Config Content"
                              size="small"
                              multiline
                              minRows={2}
                              maxRows={8}
                              placeholder={
                                hook.type.startsWith("bird")
                                  ? 'protocol direct {\n    ipv4;\n    interface "br-lan", "wan";\n}'
                                  : hook.type.startsWith("wg")
                                    ? "PostUp = sysctl -w net.ipv4.ip_forward=1"
                                    : "chain custom_chain {\n    tcp dport 8080 accept\n}"
                              }
                              value={hook.content}
                              onChange={(e) => handleUpdateConfigHook(hook.id, "content", e.target.value)}
                              fullWidth
                              inputProps={{
                                style: { fontFamily: "monospace", fontSize: "0.78rem" },
                              }}
                            />
                          </Box>
                        );
                      })}
                    </Box>
                  )}
                </Box>
              </Box>

              {/* Step 5: Config Templates (Optional) */}
              <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                  <FileCode size={16} color="#4F46E5" />
                  <Typography variant="caption" sx={{ color: "#475569", fontWeight: 700, letterSpacing: "0.5px" }}>
                    STEP 5: CONFIG TEMPLATES (OPTIONAL)
                  </Typography>
                </Box>
                <Typography variant="body2" sx={{ color: "#64748B", fontSize: "0.8rem", mt: -1 }}>
                  Optionally select custom Go text templates to generate WireGuard, BIRD, or nftables configurations for
                  this node.
                </Typography>

                <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr", sm: "1fr 1fr 1fr" }, gap: 1 }}>
                  <TextField
                    select
                    label="WireGuard Template"
                    size="small"
                    value={wgTemplate && wgTemplate !== "default_wg" ? wgTemplate : "_"}
                    onChange={(e) => setWgTemplate(e.target.value !== "_" ? e.target.value : "")}
                    helperText="WireGuard interface template"
                    disabled={saving}
                  >
                    <MenuItem value="_">
                      <em>(Default: System Template)</em>
                    </MenuItem>
                    {availableTemplates
                      .filter((t) => t.type === "wg" && t.id !== "default_wg")
                      .map((t) => (
                        <MenuItem key={t.id} value={t.id}>
                          {t.name} {t.is_builtin ? "(Built-in)" : ""}
                        </MenuItem>
                      ))}
                  </TextField>

                  <TextField
                    select
                    label="BIRD Template"
                    size="small"
                    value={birdTemplate && birdTemplate !== "default_bird" ? birdTemplate : "_"}
                    onChange={(e) => setBirdTemplate(e.target.value !== "_" ? e.target.value : "")}
                    helperText="BIRD 2 routing template"
                    disabled={saving}
                  >
                    <MenuItem value="_">
                      <em>(Default: System Template)</em>
                    </MenuItem>
                    {availableTemplates
                      .filter((t) => t.type === "bird" && t.id !== "default_bird")
                      .map((t) => (
                        <MenuItem key={t.id} value={t.id}>
                          {t.name} {t.is_builtin ? "(Built-in)" : ""}
                        </MenuItem>
                      ))}
                  </TextField>

                  <TextField
                    select
                    label="nftables Template"
                    size="small"
                    value={nftTemplate && nftTemplate !== "default_nft" ? nftTemplate : "_"}
                    onChange={(e) => setNftTemplate(e.target.value !== "_" ? e.target.value : "")}
                    helperText="nftables firewall template"
                    disabled={saving}
                  >
                    <MenuItem value="_">
                      <em>(Default: System Template)</em>
                    </MenuItem>
                    {availableTemplates
                      .filter((t) => t.type === "nft" && t.id !== "default_nft")
                      .map((t) => (
                        <MenuItem key={t.id} value={t.id}>
                          {t.name} {t.is_builtin ? "(Built-in)" : ""}
                        </MenuItem>
                      ))}
                  </TextField>
                </Box>
              </Box>
            </>
          )}

          {saveError && (
            <Alert severity="error" sx={{ borderRadius: 2 }}>
              {saveError}
            </Alert>
          )}
        </DialogContent>

        <DialogActions sx={{ px: 3, py: 1, borderTop: "1px solid #E2E8F0", backgroundColor: "#F8FAFC" }}>
          <Button onClick={onClose} disabled={saving} sx={{ color: "#64748B" }}>
            Cancel
          </Button>
          <Button
            type="submit"
            variant="contained"
            color="primary"
            disabled={
              saving ||
              !name ||
              Boolean(duplicateNameNode) ||
              Boolean(conflictingIfaceNode) ||
              Boolean(duplicateIpNode) ||
              Boolean(duplicateIp6Node) ||
              (!isExternal && !isClient && (!sshHost || !ip)) ||
              (isClient && (!clientParent || (clientAdvertiseMainIp && !ip.trim())))
            }
            startIcon={saving ? <CircularProgress size={16} color="inherit" /> : null}
          >
            {nodeToEdit ? (saving ? "Saving..." : "Save Changes") : saving ? "Adding Node..." : "Add Node"}
          </Button>
        </DialogActions>
      </form>
    </Dialog>
  );
};
