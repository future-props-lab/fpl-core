import type { ReactElement } from "react";
export type FileRequest = (
  path: string,
  init?: RequestInit,
) => Promise<Response>;
export type FileBrowserProject = { id: string; title: string };
export type FileBrowserLocation = {
  projectId?: string;
  folderId?: string;
  source?: "core" | "application";
};
export type FileBrowserItem = {
  key: string;
  id: string;
  name: string;
  type: "file" | "folder";
  source: "core" | "application" | "project";
  projectId?: string;
  parentId?: string | null;
  mimeType: string;
  kind: string;
  size: number;
  revision?: number;
  updatedAt?: string | null;
  contentUrl?: string;
  thumbnailUrl?: string;
  canRename?: boolean;
  canMove?: boolean;
  canRemove?: boolean;
};
export type FileBrowserPage = {
  items: FileBrowserItem[];
  breadcrumbs: FileBrowserItem[];
  warnings?: string[];
};
export type FileBrowserScope = { accountId: string; serviceOrigin: string };
export type FileBrowserAdapter = {
  forScope?: (scope: FileBrowserScope) => FileBrowserAdapter;
  id: string;
  /** Optional provider-owned URL lease for authenticated media or streaming playback. */
  resolveMedia?: (
    item: FileBrowserItem,
    purpose: "thumbnail" | "preview",
    signal: AbortSignal,
  ) => Promise<{ url: string; dispose?: () => void }>;
  request: FileRequest;
  projects: (signal?: AbortSignal) => Promise<FileBrowserProject[]>;
  browse: (
    location: FileBrowserLocation,
    signal?: AbortSignal,
  ) => Promise<FileBrowserPage>;
  upload: (
    files: File[],
    location: FileBrowserLocation,
    signal: AbortSignal,
    progress: (message: string) => void,
  ) => Promise<void>;
  createFolder?: (name: string, location: FileBrowserLocation) => Promise<void>;
  rename?: (item: FileBrowserItem, name: string) => Promise<void>;
  move?: (
    item: FileBrowserItem,
    folder: FileBrowserItem | null,
  ) => Promise<void>;
  remove?: (item: FileBrowserItem) => Promise<void>;
  folders?: (
    location: FileBrowserLocation,
    signal?: AbortSignal,
  ) => Promise<FileBrowserItem[]>;
  importArchive?: (
    file: File,
    location: FileBrowserLocation,
    signal: AbortSignal,
  ) => Promise<void>;
  importDirectory?: (
    files: File[],
    location: FileBrowserLocation,
    signal: AbortSignal,
  ) => Promise<void>;
  exportFolder?: (
    location: FileBrowserLocation,
    signal: AbortSignal,
  ) => Promise<Blob>;
};
export type ProjectFileRequests = {
  read: <T>(path: string, signal?: AbortSignal) => Promise<T>;
  write: (
    path: string,
    method: "POST" | "PATCH" | "DELETE",
    body?: unknown,
    signal?: AbortSignal,
  ) => Promise<unknown>;
  upload: (
    path: string,
    file: File,
    signal: AbortSignal,
    fields?: Record<string, string>,
  ) => Promise<unknown>;
};
export type NativeProjectFiles = {
  browse: (projectId: string, signal?: AbortSignal) => Promise<FileBrowserPage>;
  upload?: (
    projectId: string,
    file: File,
    signal: AbortSignal,
  ) => Promise<unknown>;
  rename?: (item: FileBrowserItem, name: string) => Promise<unknown>;
  remove?: (item: FileBrowserItem) => Promise<unknown>;
};

export function createFileBrowserAdapter(options: {
  scope?: FileBrowserScope;
  resolveMedia?: FileBrowserAdapter["resolveMedia"];
  id: string;
  request: FileRequest;
  projects?: FileBrowserAdapter["projects"];
  projectFiles:
    | NativeProjectFiles
    | "references"
    | ((requests: ProjectFileRequests) => NativeProjectFiles);
}): FileBrowserAdapter;
export function browserFile(
  row: Record<string, unknown>,
  source: FileBrowserItem["source"],
  projectId?: string,
): FileBrowserItem;
export function browserJson<T>(
  request: FileRequest,
  path: string,
  init?: RequestInit,
): Promise<T>;
export function documentAssetIds(document: unknown): Set<string>;
export function referencedBrowserFiles(
  request: FileRequest,
  documents: unknown[],
  projectId: string,
  signal?: AbortSignal,
): Promise<FileBrowserItem[]>;
export type ProductFilePickerProps = {
  adapter: FileBrowserAdapter;
  projectId?: string;
  accept?: string;
  disabled?: boolean;
  multiple?: boolean;
  onChoose?: (file: File, signal: AbortSignal) => Promise<unknown> | void;
  onSelect?: (
    items: FileBrowserItem[],
    signal: AbortSignal,
  ) => Promise<unknown> | void;
  label?: string;
};
export function ProductFilePicker(props: ProductFilePickerProps): ReactElement;

export function readBrowserFile(
  request: FileRequest,
  item: FileBrowserItem,
  signal: AbortSignal,
): Promise<File>;
export type SharedFileBrowserProps = {
  adapter: FileBrowserAdapter;
  scopeKey?: string;
  projectId?: string;
  onProjectChange?: (id: string) => void;
  writable?: boolean;
  picker?: boolean;
  compact?: boolean;
  accept?: string;
  multiple?: boolean;
  disabled?: boolean;
  onSelect?: (
    items: FileBrowserItem[],
    signal: AbortSignal,
  ) => Promise<unknown> | void;
  onChoose?: (file: File, signal: AbortSignal) => Promise<unknown> | void;
  close?: () => void;
  initialSource?: "library" | "project" | "cross";
};
export function SharedFileBrowser(props: SharedFileBrowserProps): ReactElement;

export function referencedBrowserFileIds(
  request: FileRequest,
  assetIds: Iterable<string>,
  projectId: string,
  signal?: AbortSignal,
): Promise<FileBrowserItem[]>;

type LibraryProps<T> = Omit<
  T,
  "adapter" | "scopeKey" | "writable" | "onSelect"
> & {
  onSelect?: (
    items: FileBrowserItem[],
    signal: AbortSignal,
    readFile: (item: FileBrowserItem) => Promise<File>,
  ) => Promise<unknown> | void;
};

type LibraryAccess = {
  adapter: FileBrowserAdapter;
  useAccountId: () => string | null;
  useCanWrite: () => boolean;
  serviceOrigin?: string;
};

export function createLibraryAttachmentPicker(access: LibraryAccess): {
  ProductFilePicker: (
    props: LibraryProps<ProductFilePickerProps>,
  ) => ReactElement | null;
  LibraryBrowser: (
    props: LibraryProps<SharedFileBrowserProps>,
  ) => ReactElement | null;
};
