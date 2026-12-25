import React, { useState, useEffect, useRef } from "react";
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
  Divider,
  FormControlLabel,
  Switch,
  Checkbox,
  Chip,
  Tooltip,
  IconButton,
  useTheme,
  useMediaQuery,
} from "@mui/material";
import {
  Link as LinkIcon,
  ArrowRightLeft,
  Edit2,
  Globe,
  Copy,
  Check,
  FileText,
  Network,
  AlertCircle,
  Activity,
  RotateCcw,
} from "lucide-react";
import { api } from "../../api/client";
import { Node, Link, NetworkPolicy, NetworkSettings } from "../../types/api";
import { useMesh } from "../../context/MeshContext";
import { MarkdownView } from "../Common/MarkdownView";
import { derivePortFromIP } from "../../utils/port";
import { resolvePeerEntrypoint, extractPort, formatEndpoint } from "../../utils/endpoint";
import TextFieldWithCopy from "../Common/TextFieldWithCopy";
import { guardDirtyClose } from "../../utils/dialog";
import DirtyChip from "../Common/DirtyChip";

export function getInterfaceNameWithSuffix(peerName: string, suffix: string, isExternal?: boolean): string {
  const cleanName = (peerName || "").trim();
  const prefix = isExternal ? "wg42-" : "wg42";
  let maxPeerLen = isExternal ? 10 : 11;
  if (suffix) {
    maxPeerLen -= suffix.length;
    if (maxPeerLen < 0) maxPeerLen = 0;
  }
  const truncated = cleanName.slice(0, maxPeerLen);
  return `${prefix}${truncated}${suffix}`;
}

interface AddLinkModalProps {
  open: boolean;
  nodes: Node[];
  links?: Link[];
  initialFrom?: string;
  initialTo?: string;
  linkToEdit?: Link | null;
  onClose: () => void;
  onLinkAdded?: (link: Link) => void;
  onLinkUpdated?: (link: Link) => void;
  onNeedUnlock?: () => void;
}

export const AddLinkModal: React.FC<AddLinkModalProps> = ({
  open,
  nodes,
  links = [],
  initialFrom = "",
  initialTo = "",
  linkToEdit,
  onClose,
  onLinkAdded,
  onLinkUpdated,
  onNeedUnlock,
}) => {
  const [fromNodeName, setFromNodeName] = useState(initialFrom);
  const [toNodeName, setToNodeName] = useState(initialTo);
  const [fromPort, setFromPort] = useState<number>(0);
  const [toPort, setToPort] = useState<number>(0);
  const [fromTag, setFromTag] = useState<string>("");
  const [toTag, setToTag] = useState<string>("");
  const [fromMtu, setFromMtu] = useState<number>(1420);
  const [toMtu, setToMtu] = useState<number>(1420);
  const [fromUseIp, setFromUseIp] = useState<boolean>(false);
  const [toUseIp, setToUseIp] = useState<boolean>(false);
  const [networkPolicies, setNetworkPolicies] = useState<NetworkPolicy[]>([]);
  const [fromPolicy, setFromPolicy] = useState<string>("default");
  const [toPolicy, setToPolicy] = useState<string>("default");
  const [fromCost, setFromCost] = useState<number | string>("");
  const [toCost, setToCost] = useState<number | string>("");
  const [fromFwmark, setFromFwmark] = useState<string>("");
  const [toFwmark, setToFwmark] = useState<string>("");
  const [fromPreference, setFromPreference] = useState<number | string>("");
  const [toPreference, setToPreference] = useState<number | string>("");
  const [fromMark, setFromMark] = useState<string>("");
  const [toMark, setToMark] = useState<string>("");
  const [fromRoutingPolicy, setFromRoutingPolicy] = useState<string>("");
  const [toRoutingPolicy, setToRoutingPolicy] = useState<string>("");
  const [fromAddPaths, setFromAddPaths] = useState<string>("");
  const [toAddPaths, setToAddPaths] = useState<string>("");
  const [fromNote, setFromNote] = useState<string>("");
  const [toNote, setToNote] = useState<string>("");
  const [fromNoteTab, setFromNoteTab] = useState<"write" | "preview">("write");
  const [toNoteTab, setToNoteTab] = useState<"write" | "preview">("write");
  const [linkNote, setLinkNote] = useState<string>("");
  const [linkNoteTab, setLinkNoteTab] = useState<"write" | "preview">("write");
  const [assignIPv4, setAssignIPv4] = useState<boolean>(false);
  const [enableBFD, setEnableBFD] = useState<boolean>(true);
  const [linkDisabled, setLinkDisabled] = useState<boolean>(false);
  const [enablePsk, setEnablePsk] = useState<boolean>(true);
  const [customPsk, setCustomPsk] = useState<string>("");
  const [obfuscatorEnabled, setObfuscatorEnabled] = useState<boolean>(false);
  const [obfuscatorClientSide, setObfuscatorClientSide] = useState<"from" | "to">("from");
  const [fromObfuscatorParams, setFromObfuscatorParams] = useState<string>("");
  const [toObfuscatorParams, setToObfuscatorParams] = useState<string>("");
  const linkHadPsk = Boolean(linkToEdit?.psk || linkToEdit?.from?.psk || linkToEdit?.to?.psk);

  // Link type
  const [linkType, setLinkType] = useState<"wireguard" | "manual" | "virtual">("wireguard");
  const [fromInterface, setFromInterface] = useState<string>("");
  const [toInterface, setToInterface] = useState<string>("");
  const [fromAddress, setFromAddress] = useState<string>("");
  const [toAddress, setToAddress] = useState<string>("");

  // External peering custom fields
  const [localAddress, setLocalAddress] = useState("");
  const [remoteAddress, setRemoteAddress] = useState("");
  const [remotePort, setRemotePort] = useState<number | "">("");
  const [remotePublicKey, setRemotePublicKey] = useState("");
  const [copiedEndpoint, setCopiedEndpoint] = useState(false);

  const copyEndpointToClipboard = (text: string) => {
    if (!text) return;
    navigator.clipboard.writeText(text);
    setCopiedEndpoint(true);
    setTimeout(() => setCopiedEndpoint(false), 2000);
  };

  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [initialSnapshot, setInitialSnapshot] = useState("");
  const [initTick, setInitTick] = useState(0);

  const currentFormSnapshot = JSON.stringify({
    fromNodeName,
    toNodeName,
    fromPort,
    toPort,
    fromTag,
    toTag,
    fromMtu,
    toMtu,
    fromUseIp,
    toUseIp,
    fromPolicy,
    toPolicy,
    fromCost,
    toCost,
    fromFwmark,
    toFwmark,
    fromPreference,
    toPreference,
    fromMark,
    toMark,
    fromRoutingPolicy,
    toRoutingPolicy,
    fromAddPaths,
    toAddPaths,
    fromNote,
    toNote,
    linkNote,
    assignIPv4,
    enableBFD,
    linkDisabled,
    enablePsk,
    customPsk,
    obfuscatorEnabled,
    obfuscatorClientSide,
    fromObfuscatorParams,
    toObfuscatorParams,
    linkType,
    fromInterface,
    toInterface,
    fromAddress,
    toAddress,
    localAddress,
    remoteAddress,
    remotePort,
    remotePublicKey,
  });

  const { networkSettings: ctxNetworkSettings, loadData } = useMesh();
  const [networkSettings, setNetworkSettings] = useState<NetworkSettings | null>(ctxNetworkSettings);

  useEffect(() => {
    if (ctxNetworkSettings) {
      setNetworkSettings(ctxNetworkSettings);
    }
  }, [ctxNetworkSettings]);

  useEffect(() => {
    if (!open) {
      setInitialSnapshot("");
      return;
    }
    if (!ctxNetworkSettings) {
      api.getNetworkSettings().then(setNetworkSettings).catch(console.error);
    }
  }, [open, ctxNetworkSettings]);

  const fromNode = nodes.find((n) => n.name === fromNodeName);
  const toNode = nodes.find((n) => n.name === toNodeName);
  const isFromClient = Boolean(fromNode?.is_client);
  const isToClient = Boolean(toNode?.is_client);
  const isClientLink = isFromClient || isToClient;
  const clientNode = isFromClient ? fromNode : isToClient ? toNode : undefined;
  const [resettingIPv6, setResettingIPv6] = useState(false);
  const [resetIPv6Success, setResetIPv6Success] = useState<string | null>(null);
  const isBothExternal = Boolean(fromNode?.is_external && toNode?.is_external);
  const isExternalLink = !isBothExternal && Boolean(fromNode?.is_external || toNode?.is_external);
  const managedNode = fromNode?.is_external ? (toNode?.is_external ? undefined : toNode) : fromNode;
  const externalNode = fromNode?.is_external ? fromNode : toNode?.is_external ? toNode : undefined;
  const isAgentNode = (n?: Node) => Boolean(n && (n.mode === "agent" || n.agent_token));
  const canUseObfuscator = linkType === "wireguard" && !isExternalLink && isAgentNode(fromNode) && isAgentNode(toNode);

  // Resolve external peer's entrypoint using matching tags with managed node
  const { entrypoint: resolvedExtEP, matchedTag } = resolvePeerEntrypoint(managedNode, externalNode);
  const resolvedExtIp = resolvedExtEP?.ip || "";

  const fullRemoteEndpoint = formatEndpoint(
    resolvedExtIp,
    typeof remotePort === "number" ? remotePort : Number(remotePort),
  );

  // Derive interface suffix and port offset for new link (matching backend buildLink logic)
  const effectiveLinks = links && links.length > 0 ? links : [];
  const nextLinkIndex = (() => {
    if (linkToEdit || !fromNode || !toNode) return 0;
    const usedFrom = new Set<string>();
    const usedTo = new Set<string>();
    for (const l of effectiveLinks) {
      if (l.from.name === fromNode.name && l.from.interface) usedFrom.add(l.from.interface);
      if (l.to.name === fromNode.name && l.to.interface) usedFrom.add(l.to.interface);
      if (l.from.name === toNode.name && l.from.interface) usedTo.add(l.from.interface);
      if (l.to.name === toNode.name && l.to.interface) usedTo.add(l.to.interface);
    }
    for (let k = 0; k < 100; k++) {
      const s = k > 0 ? `${k}` : "";
      const candFrom = getInterfaceNameWithSuffix(toNode.name, s, toNode.is_external);
      const candTo = getInterfaceNameWithSuffix(fromNode.name, s, fromNode.is_external);
      if (!usedFrom.has(candFrom) && !usedTo.has(candTo)) {
        return k;
      }
    }
    return effectiveLinks.filter(
      (l) =>
        (l.from.name === fromNodeName && l.to.name === toNodeName) ||
        (l.from.name === toNodeName && l.to.name === fromNodeName),
    ).length;
  })();
  const linkSuffix = linkToEdit ? "" : nextLinkIndex > 0 ? `${nextLinkIndex}` : "";
  const linkPortOffset = linkToEdit ? 0 : nextLinkIndex;

  const managedListenPort = (managedNode === fromNode ? fromPort : toPort) || 10000 + linkPortOffset;
  const managedTag = managedNode === fromNode ? fromTag : toTag;
  const { entrypoint: managedEP } = resolvePeerEntrypoint(externalNode, managedNode, managedTag);
  const managedPeerEndpoint = formatEndpoint(managedEP?.ip || managedNode?.host, managedListenPort);

  useEffect(() => {
    if (!open) {
      setInitialSnapshot("");
      return;
    }
    api.getNetworkPolicies().then(setNetworkPolicies).catch(console.error);
  }, [open]);

  useEffect(() => {
    if (!open) {
      setInitialSnapshot("");
      return;
    }
    if (linkToEdit) {
      const isVirt =
        linkToEdit.type === "virtual" || linkToEdit.from?.type === "virtual" || linkToEdit.to?.type === "virtual";
      const isMan =
        !isVirt &&
        (linkToEdit.type === "manual" || linkToEdit.from?.type === "manual" || linkToEdit.to?.type === "manual");
      setLinkType(isVirt ? "virtual" : isMan ? "manual" : "wireguard");
      setFromInterface(linkToEdit.from?.interface || "");
      setToInterface(linkToEdit.to?.interface || "");
      setFromAddress(linkToEdit.from?.address || "");
      setToAddress(linkToEdit.to?.address || "");

      setFromNodeName(linkToEdit.from.name);
      setToNodeName(linkToEdit.to.name);
      setFromPort(linkToEdit.from.listen_port);
      setToPort(linkToEdit.to.listen_port);
      setFromTag(linkToEdit.from.tag || "");
      setToTag(linkToEdit.to.tag || "");
      setFromMtu(linkToEdit.from.mtu || 1420);
      setToMtu(linkToEdit.to.mtu || 1420);

      const fNode = nodes.find((n) => n.name === linkToEdit.from.name);
      const tNode = nodes.find((n) => n.name === linkToEdit.to.name);
      const isExt = Boolean(fNode?.is_external || tNode?.is_external);
      const isCli = Boolean(fNode?.is_client || tNode?.is_client);

      setFromPolicy(linkToEdit.from.policy || (isCli && !fNode?.is_client ? "access" : isExt ? "dn42" : "default"));
      setToPolicy(linkToEdit.to.policy || (isCli && !tNode?.is_client ? "access" : isExt ? "dn42" : "default"));
      setResetIPv6Success(null);

      if (fNode?.is_external) {
        setLocalAddress(linkToEdit.to.address || "fe80::1/64");
        setRemoteAddress(linkToEdit.from.address || "fe80::2/64");
        const ep = linkToEdit.to.endpoint || "";
        const portFromEp = extractPort(ep);
        const p = portFromEp ?? (linkToEdit.from.listen_port > 0 ? linkToEdit.from.listen_port : "");
        setRemotePort(p);
        setRemotePublicKey(linkToEdit.from.public_key || "");
      } else if (tNode?.is_external) {
        setLocalAddress(linkToEdit.from.address || "fe80::1/64");
        setRemoteAddress(linkToEdit.to.address || "fe80::2/64");
        const ep = linkToEdit.from.endpoint || "";
        const portFromEp = extractPort(ep);
        const p = portFromEp ?? (linkToEdit.to.listen_port > 0 ? linkToEdit.to.listen_port : "");
        setRemotePort(p);
        setRemotePublicKey(linkToEdit.to.public_key || "");
      } else {
        setLocalAddress("fe80::1/64");
        setRemoteAddress("fe80::2/64");
        setRemotePort("");
        setRemotePublicKey("");
      }
      setFromUseIp(Boolean(linkToEdit.from.use_ip));
      setToUseIp(Boolean(linkToEdit.to.use_ip));
      setFromCost(linkToEdit.from.cost !== undefined && linkToEdit.from.cost !== 0 ? linkToEdit.from.cost : "");
      setToCost(linkToEdit.to.cost !== undefined && linkToEdit.to.cost !== 0 ? linkToEdit.to.cost : "");
      setFromFwmark(linkToEdit.from.fwmark || "");
      setToFwmark(linkToEdit.to.fwmark || "");
      setFromPreference(linkToEdit.from.preference !== undefined ? linkToEdit.from.preference : "");
      setToPreference(linkToEdit.to.preference !== undefined ? linkToEdit.to.preference : "");
      setFromMark(linkToEdit.from.mark || "");
      setToMark(linkToEdit.to.mark || "");
      setFromRoutingPolicy(linkToEdit.from.routing_policy || "");
      setToRoutingPolicy(linkToEdit.to.routing_policy || "");
      setFromAddPaths(linkToEdit.from.add_paths || "");
      setToAddPaths(linkToEdit.to.add_paths || "");
      setFromNote(linkToEdit.from.note || "");
      setToNote(linkToEdit.to.note || "");
      setLinkNote(linkToEdit.note || "");
      setLinkNoteTab("write");
      setAssignIPv4(Boolean(linkToEdit.assign_ipv4));
      setEnableBFD(!Boolean(linkToEdit.disable_bfd));
      setLinkDisabled(Boolean(linkToEdit.disabled));
      setEnablePsk(Boolean(linkToEdit.psk || linkToEdit.from.psk || linkToEdit.to.psk));
      setCustomPsk("");
      const fromRole = linkToEdit.from.obfuscator || "none";
      const toRole = linkToEdit.to.obfuscator || "none";
      setObfuscatorEnabled(fromRole !== "none" || toRole !== "none");
      setObfuscatorClientSide(fromRole === "phantun_server" ? "to" : "from");
      setFromObfuscatorParams(
        linkToEdit.from.obfuscator_parameters ? JSON.stringify(linkToEdit.from.obfuscator_parameters, null, 2) : "",
      );
      setToObfuscatorParams(
        linkToEdit.to.obfuscator_parameters ? JSON.stringify(linkToEdit.to.obfuscator_parameters, null, 2) : "",
      );
      setError(null);
    } else {
      setLinkType("wireguard");
      setAssignIPv4(false);
      setEnableBFD(true);
      setLinkDisabled(false);
      setEnablePsk(true);
      setCustomPsk("");
      setObfuscatorEnabled(false);
      setObfuscatorClientSide("from");
      setFromObfuscatorParams("");
      setToObfuscatorParams("");
      setFromInterface("");
      setToInterface("");
      setFromAddress("");
      setToAddress("");

      if (initialFrom && initialTo) {
        const nFrom = nodes.find((n) => n.name === initialFrom);
        const nTo = nodes.find((n) => n.name === initialTo);
        if (nFrom?.is_external && nTo?.is_external) {
          setFromNodeName(initialFrom);
          setToNodeName("");
        } else {
          setFromNodeName(initialFrom);
          setToNodeName(initialTo);
        }
      } else {
        setFromNodeName(initialFrom || "");
        setToNodeName(initialTo || "");
      }
      setFromPort(0);
      setToPort(0);
      setFromTag("");
      setToTag("");
      setFromMtu(1420);
      setToMtu(1420);
      const isExt = Boolean(
        nodes.find((n) => n.name === initialFrom)?.is_external || nodes.find((n) => n.name === initialTo)?.is_external,
      );
      setFromPolicy(isExt ? "dn42" : "default");
      setToPolicy(isExt ? "dn42" : "default");
      setFromCost("");
      setToCost("");
      setFromFwmark("");
      setToFwmark("");
      setFromPreference("");
      setToPreference("");
      setFromMark("");
      setToMark("");
      setFromRoutingPolicy("");
      setToRoutingPolicy("");
      setFromAddPaths("");
      setToAddPaths("");
      setFromNote("");
      setToNote("");
      setLinkNote("");
      setLinkNoteTab("write");
      setLocalAddress("fe80::1/64");
      setRemoteAddress("fe80::2/64");
      setRemotePort("");
      setRemotePublicKey("");
      setFromUseIp(false);
      setToUseIp(false);
      setError(null);
      lastExtPeerRef.current = "";
      lastInternalPeerRef.current = "";
    }
    const timer = window.setTimeout(() => {
      setInitTick((t) => t + 1);
    }, 0);
    return () => window.clearTimeout(timer);
  }, [open, linkToEdit, initialFrom, initialTo, nodes]);

  useEffect(() => {
    if (open && initTick > 0) {
      setInitialSnapshot(currentFormSnapshot);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [initTick]);

  const isDirty = open && initialSnapshot !== "" && currentFormSnapshot !== initialSnapshot;

  // Update default policies when external status changes for new link
  useEffect(() => {
    if (linkToEdit) return;
    if (isExternalLink) {
      setFromPolicy("dn42");
      setToPolicy("dn42");
    } else {
      setFromPolicy("default");
      setToPolicy("default");
    }
  }, [isExternalLink, linkToEdit]);

  const lastExtPeerRef = useRef<string>("");
  const lastInternalPeerRef = useRef<string>("");

  // Auto calculate default ports and MTUs only when creating new link
  useEffect(() => {
    if (linkToEdit) return;

    if (isExternalLink && managedNode && externalNode) {
      lastInternalPeerRef.current = "";
      const publicAsn = networkSettings?.public_asn || managedNode.asn || 4242420000;
      const publicAsnStr = String(publicAsn).trim();
      const publicSuffix4 = publicAsnStr ? publicAsnStr.slice(-4) : "1";
      let publicPort5 = Number(publicAsnStr.slice(-5));
      if (isNaN(publicPort5) || publicPort5 <= 0) {
        publicPort5 = 10000 + linkPortOffset;
      } else if (publicPort5 > 65535) {
        publicPort5 -= 40000;
      }

      const extAsnStr = String(externalNode.asn || "").trim();
      const extSuffix4 = extAsnStr ? extAsnStr.slice(-4) : "2";
      let extPort5 = Number(extAsnStr.slice(-5));
      if (isNaN(extPort5) || extPort5 <= 0) {
        extPort5 = 10000 + linkPortOffset;
      } else if (extPort5 > 65535) {
        extPort5 -= 40000;
      }

      const peerKey = `${managedNode.name}-${externalNode.name}-${externalNode.asn}-${publicAsn}`;
      if (lastExtPeerRef.current !== peerKey) {
        lastExtPeerRef.current = peerKey;

        // Local WG Address: fe80::<suffix>/64 where <suffix> is last 4 digits of Public ASN
        setLocalAddress(`fe80::${publicSuffix4}/64`);

        // Local Listen Port: external peer ASN last 5 digits
        if (managedNode === fromNode) {
          setFromPort(extPort5);
        } else {
          setToPort(extPort5);
        }

        // Remote WG Address: fe80::<suffix> where <suffix> is last 4 digits of external node ASN
        setRemoteAddress(`fe80::${extSuffix4}`);

        // Remote Port: Public ASN last 5 digits (or entrypoint port if specified on external node)
        const { entrypoint: extEP } = resolvePeerEntrypoint(managedNode, externalNode);
        let foundPort: number | "" = "";
        if (extEP?.ports && extEP.ports.length > 0) {
          const p = extEP.ports[0].external_port || extEP.ports[0].port;
          if (p) foundPort = p;
        }
        setRemotePort(foundPort || publicPort5);

        if (extEP?.mtu && extEP.mtu > 0) {
          if (managedNode === fromNode) setFromMtu(extEP.mtu - 80);
          else setToMtu(extEP.mtu - 80);
        }
      }
      return;
    } else {
      lastExtPeerRef.current = "";
    }

    const internalPeerKey = `${fromNode?.name || ""}-${toNode?.name || ""}-${linkPortOffset}`;
    if (lastInternalPeerRef.current !== internalPeerKey) {
      lastInternalPeerRef.current = internalPeerKey;

      const isPortUsedOnNode = (nodeName: string, port: number) =>
        effectiveLinks.some(
          (l) =>
            (l.from.name === nodeName && l.from.listen_port === port) ||
            (l.to.name === nodeName && l.to.listen_port === port),
        );

      if (toNode && toNode.ip && fromNode) {
        let p = derivePortFromIP(toNode.ip) + linkPortOffset;
        while (isPortUsedOnNode(fromNode.name, p) && p < 65535) {
          p++;
        }
        setFromPort(p);
      }
      if (fromNode && fromNode.ip && toNode) {
        let p = derivePortFromIP(fromNode.ip) + linkPortOffset;
        while (isPortUsedOnNode(toNode.name, p) && p < 65535) {
          p++;
        }
        setToPort(p);
      }

      const getUsedEpMTU = (targetNode?: Node, sourceNode?: Node) => {
        let foundMTU = 1500;
        const { entrypoint: matchedEP } = resolvePeerEntrypoint(sourceNode, targetNode);
        if (matchedEP?.mtu && matchedEP.mtu > 0) {
          return matchedEP.mtu - 80;
        }
        if (targetNode?.entrypoints) {
          for (const ep of targetNode.entrypoints) {
            if (ep.ip && ep.mtu && ep.mtu > 0) {
              foundMTU = ep.mtu;
              break;
            }
          }
        }
        if (foundMTU === 1500 && sourceNode?.entrypoints) {
          for (const ep of sourceNode.entrypoints) {
            if (ep.ip && ep.mtu && ep.mtu > 0) {
              foundMTU = ep.mtu;
              break;
            }
          }
        }
        return foundMTU - 80;
      };

      if (fromNode || toNode) {
        setFromMtu(getUsedEpMTU(toNode, fromNode));
        setToMtu(getUsedEpMTU(fromNode, toNode));
      }
    }
  }, [fromNode, toNode, linkToEdit, isExternalLink, managedNode, externalNode, linkPortOffset, networkSettings]);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!fromNodeName || !toNodeName || fromNodeName === toNodeName) {
      setError("Please select two distinct nodes");
      return;
    }

    if (fromNode?.is_external && toNode?.is_external) {
      setError("Cannot link two external nodes together");
      return;
    }

    setSubmitting(true);
    setError(null);

    const parsedFromCost = fromCost === "" ? 0 : Number(fromCost);
    const parsedToCost = toCost === "" ? 0 : Number(toCost);
    const parsedFromFwmark = fromFwmark.trim() || undefined;
    const parsedToFwmark = toFwmark.trim() || undefined;
    const parsedFromPreference = fromPreference === "" ? undefined : Number(fromPreference);
    const parsedToPreference = toPreference === "" ? undefined : Number(toPreference);
    const parsedFromMark = fromMark.trim() || undefined;
    const parsedToMark = toMark.trim() || undefined;

    const useObfuscator = obfuscatorEnabled && canUseObfuscator;
    let fromObfuscatorParamsValue: Record<string, unknown> | undefined = undefined;
    let toObfuscatorParamsValue: Record<string, unknown> | undefined = undefined;
    if (useObfuscator) {
      try {
        if (fromObfuscatorParams.trim()) fromObfuscatorParamsValue = JSON.parse(fromObfuscatorParams);
        if (toObfuscatorParams.trim()) toObfuscatorParamsValue = JSON.parse(toObfuscatorParams);
      } catch {
        setError("Obfuscator parameters must be valid JSON");
        setSubmitting(false);
        return;
      }
    }
    const fromObfuscatorRole = !useObfuscator
      ? "none"
      : obfuscatorClientSide === "from"
        ? "phantun_client"
        : "phantun_server";
    const toObfuscatorRole = !useObfuscator
      ? "none"
      : obfuscatorClientSide === "to"
        ? "phantun_client"
        : "phantun_server";

    try {
      if (linkType === "virtual") {
        const reqFrom = {
          name: fromNodeName,
          type: "virtual",
          interface: fromInterface.trim() || undefined,
          address: fromAddress.trim() || undefined,
          note: fromNote.trim() || undefined,
        };

        const reqTo = {
          name: toNodeName,
          type: "virtual",
          interface: toInterface.trim() || undefined,
          address: toAddress.trim() || undefined,
          note: toNote.trim() || undefined,
        };

        if (linkToEdit) {
          const updated = await api.updateLink({
            type: "virtual",
            from_node: fromNodeName,
            to_node: toNodeName,
            from: reqFrom,
            to: reqTo,
            from_note: reqFrom.note || "",
            to_note: reqTo.note || "",
            disabled: linkDisabled,
            note: linkNote.trim(),
            modified_at: linkToEdit.modified_at,
          });
          onLinkUpdated?.(updated);
        } else {
          const link = await api.addLink({
            type: "virtual",
            from_node: fromNodeName,
            to_node: toNodeName,
            from: reqFrom,
            to: reqTo,
            from_note: reqFrom.note,
            to_note: reqTo.note,
            disabled: linkDisabled,
            note: linkNote.trim() || undefined,
          });
          onLinkAdded?.(link);
        }
        onClose();
        return;
      }

      if (linkType === "manual") {
        const isFromExt = Boolean(fromNode?.is_external);
        const isToExt = Boolean(toNode?.is_external);
        if ((!isFromExt && !fromInterface.trim()) || (!isToExt && !toInterface.trim())) {
          setError(
            isFromExt || isToExt
              ? "Managed endpoint must specify an interface name for a manual link"
              : "Both endpoints must specify an interface name for a manual link",
          );
          setSubmitting(false);
          return;
        }

        const effectiveFromAddr = fromAddress.trim();
        const effectiveToAddr = toAddress.trim();

        if (!effectiveFromAddr || !effectiveToAddr) {
          setError("Both endpoints must specify a local IP address for a manual link");
          setSubmitting(false);
          return;
        }

        const reqFrom = {
          name: fromNodeName,
          type: "manual",
          interface: fromInterface.trim(),
          address: effectiveFromAddr,
          policy: isFromExt ? "none" : fromPolicy,
          routing_policy: isFromExt ? undefined : fromRoutingPolicy || (linkToEdit ? "inherit" : undefined),
          add_paths: isFromExt ? undefined : fromAddPaths || (linkToEdit ? "inherit" : undefined),
          cost: isFromExt ? undefined : parsedFromCost,
          fwmark: isFromExt ? undefined : parsedFromFwmark,
          preference: isFromExt ? undefined : parsedFromPreference,
          mark: isFromExt ? undefined : parsedFromMark,
          note: fromNote.trim() || undefined,
        };

        const reqTo = {
          name: toNodeName,
          type: "manual",
          interface: toInterface.trim(),
          address: effectiveToAddr,
          policy: isToExt ? "none" : toPolicy,
          routing_policy: isToExt ? undefined : toRoutingPolicy || (linkToEdit ? "inherit" : undefined),
          add_paths: isToExt ? undefined : toAddPaths || (linkToEdit ? "inherit" : undefined),
          cost: isToExt ? undefined : parsedToCost,
          fwmark: isToExt ? undefined : parsedToFwmark,
          preference: isToExt ? undefined : parsedToPreference,
          mark: isToExt ? undefined : parsedToMark,
          note: toNote.trim() || undefined,
        };

        if (linkToEdit) {
          const updated = await api.updateLink({
            type: "manual",
            from_node: fromNodeName,
            to_node: toNodeName,
            from: reqFrom,
            to: reqTo,
            from_policy: reqFrom.policy,
            to_policy: reqTo.policy,
            from_routing_policy: reqFrom.routing_policy,
            to_routing_policy: reqTo.routing_policy,
            from_add_paths: reqFrom.add_paths,
            to_add_paths: reqTo.add_paths,
            from_cost: reqFrom.cost,
            to_cost: reqTo.cost,
            from_fwmark: reqFrom.fwmark,
            to_fwmark: reqTo.fwmark,
            from_preference: reqFrom.preference,
            to_preference: reqTo.preference,
            from_mark: reqFrom.mark,
            to_mark: reqTo.mark,
            from_note: reqFrom.note || "",
            to_note: reqTo.note || "",
            disable_bfd: !enableBFD,
            disabled: linkDisabled,
            note: linkNote.trim(),
            modified_at: linkToEdit.modified_at,
          });
          onLinkUpdated?.(updated);
        } else {
          const link = await api.addLink({
            type: "manual",
            from_node: fromNodeName,
            to_node: toNodeName,
            from: reqFrom,
            to: reqTo,
            from_policy: reqFrom.policy,
            to_policy: reqTo.policy,
            from_routing_policy: reqFrom.routing_policy,
            to_routing_policy: reqTo.routing_policy,
            from_add_paths: reqFrom.add_paths,
            to_add_paths: reqTo.add_paths,
            from_cost: reqFrom.cost,
            to_cost: reqTo.cost,
            from_fwmark: reqFrom.fwmark,
            to_fwmark: reqTo.fwmark,
            from_preference: reqFrom.preference,
            to_preference: reqTo.preference,
            from_mark: reqFrom.mark,
            to_mark: reqTo.mark,
            from_note: reqFrom.note,
            to_note: reqTo.note,
            disable_bfd: !enableBFD,
            disabled: linkDisabled,
            note: linkNote.trim() || undefined,
          });
          onLinkAdded?.(link);
        }
        onClose();
        return;
      } else if (isExternalLink && managedNode && externalNode) {
        const managedMtuVal = (managedNode === fromNode ? fromMtu : toMtu) || 1420;
        const extEndpoint = fullRemoteEndpoint || undefined;
        const parsedRemotePort = typeof remotePort === "number" ? remotePort : Number(remotePort) || 0;
        const managedPolicy = managedNode === fromNode ? fromPolicy : toPolicy;
        const managedFwmark = managedNode === fromNode ? parsedFromFwmark : parsedToFwmark;
        const managedPreference = managedNode === fromNode ? parsedFromPreference : parsedToPreference;
        const managedMark = managedNode === fromNode ? parsedFromMark : parsedToMark;
        const managedRoutingPolicy = managedNode === fromNode ? fromRoutingPolicy : toRoutingPolicy;
        const managedAddPaths = managedNode === fromNode ? fromAddPaths : toAddPaths;
        const externalFwmark = externalNode === fromNode ? parsedFromFwmark : parsedToFwmark;
        const externalPreference = externalNode === fromNode ? parsedFromPreference : parsedToPreference;
        const externalMark = externalNode === fromNode ? parsedFromMark : parsedToMark;
        const externalRoutingPolicy = externalNode === fromNode ? fromRoutingPolicy : toRoutingPolicy;
        const externalAddPaths = externalNode === fromNode ? fromAddPaths : toAddPaths;

        const managedEnd = {
          name: managedNode.name,
          listen_port: managedListenPort,
          tag: (managedNode === fromNode ? fromTag : toTag).trim() || undefined,
          address: localAddress.trim() || "fe80::1/64",
          endpoint: extEndpoint,
          mtu: managedMtuVal,
          use_ip: managedNode === fromNode ? fromUseIp : toUseIp,
          policy: managedPolicy,
          routing_policy: managedRoutingPolicy || undefined,
          add_paths: managedAddPaths || undefined,
          cost: managedNode === fromNode ? parsedFromCost : parsedToCost,
          fwmark: managedFwmark,
          preference: managedPreference,
          mark: managedMark,
          note: (managedNode === fromNode ? fromNote : toNote).trim() || undefined,
        };

        const externalEnd = {
          name: externalNode.name,
          listen_port: parsedRemotePort,
          tag: (externalNode === fromNode ? fromTag : toTag).trim() || undefined,
          address: remoteAddress.trim() || "fe80::2/64",
          endpoint: undefined,
          public_key: remotePublicKey.trim() || undefined,
          mtu: 1420,
          policy: "none",
          routing_policy: externalRoutingPolicy || undefined,
          add_paths: externalAddPaths || undefined,
          cost: externalNode === fromNode ? parsedFromCost : parsedToCost,
          fwmark: externalFwmark,
          preference: externalPreference,
          mark: externalMark,
          note: (externalNode === fromNode ? fromNote : toNote).trim() || undefined,
        };

        const reqFrom = fromNode === managedNode ? managedEnd : externalEnd;
        const reqTo = toNode === managedNode ? managedEnd : externalEnd;

        const hadPsk = Boolean(linkToEdit?.psk || linkToEdit?.from?.psk || linkToEdit?.to?.psk);
        let pskVal: string | undefined = undefined;
        if (!enablePsk) {
          pskVal = "__NONE__";
        } else if (customPsk.trim()) {
          pskVal = customPsk.trim();
        } else if (linkToEdit && !hadPsk && enablePsk) {
          pskVal = "__GENERATE__";
        }

        if (linkToEdit) {
          const updated = await api.updateLink({
            from_node: fromNodeName,
            to_node: toNodeName,
            from: {
              ...reqFrom,
              psk: pskVal !== undefined ? pskVal : linkToEdit.from?.psk || undefined,
            },
            to: {
              ...reqTo,
              psk: pskVal !== undefined ? pskVal : linkToEdit.to?.psk || undefined,
            },
            from_use_ip: fromUseIp,
            to_use_ip: toUseIp,
            from_policy: reqFrom.policy,
            to_policy: reqTo.policy,
            from_routing_policy: reqFrom.routing_policy || (linkToEdit ? "inherit" : undefined),
            to_routing_policy: reqTo.routing_policy || (linkToEdit ? "inherit" : undefined),
            from_add_paths: reqFrom.add_paths || (linkToEdit ? "inherit" : undefined),
            to_add_paths: reqTo.add_paths || (linkToEdit ? "inherit" : undefined),
            from_cost: reqFrom.cost,
            to_cost: reqTo.cost,
            from_fwmark: reqFrom.fwmark,
            to_fwmark: reqTo.fwmark,
            from_preference: reqFrom.preference,
            to_preference: reqTo.preference,
            from_mark: reqFrom.mark,
            to_mark: reqTo.mark,
            from_note: reqFrom.note || "",
            to_note: reqTo.note || "",
            from_tag: fromTag.trim(),
            to_tag: toTag.trim(),
            note: linkNote.trim(),
            assign_ipv4: assignIPv4,
            disable_bfd: !enableBFD,
            disabled: linkDisabled,
            psk: pskVal,
            modified_at: linkToEdit.modified_at,
          });
          onLinkUpdated?.(updated);
        } else {
          const link = await api.addLink({
            from_node: fromNodeName,
            to_node: toNodeName,
            from: reqFrom,
            to: reqTo,
            from_use_ip: fromUseIp,
            to_use_ip: toUseIp,
            from_policy: reqFrom.policy,
            to_policy: reqTo.policy,
            from_routing_policy: reqFrom.routing_policy,
            to_routing_policy: reqTo.routing_policy,
            from_add_paths: reqFrom.add_paths,
            to_add_paths: reqTo.add_paths,
            from_cost: reqFrom.cost,
            to_cost: reqTo.cost,
            from_fwmark: reqFrom.fwmark,
            to_fwmark: reqTo.fwmark,
            from_preference: reqFrom.preference,
            to_preference: reqTo.preference,
            from_mark: reqFrom.mark,
            to_mark: reqTo.mark,
            from_note: reqFrom.note,
            to_note: reqTo.note,
            from_tag: fromTag.trim() || undefined,
            to_tag: toTag.trim() || undefined,
            note: linkNote.trim() || undefined,
            assign_ipv4: assignIPv4,
            disable_bfd: !enableBFD,
            disabled: linkDisabled,
            psk: pskVal,
          });
          onLinkAdded?.(link);
        }
      } else {
        const hadPsk = Boolean(linkToEdit?.psk || linkToEdit?.from?.psk || linkToEdit?.to?.psk);
        let pskVal: string | undefined = undefined;
        if (!enablePsk) {
          pskVal = "__NONE__";
        } else if (customPsk.trim()) {
          pskVal = customPsk.trim();
        } else if (linkToEdit && !hadPsk && enablePsk) {
          pskVal = "__GENERATE__";
        }

        if (linkToEdit) {
          const updated = await api.updateLink({
            from_node: fromNodeName,
            to_node: toNodeName,
            from_port: fromPort || undefined,
            to_port: toPort || undefined,
            from_mtu: fromMtu || undefined,
            to_mtu: toMtu || undefined,
            from_use_ip: fromUseIp,
            to_use_ip: toUseIp,
            from_policy: fromPolicy,
            to_policy: toPolicy,
            from_routing_policy: fromRoutingPolicy ? fromRoutingPolicy : linkToEdit ? "inherit" : undefined,
            to_routing_policy: toRoutingPolicy ? toRoutingPolicy : linkToEdit ? "inherit" : undefined,
            from_add_paths: fromAddPaths ? fromAddPaths : linkToEdit ? "inherit" : undefined,
            to_add_paths: toAddPaths ? toAddPaths : linkToEdit ? "inherit" : undefined,
            from_cost: parsedFromCost,
            to_cost: parsedToCost,
            from_fwmark: parsedFromFwmark,
            to_fwmark: parsedToFwmark,
            from_preference: parsedFromPreference,
            to_preference: parsedToPreference,
            from_mark: parsedFromMark,
            to_mark: parsedToMark,
            from_note: fromNote.trim(),
            to_note: toNote.trim(),
            from_tag: fromTag.trim(),
            to_tag: toTag.trim(),
            from: {
              ...linkToEdit.from,
              listen_port: fromPort || undefined,
              tag: fromTag.trim() || "__CLEAR__",
              mtu: fromMtu || undefined,
              use_ip: fromUseIp,
              policy: fromPolicy,
              routing_policy: fromRoutingPolicy ? fromRoutingPolicy : "inherit",
              add_paths: fromAddPaths ? fromAddPaths : "inherit",
              cost: parsedFromCost,
              fwmark: parsedFromFwmark,
              preference: parsedFromPreference,
              mark: parsedFromMark,
              endpoint: undefined,
              resolved_endpoint: undefined,
              note: fromNote.trim() || undefined,
              psk: pskVal !== undefined ? pskVal : linkToEdit.from?.psk || undefined,
              obfuscator: fromObfuscatorRole,
              obfuscator_parameters: fromObfuscatorParamsValue,
            },
            to: {
              ...linkToEdit.to,
              listen_port: toPort || undefined,
              tag: toTag.trim() || "__CLEAR__",
              mtu: toMtu || undefined,
              use_ip: toUseIp,
              policy: toPolicy,
              routing_policy: toRoutingPolicy ? toRoutingPolicy : "inherit",
              add_paths: toAddPaths ? toAddPaths : "inherit",
              cost: parsedToCost,
              fwmark: parsedToFwmark,
              preference: parsedToPreference,
              mark: parsedToMark,
              endpoint: undefined,
              resolved_endpoint: undefined,
              note: toNote.trim() || undefined,
              psk: pskVal !== undefined ? pskVal : linkToEdit.to?.psk || undefined,
              obfuscator: toObfuscatorRole,
              obfuscator_parameters: toObfuscatorParamsValue,
            },
            assign_ipv4: assignIPv4,
            disable_bfd: !enableBFD,
            disabled: linkDisabled,
            psk: pskVal,
            note: linkNote.trim(),
            modified_at: linkToEdit.modified_at,
          });
          onLinkUpdated?.(updated);
        } else {
          const link = await api.addLink({
            from_node: fromNodeName,
            to_node: toNodeName,
            from_port: fromPort || undefined,
            to_port: toPort || undefined,
            from_mtu: fromMtu || undefined,
            to_mtu: toMtu || undefined,
            from_use_ip: fromUseIp,
            to_use_ip: toUseIp,
            from_policy: fromPolicy,
            to_policy: toPolicy,
            from_routing_policy: fromRoutingPolicy || undefined,
            to_routing_policy: toRoutingPolicy || undefined,
            from_add_paths: fromAddPaths || undefined,
            to_add_paths: toAddPaths || undefined,
            from_cost: parsedFromCost,
            to_cost: parsedToCost,
            from_fwmark: parsedFromFwmark,
            to_fwmark: parsedToFwmark,
            from_preference: parsedFromPreference,
            to_preference: parsedToPreference,
            from_mark: parsedFromMark,
            to_mark: parsedToMark,
            from_note: fromNote.trim() || undefined,
            to_note: toNote.trim() || undefined,
            from_tag: fromTag.trim() || undefined,
            to_tag: toTag.trim() || undefined,
            note: linkNote.trim() || undefined,
            assign_ipv4: assignIPv4,
            disable_bfd: !enableBFD,
            disabled: linkDisabled,
            psk: pskVal,
            from: {
              listen_port: fromPort || undefined,
              tag: fromTag.trim() || undefined,
              use_ip: fromUseIp,
              policy: fromPolicy,
              routing_policy: fromRoutingPolicy || undefined,
              add_paths: fromAddPaths || undefined,
              cost: parsedFromCost,
              fwmark: parsedFromFwmark,
              preference: parsedFromPreference,
              mark: parsedFromMark,
              note: fromNote.trim() || undefined,
              obfuscator: fromObfuscatorRole,
              obfuscator_parameters: fromObfuscatorParamsValue,
            },
            to: {
              listen_port: toPort || undefined,
              tag: toTag.trim() || undefined,
              use_ip: toUseIp,
              policy: toPolicy,
              routing_policy: toRoutingPolicy || undefined,
              add_paths: toAddPaths || undefined,
              cost: parsedToCost,
              fwmark: parsedToFwmark,
              preference: parsedToPreference,
              mark: parsedToMark,
              note: toNote.trim() || undefined,
              obfuscator: toObfuscatorRole,
              obfuscator_parameters: toObfuscatorParamsValue,
            },
          });
          onLinkAdded?.(link);
        }
      }
      onClose();
    } catch (err: unknown) {
      const e = err as Error & { status?: number };
      if (e.status === 423 && onNeedUnlock) {
        onClose();
        onNeedUnlock();
        return;
      }
      setError(e.message || (linkToEdit ? "Failed to update link" : "Failed to create link"));
    } finally {
      setSubmitting(false);
    }
  };

  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));

  return (
    <Dialog
      open={open}
      onClose={submitting ? undefined : guardDirtyClose(isDirty, onClose)}
      maxWidth="md"
      fullWidth
      fullScreen={isMobile}
    >
      <DialogTitle sx={{ display: "flex", alignItems: "center", gap: 1, pb: 1, borderBottom: "1px solid #E2E8F0" }}>
        <Box
          sx={{
            width: 34,
            height: 34,
            borderRadius: 1,
            backgroundColor: isBothExternal
              ? "rgba(239, 68, 68, 0.1)"
              : isExternalLink
                ? "rgba(139, 92, 246, 0.1)"
                : linkType === "virtual"
                  ? "rgba(2, 132, 199, 0.1)"
                  : linkType === "manual"
                    ? "rgba(124, 58, 237, 0.1)"
                    : "rgba(8, 145, 178, 0.1)",
            display: "flex",
            alignItems: "center",
            justifyContent: "center",
            color: isBothExternal
              ? "#EF4444"
              : isExternalLink
                ? "#8B5CF6"
                : linkType === "virtual"
                  ? "#0284C7"
                  : linkType === "manual"
                    ? "#7C3AED"
                    : "#0891B2",
          }}
        >
          {isBothExternal ? (
            <AlertCircle size={18} />
          ) : isExternalLink ? (
            <Globe size={18} />
          ) : linkType === "virtual" ? (
            <Activity size={18} />
          ) : linkType === "manual" ? (
            <Network size={18} />
          ) : linkToEdit ? (
            <Edit2 size={18} />
          ) : (
            <LinkIcon size={18} />
          )}
        </Box>
        <Typography variant="h6" sx={{ fontWeight: 700, color: "#0F172A", flex: 1 }}>
          {linkToEdit
            ? linkType === "virtual"
              ? `Edit Virtual Link: ${linkToEdit.from.name} ↔ ${linkToEdit.to.name}`
              : linkType === "manual"
                ? `Edit Manual Link: ${linkToEdit.from.name} ↔ ${linkToEdit.to.name}`
                : `Edit WireGuard Link: ${linkToEdit.from.name} ↔ ${linkToEdit.to.name}`
            : isBothExternal
              ? "Invalid Link (Both External)"
              : linkType === "virtual"
                ? "Create Virtual Link (Unmanaged)"
                : linkType === "manual"
                  ? isExternalLink
                    ? "Create Manual External Peering Link"
                    : "Create Manual (BGP Only) Link"
                  : isExternalLink
                    ? "Create External Peering Link"
                    : "Create WireGuard Link"}
        </Typography>
        <DirtyChip isDirty={isDirty} />
      </DialogTitle>

      <form onSubmit={handleSubmit}>
        <DialogContent sx={{ display: "flex", flexDirection: "column", gap: 1, pt: 1 }}>
          {/* Node Selection */}
          <Box sx={{ display: "grid", gridTemplateColumns: "1fr auto 1fr", gap: 1, alignItems: "center" }}>
            <TextField
              select
              label="Source Node (From)"
              size="small"
              value={fromNodeName}
              onChange={(e) => {
                const newFrom = e.target.value;
                setFromNodeName(newFrom);
                const selected = nodes.find((n) => n.name === newFrom);
                if (selected?.is_external && toNode?.is_external) {
                  setToNodeName("");
                }
              }}
              required
              disabled={submitting || Boolean(linkToEdit)}
            >
              {nodes
                .filter((n) => !n.is_client)
                .map((n) => {
                  const isSelf = n.name === toNodeName;
                  const isBothExt = Boolean(toNode?.is_external && n.is_external);
                  return (
                    <MenuItem key={n.name} value={n.name} disabled={isSelf || isBothExt}>
                      {n.name} {n.is_external ? "(External Peer)" : n.ip ? `(${n.ip})` : ""}
                      {isBothExt ? " — cannot link to another external peer" : ""}
                    </MenuItem>
                  );
                })}
            </TextField>

            <Box
              sx={{
                width: 32,
                height: 32,
                borderRadius: "50%",
                backgroundColor: "#F1F5F9",
                border: "1px solid #E2E8F0",
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
                color: "#64748B",
              }}
            >
              <ArrowRightLeft size={16} />
            </Box>

            <TextField
              select
              label="Target Node (To)"
              size="small"
              value={toNodeName}
              onChange={(e) => {
                const newTo = e.target.value;
                setToNodeName(newTo);
                const selected = nodes.find((n) => n.name === newTo);
                if (selected?.is_external && fromNode?.is_external) {
                  setFromNodeName("");
                }
              }}
              required
              disabled={submitting || Boolean(linkToEdit)}
            >
              {nodes
                .filter((n) => !n.is_client)
                .map((n) => {
                  const isSelf = n.name === fromNodeName;
                  const isBothExt = Boolean(fromNode?.is_external && n.is_external);
                  return (
                    <MenuItem key={n.name} value={n.name} disabled={isSelf || isBothExt}>
                      {n.name} {n.is_external ? "(External Peer)" : n.ip ? `(${n.ip})` : ""}
                      {isBothExt ? " — cannot link to another external peer" : ""}
                    </MenuItem>
                  );
                })}
            </TextField>
          </Box>

          {isBothExternal && (
            <Alert severity="error" sx={{ borderRadius: 2 }}>
              Cannot link two external peers together. Easy42 is a mesh control plane for your managed nodes; an
              external peer (DN42 / upstream) must connect to one of your managed nodes.
            </Alert>
          )}

          {linkToEdit && (
            <Typography variant="caption" sx={{ color: "#64748B", fontStyle: "italic", mt: -1 }}>
              {linkType === "virtual"
                ? "Editing virtual link reference parameters."
                : linkType === "manual"
                  ? "Editing manual link interfaces and peering settings."
                  : "Endpoints are fixed for this WireGuard link. You can configure listen ports and MTUs below."}
            </Typography>
          )}

          {/* Link Type Selector */}
          {!isBothExternal && (
            <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
              <Typography variant="caption" sx={{ color: "#475569", fontWeight: 700, letterSpacing: "0.5px" }}>
                LINK TYPE
              </Typography>
              <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr", sm: "repeat(3, 1fr)" }, gap: 1 }}>
                <Box
                  id="link-type-wireguard"
                  onClick={() => !linkToEdit && setLinkType("wireguard")}
                  sx={{
                    p: 1,
                    borderRadius: 1,
                    border: "2px solid",
                    borderColor: linkType === "wireguard" ? "#0891B2" : "#E2E8F0",
                    backgroundColor: linkType === "wireguard" ? "rgba(8, 145, 178, 0.05)" : "#F8FAFC",
                    cursor: linkToEdit ? "default" : "pointer",
                    transition: "all 0.15s ease",
                  }}
                >
                  <Box sx={{ display: "flex", alignItems: "center", gap: 1, mb: 0.5 }}>
                    <Box
                      sx={{
                        width: 10,
                        height: 10,
                        borderRadius: "50%",
                        backgroundColor: linkType === "wireguard" ? "#0891B2" : "#CBD5E1",
                      }}
                    />
                    <Typography
                      variant="subtitle2"
                      sx={{ fontWeight: 700, color: linkType === "wireguard" ? "#0E7490" : "#475569" }}
                    >
                      WireGuard (Managed)
                    </Typography>
                  </Box>
                  <Typography variant="caption" sx={{ color: "#64748B", display: "block", lineHeight: 1.3 }}>
                    Automatically manages WireGuard interface, crypto keys, endpoints & BGP peering.
                  </Typography>
                </Box>

                <Box
                  id="link-type-manual"
                  onClick={() => !linkToEdit && setLinkType("manual")}
                  sx={{
                    p: 1,
                    borderRadius: 1,
                    border: "2px solid",
                    borderColor: linkType === "manual" ? "#7C3AED" : "#E2E8F0",
                    backgroundColor: linkType === "manual" ? "rgba(124, 58, 237, 0.05)" : "#F8FAFC",
                    cursor: linkToEdit ? "default" : "pointer",
                    transition: "all 0.15s ease",
                  }}
                >
                  <Box sx={{ display: "flex", alignItems: "center", gap: 1, mb: 0.5 }}>
                    <Box
                      sx={{
                        width: 10,
                        height: 10,
                        borderRadius: "50%",
                        backgroundColor: linkType === "manual" ? "#7C3AED" : "#CBD5E1",
                      }}
                    />
                    <Typography
                      variant="subtitle2"
                      sx={{ fontWeight: 700, color: linkType === "manual" ? "#6D28D9" : "#475569" }}
                    >
                      Manual Link (BGP Only)
                    </Typography>
                  </Box>
                  <Typography variant="caption" sx={{ color: "#64748B", display: "block", lineHeight: 1.3 }}>
                    Data plane managed manually (ethernet/tunnel). Easy42 manages BGP peering & nftables.
                  </Typography>
                </Box>

                <Box
                  id="link-type-virtual"
                  onClick={() => !linkToEdit && setLinkType("virtual")}
                  sx={{
                    p: 1,
                    borderRadius: 1,
                    border: "2px solid",
                    borderColor: linkType === "virtual" ? "#0284C7" : "#E2E8F0",
                    backgroundColor: linkType === "virtual" ? "rgba(2, 132, 199, 0.05)" : "#F8FAFC",
                    cursor: linkToEdit ? "default" : "pointer",
                    transition: "all 0.15s ease",
                  }}
                >
                  <Box sx={{ display: "flex", alignItems: "center", gap: 1, mb: 0.5 }}>
                    <Box
                      sx={{
                        width: 10,
                        height: 10,
                        borderRadius: "50%",
                        backgroundColor: linkType === "virtual" ? "#0284C7" : "#CBD5E1",
                      }}
                    />
                    <Typography
                      variant="subtitle2"
                      sx={{ fontWeight: 700, color: linkType === "virtual" ? "#0369A1" : "#475569" }}
                    >
                      Virtual Link (Unmanaged)
                    </Typography>
                  </Box>
                  <Typography variant="caption" sx={{ color: "#64748B", display: "block", lineHeight: 1.3 }}>
                    Existing physical or logical direct link (LAN/cable). No wg/bird/nft managed by easy42.
                  </Typography>
                </Box>
              </Box>
            </Box>
          )}

          <Divider sx={{ borderColor: "#E2E8F0" }} />

          {/* BFD Option: Enable BFD */}
          {linkType !== "virtual" && !isClientLink && (
            <Box
              sx={{
                p: 1.75,
                borderRadius: 1,
                backgroundColor: enableBFD ? "rgba(16, 185, 129, 0.05)" : "#F8FAFC",
                border: "1px solid",
                borderColor: enableBFD ? "rgba(16, 185, 129, 0.35)" : "#E2E8F0",
                transition: "all 0.2s ease",
              }}
            >
              <FormControlLabel
                control={
                  <Checkbox
                    id="link-enable-bfd-checkbox"
                    size="small"
                    checked={enableBFD}
                    onChange={(e) => setEnableBFD(e.target.checked)}
                    color="primary"
                  />
                }
                label={
                  <Box>
                    <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                      <Typography variant="body2" sx={{ fontSize: "0.85rem", fontWeight: 700, color: "#1E293B" }}>
                        Enable BFD
                      </Typography>
                      <Chip
                        label={enableBFD ? "Enabled (Default)" : "Disabled (bfd no)"}
                        size="small"
                        sx={{
                          height: 18,
                          fontSize: "0.62rem",
                          fontWeight: 800,
                          bgcolor: enableBFD ? "rgba(16, 185, 129, 0.15)" : "#E2E8F0",
                          color: enableBFD ? "#059669" : "#64748B",
                          borderRadius: "4px",
                        }}
                      />
                    </Box>
                    <Typography
                      variant="caption"
                      sx={{ color: "#64748B", display: "block", fontSize: "0.72rem", lineHeight: 1.4, mt: 0.3 }}
                    >
                      Bidirectional Forwarding Detection (BFD) provides sub-second link failure detection for BGP
                      peering sessions. When disabled, adds &quot;bfd no;&quot; to BIRD link configuration on both link
                      ends.
                    </Typography>
                  </Box>
                }
                sx={{ alignItems: "flex-start", ml: 0, m: 0 }}
              />
            </Box>
          )}

          {/* Link Status: Disable Link */}
          <Box
            sx={{
              p: 1.75,
              borderRadius: 1,
              backgroundColor: linkDisabled ? "rgba(100, 116, 139, 0.08)" : "#F8FAFC",
              border: "1px solid",
              borderColor: linkDisabled ? "rgba(100, 116, 139, 0.4)" : "#E2E8F0",
              transition: "all 0.2s ease",
            }}
          >
            <FormControlLabel
              control={
                <Checkbox
                  id="link-disabled-checkbox"
                  size="small"
                  checked={linkDisabled}
                  onChange={(e) => setLinkDisabled(e.target.checked)}
                  sx={{
                    color: "#94A3B8",
                    "&.Mui-checked": {
                      color: "#64748B",
                    },
                  }}
                />
              }
              label={
                <Box>
                  <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                    <Typography variant="body2" sx={{ fontSize: "0.85rem", fontWeight: 700, color: "#1E293B" }}>
                      Disable Link
                    </Typography>
                    <Chip
                      label={linkDisabled ? "Disabled (Skipped on Sync)" : "Active"}
                      size="small"
                      sx={{
                        height: 18,
                        fontSize: "0.62rem",
                        fontWeight: 800,
                        bgcolor: linkDisabled ? "#94A3B8" : "rgba(16, 185, 129, 0.15)",
                        color: linkDisabled ? "#FFFFFF" : "#059669",
                        borderRadius: "4px",
                      }}
                    />
                  </Box>
                  <Typography
                    variant="caption"
                    sx={{ color: "#64748B", display: "block", fontSize: "0.72rem", lineHeight: 1.4, mt: 0.3 }}
                  >
                    When disabled, this link is treated as deleted when syncing to nodes (interfaces and BGP sessions
                    will be removed on nodes), but its configuration is preserved in Easy42.
                  </Typography>
                </Box>
              }
              sx={{ alignItems: "flex-start", ml: 0, m: 0 }}
            />
          </Box>

          {/* WireGuard Options: Assign IPv4 Link-Local */}
          {linkType === "wireguard" && (
            <Box
              sx={{
                p: 1.75,
                borderRadius: 1,
                backgroundColor: assignIPv4 ? "rgba(8, 145, 178, 0.05)" : "#F8FAFC",
                border: "1px solid",
                borderColor: assignIPv4 ? "rgba(8, 145, 178, 0.35)" : "#E2E8F0",
                transition: "all 0.2s ease",
              }}
            >
              <FormControlLabel
                control={
                  <Switch
                    id="link-assign-ipv4-switch"
                    size="small"
                    checked={assignIPv4}
                    onChange={(e) => setAssignIPv4(e.target.checked)}
                    color="primary"
                  />
                }
                label={
                  <Box>
                    <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                      <Typography variant="body2" sx={{ fontSize: "0.85rem", fontWeight: 700, color: "#1E293B" }}>
                        Assign IPv4
                      </Typography>
                      <Chip
                        label={assignIPv4 ? "169.254.X.X/32 Enabled" : "Optional"}
                        size="small"
                        sx={{
                          height: 18,
                          fontSize: "0.62rem",
                          fontWeight: 800,
                          bgcolor: assignIPv4 ? "rgba(8, 145, 178, 0.15)" : "#E2E8F0",
                          color: assignIPv4 ? "#0891B2" : "#64748B",
                          borderRadius: "4px",
                        }}
                      />
                    </Box>
                    <Typography
                      variant="caption"
                      sx={{ color: "#64748B", display: "block", fontSize: "0.72rem", lineHeight: 1.4, mt: 0.3 }}
                    >
                      Assigns a pair of IPv4 link-local addresses (169.254.X.X/32 derived automatically from the peer's
                      main IP and link index) to the WireGuard interface of link ends. Intended for nftables IPv4
                      masquerading; BIRD BGP peering still uses IPv6 link-local addresses exclusively.
                    </Typography>
                  </Box>
                }
                sx={{ alignItems: "flex-start", ml: 0, m: 0 }}
              />
            </Box>
          )}

          {/* WireGuard Obfuscator (Phantun) */}
          {canUseObfuscator && (
            <Box
              sx={{
                p: 1.75,
                borderRadius: 1,
                backgroundColor: obfuscatorEnabled ? "rgba(124, 58, 237, 0.05)" : "#F8FAFC",
                border: "1px solid",
                borderColor: obfuscatorEnabled ? "rgba(124, 58, 237, 0.35)" : "#E2E8F0",
                transition: "all 0.2s ease",
              }}
            >
              <FormControlLabel
                control={
                  <Switch
                    id="link-obfuscator-switch"
                    size="small"
                    checked={obfuscatorEnabled}
                    onChange={(e) => setObfuscatorEnabled(e.target.checked)}
                    color="primary"
                  />
                }
                label={
                  <Box>
                    <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                      <Typography variant="body2" sx={{ fontSize: "0.85rem", fontWeight: 700, color: "#1E293B" }}>
                        WireGuard Obfuscator (Phantun)
                      </Typography>
                      <Chip
                        label={obfuscatorEnabled ? "UDP over TCP" : "Disabled"}
                        size="small"
                        sx={{
                          height: 18,
                          fontSize: "0.62rem",
                          fontWeight: 800,
                          bgcolor: obfuscatorEnabled ? "rgba(124, 58, 237, 0.15)" : "#E2E8F0",
                          color: obfuscatorEnabled ? "#7C3AED" : "#64748B",
                          borderRadius: "4px",
                        }}
                      />
                    </Box>
                    <Typography
                      variant="caption"
                      sx={{ color: "#64748B", display: "block", fontSize: "0.72rem", lineHeight: 1.4, mt: 0.3 }}
                    >
                      Wraps this WireGuard UDP link in a TCP tunnel. Both nodes must run the Easy42 agent with
                      phantun_client and phantun_server installed. Parameters are generated automatically on first
                      enable and can be edited afterwards. Requires a fork version of phantun{" "}
                      <a
                        target="_blank"
                        rel="noopener noreferrer"
                        href="https://github.com/sagan/phantun"
                        style={{ textDecoration: "none" }}
                      >
                        sagan/phantun
                      </a>
                      .
                    </Typography>
                  </Box>
                }
                sx={{ alignItems: "flex-start", ml: 0, m: 0 }}
              />
              {obfuscatorEnabled && (
                <Box sx={{ mt: 1, display: "flex", flexDirection: "column", gap: 1 }}>
                  <TextField
                    select
                    size="small"
                    label="Client side"
                    value={obfuscatorClientSide}
                    onChange={(e) => setObfuscatorClientSide(e.target.value as "from" | "to")}
                    helperText="The client initiates the TCP connection; the other end runs phantun_server."
                  >
                    <MenuItem value="from">{fromNodeName || "From"} (from)</MenuItem>
                    <MenuItem value="to">{toNodeName || "To"} (to)</MenuItem>
                  </TextField>
                  <TextField
                    label={`${fromNodeName || "From"} parameters (JSON)`}
                    value={fromObfuscatorParams}
                    onChange={(e) => setFromObfuscatorParams(e.target.value)}
                    multiline
                    minRows={2}
                    size="small"
                    placeholder={linkToEdit ? "" : "Leave blank to generate automatically"}
                    slotProps={{ input: { sx: { fontFamily: "monospace", fontSize: "0.75rem" } } }}
                  />
                  <TextField
                    label={`${toNodeName || "To"} parameters (JSON)`}
                    value={toObfuscatorParams}
                    onChange={(e) => setToObfuscatorParams(e.target.value)}
                    multiline
                    minRows={2}
                    size="small"
                    placeholder={linkToEdit ? "" : "Leave blank to generate automatically"}
                    slotProps={{ input: { sx: { fontFamily: "monospace", fontSize: "0.75rem" } } }}
                  />
                </Box>
              )}
            </Box>
          )}

          {/* WireGuard PSK Toggle & Configuration */}
          {linkType === "wireguard" && (
            <Box
              sx={{
                p: 1.75,
                borderRadius: 1,
                backgroundColor: enablePsk ? "rgba(99, 102, 241, 0.05)" : "#F8FAFC",
                border: "1px solid",
                borderColor: enablePsk ? "rgba(99, 102, 241, 0.35)" : "#E2E8F0",
                transition: "all 0.2s ease",
              }}
            >
              <FormControlLabel
                control={
                  <Switch
                    id="link-enable-psk-switch"
                    size="small"
                    checked={enablePsk}
                    onChange={(e) => setEnablePsk(e.target.checked)}
                    color="primary"
                  />
                }
                label={
                  <Box sx={{ width: "100%" }}>
                    <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                      <Typography variant="body2" sx={{ fontSize: "0.85rem", fontWeight: 700, color: "#1E293B" }}>
                        WireGuard Pre-shared Key (PSK)
                      </Typography>
                      <Chip
                        label={enablePsk ? "Enabled (Recommended)" : "Disabled"}
                        size="small"
                        sx={{
                          height: 18,
                          fontSize: "0.62rem",
                          fontWeight: 800,
                          bgcolor: enablePsk ? "rgba(99, 102, 241, 0.15)" : "#E2E8F0",
                          color: enablePsk ? "#4F46E5" : "#64748B",
                          borderRadius: "4px",
                        }}
                      />
                    </Box>
                    <Typography
                      variant="caption"
                      sx={{ color: "#64748B", display: "block", fontSize: "0.72rem", lineHeight: 1.4, mt: 0.3 }}
                    >
                      Enables a 256-bit symmetric key for post-quantum resistance. By default, Easy42 generates and
                      encrypts the PSK automatically. You can also specify a custom PSK below.
                    </Typography>

                    {enablePsk && (
                      <Box sx={{ mt: 1 }}>
                        <TextFieldWithCopy
                          id="link-custom-psk-input"
                          fullWidth
                          size="small"
                          label="Custom PSK (Optional)"
                          placeholder="Leave blank to auto-generate random 32-byte Base64 PSK"
                          value={customPsk}
                          onChange={(e) => setCustomPsk(e.target.value)}
                          helperText={
                            linkToEdit && linkHadPsk
                              ? "Leave blank to keep existing PSK, or enter a new 32-byte Base64 key to overwrite."
                              : "Leave blank to auto-generate a secure random 32-byte Base64 PSK."
                          }
                          slotProps={{
                            htmlInput: { style: { fontFamily: "monospace", fontSize: "0.8rem" } },
                            formHelperText: { sx: { fontSize: "0.68rem" } },
                          }}
                        />
                      </Box>
                    )}
                  </Box>
                }
                sx={{ alignItems: "flex-start", ml: 0, m: 0, width: "100%" }}
              />
            </Box>
          )}

          {/* Link Note (Markdown) */}
          <Box
            sx={{
              p: 1.75,
              borderRadius: 1,
              backgroundColor: "#F8FAFC",
              border: "1px solid",
              borderColor: "#E2E8F0",
              transition: "all 0.2s ease",
            }}
          >
            <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 0.8 }}>
              <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                <Typography
                  variant="caption"
                  sx={{ color: "#0F766E", fontWeight: 700, display: "flex", alignItems: "center", gap: 0.6 }}
                >
                  <FileText size={14} color="#0D9488" /> LINK NOTE (MARKDOWN)
                </Typography>
                <Chip
                  label="Link Scope"
                  size="small"
                  sx={{
                    height: 18,
                    fontSize: "0.62rem",
                    fontWeight: 700,
                    bgcolor: "rgba(13, 148, 136, 0.12)",
                    color: "#0F766E",
                    borderRadius: "4px",
                  }}
                />
              </Box>
              <Box sx={{ display: "flex", gap: 0.5 }}>
                <Button
                  id="link-note-tab-write"
                  size="small"
                  variant={linkNoteTab === "write" ? "contained" : "text"}
                  onClick={() => setLinkNoteTab("write")}
                  sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                >
                  Write
                </Button>
                <Button
                  id="link-note-tab-preview"
                  size="small"
                  variant={linkNoteTab === "preview" ? "contained" : "text"}
                  onClick={() => setLinkNoteTab("preview")}
                  sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                >
                  Preview
                </Button>
              </Box>
            </Box>
            <Typography variant="caption" sx={{ color: "#64748B", display: "block", fontSize: "0.72rem", mb: 1 }}>
              Shared documentation for the entire link (transit circuits, SLAs, peering context, provider ticket IDs,
              etc.).
            </Typography>
            {linkNoteTab === "write" ? (
              <TextField
                id="link-note-input"
                fullWidth
                multiline
                minRows={2}
                maxRows={6}
                size="small"
                placeholder="Markdown documentation for this link..."
                value={linkNote}
                onChange={(e) => setLinkNote(e.target.value)}
                disabled={submitting}
                sx={{
                  backgroundColor: "#FFFFFF",
                  borderRadius: 1,
                  "& .MuiInputBase-root": {
                    fontSize: "0.8rem",
                    fontFamily: "'JetBrains Mono', 'Fira Code', monospace",
                  },
                }}
              />
            ) : (
              <Box
                sx={{
                  p: 1.25,
                  minHeight: 60,
                  maxHeight: 180,
                  overflowY: "auto",
                  backgroundColor: "#FFFFFF",
                  borderRadius: 1,
                  border: "1px solid #E2E8F0",
                }}
              >
                <MarkdownView content={linkNote} emptyText="No link note written yet" />
              </Box>
            )}
          </Box>

          {/* External Peering Configuration Form (WireGuard) */}
          {linkType === "wireguard" && isExternalLink && managedNode && externalNode ? (
            <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
              <Alert
                icon={<Globe size={18} />}
                severity="info"
                sx={{
                  borderRadius: 1,
                  backgroundColor: "#FAF5FF",
                  borderColor: "rgba(139, 92, 246, 0.3)",
                  color: "#5B21B6",
                  "& .MuiAlert-icon": { color: "#8B5CF6" },
                }}
              >
                External Peering Link: configuring WireGuard on managed node <strong>{managedNode.name}</strong> to peer
                with <strong>{externalNode.name}</strong> (AS{externalNode.asn}).
              </Alert>

              {/* Local Managed Node Configuration */}
              <Box
                sx={{
                  p: 1,
                  borderRadius: 1,
                  backgroundColor: "#EEF2FF",
                  border: "1px solid #C7D2FE",
                }}
              >
                <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#3730A3", mb: 1.2 }}>
                  Local Interface: {managedNode.name}
                </Typography>
                <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1, mb: 1 }}>
                  <TextFieldWithCopy
                    label="Interface Name"
                    size="small"
                    value={
                      linkToEdit
                        ? managedNode === fromNode
                          ? linkToEdit.from.interface
                          : linkToEdit.to.interface
                        : getInterfaceNameWithSuffix(externalNode.name, linkSuffix, true)
                    }
                    disabled
                  />
                  <TextFieldWithCopy
                    label="Local Listen Port"
                    type="number"
                    size="small"
                    value={(managedNode === fromNode ? fromPort : toPort) || ""}
                    onChange={(e) => {
                      const val = e.target.value === "" ? 0 : Number(e.target.value);
                      if (managedNode === fromNode) setFromPort(val);
                      else setToPort(val);
                    }}
                    helperText="WireGuard listen port on your node"
                    required
                  />
                </Box>
                <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1 }}>
                  <TextFieldWithCopy
                    label="Local WG Address"
                    size="small"
                    value={localAddress}
                    onChange={(e) => setLocalAddress(e.target.value)}
                    placeholder="e.g. fe80::1/64 or 172.20.x.x/32"
                    helperText="IP assigned to local interface"
                    required
                  />
                  <TextFieldWithCopy
                    label="Interface MTU"
                    type="number"
                    size="small"
                    value={managedNode === fromNode ? fromMtu : toMtu}
                    onChange={(e) => {
                      const val = Number(e.target.value);
                      if (managedNode === fromNode) setFromMtu(val);
                      else setToMtu(val);
                    }}
                    helperText="Default: 1420"
                  />
                </Box>
                <TextField
                  label="Entrypoint Tag (Optional)"
                  size="small"
                  fullWidth
                  value={managedNode === fromNode ? fromTag : toTag}
                  onChange={(e) => {
                    if (managedNode === fromNode) setFromTag(e.target.value);
                    else setToTag(e.target.value);
                  }}
                  placeholder="Leave empty for auto tag matching"
                  helperText={(() => {
                    const tags = Array.from(
                      new Set((managedNode.entrypoints || []).flatMap((ep) => ep.tags || []).filter(Boolean)),
                    );
                    return tags.length > 0
                      ? `Pin ${managedNode.name}'s entrypoint by tag (available: ${tags.join(", ")})`
                      : `Pin ${managedNode.name}'s entrypoint to the first entrypoint with this tag`;
                  })()}
                  sx={{ mt: 1 }}
                />
                <FormControlLabel
                  control={
                    <Switch
                      size="small"
                      checked={managedNode === fromNode ? fromUseIp : toUseIp}
                      onChange={(e) => {
                        if (managedNode === fromNode) setFromUseIp(e.target.checked);
                        else setToUseIp(e.target.checked);
                      }}
                      color="primary"
                    />
                  }
                  label={
                    <Box>
                      <Typography variant="body2" sx={{ fontSize: "0.8rem", fontWeight: 600, color: "#1E293B" }}>
                        Use IP (Resolve external peer domain to IP)
                      </Typography>
                      <Typography variant="caption" sx={{ color: "#64748B", display: "block", fontSize: "0.72rem" }}>
                        Resolves remote endpoint hostname to IP in Easy42 server and uses IP in {managedNode.name}'s
                        WireGuard config.
                      </Typography>
                    </Box>
                  }
                  sx={{ alignItems: "flex-start", ml: 0, mt: 1 }}
                />

                <Box sx={{ mt: 1, display: "grid", gridTemplateColumns: "1fr 1fr 1fr", gap: 1 }}>
                  <TextField
                    select
                    fullWidth
                    size="small"
                    label="Network Policy"
                    value={managedNode === fromNode ? fromPolicy : toPolicy}
                    onChange={(e) => {
                      if (managedNode === fromNode) setFromPolicy(e.target.value);
                      else setToPolicy(e.target.value);
                    }}
                    helperText="Firewall & BGP routing policy applied on this peering link"
                  >
                    {networkPolicies.map((p: NetworkPolicy) => (
                      <MenuItem key={p.id} value={p.id}>
                        {p.name} ({p.id}){p.is_internal ? " — Built-in" : ""}
                      </MenuItem>
                    ))}
                  </TextField>
                  <TextField
                    select
                    fullWidth
                    size="small"
                    label="Routing Policy (Optional)"
                    value={managedNode === fromNode ? fromRoutingPolicy : toRoutingPolicy}
                    onChange={(e) => {
                      if (managedNode === fromNode) setFromRoutingPolicy(e.target.value);
                      else setToRoutingPolicy(e.target.value);
                    }}
                    helperText="Overrides policy routing policy"
                  >
                    <MenuItem value="">Policy default</MenuItem>
                    <MenuItem value="full">Full (Default) — All valid routes</MenuItem>
                    <MenuItem value="stub">Stub — Receive all, only send local</MenuItem>
                    <MenuItem value="receive_only">Receive Only — Import only</MenuItem>
                    <MenuItem value="advertise_only">Advertise Only — Export only</MenuItem>
                  </TextField>
                  <TextFieldWithCopy
                    fullWidth
                    size="small"
                    label="Link Cost (Optional)"
                    type="number"
                    value={managedNode === fromNode ? fromCost : toCost}
                    onChange={(e) => {
                      const val = e.target.value === "" ? "" : Number(e.target.value);
                      if (managedNode === fromNode) setFromCost(val);
                      else setToCost(val);
                    }}
                    placeholder="Policy default"
                    helperText="Overrides policy cost if set (non-zero)"
                  />
                </Box>
                <Box sx={{ mt: 1, display: "grid", gridTemplateColumns: "1fr 1fr 1fr", gap: 1 }}>
                  <TextFieldWithCopy
                    fullWidth
                    size="small"
                    label="WireGuard FwMark (Optional)"
                    value={managedNode === fromNode ? fromFwmark : toFwmark}
                    onChange={(e) => {
                      const val = e.target.value;
                      if (managedNode === fromNode) setFromFwmark(val);
                      else setToFwmark(val);
                    }}
                    placeholder="Policy default"
                    helperText="Overrides policy WireGuard FwMark"
                  />
                  <TextFieldWithCopy
                    fullWidth
                    size="small"
                    type="number"
                    label="BGP Preference (Optional)"
                    value={managedNode === fromNode ? fromPreference : toPreference}
                    onChange={(e) => {
                      const val = e.target.value === "" ? "" : Number(e.target.value);
                      if (managedNode === fromNode) setFromPreference(val);
                      else setToPreference(val);
                    }}
                    placeholder="Policy default"
                    helperText="Overrides policy BGP preference"
                  />
                  <TextField
                    select
                    fullWidth
                    size="small"
                    label="BGP Add-Paths (Optional)"
                    value={managedNode === fromNode ? fromAddPaths : toAddPaths}
                    onChange={(e) => {
                      const val = e.target.value;
                      if (managedNode === fromNode) setFromAddPaths(val);
                      else setToAddPaths(val);
                    }}
                    helperText="Overrides policy add paths"
                  >
                    <MenuItem value="">Policy default</MenuItem>
                    <MenuItem value="off">Off — Disabled</MenuItem>
                    <MenuItem value="on">On — Both rx and tx</MenuItem>
                    <MenuItem value="rx">Rx — Receive only</MenuItem>
                    <MenuItem value="tx">Tx — Transmit only</MenuItem>
                  </TextField>
                  <TextFieldWithCopy
                    fullWidth
                    size="small"
                    label="Netfilter Mark (Optional)"
                    value={managedNode === fromNode ? fromMark : toMark}
                    onChange={(e) => {
                      const val = e.target.value;
                      if (managedNode === fromNode) setFromMark(val);
                      else setToMark(val);
                    }}
                    placeholder="Policy default"
                    helperText="Overrides policy netfilter mark"
                  />
                </Box>

                {/* Managed Node Endpoint Note */}
                <Box sx={{ mt: 1, p: 1, borderRadius: 1, backgroundColor: "#F8FAFC", border: "1px solid #E2E8F0" }}>
                  <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 0.8 }}>
                    <Typography
                      variant="caption"
                      sx={{ color: "#475569", fontWeight: 700, display: "flex", alignItems: "center", gap: 0.6 }}
                    >
                      <FileText size={13} color="#4F46E5" /> {managedNode?.name} ENDPOINT NOTE (MARKDOWN)
                    </Typography>
                    <Box sx={{ display: "flex", gap: 0.5 }}>
                      <Button
                        size="small"
                        variant={
                          (managedNode === fromNode ? fromNoteTab : toNoteTab) === "write" ? "contained" : "text"
                        }
                        onClick={() => (managedNode === fromNode ? setFromNoteTab("write") : setToNoteTab("write"))}
                        sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                      >
                        Write
                      </Button>
                      <Button
                        size="small"
                        variant={
                          (managedNode === fromNode ? fromNoteTab : toNoteTab) === "preview" ? "contained" : "text"
                        }
                        onClick={() => (managedNode === fromNode ? setFromNoteTab("preview") : setToNoteTab("preview"))}
                        sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                      >
                        Preview
                      </Button>
                    </Box>
                  </Box>
                  {(managedNode === fromNode ? fromNoteTab : toNoteTab) === "write" ? (
                    <TextField
                      fullWidth
                      multiline
                      minRows={2}
                      maxRows={5}
                      size="small"
                      placeholder="Markdown note for this endpoint..."
                      value={managedNode === fromNode ? fromNote : toNote}
                      onChange={(e) =>
                        managedNode === fromNode ? setFromNote(e.target.value) : setToNote(e.target.value)
                      }
                      disabled={submitting}
                      sx={{
                        "& .MuiInputBase-root": {
                          fontSize: "0.8rem",
                          fontFamily: "'JetBrains Mono', 'Fira Code', monospace",
                        },
                      }}
                    />
                  ) : (
                    <Box
                      sx={{
                        p: 1,
                        minHeight: 60,
                        maxHeight: 150,
                        overflowY: "auto",
                        backgroundColor: "#FFFFFF",
                        borderRadius: 1,
                        border: "1px solid #E2E8F0",
                      }}
                    >
                      <MarkdownView
                        content={managedNode === fromNode ? fromNote : toNote}
                        emptyText="No note written yet"
                      />
                    </Box>
                  )}
                </Box>

                {/* External Peer Endpoint Note */}
                <Box sx={{ mt: 1, p: 1, borderRadius: 1, backgroundColor: "#F8FAFC", border: "1px solid #E2E8F0" }}>
                  <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 0.8 }}>
                    <Typography
                      variant="caption"
                      sx={{ color: "#475569", fontWeight: 700, display: "flex", alignItems: "center", gap: 0.6 }}
                    >
                      <FileText size={13} color="#4F46E5" /> {externalNode?.name} ENDPOINT NOTE (MARKDOWN)
                    </Typography>
                    <Box sx={{ display: "flex", gap: 0.5 }}>
                      <Button
                        size="small"
                        variant={
                          (externalNode === fromNode ? fromNoteTab : toNoteTab) === "write" ? "contained" : "text"
                        }
                        onClick={() => (externalNode === fromNode ? setFromNoteTab("write") : setToNoteTab("write"))}
                        sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                      >
                        Write
                      </Button>
                      <Button
                        size="small"
                        variant={
                          (externalNode === fromNode ? fromNoteTab : toNoteTab) === "preview" ? "contained" : "text"
                        }
                        onClick={() =>
                          externalNode === fromNode ? setFromNoteTab("preview") : setToNoteTab("preview")
                        }
                        sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                      >
                        Preview
                      </Button>
                    </Box>
                  </Box>
                  {(externalNode === fromNode ? fromNoteTab : toNoteTab) === "write" ? (
                    <TextField
                      fullWidth
                      multiline
                      minRows={2}
                      maxRows={5}
                      size="small"
                      placeholder="Markdown note for external peer endpoint..."
                      value={externalNode === fromNode ? fromNote : toNote}
                      onChange={(e) =>
                        externalNode === fromNode ? setFromNote(e.target.value) : setToNote(e.target.value)
                      }
                      disabled={submitting}
                      sx={{
                        "& .MuiInputBase-root": {
                          fontSize: "0.8rem",
                          fontFamily: "'JetBrains Mono', 'Fira Code', monospace",
                        },
                      }}
                    />
                  ) : (
                    <Box
                      sx={{
                        p: 1,
                        minHeight: 60,
                        maxHeight: 150,
                        overflowY: "auto",
                        backgroundColor: "#FFFFFF",
                        borderRadius: 1,
                        border: "1px solid #E2E8F0",
                      }}
                    >
                      <MarkdownView
                        content={externalNode === fromNode ? fromNote : toNote}
                        emptyText="No note written yet"
                      />
                    </Box>
                  )}
                </Box>
              </Box>

              {/* External Peer Configuration */}
              <Box
                sx={{
                  p: 1,
                  borderRadius: 1,
                  backgroundColor: "#FAF5FF",
                  border: "1px solid #DDD6FE",
                }}
              >
                <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 1.2 }}>
                  <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#6D28D9" }}>
                    Remote Peer: {externalNode.name} (AS{externalNode.asn})
                  </Typography>
                  {matchedTag && (
                    <Chip
                      label={`Tag: #${matchedTag}`}
                      size="small"
                      sx={{
                        height: 20,
                        fontSize: "0.65rem",
                        fontWeight: 700,
                        backgroundColor: "rgba(109, 40, 217, 0.1)",
                        color: "#6D28D9",
                        border: "1px solid rgba(109, 40, 217, 0.3)",
                      }}
                    />
                  )}
                </Box>

                <Box sx={{ display: "grid", gridTemplateColumns: "1.2fr 0.8fr", gap: 1, mb: 1 }}>
                  <TextFieldWithCopy
                    label="Resolved Entrypoint (IP / Host)"
                    size="small"
                    value={
                      resolvedExtIp ||
                      (resolvedExtEP
                        ? "No endpoint (passive)"
                        : externalNode?.entrypoints && externalNode.entrypoints.length > 0
                          ? "No matching tag (passive)"
                          : externalNode
                            ? "No endpoint configured"
                            : "")
                    }
                    disabled
                    helperText={
                      matchedTag
                        ? `Matched tag: #${matchedTag} with ${managedNode?.name}${
                            !resolvedExtIp ? " (No endpoint host, passive listener)" : ""
                          }`
                        : resolvedExtIp
                          ? "Resolved from external peer's entrypoints"
                          : "Peer has no endpoint host; WireGuard will await incoming connection"
                    }
                    slotProps={{ input: {
                      sx: {
                        backgroundColor: "#FFFFFF",
                        fontWeight: 600,
                        color: resolvedExtIp ? "#6D28D9" : resolvedExtEP ? "#059669" : "#94A3B8",
                      },
                    } }}
                  />
                  <TextFieldWithCopy
                    label="Remote Port"
                    type="number"
                    size="small"
                    value={remotePort}
                    onChange={(e) => setRemotePort(e.target.value === "" ? "" : Number(e.target.value))}
                    placeholder="e.g. 10000"
                    helperText="WireGuard listen port (or leave empty)"
                  />
                </Box>

                <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1, mb: 1 }}>
                  <TextFieldWithCopy
                    label="Remote WG Address"
                    size="small"
                    value={remoteAddress}
                    onChange={(e) => setRemoteAddress(e.target.value)}
                    placeholder="e.g. fe80::9876 or 172.20.x.y/32"
                    helperText="Peer's WireGuard IP address (fe80::<peer ASN last 4 digits>)"
                    required
                  />
                  <TextFieldWithCopy
                    size="small"
                    label="Remote WireGuard Public Key (Optional)"
                    value={remotePublicKey}
                    onChange={(e) => setRemotePublicKey(e.target.value)}
                    placeholder="Base64 44-character key"
                    helperText="WireGuard public key of peer (optional, can be added later)"
                  />
                </Box>

                {managedPeerEndpoint && (
                  <Box
                    sx={{
                      mt: 1,
                      p: 1,
                      borderRadius: 1,
                      bgcolor: "#FFFFFF",
                      border: "1px solid #DDD6FE",
                      display: "flex",
                      justifyContent: "space-between",
                      alignItems: "center",
                    }}
                  >
                    <Box>
                      <Typography variant="caption" sx={{ color: "#6D28D9", fontWeight: 700, display: "block" }}>
                        Peer Endpoint (Provide to External Peer):
                      </Typography>
                      <Typography variant="caption" className="mono-font" sx={{ color: "#0F172A", fontWeight: 700 }}>
                        {managedPeerEndpoint}
                      </Typography>
                    </Box>
                    <Tooltip title={copiedEndpoint ? "Copied!" : "Copy Endpoint"}>
                      <IconButton
                        size="small"
                        onClick={() => copyEndpointToClipboard(managedPeerEndpoint)}
                        sx={{ p: 0.5, color: copiedEndpoint ? "#10B981" : "#6D28D9" }}
                      >
                        {copiedEndpoint ? <Check size={15} /> : <Copy size={15} />}
                      </IconButton>
                    </Tooltip>
                  </Box>
                )}
              </Box>
            </Box>
          ) : fromNode && toNode && linkType === "virtual" ? (
            /* Virtual Link Form */
            <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
              <Alert
                icon={<Activity size={18} />}
                severity="info"
                sx={{
                  borderRadius: 1,
                  backgroundColor: "#F0F9FF",
                  borderColor: "rgba(2, 132, 199, 0.3)",
                  color: "#0369A1",
                  "& .MuiAlert-icon": { color: "#0284C7" },
                }}
              >
                <strong>Virtual Link Mode:</strong> Represents an existing physical or logical direct link (e.g. direct
                cable, switch/LAN, or unmanaged tunnel) between these two nodes. Easy42 will <em>not</em> configure
                WireGuard keys, BIRD BGP peering sessions, or nftables interfaces for this link. All interface, IP, and
                note fields below are <strong>optional</strong> and saved for your reference only.
              </Alert>

              <Typography variant="caption" sx={{ color: "#475569", fontWeight: 700, letterSpacing: "0.5px" }}>
                OPTIONAL REFERENCE PARAMETERS
              </Typography>

              {/* End 1: fromNode */}
              <Box
                sx={{
                  p: 1,
                  borderRadius: 1,
                  backgroundColor: "#F0F9FF",
                  border: "1px solid #BAE6FD",
                }}
              >
                <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#0284C7", mb: 1.2 }}>
                  End 1: {fromNode.name} {fromNode.is_external ? "(External Peer)" : ""}
                </Typography>

                <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1, mb: 1 }}>
                  <TextFieldWithCopy
                    id="virtual-from-interface"
                    label="Interface Name (Optional)"
                    size="small"
                    placeholder="e.g. eth0, lan0 (optional)"
                    value={fromInterface}
                    onChange={(e) => setFromInterface(e.target.value)}
                    helperText="Reference only: physical or local interface name on this node"
                  />
                  <TextFieldWithCopy
                    id="virtual-from-address"
                    label="Local IP Address (Optional)"
                    size="small"
                    placeholder="e.g. 192.168.1.1/24 (optional)"
                    value={fromAddress}
                    onChange={(e) => setFromAddress(e.target.value)}
                    helperText="Reference only: local IP address on this link"
                  />
                </Box>

                {/* Node 1 Endpoint Note */}
                <Box sx={{ mt: 1, p: 1, borderRadius: 1, backgroundColor: "#FFFFFF", border: "1px solid #BAE6FD" }}>
                  <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 0.8 }}>
                    <Typography
                      variant="caption"
                      sx={{ color: "#0369A1", fontWeight: 700, display: "flex", alignItems: "center", gap: 0.6 }}
                    >
                      <FileText size={13} color="#0284C7" /> {fromNode.name} ENDPOINT NOTE (MARKDOWN)
                    </Typography>
                    <Box sx={{ display: "flex", gap: 0.5 }}>
                      <Button
                        size="small"
                        variant={fromNoteTab === "write" ? "contained" : "text"}
                        onClick={() => setFromNoteTab("write")}
                        sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                      >
                        Write
                      </Button>
                      <Button
                        size="small"
                        variant={fromNoteTab === "preview" ? "contained" : "text"}
                        onClick={() => setFromNoteTab("preview")}
                        sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                      >
                        Preview
                      </Button>
                    </Box>
                  </Box>
                  {fromNoteTab === "write" ? (
                    <TextField
                      fullWidth
                      multiline
                      minRows={2}
                      maxRows={5}
                      size="small"
                      placeholder="Arbitrary reference note for this endpoint..."
                      value={fromNote}
                      onChange={(e) => setFromNote(e.target.value)}
                      disabled={submitting}
                      sx={{
                        "& .MuiInputBase-root": {
                          fontSize: "0.8rem",
                          fontFamily: "'JetBrains Mono', 'Fira Code', monospace",
                        },
                      }}
                    />
                  ) : (
                    <Box
                      sx={{
                        p: 1,
                        minHeight: 60,
                        maxHeight: 150,
                        overflowY: "auto",
                        backgroundColor: "#F8FAFC",
                        borderRadius: 1,
                        border: "1px solid #E2E8F0",
                      }}
                    >
                      <MarkdownView content={fromNote} emptyText="No note written yet" />
                    </Box>
                  )}
                </Box>
              </Box>

              {/* End 2: toNode */}
              <Box
                sx={{
                  p: 1,
                  borderRadius: 1,
                  backgroundColor: "#F0F9FF",
                  border: "1px solid #BAE6FD",
                }}
              >
                <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#0284C7", mb: 1.2 }}>
                  End 2: {toNode.name} {toNode.is_external ? "(External Peer)" : ""}
                </Typography>

                <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1, mb: 1 }}>
                  <TextFieldWithCopy
                    id="virtual-to-interface"
                    label="Interface Name (Optional)"
                    size="small"
                    placeholder="e.g. eth1, lan1 (optional)"
                    value={toInterface}
                    onChange={(e) => setToInterface(e.target.value)}
                    helperText="Reference only: physical or local interface name on this node"
                  />
                  <TextFieldWithCopy
                    id="virtual-to-address"
                    label="Local IP Address (Optional)"
                    size="small"
                    placeholder="e.g. 192.168.1.2/24 (optional)"
                    value={toAddress}
                    onChange={(e) => setToAddress(e.target.value)}
                    helperText="Reference only: local IP address on this link"
                  />
                </Box>

                {/* Node 2 Endpoint Note */}
                <Box sx={{ mt: 1, p: 1, borderRadius: 1, backgroundColor: "#FFFFFF", border: "1px solid #BAE6FD" }}>
                  <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 0.8 }}>
                    <Typography
                      variant="caption"
                      sx={{ color: "#0369A1", fontWeight: 700, display: "flex", alignItems: "center", gap: 0.6 }}
                    >
                      <FileText size={13} color="#0284C7" /> {toNode.name} ENDPOINT NOTE (MARKDOWN)
                    </Typography>
                    <Box sx={{ display: "flex", gap: 0.5 }}>
                      <Button
                        size="small"
                        variant={toNoteTab === "write" ? "contained" : "text"}
                        onClick={() => setToNoteTab("write")}
                        sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                      >
                        Write
                      </Button>
                      <Button
                        size="small"
                        variant={toNoteTab === "preview" ? "contained" : "text"}
                        onClick={() => setToNoteTab("preview")}
                        sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                      >
                        Preview
                      </Button>
                    </Box>
                  </Box>
                  {toNoteTab === "write" ? (
                    <TextField
                      fullWidth
                      multiline
                      minRows={2}
                      maxRows={5}
                      size="small"
                      placeholder="Arbitrary reference note for this endpoint..."
                      value={toNote}
                      onChange={(e) => setToNote(e.target.value)}
                      disabled={submitting}
                      sx={{
                        "& .MuiInputBase-root": {
                          fontSize: "0.8rem",
                          fontFamily: "'JetBrains Mono', 'Fira Code', monospace",
                        },
                      }}
                    />
                  ) : (
                    <Box
                      sx={{
                        p: 1,
                        minHeight: 60,
                        maxHeight: 150,
                        overflowY: "auto",
                        backgroundColor: "#F8FAFC",
                        borderRadius: 1,
                        border: "1px solid #E2E8F0",
                      }}
                    >
                      <MarkdownView content={toNote} emptyText="No note written yet" />
                    </Box>
                  )}
                </Box>
              </Box>
            </Box>
          ) : fromNode && toNode && linkType === "manual" ? (
            /* Manual Link Form */
            <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
              <Alert
                icon={<Network size={18} />}
                severity="info"
                sx={{
                  borderRadius: 1,
                  backgroundColor: "#FAF5FF",
                  borderColor: "rgba(124, 58, 237, 0.3)",
                  color: "#5B21B6",
                  "& .MuiAlert-icon": { color: "#7C3AED" },
                }}
              >
                <strong>Manual Link Mode:</strong> Easy42 will <em>not</em> create or manage WireGuard interfaces for
                this link. You create and manage the data plane link manually (via physical ethernet, VLAN, or custom
                tunnel). Easy42 will configure BIRD BGP peering and automatically add the specified interfaces to the{" "}
                <code>easy42_ifname</code> nftables set.
              </Alert>

              <Typography variant="caption" sx={{ color: "#475569", fontWeight: 700, letterSpacing: "0.5px" }}>
                MANUAL LINK INTERFACE SPECIFICATIONS
              </Typography>

              {/* End 1: fromNode */}
              <Box
                sx={{
                  p: 1,
                  borderRadius: 1,
                  backgroundColor: "#FAF5FF",
                  border: "1px solid #DDD6FE",
                }}
              >
                <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#6D28D9", mb: 1.2 }}>
                  End 1: {fromNode.name} {fromNode.is_external ? "(External Peer)" : ""}
                </Typography>

                <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1, mb: 1 }}>
                  <TextFieldWithCopy
                    id="manual-from-interface"
                    label="Interface Name"
                    size="small"
                    placeholder={fromNode.is_external ? "e.g. eth1 (optional)" : "e.g. eth1, tun0"}
                    value={fromInterface}
                    onChange={(e) => setFromInterface(e.target.value)}
                    required={!fromNode.is_external}
                    helperText={
                      fromNode.is_external
                        ? "Interface name on external peer (optional)"
                        : "Name of existing link interface"
                    }
                  />
                  <TextFieldWithCopy
                    id="manual-from-address"
                    label="Local IP Address"
                    size="small"
                    placeholder="e.g. 10.0.0.1/30 or fe80::1/64"
                    value={fromAddress}
                    onChange={(e) => setFromAddress(e.target.value)}
                    required
                    helperText="Local IP on this interface (neighbor IP is derived automatically)"
                  />
                </Box>

                {!fromNode.is_external && (
                  <>
                    <Box sx={{ mt: 1, display: "grid", gridTemplateColumns: "1fr 1fr 1fr", gap: 1 }}>
                      <TextField
                        select
                        fullWidth
                        size="small"
                        label="Network Policy"
                        value={fromPolicy}
                        onChange={(e) => setFromPolicy(e.target.value)}
                        helperText="Firewall & BGP routing policy applied"
                      >
                        {networkPolicies.map((p) => (
                          <MenuItem key={p.id} value={p.id}>
                            {p.name} ({p.id}){p.is_internal ? " — Built-in" : ""}
                          </MenuItem>
                        ))}
                      </TextField>
                      <TextField
                        select
                        fullWidth
                        size="small"
                        label="Routing Policy (Optional)"
                        value={fromRoutingPolicy}
                        onChange={(e) => setFromRoutingPolicy(e.target.value)}
                        helperText="Overrides policy routing policy"
                      >
                        <MenuItem value="">Policy default</MenuItem>
                        <MenuItem value="full">Full (Default) — All valid routes</MenuItem>
                        <MenuItem value="stub">Stub — Receive all, only send local</MenuItem>
                        <MenuItem value="receive_only">Receive Only — Import only</MenuItem>
                        <MenuItem value="advertise_only">Advertise Only — Export only</MenuItem>
                      </TextField>
                      <TextFieldWithCopy
                        fullWidth
                        size="small"
                        label="Link Cost (Optional)"
                        type="number"
                        value={fromCost}
                        onChange={(e) => setFromCost(e.target.value === "" ? "" : Number(e.target.value))}
                        placeholder="Policy default"
                        helperText="Overrides policy cost if set (non-zero)"
                      />
                    </Box>

                    <Box sx={{ mt: 1, display: "grid", gridTemplateColumns: "1fr 1fr 1fr", gap: 1 }}>
                      <TextFieldWithCopy
                        fullWidth
                        size="small"
                        type="number"
                        label="BGP Preference (Optional)"
                        value={fromPreference}
                        onChange={(e) => setFromPreference(e.target.value === "" ? "" : Number(e.target.value))}
                        placeholder="Policy default"
                        helperText="Overrides policy BGP preference"
                      />
                      <TextField
                        select
                        fullWidth
                        size="small"
                        label="BGP Add-Paths (Optional)"
                        value={fromAddPaths}
                        onChange={(e) => setFromAddPaths(e.target.value)}
                        helperText="Overrides policy add paths"
                      >
                        <MenuItem value="">Policy default</MenuItem>
                        <MenuItem value="off">Off — Disabled</MenuItem>
                        <MenuItem value="on">On — Both rx and tx</MenuItem>
                        <MenuItem value="rx">Rx — Receive only</MenuItem>
                        <MenuItem value="tx">Tx — Transmit only</MenuItem>
                      </TextField>
                      <TextFieldWithCopy
                        fullWidth
                        size="small"
                        label="Netfilter Mark (Optional)"
                        value={fromMark}
                        onChange={(e) => setFromMark(e.target.value)}
                        placeholder="Policy default"
                        helperText="Overrides policy netfilter mark"
                      />
                    </Box>
                  </>
                )}

                {/* End 1 Note */}
                <Box sx={{ mt: 1, p: 1, borderRadius: 1, backgroundColor: "#FFFFFF", border: "1px solid #DDD6FE" }}>
                  <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 0.8 }}>
                    <Typography
                      variant="caption"
                      sx={{ color: "#6D28D9", fontWeight: 700, display: "flex", alignItems: "center", gap: 0.6 }}
                    >
                      <FileText size={13} color="#7C3AED" /> {fromNode.name} ENDPOINT NOTE (MARKDOWN)
                    </Typography>
                    <Box sx={{ display: "flex", gap: 0.5 }}>
                      <Button
                        size="small"
                        variant={fromNoteTab === "write" ? "contained" : "text"}
                        onClick={() => setFromNoteTab("write")}
                        sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                      >
                        Write
                      </Button>
                      <Button
                        size="small"
                        variant={fromNoteTab === "preview" ? "contained" : "text"}
                        onClick={() => setFromNoteTab("preview")}
                        sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                      >
                        Preview
                      </Button>
                    </Box>
                  </Box>
                  {fromNoteTab === "write" ? (
                    <TextField
                      fullWidth
                      multiline
                      minRows={2}
                      maxRows={5}
                      size="small"
                      placeholder="Markdown note for this endpoint..."
                      value={fromNote}
                      onChange={(e) => setFromNote(e.target.value)}
                      disabled={submitting}
                      sx={{
                        "& .MuiInputBase-root": {
                          fontSize: "0.8rem",
                          fontFamily: "'JetBrains Mono', 'Fira Code', monospace",
                        },
                      }}
                    />
                  ) : (
                    <Box
                      sx={{
                        p: 1,
                        minHeight: 60,
                        maxHeight: 150,
                        overflowY: "auto",
                        backgroundColor: "#F8FAFC",
                        borderRadius: 1,
                        border: "1px solid #E2E8F0",
                      }}
                    >
                      <MarkdownView content={fromNote} emptyText="No note written yet" />
                    </Box>
                  )}
                </Box>
              </Box>

              {/* End 2: toNode */}
              <Box
                sx={{
                  p: 1,
                  borderRadius: 1,
                  backgroundColor: "#FAF5FF",
                  border: "1px solid #DDD6FE",
                }}
              >
                <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#6D28D9", mb: 1.2 }}>
                  End 2: {toNode.name} {toNode.is_external ? "(External Peer)" : ""}
                </Typography>

                <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1, mb: 1 }}>
                  <TextFieldWithCopy
                    id="manual-to-interface"
                    label="Interface Name"
                    size="small"
                    placeholder={toNode.is_external ? "e.g. eth2 (optional)" : "e.g. eth2, tun1"}
                    value={toInterface}
                    onChange={(e) => setToInterface(e.target.value)}
                    required={!toNode.is_external}
                    helperText={
                      toNode.is_external
                        ? "Interface name on external peer (optional)"
                        : "Name of existing link interface"
                    }
                  />
                  <TextFieldWithCopy
                    id="manual-to-address"
                    label="Local IP Address"
                    size="small"
                    placeholder="e.g. 10.0.0.2/30 or fe80::2/64"
                    value={toAddress}
                    onChange={(e) => setToAddress(e.target.value)}
                    required
                    helperText="Local IP on this interface (neighbor IP is derived automatically)"
                  />
                </Box>

                {!toNode.is_external && (
                  <>
                    <Box sx={{ mt: 1, display: "grid", gridTemplateColumns: "1fr 1fr 1fr", gap: 1 }}>
                      <TextField
                        select
                        fullWidth
                        size="small"
                        label="Network Policy"
                        value={toPolicy}
                        onChange={(e) => setToPolicy(e.target.value)}
                        helperText="Firewall & BGP routing policy applied"
                      >
                        {networkPolicies.map((p) => (
                          <MenuItem key={p.id} value={p.id}>
                            {p.name} ({p.id}){p.is_internal ? " — Built-in" : ""}
                          </MenuItem>
                        ))}
                      </TextField>
                      <TextField
                        select
                        fullWidth
                        size="small"
                        label="Routing Policy (Optional)"
                        value={toRoutingPolicy}
                        onChange={(e) => setToRoutingPolicy(e.target.value)}
                        helperText="Overrides policy routing policy"
                      >
                        <MenuItem value="">Policy default</MenuItem>
                        <MenuItem value="full">Full (Default) — All valid routes</MenuItem>
                        <MenuItem value="stub">Stub — Receive all, only send local</MenuItem>
                        <MenuItem value="receive_only">Receive Only — Import only</MenuItem>
                        <MenuItem value="advertise_only">Advertise Only — Export only</MenuItem>
                      </TextField>
                      <TextFieldWithCopy
                        fullWidth
                        size="small"
                        label="Link Cost (Optional)"
                        type="number"
                        value={toCost}
                        onChange={(e) => setToCost(e.target.value === "" ? "" : Number(e.target.value))}
                        placeholder="Policy default"
                        helperText="Overrides policy cost if set (non-zero)"
                      />
                    </Box>

                    <Box sx={{ mt: 1, display: "grid", gridTemplateColumns: "1fr 1fr 1fr", gap: 1 }}>
                      <TextFieldWithCopy
                        fullWidth
                        size="small"
                        type="number"
                        label="BGP Preference (Optional)"
                        value={toPreference}
                        onChange={(e) => setToPreference(e.target.value === "" ? "" : Number(e.target.value))}
                        placeholder="Policy default"
                        helperText="Overrides policy BGP preference"
                      />
                      <TextField
                        select
                        fullWidth
                        size="small"
                        label="BGP Add-Paths (Optional)"
                        value={toAddPaths}
                        onChange={(e) => setToAddPaths(e.target.value)}
                        helperText="Overrides policy add paths"
                      >
                        <MenuItem value="">Policy default</MenuItem>
                        <MenuItem value="off">Off — Disabled</MenuItem>
                        <MenuItem value="on">On — Both rx and tx</MenuItem>
                        <MenuItem value="rx">Rx — Receive only</MenuItem>
                        <MenuItem value="tx">Tx — Transmit only</MenuItem>
                      </TextField>
                      <TextFieldWithCopy
                        fullWidth
                        size="small"
                        label="Netfilter Mark (Optional)"
                        value={toMark}
                        onChange={(e) => setToMark(e.target.value)}
                        placeholder="Policy default"
                        helperText="Overrides policy netfilter mark"
                      />
                    </Box>
                  </>
                )}

                {/* End 2 Note */}
                <Box sx={{ mt: 1, p: 1, borderRadius: 1, backgroundColor: "#FFFFFF", border: "1px solid #DDD6FE" }}>
                  <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 0.8 }}>
                    <Typography
                      variant="caption"
                      sx={{ color: "#6D28D9", fontWeight: 700, display: "flex", alignItems: "center", gap: 0.6 }}
                    >
                      <FileText size={13} color="#7C3AED" /> {toNode.name} ENDPOINT NOTE (MARKDOWN)
                    </Typography>
                    <Box sx={{ display: "flex", gap: 0.5 }}>
                      <Button
                        size="small"
                        variant={toNoteTab === "write" ? "contained" : "text"}
                        onClick={() => setToNoteTab("write")}
                        sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                      >
                        Write
                      </Button>
                      <Button
                        size="small"
                        variant={toNoteTab === "preview" ? "contained" : "text"}
                        onClick={() => setToNoteTab("preview")}
                        sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                      >
                        Preview
                      </Button>
                    </Box>
                  </Box>
                  {toNoteTab === "write" ? (
                    <TextField
                      fullWidth
                      multiline
                      minRows={2}
                      maxRows={5}
                      size="small"
                      placeholder="Markdown note for this endpoint..."
                      value={toNote}
                      onChange={(e) => setToNote(e.target.value)}
                      disabled={submitting}
                      sx={{
                        "& .MuiInputBase-root": {
                          fontSize: "0.8rem",
                          fontFamily: "'JetBrains Mono', 'Fira Code', monospace",
                        },
                      }}
                    />
                  ) : (
                    <Box
                      sx={{
                        p: 1,
                        minHeight: 60,
                        maxHeight: 150,
                        overflowY: "auto",
                        backgroundColor: "#F8FAFC",
                        borderRadius: 1,
                        border: "1px solid #E2E8F0",
                      }}
                    >
                      <MarkdownView content={toNote} emptyText="No note written yet" />
                    </Box>
                  )}
                </Box>
              </Box>
            </Box>
          ) : (
            /* Generated Standard Link Ends */
            fromNode &&
            toNode &&
            !isBothExternal && (
              <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                <Typography variant="caption" sx={{ color: "#475569", fontWeight: 700, letterSpacing: "0.5px" }}>
                  WIREGUARD INTERFACE SPECIFICATIONS
                </Typography>

                {/* From Node End */}
                <Box
                  sx={{
                    p: 1,
                    borderRadius: 1,
                    backgroundColor: "#EEF2FF",
                    border: "1px solid #C7D2FE",
                  }}
                >
                  <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#3730A3", mb: 1.2 }}>
                    End 1: {fromNode.name} {isFromClient ? "(Client Node)" : ""}
                  </Typography>
                  {isFromClient ? (
                    <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                      <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1 }}>
                        <TextFieldWithCopy
                          label="Interface"
                          size="small"
                          value={linkToEdit ? linkToEdit.from.interface : ""}
                          disabled
                        />
                        <TextFieldWithCopy
                          label="MTU"
                          type="number"
                          size="small"
                          value={fromMtu}
                          onChange={(e) => setFromMtu(Number(e.target.value))}
                          helperText="Default: 1420 (-80 overhead)"
                        />
                      </Box>
                      {linkToEdit && clientNode && (
                        <Box
                          sx={{
                            display: "flex",
                            alignItems: "center",
                            justifyContent: "space-between",
                            gap: 1,
                            p: 1,
                            borderRadius: 1,
                            backgroundColor: "#F0FDFA",
                            border: "1px solid #99F6E4",
                          }}
                        >
                          <Box>
                            <Typography variant="caption" sx={{ color: "#0F766E", fontWeight: 700, display: "block" }}>
                              Client IPv6 ULA (/127):{" "}
                              <span className="mono-font">{linkToEdit.from.address || "—"}</span>
                            </Typography>
                            {resetIPv6Success && (
                              <Typography variant="caption" sx={{ color: "#059669", fontWeight: 600 }}>
                                {resetIPv6Success}
                              </Typography>
                            )}
                          </Box>
                          <Button
                            size="small"
                            variant="outlined"
                            disabled={resettingIPv6}
                            startIcon={resettingIPv6 ? <CircularProgress size={14} /> : <RotateCcw size={14} />}
                            onClick={async () => {
                              setResettingIPv6(true);
                              setError(null);
                              setResetIPv6Success(null);
                              try {
                                await api.resetClientNodeIPv6(clientNode.name);
                                await loadData();
                                setResetIPv6Success("Assigned new random IPv6 /127");
                              } catch (err: any) {
                                setError(err?.message || "Failed to reset IPv6");
                              } finally {
                                setResettingIPv6(false);
                              }
                            }}
                            sx={{ color: "#0F766E", borderColor: "#5EEAD4", textTransform: "none", fontWeight: 600 }}
                          >
                            Reset Client IPv6 (/127)
                          </Button>
                        </Box>
                      )}
                    </Box>
                  ) : (
                    <>
                      <Box sx={{ display: "grid", gridTemplateColumns: "1.2fr 1fr 1fr", gap: 1 }}>
                        <TextFieldWithCopy
                          label="Interface"
                          size="small"
                          value={
                            linkToEdit
                              ? linkToEdit.from.interface
                              : toNode
                                ? getInterfaceNameWithSuffix(toNode.name, linkSuffix, toNode.is_external)
                                : ""
                          }
                          disabled
                        />
                        <TextFieldWithCopy
                          label="Listen Port"
                          type="number"
                          size="small"
                          value={fromPort || ""}
                          onChange={(e) => setFromPort(e.target.value === "" ? 0 : Number(e.target.value))}
                          helperText={toNode.ip ? `Derived from ${toNode.ip}` : "Default port: 20000"}
                        />
                        <TextFieldWithCopy
                          label="MTU"
                          type="number"
                          size="small"
                          value={fromMtu}
                          onChange={(e) => setFromMtu(Number(e.target.value))}
                          helperText="Default: 1420 (-80 overhead)"
                        />
                        <TextField
                          label="Entrypoint Tag"
                          size="small"
                          value={fromTag}
                          onChange={(e) => setFromTag(e.target.value)}
                          placeholder="Auto (tag matching)"
                          helperText={(() => {
                            const tags = Array.from(
                              new Set((fromNode.entrypoints || []).flatMap((ep) => ep.tags || []).filter(Boolean)),
                            );
                            return tags.length > 0
                              ? `Pin ${fromNode.name}'s entrypoint (tags: ${tags.join(", ")})`
                              : "Pin this node's entrypoint by tag (optional)";
                          })()}
                        />
                      </Box>

                      <Box
                        sx={{
                          mt: 1,
                          p: 1,
                          borderRadius: 1,
                          backgroundColor: "rgba(255, 255, 255, 0.7)",
                          border: "1px solid #C7D2FE",
                          display: "flex",
                          flexDirection: "column",
                          gap: 1,
                        }}
                      >
                        <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                          <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                            Peer Endpoint:
                          </Typography>
                          <Box sx={{ display: "flex", alignItems: "center", gap: 0.8 }}>
                            <Typography
                              variant="caption"
                              className="mono-font"
                              sx={{ color: "#0F172A", fontWeight: 700 }}
                            >
                              {fromUseIp
                                ? linkToEdit?.from.resolved_endpoint || "(Resolves domain to IP on server)"
                                : (() => {
                                    const resolved = resolvePeerEntrypoint(fromNode, toNode, toTag);
                                    const port = toPort || (fromNode?.ip ? derivePortFromIP(fromNode.ip) : 20000);
                                    if (resolved.entrypoint?.ip) {
                                      return `${resolved.entrypoint.ip}:${port}`;
                                    }
                                    if (toTag.trim()) {
                                      return `No entrypoint matching tag "${toTag.trim()}"`;
                                    }
                                    if (linkToEdit?.from.endpoint) {
                                      const parts = linkToEdit.from.endpoint.split(":");
                                      if (parts.length === 2 && port) {
                                        return `${parts[0]}:${port}`;
                                      }
                                      return linkToEdit.from.endpoint;
                                    }
                                    return "Dynamic / Automatic";
                                  })()}
                            </Typography>
                            {fromUseIp && (
                              <Chip
                                label="IP"
                                size="small"
                                sx={{
                                  height: 16,
                                  fontSize: "0.6rem",
                                  fontWeight: 800,
                                  bgcolor: "rgba(16, 185, 129, 0.15)",
                                  color: "#059669",
                                  borderRadius: "4px",
                                }}
                              />
                            )}
                          </Box>
                        </Box>

                        <FormControlLabel
                          control={
                            <Switch
                              size="small"
                              checked={fromUseIp}
                              onChange={(e) => setFromUseIp(e.target.checked)}
                              color="primary"
                            />
                          }
                          label={
                            <Box>
                              <Typography
                                variant="body2"
                                sx={{ fontSize: "0.8rem", fontWeight: 600, color: "#1E293B" }}
                              >
                                Use IP (Resolve peer endpoint domain to IP)
                              </Typography>
                              <Typography
                                variant="caption"
                                sx={{ color: "#64748B", display: "block", fontSize: "0.72rem" }}
                              >
                                Resolves peer's endpoint hostname to IP in Easy42 server and uses IP in {fromNode.name}
                                's WireGuard config.
                              </Typography>
                            </Box>
                          }
                          sx={{ alignItems: "flex-start", ml: 0, mt: 0.5 }}
                        />
                      </Box>

                      <Box
                        sx={{
                          mt: 1,
                          display: "grid",
                          gridTemplateColumns: isClientLink ? "1fr" : "1fr 1fr 1fr",
                          gap: 1,
                        }}
                      >
                        <TextField
                          select
                          fullWidth
                          size="small"
                          label="Network Policy"
                          value={fromPolicy}
                          onChange={(e) => setFromPolicy(e.target.value)}
                          helperText={
                            isClientLink
                              ? "Firewall & NAT policy applied on this endpoint"
                              : "Firewall & BGP routing policy applied on this endpoint"
                          }
                        >
                          {networkPolicies.map((p) => (
                            <MenuItem key={p.id} value={p.id}>
                              {p.name} ({p.id}){p.is_internal ? " — Built-in" : ""}
                            </MenuItem>
                          ))}
                        </TextField>
                        {!isClientLink && (
                          <>
                            <TextField
                              select
                              fullWidth
                              size="small"
                              label="Routing Policy (Optional)"
                              value={fromRoutingPolicy}
                              onChange={(e) => setFromRoutingPolicy(e.target.value)}
                              helperText="Overrides policy routing policy"
                            >
                              <MenuItem value="">Policy default</MenuItem>
                              <MenuItem value="full">Full (Default) — All valid routes</MenuItem>
                              <MenuItem value="stub">Stub — Receive all, only send local</MenuItem>
                              <MenuItem value="receive_only">Receive Only — Import only</MenuItem>
                              <MenuItem value="advertise_only">Advertise Only — Export only</MenuItem>
                            </TextField>
                            <TextFieldWithCopy
                              fullWidth
                              size="small"
                              label="Link Cost (Optional)"
                              type="number"
                              value={fromCost}
                              onChange={(e) => setFromCost(e.target.value === "" ? "" : Number(e.target.value))}
                              placeholder="Policy default"
                              helperText="Overrides policy cost if set (non-zero)"
                            />
                          </>
                        )}
                      </Box>
                      <Box
                        sx={{
                          mt: 1,
                          display: "grid",
                          gridTemplateColumns: isClientLink ? "1fr 1fr" : "1fr 1fr 1fr 1fr",
                          gap: 1,
                        }}
                      >
                        <TextFieldWithCopy
                          fullWidth
                          size="small"
                          label="WireGuard FwMark (Optional)"
                          value={fromFwmark}
                          onChange={(e) => setFromFwmark(e.target.value)}
                          placeholder="Policy default"
                          helperText="Overrides policy WireGuard FwMark"
                        />
                        {!isClientLink && (
                          <>
                            <TextFieldWithCopy
                              fullWidth
                              size="small"
                              type="number"
                              label="BGP Preference (Optional)"
                              value={fromPreference}
                              onChange={(e) => setFromPreference(e.target.value === "" ? "" : Number(e.target.value))}
                              placeholder="Policy default"
                              helperText="Overrides policy BGP preference"
                            />
                            <TextField
                              select
                              fullWidth
                              size="small"
                              label="BGP Add-Paths (Optional)"
                              value={fromAddPaths}
                              onChange={(e) => setFromAddPaths(e.target.value)}
                              helperText="Overrides policy add paths"
                            >
                              <MenuItem value="">Policy default</MenuItem>
                              <MenuItem value="off">Off — Disabled</MenuItem>
                              <MenuItem value="on">On — Both rx and tx</MenuItem>
                              <MenuItem value="rx">Rx — Receive only</MenuItem>
                              <MenuItem value="tx">Tx — Transmit only</MenuItem>
                            </TextField>
                          </>
                        )}
                        <TextFieldWithCopy
                          fullWidth
                          size="small"
                          label="Netfilter Mark (Optional)"
                          value={fromMark}
                          onChange={(e) => setFromMark(e.target.value)}
                          placeholder="Policy default"
                          helperText="Overrides policy netfilter mark"
                        />
                      </Box>
                    </>
                  )}

                  {/* Node 1 Endpoint Note */}
                  <Box sx={{ mt: 1, p: 1, borderRadius: 1, backgroundColor: "#FFFFFF", border: "1px solid #C7D2FE" }}>
                    <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 0.8 }}>
                      <Typography
                        variant="caption"
                        sx={{ color: "#4338CA", fontWeight: 700, display: "flex", alignItems: "center", gap: 0.6 }}
                      >
                        <FileText size={13} color="#4F46E5" /> {fromNode.name} ENDPOINT NOTE (MARKDOWN)
                      </Typography>
                      <Box sx={{ display: "flex", gap: 0.5 }}>
                        <Button
                          size="small"
                          variant={fromNoteTab === "write" ? "contained" : "text"}
                          onClick={() => setFromNoteTab("write")}
                          sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                        >
                          Write
                        </Button>
                        <Button
                          size="small"
                          variant={fromNoteTab === "preview" ? "contained" : "text"}
                          onClick={() => setFromNoteTab("preview")}
                          sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                        >
                          Preview
                        </Button>
                      </Box>
                    </Box>
                    {fromNoteTab === "write" ? (
                      <TextField
                        fullWidth
                        multiline
                        minRows={2}
                        maxRows={5}
                        size="small"
                        placeholder="Arbitrary markdown note for this endpoint..."
                        value={fromNote}
                        onChange={(e) => setFromNote(e.target.value)}
                        disabled={submitting}
                        sx={{
                          "& .MuiInputBase-root": {
                            fontSize: "0.8rem",
                            fontFamily: "'JetBrains Mono', 'Fira Code', monospace",
                          },
                        }}
                      />
                    ) : (
                      <Box
                        sx={{
                          p: 1,
                          minHeight: 60,
                          maxHeight: 150,
                          overflowY: "auto",
                          backgroundColor: "#F8FAFC",
                          borderRadius: 1,
                          border: "1px solid #E2E8F0",
                        }}
                      >
                        <MarkdownView content={fromNote} emptyText="No note written yet" />
                      </Box>
                    )}
                  </Box>
                </Box>

                {/* To Node End */}
                <Box
                  sx={{
                    p: 1,
                    borderRadius: 1,
                    backgroundColor: "#ECFEFF",
                    border: "1px solid #A5F3FC",
                  }}
                >
                  <Typography variant="subtitle2" sx={{ fontWeight: 700, color: "#0E7490", mb: 1.2 }}>
                    End 2: {toNode.name} {isToClient ? "(Client Node)" : ""}
                  </Typography>
                  {isToClient ? (
                    <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
                      <Box sx={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 1 }}>
                        <TextFieldWithCopy
                          label="Interface"
                          size="small"
                          value={linkToEdit ? linkToEdit.to.interface : ""}
                          disabled
                        />
                        <TextFieldWithCopy
                          label="MTU"
                          type="number"
                          size="small"
                          value={toMtu}
                          onChange={(e) => setToMtu(Number(e.target.value))}
                          helperText="Default: 1420 (-80 overhead)"
                        />
                      </Box>
                      {linkToEdit && clientNode && (
                        <Box
                          sx={{
                            display: "flex",
                            alignItems: "center",
                            justifyContent: "space-between",
                            gap: 1,
                            p: 1,
                            borderRadius: 1,
                            backgroundColor: "#F0FDFA",
                            border: "1px solid #99F6E4",
                          }}
                        >
                          <Box>
                            <Typography variant="caption" sx={{ color: "#0F766E", fontWeight: 700, display: "block" }}>
                              Client IPv6 ULA (/127): <span className="mono-font">{linkToEdit.to.address || "—"}</span>
                            </Typography>
                            {resetIPv6Success && (
                              <Typography variant="caption" sx={{ color: "#059669", fontWeight: 600 }}>
                                {resetIPv6Success}
                              </Typography>
                            )}
                          </Box>
                          <Button
                            size="small"
                            variant="outlined"
                            disabled={resettingIPv6}
                            startIcon={resettingIPv6 ? <CircularProgress size={14} /> : <RotateCcw size={14} />}
                            onClick={async () => {
                              setResettingIPv6(true);
                              setError(null);
                              setResetIPv6Success(null);
                              try {
                                await api.resetClientNodeIPv6(clientNode.name);
                                await loadData();
                                setResetIPv6Success("Assigned new random IPv6 /127");
                              } catch (err: any) {
                                setError(err?.message || "Failed to reset IPv6");
                              } finally {
                                setResettingIPv6(false);
                              }
                            }}
                            sx={{ color: "#0F766E", borderColor: "#5EEAD4", textTransform: "none", fontWeight: 600 }}
                          >
                            Reset Client IPv6 (/127)
                          </Button>
                        </Box>
                      )}
                    </Box>
                  ) : (
                    <>
                      <Box sx={{ display: "grid", gridTemplateColumns: "1.2fr 1fr 1fr", gap: 1 }}>
                        <TextFieldWithCopy
                          label="Interface"
                          size="small"
                          value={
                            linkToEdit
                              ? linkToEdit.to.interface
                              : fromNode
                                ? getInterfaceNameWithSuffix(fromNode.name, linkSuffix, fromNode.is_external)
                                : ""
                          }
                          disabled
                        />
                        <TextFieldWithCopy
                          label="Listen Port"
                          type="number"
                          size="small"
                          value={toPort || ""}
                          onChange={(e) => setToPort(e.target.value === "" ? 0 : Number(e.target.value))}
                          helperText={fromNode.ip ? `Derived from ${fromNode.ip}` : "Default port: 20000"}
                        />
                        <TextFieldWithCopy
                          label="MTU"
                          type="number"
                          size="small"
                          value={toMtu}
                          onChange={(e) => setToMtu(Number(e.target.value))}
                          helperText="Default: 1420 (-80 overhead)"
                        />
                        <TextField
                          label="Entrypoint Tag"
                          size="small"
                          value={toTag}
                          onChange={(e) => setToTag(e.target.value)}
                          placeholder="Auto (tag matching)"
                          helperText={(() => {
                            const tags = Array.from(
                              new Set((toNode.entrypoints || []).flatMap((ep) => ep.tags || []).filter(Boolean)),
                            );
                            return tags.length > 0
                              ? `Pin ${toNode.name}'s entrypoint (tags: ${tags.join(", ")})`
                              : "Pin this node's entrypoint by tag (optional)";
                          })()}
                        />
                      </Box>

                      <Box
                        sx={{
                          mt: 1,
                          p: 1,
                          borderRadius: 1,
                          backgroundColor: "rgba(255, 255, 255, 0.7)",
                          border: "1px solid #A5F3FC",
                          display: "flex",
                          flexDirection: "column",
                          gap: 1,
                        }}
                      >
                        <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                          <Typography variant="caption" sx={{ color: "#64748B", fontWeight: 600 }}>
                            Peer Endpoint:
                          </Typography>
                          <Box sx={{ display: "flex", alignItems: "center", gap: 0.8 }}>
                            <Typography
                              variant="caption"
                              className="mono-font"
                              sx={{ color: "#0F172A", fontWeight: 700 }}
                            >
                              {toUseIp
                                ? linkToEdit?.to.resolved_endpoint || "(Resolves domain to IP on server)"
                                : (() => {
                                    const resolved = resolvePeerEntrypoint(toNode, fromNode, fromTag);
                                    const port = fromPort || (toNode?.ip ? derivePortFromIP(toNode.ip) : 20000);
                                    if (resolved.entrypoint?.ip) {
                                      return `${resolved.entrypoint.ip}:${port}`;
                                    }
                                    if (fromTag.trim()) {
                                      return `No entrypoint matching tag "${fromTag.trim()}"`;
                                    }
                                    if (linkToEdit?.to.endpoint) {
                                      const parts = linkToEdit.to.endpoint.split(":");
                                      if (parts.length === 2 && port) {
                                        return `${parts[0]}:${port}`;
                                      }
                                      return linkToEdit.to.endpoint;
                                    }
                                    return "Dynamic / Automatic";
                                  })()}
                            </Typography>
                            {toUseIp && (
                              <Chip
                                label="IP"
                                size="small"
                                sx={{
                                  height: 16,
                                  fontSize: "0.6rem",
                                  fontWeight: 800,
                                  bgcolor: "rgba(16, 185, 129, 0.15)",
                                  color: "#059669",
                                  borderRadius: "4px",
                                }}
                              />
                            )}
                          </Box>
                        </Box>

                        <FormControlLabel
                          control={
                            <Switch
                              size="small"
                              checked={toUseIp}
                              onChange={(e) => setToUseIp(e.target.checked)}
                              color="primary"
                            />
                          }
                          label={
                            <Box>
                              <Typography
                                variant="body2"
                                sx={{ fontSize: "0.8rem", fontWeight: 600, color: "#1E293B" }}
                              >
                                Use IP (Resolve peer endpoint domain to IP)
                              </Typography>
                              <Typography
                                variant="caption"
                                sx={{ color: "#64748B", display: "block", fontSize: "0.72rem" }}
                              >
                                Resolves peer's endpoint hostname to IP in Easy42 server and uses IP in {toNode.name}'s
                                WireGuard config.
                              </Typography>
                            </Box>
                          }
                          sx={{ alignItems: "flex-start", ml: 0, mt: 0.5 }}
                        />
                      </Box>

                      <Box
                        sx={{
                          mt: 1,
                          display: "grid",
                          gridTemplateColumns: isClientLink ? "1fr" : "1fr 1fr 1fr",
                          gap: 1,
                        }}
                      >
                        <TextField
                          select
                          fullWidth
                          size="small"
                          label="Network Policy"
                          value={toPolicy}
                          onChange={(e) => setToPolicy(e.target.value)}
                          helperText={
                            isClientLink
                              ? "Firewall & NAT policy applied on this endpoint"
                              : "Firewall & BGP routing policy applied on this endpoint"
                          }
                        >
                          {networkPolicies.map((p) => (
                            <MenuItem key={p.id} value={p.id}>
                              {p.name} ({p.id}){p.is_internal ? " — Built-in" : ""}
                            </MenuItem>
                          ))}
                        </TextField>
                        {!isClientLink && (
                          <>
                            <TextField
                              select
                              fullWidth
                              size="small"
                              label="Routing Policy (Optional)"
                              value={toRoutingPolicy}
                              onChange={(e) => setToRoutingPolicy(e.target.value)}
                              helperText="Overrides policy routing policy"
                            >
                              <MenuItem value="">Policy default</MenuItem>
                              <MenuItem value="full">Full (Default) — All valid routes</MenuItem>
                              <MenuItem value="stub">Stub — Receive all, only send local</MenuItem>
                              <MenuItem value="receive_only">Receive Only — Import only</MenuItem>
                              <MenuItem value="advertise_only">Advertise Only — Export only</MenuItem>
                            </TextField>
                            <TextFieldWithCopy
                              fullWidth
                              size="small"
                              label="Link Cost (Optional)"
                              type="number"
                              value={toCost}
                              onChange={(e) => setToCost(e.target.value === "" ? "" : Number(e.target.value))}
                              placeholder="Policy default"
                              helperText="Overrides policy cost if set (non-zero)"
                            />
                          </>
                        )}
                      </Box>
                      <Box
                        sx={{
                          mt: 1,
                          display: "grid",
                          gridTemplateColumns: isClientLink ? "1fr 1fr" : "1fr 1fr 1fr 1fr",
                          gap: 1,
                        }}
                      >
                        <TextFieldWithCopy
                          fullWidth
                          size="small"
                          label="WireGuard FwMark (Optional)"
                          value={toFwmark}
                          onChange={(e) => setToFwmark(e.target.value)}
                          placeholder="Policy default"
                          helperText="Overrides policy WireGuard FwMark"
                        />
                        {!isClientLink && (
                          <>
                            <TextFieldWithCopy
                              fullWidth
                              size="small"
                              type="number"
                              label="BGP Preference (Optional)"
                              value={toPreference}
                              onChange={(e) => setToPreference(e.target.value === "" ? "" : Number(e.target.value))}
                              placeholder="Policy default"
                              helperText="Overrides policy BGP preference"
                            />
                            <TextField
                              select
                              fullWidth
                              size="small"
                              label="BGP Add-Paths (Optional)"
                              value={toAddPaths}
                              onChange={(e) => setToAddPaths(e.target.value)}
                              helperText="Overrides policy add paths"
                            >
                              <MenuItem value="">Policy default</MenuItem>
                              <MenuItem value="off">Off — Disabled</MenuItem>
                              <MenuItem value="on">On — Both rx and tx</MenuItem>
                              <MenuItem value="rx">Rx — Receive only</MenuItem>
                              <MenuItem value="tx">Tx — Transmit only</MenuItem>
                            </TextField>
                          </>
                        )}
                        <TextFieldWithCopy
                          fullWidth
                          size="small"
                          label="Netfilter Mark (Optional)"
                          value={toMark}
                          onChange={(e) => setToMark(e.target.value)}
                          placeholder="Policy default"
                          helperText="Overrides policy netfilter mark"
                        />
                      </Box>
                    </>
                  )}

                  {/* Node 2 Endpoint Note */}
                  <Box sx={{ mt: 1, p: 1, borderRadius: 1, backgroundColor: "#FFFFFF", border: "1px solid #A5F3FC" }}>
                    <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 0.8 }}>
                      <Typography
                        variant="caption"
                        sx={{ color: "#0E7490", fontWeight: 700, display: "flex", alignItems: "center", gap: 0.6 }}
                      >
                        <FileText size={13} color="#0891B2" /> {toNode.name} ENDPOINT NOTE (MARKDOWN)
                      </Typography>
                      <Box sx={{ display: "flex", gap: 0.5 }}>
                        <Button
                          size="small"
                          variant={toNoteTab === "write" ? "contained" : "text"}
                          onClick={() => setToNoteTab("write")}
                          sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                        >
                          Write
                        </Button>
                        <Button
                          size="small"
                          variant={toNoteTab === "preview" ? "contained" : "text"}
                          onClick={() => setToNoteTab("preview")}
                          sx={{ minWidth: "auto", px: 1, py: 0.2, fontSize: "0.7rem", textTransform: "none" }}
                        >
                          Preview
                        </Button>
                      </Box>
                    </Box>
                    {toNoteTab === "write" ? (
                      <TextField
                        fullWidth
                        multiline
                        minRows={2}
                        maxRows={5}
                        size="small"
                        placeholder="Arbitrary markdown note for this endpoint..."
                        value={toNote}
                        onChange={(e) => setToNote(e.target.value)}
                        disabled={submitting}
                        sx={{
                          "& .MuiInputBase-root": {
                            fontSize: "0.8rem",
                            fontFamily: "'JetBrains Mono', 'Fira Code', monospace",
                          },
                        }}
                      />
                    ) : (
                      <Box
                        sx={{
                          p: 1,
                          minHeight: 60,
                          maxHeight: 150,
                          overflowY: "auto",
                          backgroundColor: "#F8FAFC",
                          borderRadius: 1,
                          border: "1px solid #E2E8F0",
                        }}
                      >
                        <MarkdownView content={toNote} emptyText="No note written yet" />
                      </Box>
                    )}
                  </Box>
                </Box>
              </Box>
            )
          )}

          {error && (
            <Alert severity="error" sx={{ borderRadius: 2 }}>
              {error}
            </Alert>
          )}
        </DialogContent>

        <DialogActions sx={{ px: 3, py: 1, borderTop: "1px solid #E2E8F0", backgroundColor: "#F8FAFC" }}>
          <Button onClick={onClose} disabled={submitting} sx={{ color: "#64748B" }}>
            Cancel
          </Button>
          <Button
            type="submit"
            variant="contained"
            color="primary"
            disabled={submitting || !fromNodeName || !toNodeName || fromNodeName === toNodeName || isBothExternal}
            startIcon={submitting ? <CircularProgress size={16} color="inherit" /> : null}
          >
            {linkToEdit ? (submitting ? "Saving..." : "Save Changes") : submitting ? "Creating Link..." : "Create Link"}
          </Button>
        </DialogActions>
      </form>
    </Dialog>
  );
};
