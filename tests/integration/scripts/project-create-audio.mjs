import { syntheticWav } from "./synthetic-audio.mjs";

function importFile(entry, name, text, size) {
  const segment = { start_ms: 100, end_ms: 750, text };
  if (entry === "project-json")
    return {
      kind: "future-props-audio-annotation",
      schema_version: "1.0",
      project: {
        title: name,
        source: {
          asset_id: "old-source",
          display_name: "原录音.wav",
          original_filename: "original.wav",
        },
      },
      speakers: [],
      segments: [{ ...segment, id: "seg1", status: "draft" }],
    };
  if (entry === "recognition-json")
    return {
      kind: "future-props-transcription",
      schema_version: "1.1",
      source: {
        kind: "library",
        asset_id: "old-source",
        filename: name + ".wav",
        mime_type: "audio/wav",
        byte_size: size,
      },
      recognition: {
        text,
        segments: [
          {
            ...segment,
            speaker: "A",
            translation: "example",
            speaker_candidates: ["A", "B"],
            is_overlap: true,
          },
        ],
      },
    };
}

export function audioEntry({ page, entry, result, check, expect }) {
  const name = "录音验收 " + entry;
  const text = "合成片段 " + entry;
  const wav = syntheticWav();
  const imported = importFile(entry, name, text, wav.length);
  const home = entry === "home";
  const dialog = page.getByRole("dialog", {
    name: imported ? "导入标注项目" : "新建标注任务",
    exact: true,
  });
  const retry = dialog.getByRole("button", {
    name: imported ? "导入并打开" : "创建并打开",
    exact: true,
  });
  const title = dialog.getByLabel("任务名称", { exact: true });
  const selected = dialog.getByText(/^已选录音 /);
  let asset, displayName;
  result.uploads = [];
  return {
    start: home ? "/core/home" : "/apps/audio-annotation",
    endpoint: {
      "project-json": "/v1/audio-annotation/imports",
      "recognition-json": "/v1/audio-annotation/transcription-imports",
    }[entry],
    async submit() {
      if (imported) {
        await page.getByLabel("导入项目 JSON", { exact: true }).setInputFiles({
          name: entry + ".json",
          mimeType: "application/json",
          buffer: Buffer.from(JSON.stringify(imported)),
        });
        await expect(title).toHaveValue(name);
      } else {
        await page
          .getByRole("button", {
            name: home ? "新建项目" : "新建任务",
            exact: true,
          })
          .first()
          .click();
        await title.fill(name);
      }
      await dialog.getByLabel("上传录音文件", { exact: true }).setInputFiles({
        name: entry + ".wav",
        mimeType: "audio/wav",
        buffer: wav,
      });
      await expect.poll(() => displayName).toBeTruthy();
      await expect(selected).toContainText(displayName);
      await retry.click();
    },
    async upload(route) {
      check(result.uploads.length === 0);
      result.uploads.push(null);
      const response = await route.fetch({ maxRedirects: 0, maxRetries: 0 });
      result.uploads[0] = response.status();
      check(response.ok());
      const stored = await response.json();
      asset = stored.id;
      displayName = stored.display_name || entry + ".wav";
      check(typeof asset === "string" && asset.length > 0);
      await route.fulfill({ response });
    },
    validateRequest(payload) {
      check(asset && payload.asset_id === asset && payload.title === name);
      if (imported)
        check(
          payload.segments?.length === 1 && payload.segments[0].text === text,
        );
      if (entry === "recognition-json") {
        check(
          payload.source_kind === "json" &&
            !("task_id" in payload) &&
            payload.text === text &&
            payload.segments[0].start_ms === 100 &&
            payload.segments[0].end_ms === 750 &&
            payload.segments[0].speaker === "A",
        );
        result.sourceKind = payload.source_kind;
        result.segmentFieldsOnly =
          Object.keys(payload.segments[0]).sort().join() ===
          "end_ms,speaker,start_ms,text";
      }
    },
    validateProject(project) {
      check(
        project.title === name &&
          project.asset_id === asset &&
          project.duration_ms === 1000,
      );
    },
    async waitForRetry() {
      await expect(dialog.getByRole("alert")).toContainText(
        "原样重试会沿用同一操作编号",
      );
      await expect(title).toHaveValue(name);
      await expect(selected).toContainText(displayName);
      await expect(retry).toBeEnabled();
      return retry;
    },
    async verifyEditor(editor) {
      if (imported) await expect(editor).toHaveValue(text);
      check(result.uploads.length === 1);
      result.recordingVerified = true;
    },
  };
}
