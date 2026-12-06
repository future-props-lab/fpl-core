import { InstructionStatus } from "./InstructionStatus";
import { AttachmentReference } from "./AttachmentReference";
import { GeneratedImageCard } from "./GeneratedImageCard";
import { MessageActionRow } from "./MessageActions";
import { messageAnchors, type MessageActions } from "./useMessageActions";
import { buildDisplayTimeline } from "../model/displayTimeline";
import { ArtifactCard, ApprovalCard } from "./RevisionCards";
import { TranscriptMarkdown } from "./TranscriptMarkdown";
import type {
  Detail,
  Reference,
  RunDetail,
  RunInstruction,
  SavedQuestion,
} from "../model/protocol";
import { QuestionCard } from "./QuestionCard";
import { ToolActivity } from "./ToolActivity";
import { RunSummary, ReasoningRow } from "./ActivityStatus";
import { feedbackTitle } from "./activityFormatting";
export { ExecutionInspector, FileInspector } from "./ActivityInspectors";
const messageTime = new Intl.DateTimeFormat("zh-CN", {
  dateStyle: "medium",
  timeStyle: "short",
});
const compactMessageTime = new Intl.DateTimeFormat("zh-CN", {
  timeStyle: "short",
});

export function ActivityFeed({
  detail,
  owner,
  runs,
  onReference,
  onRestoreInstruction,
  onApproval,
  onAnswer,
  onContinue,
  onReviseArtifact = async () => undefined,
  onReviseApproval = async () => undefined,
  onInspect,
  selectedTool,
  display,
  messageActions,
}: {
  detail: Detail;
  owner?: string;
  runs: RunDetail[];
  onReference: (reference: Reference) => void;
  onApproval: (actionId: string, allow: boolean) => Promise<void>;
  onAnswer: (
    question: SavedQuestion,
    answer: string,
    note: string,
  ) => Promise<void>;
  onContinue: (
    runId: string,
    mode: "agent" | "plan",
    prompt: string,
  ) => Promise<void>;
  onReviseArtifact?: (
    runId: string,
    kind: "plan" | "draft",
    content: string,
    note: string,
  ) => Promise<void>;
  onReviseApproval?: (
    actionId: string,
    arguments_: Record<string, unknown>,
    note: string,
  ) => Promise<void>;
  onRestoreInstruction?: (item: RunInstruction) => void;
  onInspect?: (key: string) => void;
  selectedTool?: string | null;
  display?: ReturnType<typeof buildDisplayTimeline>;
  messageActions?: MessageActions;
}) {
  const readOnly = !!detail.conversation.observation_only;
  const { entries } = display || buildDisplayTimeline(detail, runs);
  const anchors = messageActions && messageAnchors(detail.messages, entries);
  const instructions = new Map(
    runs.flatMap((run) =>
      (run.instructions ?? []).map((item) => [item.message_id, item] as const),
    ),
  );
  const runById = new Map(runs.map((item) => [item.run.id, item.run]));
  const imageRuns = new Set(
    entries
      .filter((item) => item.kind === "image_generation")
      .map((item) => item.runId),
  );
  const continued = new Set(
    runs.map((item) => item.run.source_run_id).filter(Boolean),
  );
  const latestArtifacts = new Map<string, string>();
  for (const item of entries)
    if (item.kind === "artifact")
      latestArtifacts.set(
        `${item.artifact.runId}:${item.artifact.kind}`,
        item.artifact.callId,
      );
  const artifactRuns = new Set(
    entries
      .filter((item) => item.kind === "artifact")
      .map((item) => item.artifact.runId),
  );
  return (
    <>
      {entries.map((item) => {
        if (item.kind === "image_generation")
          return (
            <GeneratedImageCard
              key={`image:${item.runId}:${item.generation.item_id}`}
              generation={item.generation}
              conversationId={detail.conversation.id}
            />
          );
        if (item.kind === "run_error")
          return (
            <div
              className="amadeus-run-status"
              key={`error:${item.id}`}
              role="status"
            >
              {item.text}
            </div>
          );
        if (item.kind === "run_summary") {
          const { run } = item;
          let label: string | undefined;
          if (run.status === "waiting_approval") {
            const actions = detail.actions.filter(
              (action) => action.run_id === run.id,
            );
            if (
              actions.length &&
              actions.every((action) =>
                ["completed", "failed", "rejected", "cancelled"].includes(
                  action.status,
                ),
              )
            )
              label = "审批已处理";
          } else if (
            run.status === "waiting_question" &&
            detail.questions?.some(
              (question) =>
                question.run_id === run.id && question.status === "answered",
            )
          )
            label = "提问已回答";
          return (
            <RunSummary key={`summary:${run.id}`} run={run} label={label} />
          );
        }
        if (item.kind === "message") {
          const message = item.message;
          if (
            message.role === "assistant" &&
            !message.content &&
            message.run_id &&
            imageRuns.has(message.run_id)
          )
            return null;
          const actionAnchor = anchors?.get(message.id);
          const feedback =
            message.role === "user" ? feedbackTitle(message.content) : null;
          const run = message.run_id ? runById.get(message.run_id) : undefined;
          const streaming = item.streaming ?? message.id.startsWith("stream:");
          const responseKey =
            run &&
            message.role === "assistant" &&
            !message.id.startsWith("event:") &&
            !message.id.startsWith("chunk:") &&
            (streaming || run.partial_text === message.content)
              ? `reply:${run.id}`
              : `message:${message.id}`;
          const legacyPlan =
            run?.mode === "plan" &&
            run.status === "completed" &&
            !artifactRuns.has(run.id) &&
            (!message.id.startsWith("chunk:") ||
              run.partial_text === message.content);
          return (
            <article
              key={responseKey}
              className={`amadeus-message ${message.role}`}
              aria-label={message.role === "user" ? "你的消息" : "Amadeus 回复"}
              data-amadeus-message-id={actionAnchor?.id}
              tabIndex={actionAnchor ? -1 : undefined}
            >
              <div className="amadeus-message-content">
                {!!message.references?.length && (
                  <div className="amadeus-message-refs">
                    {message.references
                      .filter(
                        (reference) =>
                          !(
                            message.run_id &&
                            imageRuns.has(message.run_id) &&
                            reference.source === "outputs"
                          ),
                      )
                      .map((reference, index) => (
                        <AttachmentReference
                          key={`${reference.id}-${index}`}
                          reference={reference}
                          conversationId={detail.conversation.id}
                          onOpen={onReference}
                        />
                      ))}
                  </div>
                )}
                {feedback ? (
                  <details className="amadeus-feedback-message">
                    <summary>{feedback} · 查看意见</summary>
                    <pre>{message.content}</pre>
                  </details>
                ) : legacyPlan ? (
                  <ArtifactCard
                    readOnly={readOnly}
                    artifact={{
                      kind: "plan",
                      title: "执行计划",
                      body: message.content,
                      steps: [],
                      runId: run.id,
                      callId: message.id,
                    }}
                    current={!continued.has(run.id)}
                    onRevise={onReviseArtifact}
                    onExecute={(id) =>
                      onContinue(
                        id,
                        "agent",
                        "按照上一份计划执行。先重新读取当前项目状态和版本；修改前等待用户审批。",
                      )
                    }
                  />
                ) : (
                  <TranscriptMarkdown
                    text={message.content}
                    streaming={streaming}
                  />
                )}
              </div>
              {instructions.has(message.id) && (
                <InstructionStatus
                  item={instructions.get(message.id)!}
                  restore={onRestoreInstruction}
                />
              )}
              {message.role === "user" &&
                Number.isFinite(Date.parse(message.created_at)) && (
                  <time
                    dateTime={message.created_at}
                    title={messageTime.format(new Date(message.created_at))}
                  >
                    {compactMessageTime.format(new Date(message.created_at))}
                  </time>
                )}
              {actionAnchor && messageActions && (
                <MessageActionRow
                  message={actionAnchor}
                  actions={messageActions}
                />
              )}
            </article>
          );
        }
        if (item.kind === "reasoning") {
          const key = `reasoning:${item.runId}:${item.sequence}`;
          return (
            <ReasoningRow
              key={key}
              text={item.text}
              storageKey={
                owner && `amadeus:${owner}:${detail.conversation.id}:${key}`
              }
            />
          );
        }
        if (item.kind === "question")
          return (
            <QuestionCard
              readOnly={readOnly}
              key={`question:${item.question.id}`}
              question={item.question}
              onAnswer={onAnswer}
              onContinue={onContinue}
              canContinue={
                item.question.status === "answered" &&
                !continued.has(item.question.run_id)
              }
              mode={runById.get(item.question.run_id)?.mode || "agent"}
            />
          );
        if (item.kind === "artifact")
          return (
            <ArtifactCard
                    readOnly={readOnly}
              key={`artifact:${item.artifact.runId}:${item.artifact.callId}`}
              artifact={item.artifact}
              current={
                !continued.has(item.artifact.runId) &&
                latestArtifacts.get(
                  `${item.artifact.runId}:${item.artifact.kind}`,
                ) === item.artifact.callId &&
                runById.get(item.artifact.runId)?.status === "completed"
              }
              onRevise={onReviseArtifact}
              onExecute={(id) =>
                onContinue(
                  id,
                  "agent",
                  "按照上一份计划执行。先重新读取当前项目状态和版本；修改前等待用户审批。",
                )
              }
            />
          );
        if (item.kind === "milestone") {
          const key = `milestone:${item.runId}:${item.steps[0].callId}`;
          return (
            <ToolActivity
              key={key}
              item={item}
              storageKey={
                owner && `amadeus:${owner}:${detail.conversation.id}:${key}`
              }
              inspect={onInspect}
              selected={selectedTool}
            />
          );
        }
        const tool = item.tool;
        const status = tool.displayStatus;
        const canContinue =
          !!tool.action?.run_id &&
          ["completed", "failed", "rejected", "cancelled"].includes(status) &&
          !continued.has(tool.runId);
        return (
          <ApprovalCard
            readOnly={readOnly}
            key={`action:${tool.runId}:${tool.callId}`}
            tool={tool}
            onApproval={onApproval}
            onRevise={onReviseApproval}
            onContinue={onContinue}
            canContinue={canContinue}
          />
        );
      })}
    </>
  );
}
