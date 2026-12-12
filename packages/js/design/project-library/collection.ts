type Identified = { id: string };
export type ProjectCollection<T extends Identified> = { items: T[] };
export type ProjectDownload = { blob: Blob; filename?: string | null };

export function upsertProject<T extends Identified>(
  current: ProjectCollection<T> | undefined,
  project: T,
): ProjectCollection<T> {
  return {
    ...current,
    items: [
      project,
      ...(current?.items ?? []).filter((item) => item.id !== project.id),
    ],
  };
}

export function removeProject<T extends Identified>(
  current: ProjectCollection<T> | undefined,
  projectId: string,
): ProjectCollection<T> {
  return {
    ...current,
    items: (current?.items ?? []).filter((item) => item.id !== projectId),
  };
}

export function downloadProjectSnapshot(
  download: ProjectDownload,
  fallbackFilename = "project-snapshot.zip",
) {
  const link = document.createElement("a");
  const url = URL.createObjectURL(download.blob);
  try {
    link.href = url;
    link.download = download.filename || fallbackFilename;
    document.body.append(link);
    link.click();
  } finally {
    link.remove();
    URL.revokeObjectURL(url);
  }
}
