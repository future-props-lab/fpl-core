export type ImageSize = 128 | 320 | 640 | 1280;

/** Standard builds ship one SVG. Only local builds contain marks and cutouts. */
export function workshopAssets(
  application: string,
  base: string,
  localBrandEnabled: boolean,
) {
  const programAsset = (path: string) => base + path.replace(/^\//, "");
  const icon = programAsset("app-icon.svg");
  return {
    programAsset,
    localBrandEnabled,
    brandAsset: localBrandEnabled
      ? programAsset(`brand/${application}-mark.png`)
      : icon,
    cutoutAsset: localBrandEnabled
      ? programAsset(`brand/${application}-mark-cutout.png`)
      : icon,
  };
}

export type ImageOptions = {
  base: string;
  programAsset: (path: string) => string;
  variants: Readonly<Record<string, Readonly<Record<string, string>>>>;
};

const thumbnail = /^\/v1\/files\/[^/]+\/(content|download)$/;
const resizable = [
  /^\/v1\/files\/[^/]+\/thumbnail$/,
  /^\/v1\/model-test\/(generation-tasks\/[^/]+|conversations\/[^/]+\/attachments\/[^/]+)\/content$/,
  /^\/v1\/account\/profile\/avatar$/,
  /^\/v1\/thought-workshop\/community\/publications\/[^/]+\/(cover|assets\/[^/]+\/content)$/,
  /^\/v1\/creative-workshop\/(items|releases)\/[^/]+\/cover$/,
];

/** Only known local preview routes accept a size. Keep external URLs opaque. */
export function imagePreviewSource(
  source: string,
  size: ImageSize = 640,
): string {
  if (!source.startsWith("/v1/")) return source;
  const hash = source.indexOf("#");
  const local = hash < 0 ? source : source.slice(0, hash);
  const query = local.indexOf("?");
  let path = query < 0 ? local : local.slice(0, query);
  if (thumbnail.test(path)) {
    path = path.slice(0, path.lastIndexOf("/") + 1) + "thumbnail";
  } else if (!resizable.some((pattern) => pattern.test(path))) return source;
  const params = new URLSearchParams(query < 0 ? "" : local.slice(query + 1));
  params.set("size", String(size));
  return path + "?" + params.toString() + (hash < 0 ? "" : source.slice(hash));
}

type Sources = { src: string; srcSet?: string; sizes?: string };

/** Public variants are build resources. The host owns their base and URL mapping. */
export function createPublicImageSources({
  base,
  programAsset,
  variants,
}: ImageOptions) {
  return function publicImageSources(source: string, width = 64): Sources {
    const canonical =
      base && base !== "/" && source.startsWith(base)
        ? "/" + source.slice(base.length)
        : source;
    if (!/^\/(brand|providers|presentation-templates)\//.test(canonical))
      return { src: source };
    const entries = variants[canonical] ?? {};
    const candidates = Object.entries(entries)
      .filter(
        ([key, value]) =>
          /^[1-9]\d*$/.test(key) &&
          Number.isSafeInteger(Number(key)) &&
          value.trim(),
      )
      .map(([key, value]) => ({ size: Number(key), src: programAsset(value) }))
      .sort((a, b) => a.size - b.size);
    if (!candidates.length) return { src: programAsset(canonical) };
    const pixels = Number.isFinite(width) && width > 0 ? width : 64;
    const chosen =
      candidates.find(({ size }) => size >= pixels) ?? candidates.at(-1)!;
    return {
      src: chosen.src,
      srcSet: candidates
        .map(({ src, size }) => src + " " + size + "w")
        .join(", "),
      sizes: pixels + "px",
    };
  };
}
