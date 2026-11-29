/** Display associations, not authorization or permission to execute a Skill. */
export const WORKSHOPS = [
  { id: "visual-workshop", name: "视觉创作工坊", aliases: ["视觉工坊"] },
  { id: "video-editor", name: "视频剪辑工坊", aliases: ["剪辑工坊"] },
  { id: "presentation-workshop", name: "演示工坊", aliases: [] },
  { id: "thought-workshop", name: "思绪工坊", aliases: [] },
  { id: "galgame-workshop", name: "Galgame 工坊", aliases: ["Galgame工坊"] },
  { id: "audio-annotation", name: "录音标注工坊", aliases: [] },
  { id: "director-desk", name: "导演台", aliases: [] },
  { id: "motion-compositor", name: "特效制作工坊", aliases: [] },
] as const;
export type WorkshopId = (typeof WORKSHOPS)[number]["id"];
type Association = {
  id?: string;
  name?: string;
  resource_id?: string;
  targets?: string[];
  tags?: string[];
};
export type SkillImport = Association & {
  integration_id: string;
  kind: string;
};
export type SkillReceipt = { created_at?: string; resources: SkillImport[] };
const scopePrefix = "workshop:";
const all = WORKSHOPS.map(({ id }) => id);
const visual: WorkshopId[] = ["visual-workshop"];
const video: WorkshopId[] = ["video-editor"];
const thought: WorkshopId[] = ["thought-workshop"];
const presentation: WorkshopId[] = ["presentation-workshop"];
const galgame: WorkshopId[] = ["galgame-workshop"];
const audio: WorkshopId[] = ["audio-annotation"];

// Compatibility for the first official catalog, whose targets were broad labels.
// Exact resource identities only: descriptions and topical tags are not routing.
const legacy: Record<string, readonly WorkshopId[]> = {
  "future-props-lab-automation": all,
  "fpl-connect": all,
  "fpl-contracts": all,
  "files-library": all,
  "integrations-admin": all,
  "call-logs-readonly": all,
  "model-inference": all,
  "workshop-project-library": all.filter((id) => id !== "thought-workshop"),
  "visual-canvas-editing": visual,
  "visual-project-assets": visual,
  "visual-generation-tasks": visual,
  "visual-character-replacement": visual,
  "character-three-view-sheet": visual,
  "scene-multiview-sheet": visual,
  "h3-prompt-writing": visual,
  "paint-mv-storyboard": visual,
  "paint-mv-animate": visual,
  "whiteboard-teacher-video": ["visual-workshop", "video-editor"],
  "video-analysis": ["visual-workshop", "video-editor"],
  "remotion-markup": ["video-editor", "motion-compositor"],
  "remotion-captions": ["video-editor", "motion-compositor"],
  "video-media-assets": video,
  "video-render-export": video,
  "video-timeline-editing": video,
  "presentation-slides-editing": presentation,
  "presentation-pptx-export": presentation,
  "ppt-authoring": presentation,
  "product-introduction": presentation,
  "thought-knowledge-library": thought,
  "thought-note-editing": thought,
  "thought-writing-assistant": thought,
  "research-to-document": thought,
  "galgame-story-editing": galgame,
  "galgame-project-assets": galgame,
  "galgame-transcription-asr": galgame,
  "galgame-export-handoff": galgame,
  "audio-annotation-project-and-document": audio,
  "audio-annotation-segment-transcription": audio,
  "director-project-library": ["director-desk"],
  "director-scene-tools": ["director-desk"],
  "fpl-character-cards": visual,
  "fpl-scene-cards": visual,
  "fpl-prop-cards": visual,
  "fpl-story-to-storyboard": visual,
  "fpl-image-model-prompts": visual,
  "fpl-video-model-prompts": visual,
  "fpl-speech-audio-prompts": visual,
  "fpl-video-replacement": ["visual-workshop", "video-editor"],
  "fpl-long-video-production": ["visual-workshop", "video-editor"],
  "visual-creation-foundations": ["visual-workshop", "video-editor"],
  "character-short-film": ["visual-workshop", "video-editor"],
};

function targetId(value: string): WorkshopId | undefined {
  const normalized = value.trim().toLowerCase();
  return WORKSHOPS.find((w) =>
    [w.id, `dsh-${w.id}`, w.name, ...w.aliases].some(
      (alias) => alias.toLowerCase() === normalized,
    ),
  )?.id;
}
export function currentWorkshop(product?: {
  projectsUrl: string;
  name: string;
}): WorkshopId | null {
  if (!product) return null;
  const path = new URL(product.projectsUrl, "https://local.invalid").pathname;
  return (
    WORKSHOPS.find(
      (w) => path === `/apps/${w.id}` || path.startsWith(`/apps/${w.id}/`),
    )?.id ??
    targetId(product.name) ??
    null
  );
}
export function publicSkillTags(tags: string[]): string[] {
  return tags.filter((tag) => !tag.startsWith(scopePrefix));
}
export function withWorkshopTags(
  tags: string[],
  ids: readonly WorkshopId[],
): string[] {
  return [
    ...publicSkillTags(tags),
    ...(ids.length
      ? [...new Set(ids)].map((id) => scopePrefix + id)
      : [scopePrefix + "none"]),
  ];
}
export function workshopIds(item: Association): WorkshopId[] {
  const explicit =
    item.tags?.filter((tag) => tag.startsWith(scopePrefix)) ?? [];
  if (explicit.length)
    return [
      ...new Set(
        explicit.flatMap(
          (tag) => targetId(tag.slice(scopePrefix.length)) ?? [],
        ),
      ),
    ];
  const targets = item.targets ?? [];
  const matched = targets.flatMap((target) => targetId(target) ?? []);
  if (matched.length) return [...new Set(matched)];
  // Only known historical umbrella labels may fall back to the legacy catalog.
  if (targets.some((target) => !["通用 Agent", "FPL 工坊"].includes(target)))
    return [];
  for (const identity of [item.resource_id, item.id, item.name]) {
    if (identity && legacy[identity]) return [...legacy[identity]];
  }
  return [];
}
export function relatedToWorkshop(
  item: Association,
  workshop: WorkshopId | null,
): boolean {
  return workshop === null || workshopIds(item).includes(workshop);
}
export function importedSkillAssociations(
  receipts: SkillReceipt[],
): Map<string, SkillImport> {
  const result = new Map<string, SkillImport>();
  for (const receipt of [...receipts].sort((a, b) =>
    (a.created_at ?? "").localeCompare(b.created_at ?? ""),
  ))
    for (const item of receipt.resources) {
      if (item.kind === "skills") result.set(item.integration_id, item);
    }
  return result;
}
export function installedSkillWorkshopIds(
  item: Association,
  imported?: SkillImport,
): WorkshopId[] {
  if (item.tags?.some((tag) => tag.startsWith(scopePrefix)))
    return workshopIds(item);
  return imported
    ? workshopIds({ ...imported, tags: item.tags })
    : workshopIds(item);
}

export function scopeSkillCatalog<
  T extends {
    id: string;
    name: string;
    tags: string[];
    enabled: boolean;
    version_count: number;
  },
>(
  catalog: { items: T[] },
  receipts: SkillReceipt[],
  workshop: WorkshopId | null,
) {
  const associations = importedSkillAssociations(receipts);
  const items = catalog.items
    .map((item) => ({
      ...item,
      workshopIds: installedSkillWorkshopIds(item, associations.get(item.id)),
    }))
    .filter((item) => !workshop || item.workshopIds.includes(workshop));
  return {
    ...catalog,
    items,
    enabled_count: items.filter((item) => item.enabled).length,
    draft_count: items.filter((item) => !item.enabled).length,
    version_count: items.reduce((total, item) => total + item.version_count, 0),
  };
}
