import { useState } from "react";
import { ChevronRight } from "lucide-react";
import type { SavedQuestion } from "../model/protocol";
export function QuestionCard({
  question,
  onAnswer,
  onContinue,
  canContinue,
  mode,
  readOnly = false,
}: {
  question: SavedQuestion;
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
  canContinue: boolean;
  mode: "agent" | "plan";
  readOnly?: boolean;
}) {
  const [answer, setAnswer] = useState("");
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  if (question.status === "answered")
    return (
      <section className="amadeus-history-receipt" aria-label="Amadeus 提问">
        <details>
          <summary>
            <ChevronRight size={14} aria-hidden />
            <strong>已回答</strong>
            <span title={question.prompt}>{question.prompt}</span>
          </summary>
          <div className="amadeus-history-receipt-body">
            <p>{question.prompt}</p>
            <p>你的回答 · {question.answer?.answer}</p>
            {question.answer?.note && <p>{question.answer.note}</p>}
          </div>
        </details>
        {!readOnly && canContinue && (
          <button
            type="button"
            onClick={() =>
              void onContinue(question.run_id, mode, "根据已经回答的问题继续。")
            }
          >
            继续对话
          </button>
        )}
      </section>
    );
  return (
    <section className="amadeus-interaction-card" aria-label="Amadeus 提问">
      <strong>需要你的回答</strong>
      <p>{question.prompt}</p>
      {readOnly ? <div>迁入历史只读，原提问状态保留</div> : question.status === "pending" ? (
        <>
          {!!question.options.length && (
            <div
              className="amadeus-question-options"
              role="group"
              aria-label="可选答案"
            >
              {question.options.map((option) => (
                <button
                  key={option}
                  type="button"
                  aria-pressed={answer === option}
                  onClick={() => setAnswer(option)}
                >
                  {option}
                </button>
              ))}
            </div>
          )}
          {question.allow_text && (
            <input
              aria-label="回答"
              value={answer}
              onChange={(event) => setAnswer(event.target.value)}
              placeholder={
                question.options.length ? "选择选项或输入其他答案" : "输入答案"
              }
            />
          )}
          <input
            aria-label="补充说明"
            value={note}
            onChange={(event) => setNote(event.target.value)}
            placeholder="补充说明（可选）"
          />
          {error && <small role="alert">{error}</small>}
          <button
            type="button"
            disabled={!answer.trim() || submitting}
            onClick={() => {
              setSubmitting(true);
              void onAnswer(question, answer.trim(), note.trim())
                .catch((cause) => setError(String(cause)))
                .finally(() => setSubmitting(false));
            }}
          >
            提交回答
          </button>
        </>
      ) : (
        <div>提问已结束</div>
      )}
    </section>
  );
}
