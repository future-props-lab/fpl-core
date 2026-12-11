import { numericParameterValue, generationFields, protocolFields, parameterDefaults, parameterError, referencePolicy, modelParameterKey, type Declaration } from "../../../../../packages/js/core-ui/model-input";
import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ApiError, fetchApiBlob, fetchApiJson } from "@platform/api/client";
import {
  getCatalog,
  getModelTestConversation,
  type ModelEntry,
} from "@features/models/api";
import { modelQueryKeys } from "@features/models/queryKeys";
import { capabilityLabel } from "@features/models/metadata";
import {
  Bot,
  Ban,
  ChevronDown,
  ChevronsLeft,
  CircleAlert,
  Download,
  FileImage,
  History,
  ImagePlus,
  LayoutGrid,
  Loader2,
  PanelLeft,
  Plus,
  RefreshCw,
  Search,
  Sparkles,
  X,
} from "lucide-react";
import {
  CapabilityIcon,
  StudioResource,
  TaskStatus,
  studioStatusLabel as statusLabel,
  type StudioMedia as Media,
  type StudioTask as Task,
} from "./modelStudioComponents";
import { useAccountId } from "@platform/auth/AccountAccess";
import { CustomSelect } from "@shared/ui/CustomSelect";
import { ProviderIcon } from "@shared/ui/ProviderIcon";
import { coreProduct } from "@platform/embedded";
import { useEditorSave } from "@shared/lifecycle";
import {
  readStudioDraft,
  writeStudioDraft,
  studioDraftKey,
  type StudioDraft,
  type StudioPending,
  type StudioPendingInput,
} from "./modelStudioDraft";
import "./standard-model-test.css";

type Props = {
  onOpenAudioAnnotation?: (id: string) => void;
  initialConversationId?: string | null;
  initialModelId?: string | null;
  initialMode?: string;
  onInitialModelHandled?: () => void;
};
const activeKinds = new Set(["openai", "openai_responses", "deepseek", "a2a"]);
const supported = new Set([
  "chat",
  "vision",
  "tools",
  "image_generation",
  "video_generation",
  "speech_recognition",
  "speech_synthesis",
  "audio_generation",
]);
const terminal = new Set([
  "completed",
  "failed",
  "cancelled",
  "interrupted",
  "waiting_input",
  "waiting_auth",
]);
const json = (value: unknown) => ({
  method: "POST",
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify(value),
});

export function ModelTestPage(props: Props) {
  const account = useAccountId();
  const draftKey = studioDraftKey(
    coreProduct()?.application ?? "core",
    account,
  );
  const [restored] = useState(() => {
    try {
      return { draft: readStudioDraft(sessionStorage, draftKey), error: "" };
    } catch (error) {
      return {
        draft: null,
        error: error instanceof Error ? error.message : String(error),
      };
    }
  });
  const draft = restored.draft;
  const catalog = useQuery({
    queryKey: modelQueryKeys.catalog,
    queryFn: getCatalog,
  });
  const models = (catalog.data?.providers ?? [])
    .filter((p) => p.enabled && activeKinds.has(p.kind))
    .flatMap((p) =>
      p.models
        .filter((m) => m.enabled)
        .map((m) => ({ ...(m as ModelEntry), provider: p })),
    );
  const [modelId, setModelId] = useState(
    props.initialModelId ?? draft?.modelId ?? "",
  );
  const [capability, setCapability] = useState(draft?.capability ?? "chat");
  const [prompt, setPrompt] = useState(draft?.prompt ?? "");
  const [parameterMemory, setParameterMemory] = useState<Record<string, string>>(draft?.parameterMemory ?? {});
  const [omittedMedia, setOmittedMedia] = useState<string[]>(draft?.omittedMedia ?? []);
  const [media, setMedia] = useState<Media[]>(draft?.media ?? []);
  const [task, setTask] = useState<Task | null>(null);
  const [history, setHistory] = useState<Task[]>([]);
  const [error, setError] = useState(restored.error);
  const [busy, setBusy] = useState(false);
  const [search, setSearch] = useState("");
  const [historyCollapsed, setHistoryCollapsed] = useState(false);
  const [mobilePanel, setMobilePanel] = useState<
    "history" | "input" | "result"
  >("input");
  const [resultTab, setResultTab] = useState<"result" | "details">("result");
  const [legacy, setLegacy] = useState<Awaited<
    ReturnType<typeof getModelTestConversation>
  > | null>(null);
  const selected = models.find((m) => m.id === modelId) ?? models[0];
  const capabilities = (selected?.capabilities ?? []).filter((c) =>
    supported.has(c),
  );
  const actualCapability = capabilities.includes(capability as never)
    ? capability
    : (capabilities[0] ?? "chat");
  const declarations = useQuery({
    queryKey: ["models", "input-declarations"],
    queryFn: () => fetchApiJson<{ models: Declaration[]; parameter_models?: Declaration[] }>("/v1/rpc", json({ method: "model.generation-options", params: {} })),
  });
  const declaration = declarations.data?.models?.find(m => m.id === selected?.id && m.kind + "_generation" === actualCapability) ?? declarations.data?.parameter_models?.find(m => m.id === selected?.id && m.kind === actualCapability);
  const fields = declaration ? generationFields(declaration) : protocolFields(actualCapability, selected?.slug);
  const parameterKey = modelParameterKey(selected?.provider.id ?? "", selected?.id ?? "", actualCapability);
  const parameters = parameterMemory[parameterKey] ??
    (draft && selected && draft.modelId === selected.id && draft.capability === actualCapability ? draft.parameters : JSON.stringify(parameterDefaults(fields), null, 2));
  const setParameters = (value: string) => setParameterMemory(old => ({ ...old, [parameterKey]: value }));
  const inputCaps = declaration?.workflow_capabilities ?? declaration?.video_capabilities;
  const inputLimits = inputCaps?.reference_limits ?? (declaration?.kind === "image" ? { image: declaration.max_reference_images ?? 0 } :
    ["chat", "vision", "tools"].includes(actualCapability) && selected?.capabilities.includes("vision") ? { image: Number.MAX_SAFE_INTEGER } :
    actualCapability === "speech_recognition" ? { audio: 1 } : {});
  const participation = referencePolicy(media, inputLimits, omittedMedia, inputCaps?.reference_mime_types ??
    (declaration?.kind === "image" ? { image: declaration.reference_mime_types ?? [] } : undefined),
    declaration?.workflow_capabilities?.max_reference_bytes ?? (actualCapability === "video_generation" ? 128 : actualCapability === "speech_recognition" ? 10 : 20) * 1024 * 1024,
    actualCapability === "video_generation" ? 32 * 1024 * 1024 : undefined);
  useEffect(() => {
    if (!restored.error) setError("");
  }, [parameterKey, omittedMedia]);
  const pendingInput = useRef<StudioPendingInput | null>(
    draft?.pendingInput ?? null,
  );
  const pending = useRef<StudioPending | null>(draft?.pending ?? null);
  const snapshot = (): StudioDraft => ({
    version: 1,
    modelId,
    capability,
    prompt,
    parameters,
    parameterMemory: { ...parameterMemory, [parameterKey]: parameters },
    omittedMedia,
    media,
    pending: pending.current,
    pendingInput: pendingInput.current,
    taskId: pending.current ? "" : (task?.id ?? ""),
  });
  const persist = () => {
    if (restored.error) throw new Error(restored.error);
    writeStudioDraft(sessionStorage, draftKey, snapshot());
  };
  const persistCurrent = useRef(persist);
  persistCurrent.current = persist;
  useEditorSave(async (signal) => {
    signal.throwIfAborted();
    persistCurrent.current();
  });
  useEffect(() => {
    try {
      if (!restored.error) persistCurrent.current();
    } catch {
      setError("草稿暂时无法保存，原输入仍保留在此窗口。请保持窗口打开。");
    }
  }, [
    draftKey,
    modelId,
    capability,
    prompt,
    parameters,
    parameterMemory,
    omittedMedia,
    media,
    busy,
    task?.id,
  ]);
  useEffect(() => {
    const beforeUnload = (event: BeforeUnloadEvent) => {
      try {
        if (restored.error) throw Error(restored.error);
        persistCurrent.current();
      } catch {
        event.preventDefault();
        event.returnValue = "";
      }
    };
    window.addEventListener("beforeunload", beforeUnload);
    return () => window.removeEventListener("beforeunload", beforeUnload);
  }, []);
  useEffect(() => {
    const id =
      draft?.pendingInput?.task || (!draft?.pending ? draft?.taskId : "");
    if (!id) return;
    let disposed = false;
    fetchApiJson<Task>(`/v1/tasks/${encodeURIComponent(id)}`)
      .then((value) => {
        if (!disposed) setTask(value);
      })
      .catch((error) => {
        if (!disposed) setError(String(error));
      });
    return () => {
      disposed = true;
    };
  }, []);
  useEffect(() => {
    if (props.initialModelId) {
      setModelId(props.initialModelId);
      props.onInitialModelHandled?.();
    }
  }, [props.initialModelId]);
  useEffect(() => {
    if (props.initialMode)
      setCapability(
        (
          {
            image: "image_generation",
            video: "video_generation",
            synthesis: "speech_synthesis",
            speech: "speech_recognition",
          } as Record<string, string>
        )[props.initialMode] ?? "chat",
      );
  }, [props.initialMode]);
  useEffect(() => {
    if (!props.initialConversationId) return;
    let disposed = false;
    getModelTestConversation(props.initialConversationId)
      .then((v) => {
        if (!disposed) setLegacy(v);
      })
      .catch((e) => {
        if (!disposed) setError(String(e));
      });
    return () => {
      disposed = true;
    };
  }, [props.initialConversationId]);
  const refreshHistory = async () =>
    setHistory((await fetchApiJson<{ items: Task[] }>("/v1/tasks")).items);
  useEffect(() => {
    let disposed = false;
    fetchApiJson<{ items: Task[] }>("/v1/tasks")
      .then((v) => {
        if (!disposed) setHistory(v.items);
      })
      .catch((e) => {
        if (!disposed) setError(String(e));
      });
    return () => {
      disposed = true;
    };
  }, []);
  useEffect(() => {
    if (!task || terminal.has(task.status)) return;
    let disposed = false;
    const timer = window.setInterval(() => {
      fetchApiJson<Task>(`/v1/tasks/${encodeURIComponent(task.id)}`)
        .then((v) => {
          if (!disposed) setTask(v);
        })
        .catch((e) => {
          if (!disposed) {
            setError(String(e));
            window.clearInterval(timer);
          }
        });
    }, 800);
    return () => {
      disposed = true;
      window.clearInterval(timer);
    };
  }, [task?.id, task?.status]);
  const perform = async (action: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try {
      await action();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };
  const submit = () =>
    perform(async () => {
      if (restored.error) throw new Error(restored.error);
      if (!selected || pending.current || pendingInput.current) return;
      const extra: unknown = JSON.parse(parameters);
      if (!extra || typeof extra !== "object" || Array.isArray(extra))
        throw new Error("参数须为 JSON 对象");
      if (["image_generation", "video_generation"].includes(actualCapability) && !declaration)
        throw new Error(declarations.isError ? "接口参数声明读取失败，请重试；输入已保留。" : "当前接口缺少已确认的参数声明，请补齐后再生成。");
      if (actualCapability === "video_generation" && !declaration?.video_capabilities && !declaration?.workflow_capabilities && !declaration?.parameter_fields)
        throw new Error("当前视频模型尚未提供已确认的参数定义，请补齐接口声明。");
      const values = { ...parameterDefaults(fields), ...extra as Record<string, unknown> };
      const invalid = parameterError(fields, values) || participation.error;
      if (invalid) throw new Error(invalid);
      if (actualCapability === "speech_recognition" && !participation.active.length) throw new Error("请选择本次参与转录的音频。");
      const request_id = crypto.randomUUID();
      const chat = ["chat", "vision", "tools"].includes(actualCapability);
      const body = {
        request_id,
        application_id: "core",
        kind: selected.provider.kind === "a2a" ? "agent" : "model",
        capability: actualCapability,
        connection_id: selected.provider.id,
        model: selected.slug,
        prompt,
        parameters: Object.fromEntries(Object.entries(values).filter(([, value]) => value != null && value !== "")),
        resource_ids: chat ? [] : participation.active.map((v) => v.id),
        messages: chat
          ? [
              {
                role: "user",
                content: prompt,
                parts: participation.active.map((v) => ({
                  type: v.mime_type.startsWith("image/")
                    ? "image"
                    : v.mime_type.startsWith("audio/")
                      ? "audio"
                      : v.mime_type.startsWith("video/")
                        ? "video"
                        : "file",
                  resource_id: v.id,
                })),
              },
            ]
          : [],
      };
      pending.current = { request_id, body };
      setTask(null);
      setLegacy(null);
      try {
        persist();
      } catch (error) {
        // Nothing has been sent, so a failed local checkpoint is not an unknown remote request.
        pending.current = null;
        throw error;
      }
      let value: Task;
      try {
        value = await fetchApiJson<Task>("/v1/tasks", json(body));
      } catch (e) {
        if (
          e instanceof ApiError &&
          e.status >= 400 &&
          e.status < 500 &&
          e.status !== 408 &&
          e.status !== 429
        )
          pending.current = null;
        if (pending.current)
          throw new Error("提交回执尚未确认，请核对原请求；输入已保留。");
        throw e;
      }
      pending.current = null;
      persist();
      setTask(value);
      setMobilePanel("result");
      setResultTab("result");
      setLegacy(null);
      await refreshHistory();
    });
  const lookup = () =>
    perform(async () => {
      const rows = (await fetchApiJson<{ items: Task[] }>("/v1/tasks")).items;
      setHistory(rows);
      const found = rows.find(
        (v) => v.request.request_id === pending.current?.request_id,
      );
      if (found) {
        setTask(found);
        pending.current = null;
        persist();
      } else
        throw new Error(
          "尚未查到提交回执。请继续核对；原输入已保留，未自动重发。",
        );
    });
  const taskAction = (action: string) =>
    perform(async () => {
      if (task)
        setTask(
          await fetchApiJson<Task>(
            `/v1/tasks/${encodeURIComponent(task.id)}/${action}`,
            json({}),
          ),
        );
    });
  const continueAgent = () =>
    perform(async () => {
      if (!task) return;
      if (!pendingInput.current)
        pendingInput.current = {
          task: task.id,
          request_id: crypto.randomUUID(),
          text: prompt,
          parts: media.map((v) => ({ type: "file", resource_id: v.id })),
        };
      persist();
      const { task: id, ...input } = pendingInput.current;
      try {
        setTask(
          await fetchApiJson<Task>(
            `/v1/tasks/${encodeURIComponent(id)}/input`,
            json(input),
          ),
        );
        pendingInput.current = null;
        persist();
      } catch (e) {
        if (
          e instanceof ApiError &&
          e.status >= 400 &&
          e.status < 500 &&
          e.status !== 408 &&
          e.status !== 429
        )
          pendingInput.current = null;
        if (pendingInput.current)
          throw new Error("续发回执尚未确认，请核对原智能体任务；输入已保留。");
        throw e;
      }
    });
  const imageMode = actualCapability === "image_generation";
  const filteredHistory = history.filter((v) =>
    `${v.request.prompt} ${v.request.capability} ${statusLabel[v.status] ?? v.status}`
      .toLocaleLowerCase()
      .includes(search.toLocaleLowerCase()),
  );
  let parsedParameters: Record<string, unknown> = parameterDefaults(fields);
  try {
    const value = JSON.parse(parameters);
    if (value && typeof value === "object" && !Array.isArray(value))
      parsedParameters = { ...parameterDefaults(fields), ...value };
  } catch {
    /* Keep invalid input visible for correction. */
  }
  const patchParameters = (patch: Record<string, unknown>) => {
    try {
      const value = JSON.parse(parameters);
      if (!value || typeof value !== "object" || Array.isArray(value))
        throw new Error("参数须为 JSON 对象");
      for (const [key, next] of Object.entries(patch)) {
        if (next === "") delete value[key];
        else value[key] = next;
      }
      setParameters(JSON.stringify(value, null, 2));
      setError("");
    } catch {
      setError("请先修正高级设置中的 JSON，再调整参数。原输入已保留。");
    }
  };
  const upload = (files: File[]) =>
    void perform(async () => {
      for (const file of files) {
        const form = new FormData();
        form.append("file", file);
        const uploaded = await fetchApiJson<Media>("/v1/resources", {
          method: "POST",
          body: form,
        });
        setMedia((old) => [...old, { ...uploaded, byte_size: file.size }]);
      }
    });
  const download = (v: Media) =>
    void perform(async () => {
      const blob = await fetchApiBlob(
        `/v1/resources/${encodeURIComponent(v.id)}/content`,
      );
      const url = URL.createObjectURL(blob),
        link = document.createElement("a");
      link.href = url;
      link.download = v.name;
      link.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    });
  const chooseTask = (v: Task) => {
    if (pendingInput.current && pendingInput.current.task !== v.id) {
      setError("请先核对当前智能体的续发回执，再切换任务。原输入已保留。");
      return;
    }
    setTask(v);
    setLegacy(null);
    setMobilePanel("result");
    setResultTab("result");
    void perform(async () => {
      const detail = await fetchApiJson<Task>(
        `/v1/tasks/${encodeURIComponent(v.id)}`,
      );
      setTask((current) => (current?.id === detail.id ? detail : current));
    });
  };
  return (
    <div
      className={`standard-model-test ${historyCollapsed ? "is-history-collapsed" : ""}`}
    >
      <header className="studio-toolbar">
        <div className="studio-heading">
          <LayoutGrid size={19} aria-hidden="true" />
          <h2>模型工作台</h2>
          <span>{models.length} 个可用模型</span>
        </div>
        <button
          type="button"
          className="studio-history-toggle"
          aria-label={historyCollapsed ? "展开任务历史" : "收起任务历史"}
          onClick={() => {
            setHistoryCollapsed((v) => !v);
            setMobilePanel("history");
          }}
        >
          <PanelLeft size={17} />
          <span>任务历史</span>
        </button>
      </header>
      {(error || catalog.error) && (
        <p className="studio-error" role="alert">
          <CircleAlert size={16} />
          {error || String(catalog.error)}
        </p>
      )}
      <nav className="studio-mobile-tabs" aria-label="工作台区域">
        {(
          [
            ["history", "记录"],
            ["input", "输入"],
            ["result", "结果"],
          ] as const
        ).map(([id, label]) => (
          <button
            type="button"
            key={id}
            aria-current={mobilePanel === id ? "page" : undefined}
            onClick={() => setMobilePanel(id)}
          >
            {label}
          </button>
        ))}
      </nav>
      <div className="studio-grid" data-mobile-panel={mobilePanel}>
        <aside className="studio-history" aria-label="任务历史">
          <div className="studio-panel-heading">
            <h3>任务历史</h3>
            <button
              type="button"
              className="studio-icon-button"
              aria-label="刷新记录"
              title="刷新记录"
              disabled={busy}
              onClick={() => void perform(refreshHistory)}
            >
              <RefreshCw size={15} />
            </button>
            <button
              type="button"
              className="studio-icon-button studio-collapse-history"
              aria-label="收起任务历史"
              onClick={() => setHistoryCollapsed(true)}
            >
              <ChevronsLeft size={17} />
            </button>
          </div>
          <label className="studio-search">
            <Search size={15} aria-hidden="true" />
            <input
              aria-label="搜索任务"
              placeholder="搜索任务…"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          </label>
          <div className="studio-history-list">
            {!filteredHistory.length && (
              <div className="studio-history-empty">
                <History size={26} aria-hidden="true" />
                <p>{history.length ? "没有匹配的任务" : "还没有任务"}</p>
                <small>
                  {history.length
                    ? "试试其他关键词"
                    : "生成后的进度与结果会保存在这里"}
                </small>
              </div>
            )}
            {filteredHistory.map((v) => (
              <button
                type="button"
                className={`standard-task-row ${task?.id === v.id ? "is-selected" : ""}`}
                key={v.id}
                aria-pressed={task?.id === v.id}
                onClick={() => chooseTask(v)}
              >
                <span className="studio-history-thumbnail">
                  {v.result?.resources?.[0] ? (
                    <StudioResource media={v.result.resources[0]} thumbnail />
                  ) : (
                    <CapabilityIcon
                      capability={v.request.capability}
                      size={22}
                    />
                  )}
                </span>
                <span className="studio-history-copy">
                  <strong>
                    {v.request.prompt?.slice(0, 52) ||
                      (capabilityLabel as Record<string, string>)[
                        v.request.capability
                      ] ||
                      v.request.capability}
                  </strong>
                  <TaskStatus status={v.status} />
                </span>
              </button>
            ))}
          </div>
        </aside>
        <section className="studio-input" aria-label="输入设置">
          <div className="studio-panel-heading">
            <h3>输入</h3>
            <div className="studio-model-picker">
              <CustomSelect
                ariaLabel="模型"
                value={selected?.id ?? ""}
                options={models.map((m) => ({
                  value: m.id,
                  label: m.label || m.slug,
                  description: m.provider.name,
                  icon:
                    m.provider.kind === "a2a" ? (
                      <Bot size={15} aria-hidden="true" />
                    ) : (
                      <ProviderIcon
                        kind={m.provider.kind}
                        icon={m.icon || m.provider.icon}
                        size={15}
                      />
                    ),
                }))}
                onChange={setModelId}
                disabled={busy || !models.length}
                placeholder="尚未配置模型"
                menuMinWidth={300}
              />
            </div>
          </div>
          <div className="studio-input-scroll">
            {!models.length && (
              <p className="studio-inline-help">
                先在模型服务中添加标准服务地址和模型，即可开始调用。
              </p>
            )}
            <div
              className="studio-capabilities"
              role="group"
              aria-label="调用能力"
            >
              {capabilities.map((c) => (
                <button
                  type="button"
                  key={c}
                  aria-label={capabilityLabel[c] ?? c}
                  aria-pressed={actualCapability === c}
                  disabled={busy}
                  onClick={() => setCapability(c)}
                >
                  <CapabilityIcon capability={c} size={16} />
                  {(
                    {
                      image_generation: "图像",
                      audio_generation: "音频",
                      video_generation: "视频",
                    } as Record<string, string>
                  )[c] ??
                    capabilityLabel[c] ??
                    c}
                </button>
              ))}
            </div>
            <label className="studio-prompt-label">
              <span>提示词</span>
              <textarea
                aria-label="输入"
                rows={6}
                value={prompt}
                onChange={(e) => setPrompt(e.target.value)}
                placeholder="描述你想生成的内容，或补充智能体需要的信息…"
              />
              <span className="studio-prompt-count">{prompt.length} 字</span>
            </label>
            <div className="studio-references">
              <div className="studio-field-heading">
                <span>
                  输入素材 <small>（可选）</small>
                </span>
                <small>
                  {Object.entries(inputLimits).filter(([, max]) => max > 0).map(([kind, max]) =>
                    `${({image:"图",audio:"音频",video:"视频"} as Record<string,string>)[kind] ?? kind} ${participation.counts[kind] ?? 0}${max === Number.MAX_SAFE_INTEGER ? "" : `/${max}`}`).join(" · ") || `保留 ${media.length} 个素材`}
                </small>
              </div>
              <div className="studio-reference-list">
                {media.map((v) => (
                  <div className="studio-reference" key={v.id}>
                    <label className="studio-reference-participation" title={participation.reasons[v.id] ?? "本次参与"}>
                      <input type="checkbox" aria-label={`本次使用 ${v.name}`} checked={!participation.reasons[v.id]} disabled={(inputLimits as Record<string, number>)[v.mime_type.split("/")[0]] == null || (inputLimits as Record<string, number>)[v.mime_type.split("/")[0]] === 0} onChange={e => setOmittedMedia(old => e.target.checked ? old.filter(id => id !== v.id) : [...old, v.id])} />
                      {participation.reasons[v.id] ? <><Ban size={11} aria-hidden />不使用</> : "本次参与"}
                    </label>
                    <StudioResource media={v} thumbnail />
                    <span title={v.name}>{v.name}</span>
                    <button
                      type="button"
                      aria-label={`移出输入 ${v.name}`}
                      title={`移出输入 ${v.name}`}
                      onClick={() =>
                        setMedia((old) => old.filter((x) => x.id !== v.id))
                      }
                    >
                      <X size={12} />
                    </button>
                  </div>
                ))}
                <label className="studio-upload">
                  <input
                    type="file"
                    aria-label="输入素材"
                    multiple
                    disabled={busy}
                    onChange={(e) => {
                      upload(Array.from(e.target.files ?? []));
                      e.target.value = "";
                    }}
                  />
                  <Plus size={22} aria-hidden="true" />
                  <span>{busy ? "处理中" : "添加素材"}</span>
                </label>
              </div>
            </div>
            <div className="studio-image-controls">
              {Object.entries(fields).map(([key, spec]) => {
                const value = parsedParameters[key];
                const defaultChoice = spec.default != null && spec.choices?.includes(String(spec.default))
                  ? String(spec.default) : "";
                const selectedChoice = value == null || value === "" ? defaultChoice : String(value);
                return <label key={key}>
                <span>{spec.label}</span>
                {spec.choices ? <select aria-label={spec.label} value={selectedChoice} onChange={e => patchParameters({ [key]: e.target.value })}>
                  {!defaultChoice && <option value="" disabled>请选择{spec.label}</option>}
                  {spec.choices.map(v => <option key={v} value={v}>{v}</option>)}
                </select> : spec.type === "boolean" ? <input type="checkbox" aria-label={spec.label} checked={parsedParameters[key] === true} onChange={e => patchParameters({ [key]: e.target.checked })} /> :
                <input type={spec.type === "number" ? "number" : "text"} aria-label={spec.label} min={spec.minimum} max={spec.maximum} step={spec.step ?? "any"} value={String(parsedParameters[key] ?? "")} onChange={e => patchParameters({ [key]: e.target.value === "" ? "" : spec.type === "number" ? numericParameterValue(spec, e.target.value) : e.target.value })} />}
              </label>;
              })}
            </div>
            {participation.error && error !== participation.error && <p role="alert">{participation.error}</p>}
            {["image_generation", "video_generation"].includes(actualCapability) && !declaration && <p role="status">{declarations.isLoading ? "正在读取接口参数…" : "当前模型参数信息不完整，请补齐接口声明后生成。"}</p>}
            <details className="studio-parameters">
              <summary>
                高级设置
                <ChevronDown size={15} />
              </summary>
              <p>
                仅填写当前服务支持的参数。
                {imageMode
                  ? "尺寸与数量也须由服务支持。"
                  : "例如 temperature、voice 或 seconds。"}
              </p>
              <textarea
                aria-label="模型参数 JSON"
                rows={5}
                value={parameters}
                onChange={(e) => setParameters(e.target.value)}
                spellCheck={false}
              />
            </details>
          </div>
          <div className="studio-submit-area">
            <button
              type="button"
              className="btn primary studio-submit"
              disabled={
                busy || !selected || !!pending.current || !!pendingInput.current
              }
              onClick={() => void submit()}
            >
              {busy ? <Loader2 size={17} /> : <Sparkles size={17} />}
              {busy ? "正在处理…" : "提交任务"}
            </button>
            {pending.current && (
              <button
                type="button"
                className="btn"
                disabled={busy}
                onClick={() => void lookup()}
              >
                核对提交回执
              </button>
            )}
            {task &&
              (["waiting_input", "waiting_auth"].includes(task.status) ||
                pendingInput.current) && (
                <button
                  type="button"
                  className="btn"
                  disabled={
                    busy ||
                    (!pendingInput.current && !prompt.trim() && !media.length)
                  }
                  onClick={() => void continueAgent()}
                >
                  {pendingInput.current ? "核对续发回执" : "补充到原智能体任务"}
                </button>
              )}
          </div>
        </section>
        <section className="studio-results" aria-label="任务结果">
          <div className="studio-result-heading">
            <div
              className="studio-result-tabs"
              role="tablist"
              aria-label="结果视图"
            >
              <button
                type="button"
                role="tab"
                id="studio-result-tab"
                aria-controls="studio-result-panel"
                aria-selected={resultTab === "result"}
                onClick={() => setResultTab("result")}
              >
                结果
              </button>
              <button
                type="button"
                role="tab"
                id="studio-detail-tab"
                aria-controls="studio-detail-panel"
                aria-selected={resultTab === "details"}
                onClick={() => setResultTab("details")}
              >
                请求详情
              </button>
            </div>
            {task && <TaskStatus status={task.status} />}
          </div>
          {resultTab === "details" ? (
            <div
              className="studio-result-body studio-details"
              role="tabpanel"
              id="studio-detail-panel"
              aria-labelledby="studio-detail-tab"
            >
              {task ? (
                <>
                  <h4>请求信息</h4>
                  <p className="studio-task-id">任务 {task.id}</p>
                  <pre>{JSON.stringify(task.request, null, 2)}</pre>
                  {!!task.result?.artifacts?.length && (
                    <>
                      <h4>结构化结果</h4>
                      <pre>
                        {JSON.stringify(task.result.artifacts, null, 2)}
                      </pre>
                    </>
                  )}
                </>
              ) : (
                <p className="studio-inline-help">
                  选择一条任务后查看请求详情。
                </p>
              )}
            </div>
          ) : (
            <div
              className="studio-result-body"
              role="tabpanel"
              id="studio-result-panel"
              aria-labelledby="studio-result-tab"
            >
              {legacy && (
                <div className="studio-details">
                  <h4>旧测试记录（只读）</h4>
                  <pre>{JSON.stringify(legacy, null, 2)}</pre>
                </div>
              )}
              {!task && !legacy && (
                <div className="standard-result-empty">
                  <div className="studio-empty-icon">
                    {pending.current ? (
                      <CircleAlert
                        size={32}
                        strokeWidth={1.3}
                        aria-hidden="true"
                      />
                    ) : (
                      <ImagePlus
                        size={32}
                        strokeWidth={1.3}
                        aria-hidden="true"
                      />
                    )}
                  </div>
                  <h3>
                    {pending.current
                      ? "提交结果待核对"
                      : "生成结果会出现在这里"}
                  </h3>
                  <p>
                    {pending.current ? (
                      "回执尚未确认，请使用核对入口查询原请求。"
                    ) : (
                      <>
                        输入提示词，添加参考素材，
                        <br />
                        选择模型后开始创作。
                      </>
                    )}
                  </p>
                </div>
              )}
              {task && (
                <>
                  {task.error && (
                    <p className="studio-error" role="alert">
                      {task.error.message}
                    </p>
                  )}
                  {!!task.result?.resources?.length && (
                    <div className="studio-result-media">
                      {task.result.resources.map((v) => (
                        <figure key={v.id}>
                          <div className="studio-media-stage">
                            <StudioResource media={v} />
                          </div>
                          <figcaption>
                            <span>
                              <FileImage size={15} aria-hidden="true" />
                              {v.name}
                            </span>
                            <button
                              type="button"
                              className="btn"
                              disabled={busy}
                              onClick={() => download(v)}
                            >
                              <Download size={15} />
                              下载
                            </button>
                          </figcaption>
                        </figure>
                      ))}
                    </div>
                  )}
                  {task.text && (
                    <div className="standard-test-text">{task.text}</div>
                  )}
                  {!task.text && !task.result?.resources?.length && (
                    <div className="studio-task-placeholder">
                      <CapabilityIcon
                        capability={task.request.capability}
                        size={32}
                      />
                      <p>
                        {["queued", "running", "processing"].includes(
                          task.status,
                        )
                          ? "正在生成，请稍候…"
                          : ["waiting_input", "waiting_auth"].includes(
                                task.status,
                              )
                            ? "智能体正在等待补充信息"
                            : task.status === "completed" &&
                                task.result?.artifacts?.length
                              ? "结构化结果已就绪，请在请求详情中查看。"
                              : (statusLabel[task.status] ?? task.status)}
                      </p>
                    </div>
                  )}
                  <div className="studio-result-footer">
                    <p>
                      {task.request.prompt?.slice(0, 160) ||
                        (capabilityLabel as Record<string, string>)[
                          task.request.capability
                        ]}
                    </p>
                    <div className="studio-task-actions">
                      {[
                        "queued",
                        "running",
                        "processing",
                        "waiting_input",
                        "waiting_auth",
                      ].includes(task.status) && (
                        <button
                          type="button"
                          className="btn"
                          disabled={busy}
                          onClick={() => void taskAction("cancel")}
                        >
                          取消任务
                        </button>
                      )}
                      {task.can_resume && (
                        <button
                          type="button"
                          className="btn"
                          disabled={busy}
                          onClick={() => void taskAction("reconcile")}
                        >
                          <RefreshCw size={14} />
                          核对原任务
                        </button>
                      )}
                    </div>
                  </div>
                </>
              )}
            </div>
          )}
        </section>
      </div>
    </div>
  );
}
