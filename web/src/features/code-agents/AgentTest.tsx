import { useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ApiError, fetchApiJson } from "@platform/api/client";
import { Feedback } from "@shared/ui/RequestFeedback";
import type { Agent } from "./api";
import "./agent-test.css";

type RunDetail = {
  run: {
    id: string;
    status: string;
    partial_text: string;
    error_message?: string;
  };
};
const post = (body?: unknown) => ({
  method: "POST",
  headers: { "Content-Type": "application/json" },
  ...(body === undefined ? {} : { body: JSON.stringify(body) }),
});
export function AgentTest({ agent }: { agent: Agent }) {
  const [prompt, setPrompt] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [conversation, setConversation] = useState("");
  const [runId, setRunId] = useState("");
  const submitted = useRef(false);
  const available = agent.enabled && agent.available;
  const root = `/v1/amadeus/conversations/${encodeURIComponent(conversation)}`;
  const result = useQuery({
    queryKey: ["acp-agent-test", conversation, runId],
    enabled: !!conversation && !!runId,
    queryFn: () =>
      fetchApiJson<RunDetail>(`${root}/runs/${encodeURIComponent(runId)}`),
    refetchInterval: (q) =>
      q.state.data?.run.status === "running" ? 800 : false,
  });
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
  const check = () =>
    perform(async () => {
      if (!conversation) return;
      const runs = await fetchApiJson<RunDetail[]>(`${root}/runs`);
      if (!runs.length)
        throw new Error("尚未查到运行回执，请继续核对；没有重新发送提示词。");
      setRunId(runs[0].run.id);
    });
  return (
    <section className="agent-test">
      <form
        className="core-form home-panel agent-test-panel"
        onSubmit={(e) => {
          e.preventDefault();
          if (busy || !available || submitted.current) return;
          void perform(async () => {
            const created = await fetchApiJson<{
              id: string;
              revision: number;
            }>("/v1/amadeus/conversations", post());
            setConversation(created.id);
            const path = `/v1/amadeus/conversations/${encodeURIComponent(created.id)}`;
            await fetchApiJson(
              `${path}/messages`,
              post({
                expected_revision: created.revision,
                role: "user",
                content: prompt,
              }),
            );
            submitted.current = true;
            try {
              const detail = await fetchApiJson<RunDetail>(
                `${path}/runs`,
                post({ agent_id: agent.id, codex_image_generation: false }),
              );
              setRunId(detail.run.id);
            } catch (e) {
              if (
                e instanceof ApiError &&
                e.status >= 400 &&
                e.status < 500 &&
                e.status !== 408 &&
                e.status !== 429
              )
                submitted.current = false;
              throw e;
            }
          });
        }}
      >
        <h2>智能体测试</h2>
        <p>通过 ACP 会话运行 {agent.name}，记录保存在当前账号的助手历史中。</p>
        {!available && <p role="status">请先启用并连接兼容的 ACP 智能体。</p>}
        <label>
          测试内容
          <textarea
            value={prompt}
            disabled={busy || !available || submitted.current}
            onChange={(e) => setPrompt(e.target.value)}
            rows={3}
          />
        </label>
        <Feedback error={error || result.error?.message} />
        <div className="agent-test-actions">
          <button
            className="btn primary"
            disabled={busy || !available || !prompt.trim() || submitted.current}
          >
            提交测试
          </button>
          {conversation && (
            <button
              type="button"
              className="btn"
              disabled={busy}
              onClick={() => void check()}
            >
              核对运行回执
            </button>
          )}
          {result.data && result.data.run.status !== "running" && (
            <button
              type="button"
              className="btn"
              onClick={() => {
                submitted.current = false;
                setConversation("");
                setRunId("");
              }}
            >
              新建测试
            </button>
          )}
        </div>
      </form>
      {result.data && (
        <section
          className="home-panel agent-test-result"
          aria-label="本次测试结果"
        >
          <p role="status">
            {(
              {
                running: "执行中",
                completed: "已完成",
                failed: "失败",
                cancelled: "已取消",
                interrupted: "已中断",
                paused: "等待处理",
              } as Record<string, string>
            )[result.data.run.status] ?? result.data.run.status}
          </p>
          <pre>{result.data.run.partial_text}</pre>
          {result.data.run.error_message && (
            <p role="alert">{result.data.run.error_message}</p>
          )}
          {result.data.run.status === "running" && (
            <button
              className="btn"
              disabled={busy}
              onClick={() =>
                void perform(async () => {
                  await fetchApiJson(
                    `${root}/runs/${encodeURIComponent(runId)}/cancel`,
                    post(),
                  );
                  await result.refetch();
                })
              }
            >
              停止测试
            </button>
          )}
        </section>
      )}
    </section>
  );
}
