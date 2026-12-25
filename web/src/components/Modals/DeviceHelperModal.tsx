import React, { useState, useEffect, useMemo, useCallback, useRef } from "react";
import { useSearchParams } from "react-router-dom";
import {
  Button,
  Box,
  Typography,
  CircularProgress,
  Alert,
  Chip,
  IconButton,
  Checkbox,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Paper,
  Tooltip,
  FormControl,
  Select,
  MenuItem,
  TextField,
  InputAdornment,
  Dialog,
  DialogTitle,
  DialogContent,
  DialogActions,
} from "@mui/material";
import {
  CheckCircle2,
  XCircle,
  Play,
  RotateCw,
  Terminal,
  Server,
  HelpCircle,
  Tag,
  CheckCheck,
  Search,
  X,
  Code2,
  Plus,
  DownloadCloud,
  Trash2,
} from "lucide-react";
import { api } from "../../api/client";
import { Node, TaskMeta, TaskStatusResult, TaskRunResult } from "../../types/api";
import { TaskSourceModal } from "./TaskSourceModal";
import { InstallTaskModal } from "./InstallTaskModal";
import { CustomTaskHelp } from "../DeviceHelper/CustomTaskHelp";
import { matchesTaskSelector } from "../../utils/taskSelector";

export const CUSTOM_TASK_HELP_ID = "+task";

interface TaskRuntimeState {
  statuses: Record<string, TaskStatusResult>;
  checkingNodes: Record<string, boolean>;
  runResults: Record<string, TaskRunResult>;
  runningNodes: Record<string, boolean>;
  activeLogNode: string | null;
  error: string | null;
  hasCheckedStatus: boolean;
}

const EMPTY_TASK_STATE: TaskRuntimeState = {
  statuses: {},
  checkingNodes: {},
  runResults: {},
  runningNodes: {},
  activeLogNode: null,
  error: null,
  hasCheckedStatus: false,
};

function makeNodeKey(taskId: string, nodeName: string): string {
  return `${taskId}\0${nodeName}`;
}

interface DeviceHelperModalProps {
  open?: boolean;
  onClose?: () => void;
  nodes: Node[];
  initialNode?: string;
  initialTaskId?: string;
}

export const DeviceHelperModal: React.FC<DeviceHelperModalProps> = ({ nodes, initialNode, initialTaskId }) => {
  const [searchParams, setSearchParams] = useSearchParams();
  const [tasks, setTasks] = useState<TaskMeta[]>([]);
  const [loadingTasks, setLoadingTasks] = useState(false);
  const initialTaskVal = searchParams.get("task") || searchParams.get("taskId") || initialTaskId || "";
  const [selectedTaskId, setSelectedTaskId] = useState<string>(initialTaskVal);
  const lastSetTaskIdRef = useRef<string>(initialTaskVal);

  // Tag filter state
  const [selectedTag, setSelectedTag] = useState<string>("All");

  // Exclude external unmanaged nodes
  const managedNodes = useMemo(() => {
    return nodes.filter((n) => !n.is_external && !n.is_client);
  }, [nodes]);

  // Unique tags across all managed nodes
  const uniqueTags = useMemo(() => {
    const set = new Set<string>();
    managedNodes.forEach((n) => {
      n.tags?.forEach((t) => {
        const trimmed = t.trim();
        if (trimmed) set.add(trimmed);
      });
    });
    return Array.from(set).sort();
  }, [managedNodes]);

  // Nodes filtered by tag
  const filteredNodes = useMemo(() => {
    if (selectedTag === "All") return managedNodes;
    return managedNodes.filter((n) => n.tags && n.tags.includes(selectedTag));
  }, [managedNodes, selectedTag]);

  // Selected node names for check / run
  const [selectedNodes, setSelectedNodes] = useState<string[]>([]);
  const lastSetNodeParamRef = useRef<string | null>(null);
  const hasInitializedNodesRef = useRef<boolean>(false);

  // Per-task execution and status state, keyed by task ID, so switching tasks
  // never leaks results, spinners, or errors between tasks.
  const [taskStates, setTaskStates] = useState<Record<string, TaskRuntimeState>>({});

  // Global error (e.g. task list load or custom task deletion failures)
  const [globalError, setGlobalError] = useState<string | null>(null);

  // Lifecycle & concurrency guards
  const isMountedRef = useRef<boolean>(true);
  const searchParamsRef = useRef(searchParams);
  searchParamsRef.current = searchParams;
  const setSearchParamsRef = useRef(setSearchParams);
  setSearchParamsRef.current = setSearchParams;
  const initialTaskIdRef = useRef(initialTaskId);
  initialTaskIdRef.current = initialTaskId;
  const loadTasksSeqRef = useRef<number>(0);
  const reqSeqRef = useRef<number>(0);
  const taskGenerationRef = useRef<Record<string, number>>({});
  const activeChecksRef = useRef<Map<string, number>>(new Map());
  const activeRunsRef = useRef<Map<string, number>>(new Map());
  const latestStatusSeqRef = useRef<Map<string, number>>(new Map());
  const latestRunSeqRef = useRef<Map<string, number>>(new Map());
  const deletingTaskRef = useRef<boolean>(false);

  useEffect(() => {
    isMountedRef.current = true;
    return () => {
      isMountedRef.current = false;
    };
  }, []);

  const updateTaskState = useCallback((taskId: string, updater: (prev: TaskRuntimeState) => TaskRuntimeState) => {
    if (!isMountedRef.current) return;
    setTaskStates((prev) => {
      const current = prev[taskId] || EMPTY_TASK_STATE;
      const next = updater(current);
      if (next === current) return prev;
      return { ...prev, [taskId]: next };
    });
  }, []);

  const invalidateTaskState = useCallback((taskId: string) => {
    taskGenerationRef.current[taskId] = (taskGenerationRef.current[taskId] || 0) + 1;
    const prefix = `${taskId}\0`;
    for (const key of Array.from(activeChecksRef.current.keys())) {
      if (key.startsWith(prefix)) activeChecksRef.current.delete(key);
    }
    for (const key of Array.from(activeRunsRef.current.keys())) {
      if (key.startsWith(prefix)) activeRunsRef.current.delete(key);
    }
    for (const key of Array.from(latestStatusSeqRef.current.keys())) {
      if (key.startsWith(prefix)) latestStatusSeqRef.current.delete(key);
    }
    for (const key of Array.from(latestRunSeqRef.current.keys())) {
      if (key.startsWith(prefix)) latestRunSeqRef.current.delete(key);
    }
    setTaskStates((prev) => {
      if (!(taskId in prev)) return prev;
      const next = { ...prev };
      delete next[taskId];
      return next;
    });
  }, []);

  // Initialize or externally sync selected nodes when initialNode or managedNodes changes
  useEffect(() => {
    const nodeParam = initialNode || "";
    const managedSet = new Set(managedNodes.map((n) => n.name));

    if (!hasInitializedNodesRef.current) {
      if (managedNodes.length === 0) {
        return;
      }
      if (initialNode) {
        const requested = Array.from(
          new Set(
            initialNode
              .split(",")
              .map((s) => s.trim())
              .filter(Boolean),
          ),
        );
        const valid = requested.filter((name) => managedSet.has(name));
        setSelectedNodes(valid);
      } else {
        setSelectedNodes([]);
      }
      lastSetNodeParamRef.current = nodeParam;
      hasInitializedNodesRef.current = true;
      return;
    }

    if (lastSetNodeParamRef.current !== nodeParam) {
      lastSetNodeParamRef.current = nodeParam;
      if (initialNode) {
        const requested = Array.from(
          new Set(
            initialNode
              .split(",")
              .map((s) => s.trim())
              .filter(Boolean),
          ),
        );
        const valid = requested.filter((name) => managedSet.has(name));
        setSelectedNodes(valid);
      } else {
        setSelectedNodes([]);
      }
      return;
    }

    // Prune any selected nodes that were removed from managedNodes
    setSelectedNodes((prev) => {
      const next = prev.filter((name) => managedSet.has(name));
      return next.length === prev.length ? prev : next;
    });
  }, [initialNode, managedNodes]);

  // Reset tag filter if the currently selected tag no longer exists
  useEffect(() => {
    if (selectedTag !== "All" && !uniqueTags.includes(selectedTag)) {
      setSelectedTag("All");
    }
  }, [selectedTag, uniqueTags]);

  // Live sync current selected nodes to the URL "node" query string via replaceState
  useEffect(() => {
    if (!hasInitializedNodesRef.current) return;

    const nextNodeParam = selectedNodes.join(",");
    lastSetNodeParamRef.current = nextNodeParam;

    setSearchParamsRef.current(
      (prev) => {
        if (nextNodeParam) {
          if (prev.get("node") === nextNodeParam) return prev;
          const next = new URLSearchParams(prev);
          next.set("node", nextNodeParam);
          return next;
        } else {
          if (!prev.has("node")) return prev;
          const next = new URLSearchParams(prev);
          next.delete("node");
          return next;
        }
      },
      { replace: true },
    );
  }, [selectedNodes]);

  const handleSelectTask = useCallback((taskId: string) => {
    setSelectedTaskId(taskId);
    lastSetTaskIdRef.current = taskId;
    setSearchParamsRef.current(
      (prev) => {
        if (taskId) {
          if (prev.has("taskId") && !prev.has("task")) {
            if (prev.get("taskId") === taskId) return prev;
            const next = new URLSearchParams(prev);
            next.set("taskId", taskId);
            return next;
          }
          if (prev.get("task") === taskId && !prev.has("taskId")) {
            return prev;
          }
          const next = new URLSearchParams(prev);
          next.set("task", taskId);
          next.delete("taskId");
          return next;
        } else {
          if (!prev.has("task") && !prev.has("taskId")) return prev;
          const next = new URLSearchParams(prev);
          next.delete("task");
          next.delete("taskId");
          return next;
        }
      },
      { replace: true },
    );
  }, []);

  // Track currently selected task in a ref so async callbacks and memoized filters
  // always observe the latest selection without stale closures.
  const selectedTaskIdRef = useRef(selectedTaskId);
  selectedTaskIdRef.current = selectedTaskId;

  // Sync selected task if URL query params change (e.g. browser back/forward or external navigation)
  useEffect(() => {
    const paramTask = searchParams.get("task") || searchParams.get("taskId") || "";
    if (paramTask) {
      if (paramTask === lastSetTaskIdRef.current) {
        return;
      }
      lastSetTaskIdRef.current = paramTask;
      if (paramTask === CUSTOM_TASK_HELP_ID || paramTask === "+task") {
        setSelectedTaskId(CUSTOM_TASK_HELP_ID);
      } else if (tasks.length === 0 || tasks.some((t) => t.id === paramTask)) {
        setSelectedTaskId(paramTask);
      } else if (tasks.length > 0) {
        handleSelectTask(tasks[0].id);
      }
    }
  }, [searchParams, tasks, handleSelectTask]);

  const loadTasks = useCallback(async () => {
    const reqId = ++loadTasksSeqRef.current;
    setLoadingTasks(true);
    setGlobalError(null);
    try {
      const data = await api.getTasks();
      if (!isMountedRef.current || reqId !== loadTasksSeqRef.current) return;

      setTasks(data);

      // Drop runtime state for any tasks that no longer exist on the server
      const validIds = new Set(data.map((t) => t.id));
      setTaskStates((prev) => {
        let changed = false;
        const next: Record<string, TaskRuntimeState> = {};
        for (const [id, st] of Object.entries(prev)) {
          if (validIds.has(id)) {
            next[id] = st;
          } else {
            changed = true;
          }
        }
        return changed ? next : prev;
      });

      const currentParams = searchParamsRef.current;
      const desiredTask =
        selectedTaskIdRef.current ||
        currentParams.get("task") ||
        currentParams.get("taskId") ||
        initialTaskIdRef.current ||
        "";

      if (desiredTask === CUSTOM_TASK_HELP_ID || desiredTask === "+task") {
        setSelectedTaskId(CUSTOM_TASK_HELP_ID);
        lastSetTaskIdRef.current = CUSTOM_TASK_HELP_ID;
        if (!currentParams.get("task") && !currentParams.get("taskId")) {
          handleSelectTask(CUSTOM_TASK_HELP_ID);
        }
      } else if (data.length > 0) {
        const matched = data.find((t) => t.id === desiredTask);
        if (matched) {
          setSelectedTaskId(matched.id);
          lastSetTaskIdRef.current = matched.id;
          if (!currentParams.get("task") && !currentParams.get("taskId")) {
            handleSelectTask(matched.id);
          }
        } else {
          const firstTaskId = data[0].id;
          setSelectedTaskId(firstTaskId);
          lastSetTaskIdRef.current = firstTaskId;
          handleSelectTask(firstTaskId);
        }
      } else {
        setSelectedTaskId("");
        lastSetTaskIdRef.current = "";
        handleSelectTask("");
      }
    } catch (err: unknown) {
      if (!isMountedRef.current || reqId !== loadTasksSeqRef.current) return;
      const e = err as Error;
      setGlobalError(e.message || "Failed to fetch helper tasks");
    } finally {
      if (isMountedRef.current && reqId === loadTasksSeqRef.current) {
        setLoadingTasks(false);
      }
    }
  }, [handleSelectTask]);

  // Load tasks on mount
  useEffect(() => {
    void loadTasks();
  }, [loadTasks]);

  const isCustomTaskHelp = selectedTaskId === CUSTOM_TASK_HELP_ID;

  const selectedTask = useMemo(() => {
    if (isCustomTaskHelp) return null;
    return tasks.find((t) => t.id === selectedTaskId) || null;
  }, [tasks, selectedTaskId, isCustomTaskHelp]);

  const currentTaskState: TaskRuntimeState = useMemo(() => {
    if (!selectedTask) return EMPTY_TASK_STATE;
    return taskStates[selectedTask.id] || EMPTY_TASK_STATE;
  }, [selectedTask, taskStates]);

  const { statuses, checkingNodes, runResults, runningNodes, activeLogNode, error, hasCheckedStatus } =
    currentTaskState;

  // Optional task selector: restricts the nodes this task can run on. A task
  // without a selector targets no device (an empty selector matches nothing;
  // {"all": "1"} targets every device).
  const activeSelector = selectedTask?.selector;
  const hasSelector = Boolean(activeSelector && Object.keys(activeSelector).length > 0);

  const selectorMatchedNodes = useMemo(() => {
    return managedNodes.filter((node) => matchesTaskSelector(node, activeSelector));
  }, [managedNodes, activeSelector]);

  const selectorMatchedSet = useMemo(() => {
    return new Set(selectorMatchedNodes.map((node) => node.name));
  }, [selectorMatchedNodes]);

  // Nodes in the current tag-filtered view that may be selected for this task.
  const selectableFilteredNodes = useMemo(() => {
    return filteredNodes.filter((node) => selectorMatchedSet.has(node.name));
  }, [filteredNodes, selectorMatchedSet]);

  // Task search filter state and View Source modal state
  const [taskFilter, setTaskFilter] = useState<string>("");
  const [sourceModalOpen, setSourceModalOpen] = useState<boolean>(false);
  const [installModalOpen, setInstallModalOpen] = useState<boolean>(false);
  const [confirmDeleteTask, setConfirmDeleteTask] = useState<string | null>(null);
  const [deletingTask, setDeletingTask] = useState<boolean>(false);

  const handleDeleteCustomTask = async (taskId: string) => {
    if (deletingTaskRef.current) return;
    deletingTaskRef.current = true;
    setDeletingTask(true);
    setGlobalError(null);
    try {
      await api.deleteCustomTask(taskId);
      if (!isMountedRef.current) return;

      invalidateTaskState(taskId);
      setConfirmDeleteTask(null);

      // Only switch away if the user is still viewing the deleted task;
      // switch BEFORE reloading tasks so loadTasks preserves the selection cleanly.
      if (selectedTaskIdRef.current === taskId) {
        setSourceModalOpen(false);
        selectedTaskIdRef.current = CUSTOM_TASK_HELP_ID;
        handleSelectTask(CUSTOM_TASK_HELP_ID);
      }

      await loadTasks();
    } catch (err: unknown) {
      if (!isMountedRef.current) return;
      const e = err as Error;
      setGlobalError(e.message || `Failed to delete task ${taskId}`);
    } finally {
      deletingTaskRef.current = false;
      if (isMountedRef.current) {
        setDeletingTask(false);
      }
    }
  };

  // Filter displayed tasks by name or description (or ID).
  // The active task at the time of typing/changing the filter is retained in the list so current selection remains visible.
  // Re-calculated ONLY when taskFilter or tasks changes.
  const filteredTasks = useMemo(() => {
    const q = taskFilter.trim().toLowerCase();
    if (!q) return tasks;
    const activeId = selectedTaskIdRef.current;
    return tasks.filter((task) => {
      if (activeId && task.id === activeId) return true;
      const title = (task.title || "").toLowerCase();
      const desc = (task.description || "").toLowerCase();
      const id = (task.id || "").toLowerCase();
      return title.includes(q) || desc.includes(q) || id.includes(q);
    });
  }, [tasks, taskFilter]);

  const builtInTasks = useMemo(() => {
    return filteredTasks.filter((t) => !t.custom);
  }, [filteredTasks]);

  const customTasks = useMemo(() => {
    return filteredTasks.filter((t) => t.custom);
  }, [filteredTasks]);

  const matchesHelpFilter = useMemo(() => {
    const q = taskFilter.trim().toLowerCase();
    if (!q) return true;
    if (selectedTaskIdRef.current === CUSTOM_TASK_HELP_ID) return true;
    return (
      "+task".includes(q) ||
      "+ task".includes(q) ||
      "custom".includes(q) ||
      "add".includes(q) ||
      "help".includes(q) ||
      "guide".includes(q) ||
      "prompt".includes(q)
    );
  }, [taskFilter]);

  // A task selector automatically deselects nodes outside the task scope.
  useEffect(() => {
    if (!selectedTask) return;
    setSelectedNodes((prev) => {
      const next = prev.filter((name) => selectorMatchedSet.has(name));
      if (next.length === prev.length) return prev;
      return next;
    });
  }, [selectedTask, selectorMatchedSet]);

  const handleSelectAll = (e: React.ChangeEvent<HTMLInputElement>) => {
    const filteredNames = new Set(selectableFilteredNodes.map((n) => n.name));
    if (e.target.checked) {
      setSelectedNodes((prev) => Array.from(new Set([...prev, ...filteredNames])));
    } else {
      setSelectedNodes((prev) => prev.filter((name) => !filteredNames.has(name)));
    }
  };

  const selectedFilteredCount = useMemo(() => {
    const selectedSet = new Set(selectedNodes);
    return selectableFilteredNodes.filter((n) => selectedSet.has(n.name)).length;
  }, [selectableFilteredNodes, selectedNodes]);

  const isAllFilteredSelected =
    selectableFilteredNodes.length > 0 && selectedFilteredCount === selectableFilteredNodes.length;
  const isSomeFilteredSelected = selectedFilteredCount > 0 && selectedFilteredCount < selectableFilteredNodes.length;

  const toggleSelectNode = (name: string) => {
    if (!selectorMatchedSet.has(name)) return;
    setSelectedNodes((prev) => (prev.includes(name) ? prev.filter((n) => n !== name) : [...prev, name]));
  };

  // Internal status check bound to an explicit taskId so results always land on
  // the originating task and stale/duplicate responses cannot clobber newer state.
  const checkStatusForTask = useCallback(
    async (taskId: string, rawTarget: string[]) => {
      const target = Array.from(new Set(rawTarget)).filter((nodeName) => {
        const key = makeNodeKey(taskId, nodeName);
        return !activeChecksRef.current.has(key) && !activeRunsRef.current.has(key);
      });
      if (target.length === 0) return;

      const taskGen = taskGenerationRef.current[taskId] || 0;
      const reqId = ++reqSeqRef.current;

      target.forEach((nodeName) => {
        const key = makeNodeKey(taskId, nodeName);
        activeChecksRef.current.set(key, reqId);
        latestStatusSeqRef.current.set(key, reqId);
      });

      updateTaskState(taskId, (prev) => {
        const nextChecking = { ...prev.checkingNodes };
        target.forEach((nodeName) => {
          nextChecking[nodeName] = true;
        });
        return {
          ...prev,
          checkingNodes: nextChecking,
          error: null,
        };
      });

      try {
        const res = await api.checkTaskStatus(taskId, target);
        if (!isMountedRef.current || (taskGenerationRef.current[taskId] || 0) !== taskGen) return;

        const entries = Object.entries(res || {});
        const accepted: Record<string, TaskStatusResult> = {};
        for (const [nodeName, statusResult] of entries) {
          const key = makeNodeKey(taskId, nodeName);
          const latestSeq = latestStatusSeqRef.current.get(key);
          if (latestSeq === undefined || latestSeq === reqId) {
            accepted[nodeName] = statusResult;
          }
        }

        if (Object.keys(accepted).length > 0) {
          updateTaskState(taskId, (prev) => ({
            ...prev,
            statuses: { ...prev.statuses, ...accepted },
            hasCheckedStatus: true,
          }));
        }
      } catch (err: unknown) {
        if (!isMountedRef.current || (taskGenerationRef.current[taskId] || 0) !== taskGen) return;
        const e = err as Error;
        updateTaskState(taskId, (prev) => ({
          ...prev,
          error: e.message || "Status check failed",
        }));
      } finally {
        target.forEach((nodeName) => {
          const key = makeNodeKey(taskId, nodeName);
          if (activeChecksRef.current.get(key) === reqId) {
            activeChecksRef.current.delete(key);
          }
        });

        if (isMountedRef.current && (taskGenerationRef.current[taskId] || 0) === taskGen) {
          updateTaskState(taskId, (prev) => {
            const nextChecking = { ...prev.checkingNodes };
            let changed = false;
            target.forEach((nodeName) => {
              const key = makeNodeKey(taskId, nodeName);
              if (!activeChecksRef.current.has(key) && nodeName in nextChecking) {
                delete nextChecking[nodeName];
                changed = true;
              }
            });
            return changed ? { ...prev, checkingNodes: nextChecking } : prev;
          });
        }
      }
    },
    [updateTaskState],
  );

  // Run status check on selected nodes (or specific node)
  const handleCheckStatus = async (targetNodes?: string[]) => {
    if (!selectedTask) return;
    const target = (targetNodes || selectedNodes).filter((name) => selectorMatchedSet.has(name));
    if (target.length === 0) return;
    await checkStatusForTask(selectedTask.id, target);
  };

  // Run task on selected nodes (or specific node)
  const handleRunTask = async (targetNodes?: string[]) => {
    if (!selectedTask) return;
    const taskId = selectedTask.id;
    const target = Array.from(
      new Set((targetNodes || selectedNodes).filter((name) => selectorMatchedSet.has(name))),
    ).filter((nodeName) => {
      const key = makeNodeKey(taskId, nodeName);
      return !activeRunsRef.current.has(key) && !activeChecksRef.current.has(key);
    });
    if (target.length === 0) return;

    const taskGen = taskGenerationRef.current[taskId] || 0;
    const reqId = ++reqSeqRef.current;

    target.forEach((nodeName) => {
      const key = makeNodeKey(taskId, nodeName);
      activeRunsRef.current.set(key, reqId);
      latestRunSeqRef.current.set(key, reqId);
    });

    updateTaskState(taskId, (prev) => {
      const nextRunning = { ...prev.runningNodes };
      target.forEach((nodeName) => {
        nextRunning[nodeName] = true;
      });
      return {
        ...prev,
        runningNodes: nextRunning,
        error: null,
      };
    });

    let shouldRecheck = false;
    try {
      const res = await api.runTask(taskId, target);
      if (!isMountedRef.current || (taskGenerationRef.current[taskId] || 0) !== taskGen) return;

      const entries = Object.entries(res || {});
      const accepted: Record<string, TaskRunResult> = {};
      for (const [nodeName, runResult] of entries) {
        const key = makeNodeKey(taskId, nodeName);
        const latestSeq = latestRunSeqRef.current.get(key);
        if (latestSeq === undefined || latestSeq === reqId) {
          accepted[nodeName] = runResult;
        }
      }

      if (Object.keys(accepted).length > 0) {
        updateTaskState(taskId, (prev) => {
          const nextRunResults = { ...prev.runResults, ...accepted };
          const nextActiveLog = target.find((n) => n in accepted) || Object.keys(accepted)[0] || prev.activeLogNode;
          return {
            ...prev,
            runResults: nextRunResults,
            activeLogNode: nextActiveLog,
          };
        });
      }

      shouldRecheck = true;
    } catch (err: unknown) {
      if (!isMountedRef.current || (taskGenerationRef.current[taskId] || 0) !== taskGen) return;
      const e = err as Error;
      updateTaskState(taskId, (prev) => ({
        ...prev,
        error: e.message || "Task execution failed",
      }));
    } finally {
      target.forEach((nodeName) => {
        const key = makeNodeKey(taskId, nodeName);
        if (activeRunsRef.current.get(key) === reqId) {
          activeRunsRef.current.delete(key);
        }
      });

      if (isMountedRef.current && (taskGenerationRef.current[taskId] || 0) === taskGen) {
        updateTaskState(taskId, (prev) => {
          const nextRunning = { ...prev.runningNodes };
          let changed = false;
          target.forEach((nodeName) => {
            const key = makeNodeKey(taskId, nodeName);
            if (!activeRunsRef.current.has(key) && nodeName in nextRunning) {
              delete nextRunning[nodeName];
              changed = true;
            }
          });
          return changed ? { ...prev, runningNodes: nextRunning } : prev;
        });

        // Automatically re-check status for the exact task that ran, after releasing
        // the running lock so the UI transitions cleanly from Running -> Checking.
        if (shouldRecheck) {
          void checkStatusForTask(taskId, target);
        }
      }
    }
  };

  const isAnyChecking = Object.values(checkingNodes).some(Boolean);
  const isAnyRunning = Object.values(runningNodes).some(Boolean);

  const canAutoSelect = hasCheckedStatus && Object.keys(statuses).length > 0 && !isAnyChecking && !isAnyRunning;

  const needsExecutionCount = useMemo(() => {
    const targetPool = selectedTag === "All" ? managedNodes : filteredNodes;
    return targetPool.filter((n) => selectorMatchedSet.has(n.name) && statuses[n.name]?.status === "ready").length;
  }, [selectedTag, managedNodes, filteredNodes, selectorMatchedSet, statuses]);

  // Auto-select nodes whose status is "ready" ("Needs Execution") and unselect other nodes
  const handleAutoSelect = () => {
    const targetPool = selectedTag === "All" ? managedNodes : filteredNodes;
    const readyNodeNames = targetPool
      .filter((n) => selectorMatchedSet.has(n.name) && statuses[n.name]?.status === "ready")
      .map((n) => n.name);
    setSelectedNodes(readyNodeNames);
  };

  const renderStatusBadge = (nodeName: string) => {
    if (runningNodes[nodeName]) {
      return (
        <Chip
          size="small"
          icon={<CircularProgress size={12} color="inherit" />}
          label="Running..."
          color="primary"
          variant="outlined"
        />
      );
    }

    if (checkingNodes[nodeName]) {
      return (
        <Chip
          size="small"
          icon={<CircularProgress size={12} color="inherit" />}
          label="Checking..."
          variant="outlined"
        />
      );
    }

    const st = statuses[nodeName];
    if (!st) {
      return (
        <Chip
          size="small"
          label="Not Checked"
          variant="outlined"
          sx={{ color: "text.disabled", borderColor: "divider" }}
        />
      );
    }

    switch (st.status) {
      case "done":
        return (
          <Chip
            size="small"
            icon={<CheckCircle2 size={13} />}
            label="Already Configured"
            color="success"
            sx={{ fontWeight: 600 }}
          />
        );
      case "ready":
        return (
          <Chip
            size="small"
            icon={<RotateCw size={13} />}
            label="Needs Execution"
            color="info"
            sx={{ fontWeight: 600 }}
          />
        );
      case "incompatible":
        return (
          <Chip
            size="small"
            icon={<HelpCircle size={13} />}
            label="Not Applicable"
            sx={{ bgcolor: "action.disabledBackground", color: "text.secondary" }}
          />
        );
      case "error":
      default:
        return (
          <Chip size="small" icon={<XCircle size={13} />} label="Check Failed" color="error" sx={{ fontWeight: 600 }} />
        );
    }
  };

  return (
    <Box
      sx={{
        p: 1,
        height: { xs: "auto", md: "100%" },
        minHeight: { xs: "auto", md: 0 },
        flexShrink: { xs: 0, md: 1 },
        overflow: { xs: "visible", md: "hidden" },
        display: "flex",
        flexDirection: "column",
      }}
    >
      {/* Main Content Area */}
      <Paper
        elevation={0}
        sx={{
          flex: { xs: "none", md: 1 },
          minHeight: { xs: "auto", md: 0 },
          borderRadius: 1,
          border: "1px solid #E2E8F0",
          bgcolor: "#FFFFFF",
          overflow: { xs: "visible", md: "hidden" },
          display: "flex",
          flexDirection: { xs: "column-reverse", md: "row" },
        }}
      >
        {/* Left Sidebar: Task List */}
        <Box
          sx={{
            width: { xs: "100%", md: 300 },
            borderRight: { xs: 0, md: 1 },
            borderTop: { xs: 1, md: 0 },
            borderColor: "divider",
            display: "flex",
            flexDirection: "column",
            bgcolor: "background.default",
            flexShrink: 0,
            minHeight: { xs: "auto", md: 0 },
            overflowY: { xs: "visible", md: "auto" },
          }}
        >
          <Box
            sx={{
              p: 1,
              borderBottom: 1,
              borderColor: "divider",
            }}
          >
            <Box
              sx={{
                display: "flex",
                alignItems: "center",
                justifyContent: "space-between",
                mb: 1,
              }}
            >
              <Box
                sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap", flex: 1, minWidth: 0, mr: 1 }}
              >
                <Typography
                  variant="subtitle2"
                  sx={{
                    fontWeight: 700,
                    textTransform: "uppercase",
                    letterSpacing: 0.5,
                    color: "text.secondary",
                    fontSize: "0.75rem",
                    whiteSpace: "nowrap",
                  }}
                >
                  Tasks
                </Typography>
                {taskFilter.trim() && (
                  <Chip
                    size="small"
                    label={`${filteredTasks.length}/${tasks.length}`}
                    sx={{ height: 18, fontSize: "0.65rem", fontWeight: 600 }}
                  />
                )}
              </Box>

              <Box sx={{ display: "flex", alignItems: "center", gap: 0.5, flexShrink: 0 }}>
                <Button
                  size="small"
                  variant="text"
                  onClick={() => setInstallModalOpen(true)}
                  startIcon={<DownloadCloud size={13} />}
                  sx={{
                    fontSize: "0.72rem",
                    py: 0.25,
                    px: 0.75,
                    textTransform: "none",
                    fontWeight: 600,
                  }}
                >
                  Install
                </Button>
              </Box>
            </Box>

            {/* Filter Search Input */}
            <Box>
              <TextField
                size="small"
                fullWidth
                placeholder="Filter tasks..."
                value={taskFilter}
                onChange={(e) => setTaskFilter(e.target.value)}
                slotProps={{ input: {
                  startAdornment: (
                    <InputAdornment position="start" sx={{ color: "text.secondary", mr: 0.5 }}>
                      <Search size={14} />
                    </InputAdornment>
                  ),
                  endAdornment: taskFilter ? (
                    <InputAdornment position="end">
                      <IconButton
                        size="small"
                        onClick={() => setTaskFilter("")}
                        sx={{ p: 0.25, color: "text.secondary" }}
                      >
                        <X size={12} />
                      </IconButton>
                    </InputAdornment>
                  ) : null,
                  sx: {
                    height: 32,
                    fontSize: "0.8rem",
                    bgcolor: "background.paper",
                    borderRadius: 1,
                    "& .MuiOutlinedInput-input": {
                      py: 0.5,
                      px: 0.5,
                    },
                  },
                } }}
              />
            </Box>
          </Box>

          <Box sx={{ p: 1 }}>
            {loadingTasks ? (
              <Box sx={{ display: "flex", justifyContent: "center", p: 4 }}>
                <CircularProgress size={24} />
              </Box>
            ) : tasks.length === 0 && !matchesHelpFilter ? (
              <Typography variant="body2" color="text.secondary" sx={{ p: 1, textAlign: "center" }}>
                No tasks available
              </Typography>
            ) : filteredTasks.length === 0 && !matchesHelpFilter ? (
              <Typography variant="body2" color="text.secondary" sx={{ p: 1, textAlign: "center" }}>
                No tasks match "{taskFilter}"
              </Typography>
            ) : (
              <>
                {/* Built-in Tasks Section */}
                <Box sx={{ mb: 1 }}>
                  <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", px: 0.5, mb: 1 }}>
                    <Typography
                      variant="caption"
                      sx={{
                        fontWeight: 700,
                        textTransform: "uppercase",
                        letterSpacing: 0.5,
                        color: "text.secondary",
                        fontSize: "0.68rem",
                      }}
                    >
                      Built-in Tasks ({builtInTasks.length})
                    </Typography>
                  </Box>
                  {builtInTasks.length === 0 ? (
                    <Typography variant="caption" sx={{ color: "text.disabled", px: 1, display: "block" }}>
                      No matching built-in tasks
                    </Typography>
                  ) : (
                    builtInTasks.map((task) => {
                      const isSelected = !isCustomTaskHelp && selectedTask?.id === task.id;
                      const tState = taskStates[task.id];
                      const isTaskBusy =
                        Boolean(tState) &&
                        (Object.values(tState.runningNodes).some(Boolean) ||
                          Object.values(tState.checkingNodes).some(Boolean));
                      return (
                        <Box
                          key={task.id}
                          onClick={() => {
                            handleSelectTask(task.id);
                          }}
                          sx={{
                            p: 1,
                            mb: 1,
                            borderRadius: 1,
                            cursor: "pointer",
                            border: 1,
                            borderColor: isSelected ? "primary.main" : "divider",
                            bgcolor: isSelected ? "action.selected" : "background.paper",
                            transition: "all 0.15s ease",
                            "&:hover": {
                              borderColor: "primary.light",
                              bgcolor: "action.hover",
                            },
                          }}
                        >
                          <Box
                            sx={{
                              display: "flex",
                              alignItems: "center",
                              justifyContent: "space-between",
                              mb: 0.5,
                              gap: 0.5,
                            }}
                          >
                            <Box sx={{ display: "flex", alignItems: "center", gap: 0.75, minWidth: 0 }}>
                              {isTaskBusy && <CircularProgress size={11} sx={{ flexShrink: 0 }} />}
                              <Typography variant="subtitle2" sx={{ fontWeight: isSelected ? 700 : 600 }}>
                                {task.title}
                              </Typography>
                            </Box>
                            <Chip size="small" label={task.category} sx={{ fontSize: "0.65rem", height: 18 }} />
                          </Box>
                          <Typography
                            variant="caption"
                            color="text.secondary"
                            sx={{
                              display: "-webkit-box",
                              WebkitLineClamp: 2,
                              WebkitBoxOrient: "vertical",
                              overflow: "hidden",
                              lineHeight: 1.3,
                            }}
                          >
                            {task.description}
                          </Typography>
                        </Box>
                      );
                    })
                  )}
                </Box>

                {/* Custom Tasks Section */}
                <Box sx={{ mt: 1 }}>
                  <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", px: 0.5, mb: 1 }}>
                    <Typography
                      variant="caption"
                      sx={{
                        fontWeight: 700,
                        textTransform: "uppercase",
                        letterSpacing: 0.5,
                        color: "text.secondary",
                        fontSize: "0.68rem",
                      }}
                    >
                      Custom Tasks ({customTasks.length})
                    </Typography>
                    <Box sx={{ display: "flex", alignItems: "center", gap: 0.75 }}>
                      <Button
                        size="small"
                        variant="text"
                        onClick={() => setInstallModalOpen(true)}
                        startIcon={<DownloadCloud size={13} />}
                        sx={{
                          fontSize: "0.68rem",
                          fontWeight: 700,
                          textTransform: "none",
                          py: 0.2,
                          px: 0.75,
                          height: 22,
                          color: "primary.main",
                          bgcolor: "rgba(79, 70, 229, 0.08)",
                          "&:hover": { bgcolor: "rgba(79, 70, 229, 0.16)" },
                        }}
                      >
                        Install Task
                      </Button>
                    </Box>
                  </Box>

                  {customTasks.map((task) => {
                    const isSelected = !isCustomTaskHelp && selectedTask?.id === task.id;
                    const tState = taskStates[task.id];
                    const isTaskBusy =
                      Boolean(tState) &&
                      (Object.values(tState.runningNodes).some(Boolean) ||
                        Object.values(tState.checkingNodes).some(Boolean));
                    return (
                      <Box
                        key={task.id}
                        onClick={() => {
                          handleSelectTask(task.id);
                        }}
                        sx={{
                          p: 1,
                          mb: 1,
                          borderRadius: 1,
                          cursor: "pointer",
                          border: 1,
                          borderColor: isSelected ? "primary.main" : "divider",
                          bgcolor: isSelected ? "action.selected" : "background.paper",
                          transition: "all 0.15s ease",
                          "&:hover": {
                            borderColor: "primary.light",
                            bgcolor: "action.hover",
                          },
                        }}
                      >
                        <Box
                          sx={{
                            display: "flex",
                            alignItems: "center",
                            justifyContent: "space-between",
                            mb: 0.5,
                            gap: 0.5,
                          }}
                        >
                          <Box sx={{ display: "flex", alignItems: "center", gap: 0.75, minWidth: 0 }}>
                            {isTaskBusy && <CircularProgress size={11} sx={{ flexShrink: 0 }} />}
                            <Typography
                              variant="subtitle2"
                              sx={{ fontWeight: isSelected ? 700 : 600, color: "#1e1b4b" }}
                            >
                              {task.title}
                            </Typography>
                          </Box>
                          <Chip
                            size="small"
                            label={task.category || "Custom"}
                            sx={{
                              fontSize: "0.65rem",
                              height: 18,
                              bgcolor: "rgba(124, 58, 237, 0.1)",
                              color: "#7c3aed",
                            }}
                          />
                        </Box>
                        <Typography
                          variant="caption"
                          color="text.secondary"
                          sx={{
                            display: "-webkit-box",
                            WebkitLineClamp: 2,
                            WebkitBoxOrient: "vertical",
                            overflow: "hidden",
                            lineHeight: 1.3,
                          }}
                        >
                          {task.description}
                        </Typography>
                      </Box>
                    );
                  })}

                  {/* Placeholder "+ task" Help Item */}
                  {matchesHelpFilter && (
                    <Box
                      onClick={() => {
                        handleSelectTask(CUSTOM_TASK_HELP_ID);
                      }}
                      sx={{
                        p: 1,
                        mb: 1,
                        borderRadius: 1,
                        cursor: "pointer",
                        border: "1.5px dashed",
                        borderColor: isCustomTaskHelp ? "primary.main" : "#cbd5e1",
                        bgcolor: isCustomTaskHelp ? "action.selected" : "background.paper",
                        transition: "all 0.15s ease",
                        "&:hover": {
                          borderColor: "primary.main",
                          bgcolor: "rgba(79, 70, 229, 0.04)",
                        },
                      }}
                    >
                      <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 0.5 }}>
                        <Box sx={{ display: "flex", alignItems: "center", gap: 0.75 }}>
                          <Plus size={15} color="#4f46e5" />
                          <Typography
                            variant="subtitle2"
                            sx={{ fontWeight: isCustomTaskHelp ? 800 : 700, color: "primary.main" }}
                          >
                            + Task
                          </Typography>
                        </Box>
                        <Chip
                          size="small"
                          label="Help & Guide"
                          color="primary"
                          variant="outlined"
                          sx={{ fontSize: "0.62rem", height: 18, fontWeight: 700 }}
                        />
                      </Box>
                      <Typography
                        variant="caption"
                        color="text.secondary"
                        sx={{
                          display: "block",
                          lineHeight: 1.3,
                        }}
                      >
                        How to write &amp; add custom tasks &amp; AI prompt generator
                      </Typography>
                    </Box>
                  )}
                </Box>
              </>
            )}
          </Box>
        </Box>

        {/* Right Main Area: Task Details, Node Selection & Status Matrix */}
        <Box
          sx={{
            flex: { xs: "none", md: 1 },
            display: "flex",
            flexDirection: "column",
            overflowY: { xs: "visible", md: "auto" },
            minHeight: { xs: "auto", md: 0 },
          }}
        >
          {globalError && (
            <Alert severity="error" sx={{ m: 1, mb: 0 }} onClose={() => setGlobalError(null)}>
              {globalError}
            </Alert>
          )}
          {isCustomTaskHelp ? (
            <CustomTaskHelp
              onRefreshTasks={loadTasks}
              isRefreshing={loadingTasks}
              onOpenInstallModal={() => setInstallModalOpen(true)}
            />
          ) : selectedTask ? (
            <Box
              sx={{
                display: "flex",
                flexDirection: "column",
                p: 1,
              }}
            >
              {/* Task Header */}
              <Box
                sx={{ mb: 1, p: 1, borderRadius: 1, bgcolor: "background.default", border: 1, borderColor: "divider" }}
              >
                <Box
                  sx={{
                    display: "flex",
                    flexDirection: { xs: "column", sm: "row" },
                    alignItems: { xs: "flex-start", sm: "center" },
                    justifyContent: "space-between",
                    gap: 1,
                    mb: 1,
                  }}
                >
                  <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
                    <Typography variant="h6" sx={{ fontWeight: 700, fontSize: { xs: "1.1rem", sm: "1.25rem" } }}>
                      {selectedTask.title}
                    </Typography>
                    <Chip size="small" label={selectedTask.category} color="primary" variant="outlined" />
                    {selectedTask.custom && (
                      <Chip
                        size="small"
                        label="Custom Task"
                        sx={{
                          fontWeight: 700,
                          fontSize: "0.68rem",
                          bgcolor: "rgba(124, 58, 237, 0.1)",
                          color: "#7c3aed",
                          border: "1px solid rgba(124, 58, 237, 0.25)",
                        }}
                      />
                    )}
                  </Box>
                  <Box
                    sx={{ display: "flex", alignItems: "center", gap: 1, alignSelf: { xs: "flex-end", sm: "center" } }}
                  >
                    {selectedTask.custom && (
                      <Button
                        size="small"
                        variant="outlined"
                        color="error"
                        startIcon={<Trash2 size={14} />}
                        onClick={() => setConfirmDeleteTask(selectedTask.id)}
                        sx={{
                          textTransform: "none",
                          fontWeight: 600,
                          fontSize: "0.78rem",
                          bgcolor: "background.paper",
                        }}
                      >
                        Delete Task
                      </Button>
                    )}
                    <Button
                      size="small"
                      variant="outlined"
                      startIcon={<Code2 size={14} />}
                      onClick={() => setSourceModalOpen(true)}
                      sx={{
                        textTransform: "none",
                        fontWeight: 600,
                        fontSize: "0.78rem",
                        bgcolor: "background.paper",
                      }}
                    >
                      View Source
                    </Button>
                  </Box>
                </Box>
                <Typography variant="body2" color="text.secondary">
                  {selectedTask.description}
                </Typography>
                {hasSelector ? (
                  <Box sx={{ display: "flex", alignItems: "center", gap: 0.75, mt: 1, flexWrap: "wrap" }}>
                    <Chip
                      size="small"
                      label="Task Selector"
                      sx={{
                        height: 20,
                        fontSize: "0.68rem",
                        fontWeight: 700,
                        bgcolor: "rgba(79, 70, 229, 0.1)",
                        color: "primary.main",
                      }}
                    />
                    <Typography variant="caption" sx={{ color: "text.secondary" }}>
                      Only {selectorMatchedNodes.length} of {managedNodes.length} managed device(s) match this
                      task&apos;s selector. Other devices are disabled.
                    </Typography>
                  </Box>
                ) : (
                  <Box sx={{ display: "flex", alignItems: "center", gap: 0.75, mt: 1 }}>
                    <Chip
                      size="small"
                      label="No Target"
                      sx={{ height: 20, fontSize: "0.68rem", fontWeight: 700, bgcolor: "#F1F5F9", color: "#64748B" }}
                    />
                    <Typography variant="caption" sx={{ color: "text.secondary" }}>
                      This task has no selector, so it cannot run on any device.
                    </Typography>
                  </Box>
                )}
              </Box>

              {error && (
                <Alert
                  severity="error"
                  sx={{ mb: 1 }}
                  onClose={() => updateTaskState(selectedTask.id, (prev) => ({ ...prev, error: null }))}
                >
                  {error}
                </Alert>
              )}

              {/* Action Toolbar */}
              <Box
                sx={{
                  display: "flex",
                  flexDirection: { xs: "column", sm: "row" },
                  alignItems: { xs: "stretch", sm: "center" },
                  justifyContent: "space-between",
                  gap: 1,
                  mb: 1,
                }}
              >
                <Box
                  sx={{
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "space-between",
                    gap: 1,
                    flexWrap: "wrap",
                  }}
                >
                  <Typography variant="subtitle2" sx={{ fontWeight: 700, fontSize: { xs: "0.8rem", sm: "0.875rem" } }}>
                    Target Devices ({selectedNodes.length} / {selectorMatchedNodes.length} selected)
                  </Typography>

                  {/* Tag Filter Selector */}
                  {uniqueTags.length > 0 && (
                    <FormControl size="small">
                      <Select
                        value={selectedTag}
                        onChange={(e) => setSelectedTag(e.target.value)}
                        displayEmpty
                        startAdornment={
                          <Box
                            sx={{
                              display: "flex",
                              alignItems: "center",
                              mr: 0.75,
                              color: selectedTag === "All" ? "text.secondary" : "primary.main",
                            }}
                          >
                            <Tag size={13} />
                          </Box>
                        }
                        sx={{
                          height: 28,
                          fontSize: "0.75rem",
                          fontWeight: 600,
                          borderRadius: 1,
                          backgroundColor: selectedTag === "All" ? "background.paper" : "rgba(79, 70, 229, 0.08)",
                          color: selectedTag === "All" ? "text.primary" : "primary.main",
                          "& .MuiSelect-select": { py: 0.3, pr: 3, pl: 0.5 },
                          "& .MuiOutlinedInput-notchedOutline": {
                            borderColor: selectedTag === "All" ? "divider" : "primary.light",
                          },
                          "&:hover .MuiOutlinedInput-notchedOutline": {
                            borderColor: "primary.main",
                          },
                        }}
                      >
                        <MenuItem value="All" sx={{ fontSize: "0.8rem", fontWeight: 600 }}>
                          Tag: All ({managedNodes.length})
                        </MenuItem>
                        {uniqueTags.map((tag) => {
                          const count = managedNodes.filter((n) => n.tags && n.tags.includes(tag)).length;
                          return (
                            <MenuItem key={tag} value={tag} sx={{ fontSize: "0.8rem", fontWeight: 600 }}>
                              #{tag} ({count})
                            </MenuItem>
                          );
                        })}
                      </Select>
                    </FormControl>
                  )}
                </Box>

                <Box
                  sx={{
                    display: "flex",
                    alignItems: "center",
                    gap: 1,
                    flexWrap: "wrap",
                    width: { xs: "100%", sm: "auto" },
                  }}
                >
                  <Button
                    size="small"
                    variant="outlined"
                    startIcon={isAnyChecking ? <CircularProgress size={14} /> : <RotateCw size={14} />}
                    disabled={isAnyChecking || isAnyRunning || selectedNodes.length === 0}
                    onClick={() => handleCheckStatus()}
                    sx={{ flex: { xs: "1 1 45%", sm: "none" }, whiteSpace: "nowrap" }}
                  >
                    Check Status
                  </Button>
                  <Tooltip
                    title={
                      !hasCheckedStatus
                        ? "Click 'Check Status' first to fetch task status"
                        : `Auto-select ${needsExecutionCount} device(s) needing execution`
                    }
                  >
                    <span style={{ display: "inline-flex", flex: 1 }}>
                      <Button
                        size="small"
                        variant="outlined"
                        fullWidth
                        startIcon={<CheckCheck size={14} />}
                        disabled={!canAutoSelect}
                        onClick={handleAutoSelect}
                        sx={{ whiteSpace: "nowrap" }}
                      >
                        Auto Select
                      </Button>
                    </span>
                  </Tooltip>
                  <Button
                    size="small"
                    variant="contained"
                    color="primary"
                    startIcon={isAnyRunning ? <CircularProgress size={14} color="inherit" /> : <Play size={14} />}
                    disabled={isAnyChecking || isAnyRunning || selectedNodes.length === 0}
                    onClick={() => handleRunTask()}
                    sx={{
                      fontWeight: 700,
                      flex: { xs: "1 1 100%", sm: "none" },
                      whiteSpace: "nowrap",
                    }}
                  >
                    Execute Task ({selectedNodes.length})
                  </Button>
                </Box>
              </Box>

              {/* Node Table */}
              <TableContainer
                component={Paper}
                variant="outlined"
                sx={{
                  overflowX: "auto",
                  mb: 1,
                }}
              >
                <Table size="small" stickyHeader sx={{ minWidth: 480 }}>
                  <TableHead>
                    <TableRow>
                      <TableCell padding="checkbox">
                        <Checkbox
                          size="small"
                          checked={isAllFilteredSelected}
                          indeterminate={isSomeFilteredSelected}
                          onChange={handleSelectAll}
                          disabled={selectableFilteredNodes.length === 0}
                        />
                      </TableCell>
                      <TableCell sx={{ fontWeight: 700 }}>Device</TableCell>
                      <TableCell sx={{ fontWeight: 700 }}>Host / IP</TableCell>
                      <TableCell sx={{ fontWeight: 700 }}>Status</TableCell>
                      <TableCell sx={{ fontWeight: 700 }}>Details</TableCell>
                      <TableCell align="right" sx={{ fontWeight: 700 }}>
                        Action
                      </TableCell>
                    </TableRow>
                  </TableHead>
                  <TableBody>
                    {filteredNodes.length === 0 && (
                      <TableRow>
                        <TableCell colSpan={6} sx={{ textAlign: "center", py: 4, color: "text.secondary" }}>
                          No devices match tag #{selectedTag}
                        </TableCell>
                      </TableRow>
                    )}
                    {filteredNodes.map((node) => {
                      const isSelected = selectedNodes.includes(node.name);
                      const isEligible = selectorMatchedSet.has(node.name);
                      const st = statuses[node.name];
                      const isChecking = checkingNodes[node.name];
                      const isRunning = runningNodes[node.name];

                      return (
                        <TableRow
                          key={node.name}
                          hover
                          selected={isSelected}
                          sx={{
                            "&:last-child td, &:last-child th": { border: 0 },
                            opacity: isEligible ? 1 : 0.5,
                          }}
                        >
                          <TableCell padding="checkbox">
                            <Tooltip
                              title={
                                isEligible ? "" : "This device does not match the task selector and cannot be selected"
                              }
                            >
                              <span>
                                <Checkbox
                                  size="small"
                                  checked={isEligible && isSelected}
                                  disabled={!isEligible}
                                  onChange={() => toggleSelectNode(node.name)}
                                />
                              </span>
                            </Tooltip>
                          </TableCell>
                          <TableCell>
                            <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                              <Server size={14} />
                              <Typography variant="body2" sx={{ fontWeight: 600 }}>
                                {node.name}
                              </Typography>
                              {node.tags &&
                                node.tags.map((t) => (
                                  <Chip key={t} size="small" label={t} sx={{ height: 16, fontSize: "0.65rem" }} />
                                ))}
                            </Box>
                          </TableCell>
                          <TableCell>
                            <Typography variant="caption" sx={{ fontFamily: "monospace" }}>
                              {node.host || node.ip}
                            </Typography>
                          </TableCell>
                          <TableCell>{renderStatusBadge(node.name)}</TableCell>
                          <TableCell>
                            <Typography
                              variant="caption"
                              color={st?.status === "error" ? "error.main" : "text.secondary"}
                              sx={{
                                display: "block",
                                maxWidth: 280,
                                whiteSpace: "nowrap",
                                overflow: "hidden",
                                textOverflow: "ellipsis",
                              }}
                              title={st?.message}
                            >
                              {st?.message || "—"}
                            </Typography>
                          </TableCell>
                          <TableCell align="right">
                            <Box sx={{ display: "flex", justifyContent: "flex-end", gap: 0.5 }}>
                              <Tooltip title="Check Status on this node">
                                <span>
                                  <IconButton
                                    size="small"
                                    disabled={isChecking || isRunning || !isEligible}
                                    onClick={() => handleCheckStatus([node.name])}
                                  >
                                    <RotateCw size={14} />
                                  </IconButton>
                                </span>
                              </Tooltip>
                              <Tooltip title="Execute Task on this node">
                                <span>
                                  <IconButton
                                    size="small"
                                    color="primary"
                                    disabled={isChecking || isRunning || !isEligible}
                                    onClick={() => handleRunTask([node.name])}
                                  >
                                    <Play size={14} />
                                  </IconButton>
                                </span>
                              </Tooltip>
                            </Box>
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              </TableContainer>

              {/* Terminal Logs Output (Collapsible if execution results exist) */}
              {Object.keys(runResults).length > 0 && (
                <Box
                  sx={{
                    borderRadius: 1,
                    border: 1,
                    borderColor: "divider",
                    bgcolor: "#0f172a",
                    color: "#f8fafc",
                    p: 1,
                    maxHeight: 220,
                    display: "flex",
                    flexDirection: "column",
                    mb: { xs: 2, md: 0 },
                  }}
                >
                  <Box
                    sx={{
                      display: "flex",
                      flexDirection: { xs: "column", sm: "row" },
                      alignItems: { xs: "flex-start", sm: "center" },
                      justifyContent: "space-between",
                      gap: 1,
                      mb: 1,
                    }}
                  >
                    <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                      <Terminal size={16} />
                      <Typography variant="subtitle2" sx={{ fontWeight: 700, fontFamily: "monospace" }}>
                        Execution Output
                      </Typography>
                    </Box>
                    <Box sx={{ display: "flex", gap: 0.5, flexWrap: "wrap" }}>
                      {Object.keys(runResults).map((n) => {
                        const r = runResults[n];
                        return (
                          <Chip
                            key={n}
                            size="small"
                            label={n}
                            icon={
                              r.success ? (
                                <CheckCircle2 size={12} color="#4ade80" />
                              ) : (
                                <XCircle size={12} color="#f87171" />
                              )
                            }
                            onClick={() => updateTaskState(selectedTask.id, (prev) => ({ ...prev, activeLogNode: n }))}
                            sx={{
                              bgcolor:
                                (activeLogNode && runResults[activeLogNode]
                                  ? activeLogNode
                                  : Object.keys(runResults)[0]) === n
                                  ? "#334155"
                                  : "#1e293b",
                              color: "#f8fafc",
                              cursor: "pointer",
                              border:
                                (activeLogNode && runResults[activeLogNode]
                                  ? activeLogNode
                                  : Object.keys(runResults)[0]) === n
                                  ? "1px solid #38bdf8"
                                  : "none",
                              fontSize: "0.75rem",
                              height: 22,
                            }}
                          />
                        );
                      })}
                    </Box>
                  </Box>

                  <Box
                    sx={{
                      flex: 1,
                      overflowY: "auto",
                      bgcolor: "#020617",
                      p: 1,
                      borderRadius: 1,
                      fontFamily: "monospace",
                      fontSize: "0.8rem",
                      whiteSpace: "pre-wrap",
                      wordBreak: "break-all",
                    }}
                  >
                    {(() => {
                      const displayedLogNode =
                        activeLogNode && runResults[activeLogNode] ? activeLogNode : Object.keys(runResults)[0] || null;
                      return displayedLogNode && runResults[displayedLogNode] ? (
                        <>
                          <Box
                            sx={{
                              color: runResults[displayedLogNode].success ? "#4ade80" : "#f87171",
                              mb: 0.5,
                              fontWeight: 600,
                            }}
                          >
                            [{displayedLogNode}] {runResults[displayedLogNode].success ? "✓ Succeeded" : "✗ Failed"} in{" "}
                            {runResults[displayedLogNode].duration_ms}ms
                          </Box>
                          {runResults[displayedLogNode].output || "(no output)"}
                        </>
                      ) : (
                        <Typography variant="caption" sx={{ color: "#64748b" }}>
                          Select a node above to view stdout/stderr output
                        </Typography>
                      );
                    })()}
                  </Box>
                </Box>
              )}
            </Box>
          ) : (
            <Box sx={{ display: "flex", alignItems: "center", justifyContent: "center", flex: 1 }}>
              <Typography variant="body2" color="text.secondary">
                Select a task on the left
              </Typography>
            </Box>
          )}
        </Box>
      </Paper>

      {/* Task Source Modal */}
      <TaskSourceModal open={sourceModalOpen} onClose={() => setSourceModalOpen(false)} task={selectedTask || null} />

      {/* Online Task Installer Modal */}
      <InstallTaskModal
        open={installModalOpen}
        onClose={() => setInstallModalOpen(false)}
        installedTasks={tasks}
        onTaskInstalled={loadTasks}
      />

      {/* Delete Confirmation Dialog */}
      <Dialog
        open={Boolean(confirmDeleteTask)}
        onClose={() => !deletingTask && setConfirmDeleteTask(null)}
        maxWidth="xs"
        fullWidth
      >
        <DialogTitle sx={{ fontWeight: 600 }}>Delete Custom Task?</DialogTitle>
        <DialogContent>
          <Typography variant="body2" color="text.secondary">
            Are you sure you want to delete custom task <strong>{confirmDeleteTask}</strong>? This will permanently
            delete the task directory and its scripts from the server.
          </Typography>
        </DialogContent>
        <DialogActions sx={{ px: 3, pb: 2 }}>
          <Button onClick={() => setConfirmDeleteTask(null)} disabled={deletingTask} color="inherit">
            Cancel
          </Button>
          <Button
            variant="contained"
            color="error"
            onClick={() => confirmDeleteTask && handleDeleteCustomTask(confirmDeleteTask)}
            disabled={deletingTask}
            startIcon={deletingTask ? <CircularProgress size={16} color="inherit" /> : <Trash2 size={16} />}
          >
            {deletingTask ? "Deleting..." : "Delete"}
          </Button>
        </DialogActions>
      </Dialog>
    </Box>
  );
};
