import { LoadingState } from "@shared/ui/LoadingState";
import { useAccountPermission } from "@platform/auth/AccountAccess";
import { useEffect, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Braces, ChevronDown, Copy, X } from "lucide-react";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { getLog } from "@features/models/api";
import { providerLabels } from "@features/models/logs/logOptions";
import { LogReproductionButton } from "@features/models/logs/LogReproductionButton";
import { modelQueryKeys } from "@features/models/queryKeys";
import {
  formatCredential,
  formatNumber,
  sourceLabels,
} from "@features/models/logs/modelCallLogPresentation";

import {
  approximateTokens,
  integerValue,
  requestMessages,
  responseContent,
  responseFinishReason,
  responseTools,
  type JsonRecord,
  type TraceMessage,
} from "./logTraceModel";

type DisplayMode = "readable" | "json";
type TextMode = "markdown" | "raw";

function copyText(value: string) {
  return navigator.clipboard.writeText(value);
}

function CopyButton({
  label,
  value,
  text = "",
}: {
  label: string;
  value: string;
  text?: string;
}) {
  return (
    <button
      type="button"
      className={text ? "text-btn log-copy-text" : "log-copy-button"}
      aria-label={label}
      title={label}
      onClick={() => void copyText(value)}
    >
      <Copy aria-hidden />
      {text}
    </button>
  );
}

function MessageTrace({ messages }: { messages: TraceMessage[] }) {
  return (
    <section className="log-trace" aria-label="消息链">
      <div className="log-section-heading">
        <div>
          <span className="log-section-kicker">PROMPT TRACE</span>
          <h3>消息链</h3>
        </div>
        <span>{messages.length} 条消息</span>
      </div>
      <div className="trace-message-list">
        {messages.map((message, index) => (
          <article className={`trace-message ${message.role}`} key={message.id}>
            <header>
              <strong>
                {message.role === "user" &&
                !messages.slice(index + 1).some((item) => item.role === "user")
                  ? "用户 · 本轮"
                  : message.label}
              </strong>
              <div>
                <span>
                  {Array.from(message.content).length.toLocaleString("zh-CN")}{" "}
                  字符 · ≈
                  {approximateTokens(message.content).toLocaleString("zh-CN")}{" "}
                  Token
                </span>
                <CopyButton
                  label={`复制第 ${index + 1} 条${message.label}消息`}
                  value={message.content}
                />
              </div>
            </header>
            {message.content ? <pre>{message.content}</pre> : null}
            {message.attachments?.length ? (
              <div className="trace-attachments">
                {message.attachments.map((attachment, attachmentIndex) => (
                  <span key={`${message.id}-attachment-${attachmentIndex}`}>
                    附件 {attachmentIndex + 1} ·{" "}
                    {String(attachment.mime_type ?? "文件")}
                    {typeof attachment.byte_size === "number"
                      ? ` · ${formatNumber(attachment.byte_size)} B`
                      : ""}
                  </span>
                ))}
              </div>
            ) : null}
          </article>
        ))}
      </div>
    </section>
  );
}

function InspectorSection({
  tone,
  title,
  children,
}: {
  tone: "request" | "response" | "metrics";
  title: string;
  children: React.ReactNode;
}) {
  return (
    <details className={`log-inspector-section ${tone}`} open>
      <summary>
        <strong>{title}</strong>
        <ChevronDown aria-hidden />
      </summary>
      <div className="log-inspector-section-body">{children}</div>
    </details>
  );
}

function RawJson({ value }: { value: JsonRecord }) {
  return (
    <div className="log-json-view">
      <CopyButton label="复制 JSON" value={JSON.stringify(value, null, 2)} />
      <pre>{JSON.stringify(value, null, 2)}</pre>
    </div>
  );
}

export function LogDetail({
  id,
  onClose,
  onDelete,
}: {
  id: string;
  onClose: () => void;
  onDelete: (id: string) => void;
}) {
  const canDelete = useAccountPermission("configuration.manage");
  const query = useQuery({
    queryKey: modelQueryKeys.log(id),
    queryFn: () => getLog(id),
  });
  const log = query.data;
  const diagnostics = useAccountPermission("diagnostics.model");
  const [displayMode, setDisplayMode] = useState<DisplayMode>("readable");
  const [textMode, setTextMode] = useState<TextMode>("markdown");
  const messages = useMemo(
    () => (log ? requestMessages(log.request_payload) : []),
    [log],
  );
  useEffect(() => {
    const previous = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") onClose();
    };
    window.addEventListener("keydown", handleKeyDown);
    return () => {
      document.body.style.overflow = previous;
      window.removeEventListener("keydown", handleKeyDown);
    };
  }, [onClose]);
  return (
    <div
      className="drawer-backdrop"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget) onClose();
      }}
    >
      <aside
        className="log-drawer"
        role="dialog"
        aria-modal="true"
        aria-labelledby="log-detail-title"
      >
        <div className="drawer-head">
          <div>
            <span className="eyebrow">CALL DETAIL</span>
            <h2 id="log-detail-title">调用详情</h2>
            <div className="log-detail-id">
              <code>{id}</code>
              <CopyButton label="复制日志 ID" value={id} />
            </div>
          </div>
          <button
            className="icon-btn log-close-button"
            aria-label="关闭调用详情"
            onClick={onClose}
          >
            <X aria-hidden />
          </button>
        </div>
        {query.isLoading ? (
          <LoadingState
            label="加载中…"
            variant="region"
            className="log-detail-state"
          />
        ) : log ? (
          <div className="drawer-content">
            <dl className="log-meta-card">
              {[
                ["时间", new Date(log.created_at).toLocaleString("zh-CN")],
                ["调用源", sourceLabels[log.call_source] ?? log.call_source],
                ["调用凭据", formatCredential(log)],
                ["模型", log.model],
                [
                  "Provider",
                  providerLabels[log.provider_kind] ?? log.provider_kind,
                ],
                ["会话", String(log.request_payload.conversation_id ?? "—")],
                ["状态", log.status === "success" ? "成功" : "失败"],
              ].map(([label, value]) => (
                <div key={label}>
                  <dt>{label}</dt>
                  <dd>{value}</dd>
                </div>
              ))}
            </dl>
            {diagnostics ? (
              <>
                <div className="log-display-toolbar">
                  <span>内容展示</span>
                  <div className="log-segmented" aria-label="内容展示模式">
                    <button
                      className={displayMode === "readable" ? "active" : ""}
                      onClick={() => setDisplayMode("readable")}
                    >
                      可读
                    </button>
                    <button
                      className={displayMode === "json" ? "active" : ""}
                      onClick={() => setDisplayMode("json")}
                    >
                      JSON
                    </button>
                  </div>
                  <div
                    className="log-segmented text-mode"
                    aria-label="回复文本模式"
                  >
                    <button
                      className={textMode === "markdown" ? "active" : ""}
                      onClick={() => setTextMode("markdown")}
                    >
                      MD
                    </button>
                    <button
                      className={textMode === "raw" ? "active" : ""}
                      onClick={() => setTextMode("raw")}
                    >
                      原文
                    </button>
                  </div>
                </div>
                {log.error_message ? (
                  <div className="inline-alert danger">{log.error_message}</div>
                ) : null}
                <InspectorSection tone="request" title="请求上下文">
                  {displayMode === "json" ? (
                    <RawJson value={log.request_payload} />
                  ) : messages.length ? (
                    <div className="log-history-card">
                      <header>
                        <strong>对话历史 ({messages.length})</strong>
                        <CopyButton
                          label="复制请求上下文"
                          value={JSON.stringify(log.request_payload, null, 2)}
                        />
                      </header>
                      <MessageTrace messages={messages} />
                    </div>
                  ) : (
                    <div className="log-empty-block">
                      该日志没有保存可读请求上下文。
                    </div>
                  )}
                </InspectorSection>
                <InspectorSection tone="response" title="模型回复">
                  {displayMode === "json" ? (
                    <RawJson value={log.response_payload} />
                  ) : (
                    <div className="log-response-stack">
                      <div className="log-response-card">
                        <header>
                          <span>文本</span>
                          <CopyButton
                            label="复制模型回复"
                            value={responseContent(log.response_payload)}
                          />
                        </header>
                        <div className="log-response-content">
                          {responseContent(log.response_payload) ? (
                            textMode === "markdown" ? (
                              <div className="markdown-body">
                                <ReactMarkdown remarkPlugins={[remarkGfm]}>
                                  {responseContent(log.response_payload)}
                                </ReactMarkdown>
                              </div>
                            ) : (
                              <pre>{responseContent(log.response_payload)}</pre>
                            )
                          ) : (
                            <span>无文本回复</span>
                          )}
                        </div>
                      </div>
                      <details
                        className="log-response-meta"
                        open={responseTools(log.response_payload).length > 0}
                      >
                        <summary>
                          <span>TOOL_CALLS</span>
                          <small>
                            {responseTools(log.response_payload).length || "—"}
                          </small>
                          <ChevronDown aria-hidden />
                        </summary>
                        <pre>
                          {JSON.stringify(
                            responseTools(log.response_payload),
                            null,
                            2,
                          )}
                        </pre>
                      </details>
                      <div className="log-response-meta static">
                        <span>FINISH_REASON</span>
                        <code>
                          {responseFinishReason(log.response_payload)}
                        </code>
                        <CopyButton
                          label="复制结束原因"
                          value={responseFinishReason(log.response_payload)}
                        />
                      </div>
                    </div>
                  )}
                </InspectorSection>
              </>
            ) : (
              <p className="log-detail-state">
                当前身份可查看调用概况，完整请求与响应需要诊断权限。
              </p>
            )}
            <InspectorSection tone="metrics" title="Token 与耗时">
              <dl className="log-metrics-grid">
                {[
                  ["Prompt Tokens", formatNumber(log.prompt_tokens)],
                  ["Completion Tokens", formatNumber(log.completion_tokens)],
                  ["Total Tokens", formatNumber(log.total_tokens)],
                  ["总耗时", `${formatNumber(log.latency_ms)} ms`],
                  [
                    "首 Token",
                    integerValue(log.response_payload.first_token_latency_ms) ==
                    null
                      ? "—"
                      : `${formatNumber(integerValue(log.response_payload.first_token_latency_ms))} ms`,
                  ],
                  [
                    "轮次",
                    formatNumber(
                      integerValue(
                        log.response_payload.rounds,
                        log.request_payload.rounds,
                      ),
                    ),
                  ],
                ].map(([label, value]) => (
                  <div key={label}>
                    <dt>{label}</dt>
                    <dd>{value}</dd>
                  </div>
                ))}
              </dl>
            </InspectorSection>
            <div className="log-identifiers">
              <div>
                <span>日志 ID</span>
                <code>{log.id}</code>
              </div>
              <CopyButton label="复制日志 ID" value={log.id} />
              <div>
                <span>Trace ID</span>
                <code>{log.trace_id}</code>
              </div>
              <CopyButton label="复制 Trace ID" value={log.trace_id} />
              <Braces aria-hidden />
            </div>
          </div>
        ) : (
          <p className="log-detail-state">日志不存在。</p>
        )}
        <div className="drawer-footer">
          {log ? <LogReproductionButton log={log} /> : null}
          {canDelete && (
            <button className="btn danger" onClick={() => onDelete(id)}>
              删除日志
            </button>
          )}
          <button className="btn primary" onClick={onClose}>
            完成
          </button>
        </div>
      </aside>
    </div>
  );
}
