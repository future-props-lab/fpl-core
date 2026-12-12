import { audioSample, fileInputs } from "./file-inputs.mjs";

// Rasterise only synthetic geometry. No account files, provider data or Python imaging tools.
async function images(page) {
  const pngs = await page.evaluate(() =>
    Array.from({ length: 19 }, (_, i) => {
      const canvas = document.createElement("canvas");
      canvas.width = i ? 480 : 32;
      canvas.height = i ? 270 : 24;
      const g = canvas.getContext("2d");
      g.fillStyle = [
        "#dae4dc",
        "#e3d8c9",
        "#cbdce5",
        "#e4d1ce",
        "#d5d3e6",
        "#c7dedc",
      ][i % 6];
      g.fillRect(0, 0, 480, 270);
      g.fillStyle = ["#d28c54", "#b96b63", "#e1af62"][i % 3];
      g.beginPath();
      g.arc(325 - (i % 4) * 20, 65, 45, 0, Math.PI * 2);
      g.fill();
      g.fillStyle = ["#628177", "#6c818f", "#8d7c72"][i % 3];
      g.beginPath();
      g.moveTo(0, 200);
      g.lineTo(120, 100 + (i % 3) * 20);
      g.lineTo(260, 200);
      g.lineTo(380, 120);
      g.lineTo(480, 190);
      g.lineTo(480, 270);
      g.lineTo(0, 270);
      g.fill();
      g.fillStyle = "white";
      g.font = "16px sans-serif";
      g.fillText("STORYBOARD / " + i, 20, 30);
      return canvas.toDataURL().split(",")[1];
    }),
  );
  return pngs.map((data) => Buffer.from(data, "base64"));
}

export async function seedFiles({ page, context, fixture, product }) {
  const [png, ...scenes] = await images(page);
  const wav = audioSample();
  const { get, post, upload, resource, createProject } = fileInputs(context, fixture);
  const image = await resource("library-image.png", "image/png", png),
    audio = await resource("library-audio.wav", "audio/wav", wav),
    text = await resource(
      "library-note.txt",
      "text/plain",
      Buffer.from("preserved original"),
    );
  const nativeFiles = [];
  for (const [i, scene] of scenes.entries()) {
    const name = `scene-${String(i + 1).padStart(2, "0")}.png`;
    nativeFiles.push(await upload(name, "image/png", scene));
  }
  const project = await createProject(product, "文件库验收");
  let note;
  if (product === "thought-workshop") {
    note = await post("/v1/thought-workshop/notes", {
      knowledge_base_id: project.id,
      expected_knowledge_revision: project.revision,
      title: "附件验收",
      schema_version: 2,
      favorite: false,
      pinned: false,
      document: { type: "doc", content: [{ type: "paragraph" }] },
    });
  }

  return {
    project,
    note,
    nativeFiles,
    get,
    png,
    scenes,
    wav,
    text,
    image,
    audio,
  };
}
