import assert from "node:assert/strict";
import test from "node:test";
import {
  approximateTokens,
  integerValue,
  requestMessages,
  responseContent,
  responseFinishReason,
  responseTools,
} from "../web/src/features/models/logs/logTraceModel.ts";

test("request system and message-array precedence is retained even for empty values", () => {
  assert.deepEqual(requestMessages({ system: "primary", system_prompt: "secondary", messages: [] }),
    [{ id: "system", role: "system", label: "系统指令", content: "primary" }]);
  assert.deepEqual(requestMessages({ system: "", system_prompt: "secondary", messages: [], prompt: "suppressed", input: "also suppressed" }), []);
  assert.deepEqual(requestMessages({ system: null, system_prompt: "fallback", prompt: "question", input: "ignored" }),
    [{ id: "system", role: "system", label: "系统指令", content: "fallback" }, { id: "prompt", role: "user", label: "用户", content: "question" }]);
  assert.deepEqual(requestMessages({ messages: {}, prompt: "", input: "ignored" }), []);
});

test("rich message parts keep text/content/image priority and unknown roles remain tool messages", () => {
  const [message] = requestMessages({ messages: [{ role: "developer", name: "worker", content: [
    { text: "text", content: "ignored", type: "image" }, { content: "content", type: "image" },
    { type: "image_url", image_url: { url: "private" } }, { type: "image", text: "" }, null, false, 0,
  ] }] });
  assert.equal(message.id, "request-0"); assert.equal(message.role, "tool");
  assert.equal(message.label, "工具 · worker"); assert.equal(message.content, "text\ncontent\n[图片]\nfalse\n0");
  assert.equal(requestMessages({ messages: [{ role: "assistant", content: null, text: "fallback" }] })[0].content, "fallback");
  assert.equal(requestMessages({ messages: [{ role: "assistant", content: "", text: "ignored" }] }).length, 0);
});

test("tool-call names and arguments retain nested and nullish selection without fabricating a base message", () => {
  assert.deepEqual(requestMessages({ messages: [{ tool_calls: [null,
    { function: { name: "zero", arguments: 0, input: "ignored" } },
    { name: "direct", input: false }, { function: { arguments: "", input: "ignored" } }, {},
  ] }] }), [
    { id: "request-0-tool-0", role: "tool", label: "工具调用 · zero", content: "0" },
    { id: "request-0-tool-1", role: "tool", label: "工具调用 · direct", content: "false" },
    { id: "request-0-tool-2", role: "tool", label: "工具调用 · 未命名工具", content: "" },
    { id: "request-0-tool-3", role: "tool", label: "工具调用 · 未命名工具", content: "{}" },
  ]);
});

test("attachments are filtered without mutating input or losing their original object identity", () => {
  const attachment = Object.freeze({ mime_type: "image/png", byte_size: 123 });
  const input = Object.freeze({ messages: Object.freeze([Object.freeze({ role: "user", attachments: Object.freeze([null, attachment, "ignored"]) })]) });
  const result = requestMessages(input);
  assert.equal(result.length, 1); assert.equal(result[0].content, "");
  const attachments = result[0].attachments; assert(attachments);
  assert.equal(attachments.length, 1); assert.equal(attachments[0], attachment);
  assert.equal(input.messages[0].attachments.length, 3);
});

test("response text prefers direct message and only the first record choice", () => {
  assert.equal(responseContent({ message: {}, content: "suppressed", choices: [{ message: { content: "ignored" } }] }), "");
  assert.equal(responseContent({ message: { text: "direct" }, choices: [{ message: { content: "choice" } }] }), "direct");
  assert.equal(responseContent({ choices: [null, 1, { message: { content: "first record" } }, { message: { content: "later" } }] }), "first record");
  assert.equal(responseContent({ choices: [{ message: null }, { message: { content: "not searched" } }], output: "top-level fallback" }), "top-level fallback");
  assert.equal(responseContent({ content: null, output: [{ type: "image" }, { text: "after image" }], text: "ignored" }), "[图片]\nafter image");
});

test("actions arrays override tool_calls, including an empty actions array", () => {
  const call = Object.freeze({ function: { name: "tool" } });
  assert.deepEqual(responseTools({ actions: [], message: { tool_calls: [call] }, tool_calls: [call] }), []);
  assert.deepEqual(responseTools({ actions: [false, call, null], tool_calls: [{ name: "ignored" }] }), [call]);
  assert.equal(responseTools({ message: { tool_calls: [call] } })[0], call);
  assert.deepEqual(responseTools({ message: { tool_calls: false }, tool_calls: [call] }), []);
  assert.deepEqual(responseTools({ message: { tool_calls: null }, tool_calls: [call] }), [call]);
});

test("finish reasons preserve empty/false/zero priority before choice and run status", () => {
  for (const value of ["", false, 0]) assert.equal(responseFinishReason({ finish_reason: value, choices: [{ finish_reason: "choice" }], run_status: "run" }), String(value));
  assert.equal(responseFinishReason({ finish_reason: null, choices: [null, { finish_reason: "choice" }], run_status: "run" }), "choice");
  assert.equal(responseFinishReason({ choices: [], run_status: "running" }), "running");
  assert.equal(responseFinishReason({}), "—");
});

test("numeric metrics select the first actual number without coercion or a new finite-number policy", () => {
  assert.equal(integerValue("12", null, 0, 9), 0);
  assert.equal(integerValue("12", false, undefined), null);
  assert.equal(integerValue(undefined, -1.5, 2), -1.5);
  assert(Number.isNaN(integerValue(NaN, 2)));
  assert.equal(integerValue(Infinity, 2), Infinity);
});

test("approximate display tokens retain Unicode code-point and basic CJK estimation boundaries", () => {
  assert.equal(approximateTokens(""), 0); assert.equal(approximateTokens("abcd"), 1); assert.equal(approximateTokens("abcde"), 2);
  assert.equal(approximateTokens("汉字"), 2); assert.equal(approximateTokens("汉a🙂"), 2);
  assert.equal(approximateTokens("\u3400\u9fff"), 2);
  assert.equal(approximateTokens("\u3400\u3401"), 2);
  assert.equal(approximateTokens("\u9fff\u9fff"), 2);
  assert.equal(approximateTokens("\u33ff\ua000"), 1);
  assert.equal(approximateTokens("𠀀𠀀"), 1);
  assert.equal(approximateTokens("🙂🙂🙂🙂"), 1); assert.equal(approximateTokens("🙂🙂🙂🙂🙂"), 2);
});

test("text stays byte-preserved while structured values use the existing indented JSON display", () => {
  assert.equal(responseContent({ text: "  unchanged\n" }), "  unchanged\n");
  assert.equal(responseContent({ content: { first: 1, second: { enabled: false } } }), '{\n  "first": 1,\n  "second": {\n    "enabled": false\n  }\n}');
  assert.equal(responseContent({ content: null }), "");
});
