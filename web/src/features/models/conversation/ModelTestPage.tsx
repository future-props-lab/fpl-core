import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ApiError, fetchApiBlob, fetchApiJson } from "@platform/api/client";
import { getCatalog, getModelTestConversation } from "@features/models/api";
import { modelQueryKeys } from "@features/models/queryKeys";
import { capabilityLabel } from "@features/models/metadata";
import "./standard-model-test.css";

type Media = { id: string; name: string; mime_type: string };
type Task = {
  id: string;
  status: string;
  text: string;
  request: { request_id: string; prompt: string; capability: string };
  result: { resources?: Media[]; artifacts?: unknown[] } | null;
  error: { message: string } | null;
  can_resume: boolean;
};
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
const statusLabel: Record<string, string> = {
  queued: "排队中",
  running: "执行中",
  processing: "执行中",
  completed: "已完成",
  failed: "失败",
  cancelled: "已取消",
  interrupted: "结果待核对",
  recoverable: "可核对",
  waiting_input: "等待补充输入",
  waiting_auth: "等待授权",
};
const json = (value: unknown) => ({
  method: "POST",
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify(value),
});

export function ModelTestPage(props: Props) {
  const catalog = useQuery({
    queryKey: modelQueryKeys.catalog,
    queryFn: getCatalog,
  });
  const models = (catalog.data?.providers ?? [])
    .filter((p) => p.enabled && activeKinds.has(p.kind))
    .flatMap((p) =>
      p.models.filter((m) => m.enabled).map((m) => ({ ...m, provider: p })),
    );
  const [modelId, setModelId] = useState(props.initialModelId ?? "");
  const [capability, setCapability] = useState("chat");
  const [prompt, setPrompt] = useState("");
  const [parameters, setParameters] = useState("{}");
  const [media, setMedia] = useState<Media[]>([]);
  const [task, setTask] = useState<Task | null>(null);
  const [history, setHistory] = useState<Task[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [legacy, setLegacy] = useState<Awaited<
    ReturnType<typeof getModelTestConversation>
  > | null>(null);
  const pendingInput = useRef<{
    task: string;
    request_id: string;
    text: string;
    parts: { type: string; resource_id: string }[];
  } | null>(null);
  const pending = useRef<{ request_id: string; body: unknown } | null>(null);
  const selected = models.find((m) => m.id === modelId) ?? models[0];
  const capabilities = (selected?.capabilities ?? []).filter((c) =>
    supported.has(c),
  );
  const actualCapability = capabilities.includes(capability as never)
    ? capability
    : (capabilities[0] ?? "chat");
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
      if (!selected || pending.current) return;
      const extra: unknown = JSON.parse(parameters);
      if (!extra || typeof extra !== "object" || Array.isArray(extra))
        throw new Error("参数须为 JSON 对象");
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
        parameters: extra,
        resource_ids: chat ? [] : media.map((v) => v.id),
        messages: chat
          ? [
              {
                role: "user",
                content: prompt,
                parts: media.map((v) => ({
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
        throw e;
      }
      pending.current = null;
      setTask(value);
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
      const { task: id, ...input } = pendingInput.current;
      try {
        setTask(
          await fetchApiJson<Task>(
            `/v1/tasks/${encodeURIComponent(id)}/input`,
            json(input),
          ),
        );
        pendingInput.current = null;
      } catch (e) {
        if (
          e instanceof ApiError &&
          e.status >= 400 &&
          e.status < 500 &&
          e.status !== 408 &&
          e.status !== 429
        )
          pendingInput.current = null;
        throw e;
      }
    });
  return (
    <div className="standard-model-test">
      <header>
        <div>
          <span className="standard-test-eyebrow">模型工作台</span>
          <h2>把想法交给模型</h2>
        </div>
        <p>选择模型、添加素材，在同一处查看生成结果与智能体进度。</p>
        <span className="standard-test-count">{models.length} 个可用模型</span>
      </header>
      {(error || catalog.error) && (
        <p role="alert">{error || String(catalog.error)}</p>
      )}
      <div className="standard-test-columns">
        <aside aria-label="任务历史">
          <div className="standard-panel-title">
            <h3>任务记录</h3>
            <span>{history.length}</span>
          </div>
          <button className="btn" onClick={() => void perform(refreshHistory)}>
            刷新记录
          </button>
          {!history.length && (
            <div className="standard-history-empty">
              <span aria-hidden="true">◇</span>
              <p>还没有任务</p>
              <small>提交后的进度与结果会保存在这里。</small>
            </div>
          )}
          {history.map((v) => (
            <button
              className={`standard-task-row ${task?.id === v.id ? "is-selected" : ""}`}
              key={v.id}
              onClick={() => {
                setTask(v);
                setLegacy(null);
              }}
            >
              {v.request.prompt?.slice(0, 36) || v.request.capability}
              <small data-status={v.status}>
                {statusLabel[v.status] ?? v.status}
              </small>
            </button>
          ))}
        </aside>
        <main>
          <section className="standard-test-form">
            <div className="standard-panel-title">
              <h3>发起调用</h3>
              <span>文字 · 图像 · 音频 · 视频</span>
            </div>
            <div className="standard-model-selection">
              <label>
                模型
                <select
                  aria-label="模型"
                  value={selected?.id ?? ""}
                  disabled={busy}
                  onChange={(e) => setModelId(e.target.value)}
                >
                  {models.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.provider.name} · {m.label || m.slug}
                    </option>
                  ))}
                </select>
              </label>
              {!models.length && (
                <p>
                  请先在模型接入中添加服务地址和模型，并声明服务支持的能力。
                </p>
              )}
              <label>
                调用能力
                <select
                  aria-label="调用能力"
                  value={actualCapability}
                  disabled={busy}
                  onChange={(e) => setCapability(e.target.value)}
                >
                  {capabilities.map((c) => (
                    <option key={c} value={c}>
                      {capabilityLabel[c] ?? c}
                    </option>
                  ))}
                </select>
              </label>
            </div>
            <label>
              输入
              <textarea
                aria-label="输入"
                rows={5}
                value={prompt}
                onChange={(e) => setPrompt(e.target.value)}
                placeholder="输入提示词，或为等待中的智能体补充信息"
              />
            </label>
            <label className="standard-media-input">
              输入素材
              <input
                type="file"
                aria-label="输入素材"
                multiple
                disabled={busy}
                onChange={(e) => {
                  const files = Array.from(e.target.files ?? []);
                  void perform(async () => {
                    const uploaded: Media[] = [];
                    for (const file of files) {
                      const form = new FormData();
                      form.append("file", file);
                      uploaded.push(
                        await fetchApiJson<Media>("/v1/resources", {
                          method: "POST",
                          body: form,
                        }),
                      );
                    }
                    setMedia((old) => [...old, ...uploaded]);
                  });
                  e.target.value = "";
                }}
              />
            </label>
            {media.map((v) => (
              <div className="standard-media-chip" key={v.id}>
                <span>{v.name}</span>
                <button
                  className="btn"
                  onClick={() =>
                    setMedia((old) => old.filter((x) => x.id !== v.id))
                  }
                >
                  移出输入
                </button>
              </div>
            ))}
            <details className="standard-parameters">
              <summary>模型参数</summary>
              <p>
                填写服务支持的参数，例如 temperature、voice、size 或 seconds。
              </p>
              <textarea
                aria-label="模型参数 JSON"
                rows={6}
                value={parameters}
                onChange={(e) => setParameters(e.target.value)}
                spellCheck={false}
              />
            </details>
            <div className="standard-test-actions">
              <button
                className="btn primary"
                disabled={busy || !selected || !!pending.current}
                onClick={() => void submit()}
              >
                提交任务
              </button>
              {pending.current && (
                <button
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
                    className="btn"
                    disabled={
                      busy ||
                      (!pendingInput.current && !prompt.trim() && !media.length)
                    }
                    onClick={() => void continueAgent()}
                  >
                    {pendingInput.current
                      ? "核对续发回执"
                      : "补充到原智能体任务"}
                  </button>
                )}
            </div>
          </section>
          {legacy && (
            <section>
              <h3>旧测试记录（只读）</h3>
              <pre>{JSON.stringify(legacy, null, 2)}</pre>
            </section>
          )}
          {!task && !legacy && (
            <section className="standard-result-empty">
              <span aria-hidden="true">✦</span>
              <h3>让下一次创作从这里开始</h3>
              <p>输入想法或上传参考素材，生成结果将在这里呈现。</p>
            </section>
          )}
          {task && (
            <section aria-label="任务结果">
              <h3>{statusLabel[task.status] ?? task.status}</h3>
              <p className="standard-task-id">任务 {task.id}</p>
              {task.error && <p role="alert">{task.error.message}</p>}
              <pre className="standard-test-text">{task.text}</pre>
              {task.result?.artifacts && (
                <pre>{JSON.stringify(task.result.artifacts, null, 2)}</pre>
              )}
              {(task.result?.resources ?? []).map((v) => (
                <button
                  className="btn"
                  key={v.id}
                  onClick={() =>
                    void perform(async () => {
                      const blob = await fetchApiBlob(
                        `/v1/resources/${encodeURIComponent(v.id)}/content`,
                      );
                      const url = URL.createObjectURL(blob);
                      const link = document.createElement("a");
                      link.href = url;
                      link.download = v.name;
                      link.click();
                      setTimeout(() => URL.revokeObjectURL(url), 1000);
                    })
                  }
                >
                  下载 {v.name}
                </button>
              ))}
              <div className="standard-test-actions">
                {[
                  "queued",
                  "running",
                  "processing",
                  "waiting_input",
                  "waiting_auth",
                ].includes(task.status) && (
                  <button
                    className="btn"
                    disabled={busy}
                    onClick={() => void taskAction("cancel")}
                  >
                    取消任务
                  </button>
                )}
                {task.can_resume && (
                  <button
                    className="btn"
                    disabled={busy}
                    onClick={() => void taskAction("reconcile")}
                  >
                    核对原任务
                  </button>
                )}
              </div>
            </section>
          )}
        </main>
      </div>
    </div>
  );
}
