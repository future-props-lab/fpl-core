import type { AssistantTransport } from "./ports";
import type { SavedQuestion } from "@fpl/core-ui/assistant-model";

export function submitAmadeusAnswer(
  { fetchApiJson }: Pick<AssistantTransport, "fetchApiJson">,
  conversationId: string,
  question: SavedQuestion,
  answer: string,
  note: string,
) {
  return fetchApiJson<SavedQuestion>(
    `/v1/amadeus/conversations/${conversationId}/questions/${question.id}/answer`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ answer, note }),
    },
  );
}
