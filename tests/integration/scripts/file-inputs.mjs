export function audioSample() {
  const wav = Buffer.alloc(64044);
  wav.write("RIFF");
  wav.writeUInt32LE(wav.length - 8, 4);
  wav.write("WAVEfmt ", 8);
  wav.writeUInt32LE(16, 16);
  wav.writeUInt16LE(1, 20);
  wav.writeUInt16LE(1, 22);
  wav.writeUInt32LE(16000, 24);
  wav.writeUInt32LE(32000, 28);
  wav.writeUInt16LE(2, 32);
  wav.writeUInt16LE(16, 34);
  wav.write("data", 36);
  wav.writeUInt32LE(wav.length - 44, 40);
  return wav;
}

/** Only use the selected, isolated browser context, never a developer profile. */
export function fileInputs(context, { origin, cookies }) {
  if (!/^http:\/\/127\.0\.0\.1:\d+$/.test(origin))
    throw Error("Expected an isolated local origin");
  const csrf = Object.entries(cookies).find(([name]) => name.endsWith("_csrf"))?.[1];
  if (!csrf) throw Error("Expected an application CSRF cookie");
  const headers = { Origin: origin, "X-CSRF-Token": csrf };

  async function request(path, options) {
    const response = await context.request.fetch(origin + path, {
      maxRedirects: 0,
      ...options,
    });
    if (!response.ok()) throw Error(path + ": " + response.status());
    return response.json();
  }
  const get = (path) => request(path, { method: "GET" });
  const post = (path, data, multipart = false) =>
    request(path, { method: "POST", headers, ...(multipart ? { multipart: data } : { data }) });
  const upload = (name, mimeType, buffer) =>
    post("/v1/files", { upload: { name, mimeType, buffer } }, true);

  async function createFolder() {
    const name = "公共文件验收";
    await post("/v1/core/file-library/folders", { name, parent_id: null });
    return name;
  }

  async function resource(name, type, buffer) {
    const rpc = (action, params) =>
      post("/v1/core/rpc", { method: "resource.upload." + action, params });
    const { id } = await rpc("begin", {
      name,
      mime_type: type,
      byte_size: buffer.length,
    });
    await rpc("append", {
      id,
      offset: 0,
      data_base64: buffer.toString("base64"),
    });
    return rpc("finish", { id });
  }

  async function createProject(product, title) {
    if (product === "thought-workshop")
      return post("/v1/thought-workshop/knowledge-bases", { title, description: "" });
    const body = { title };
    if (product === "audio-annotation")
      body.asset_id = (await upload("source.wav", "audio/wav", audioSample())).id;
    if (product === "visual-workshop") body.kind = "canvas";
    if (product === "presentation-workshop")
      body.document = {
        version: 3,
        width: 1280,
        height: 720,
        slides: [{ id: "slide1", background: "#ffffff", notes: "", elements: [] }],
      };
    return post(`/v1/${product}/projects`, body);
  }
  return { get, post, upload, createFolder, resource, createProject };
}
