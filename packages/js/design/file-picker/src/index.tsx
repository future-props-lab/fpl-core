import { useState, useMemo } from "react";
import { readBrowserFile } from "./fileBrowserTypes";
import {
  FileBrowserPicker,
  SharedFileBrowser,
  type SharedFileBrowserProps,
} from "./FileBrowser";
import type { FileBrowserAdapter, FileBrowserItem } from "./fileBrowserTypes";
export {
  createFileBrowserAdapter,
  browserFile,
  browserJson,
  documentAssetIds,
  referencedBrowserFiles,
  referencedBrowserFileIds,
} from "./fileBrowserAdapter";
export { SharedFileBrowser } from "./FileBrowser";
export type { SharedFileBrowserProps } from "./FileBrowser";
export { readBrowserFile } from "./fileBrowserTypes";
export type {
  FileBrowserAdapter,
  FileBrowserScope,
  FileBrowserItem,
  FileBrowserLocation,
  FileBrowserPage,
  FileBrowserProject,
  FileRequest,
  FileRequest as BrowserFileRequest,
  NativeProjectFiles,
  ProjectFileRequests,
} from "./fileBrowserTypes";
export type ProductFilePickerProps = {
  adapter: FileBrowserAdapter;
  projectId?: string;
  accept?: string;
  disabled?: boolean;
  onChoose?: (file: File, signal: AbortSignal) => Promise<unknown> | void;
  label?: string;
  multiple?: boolean;
  onSelect?: (
    items: FileBrowserItem[],
    signal: AbortSignal,
  ) => Promise<unknown> | void;
};
/** Uses only the provider-owned FileBrowser contract; no legacy HTTP discovery. */
export function ProductFilePicker({
  adapter,
  projectId,
  accept,
  disabled,
  onChoose,
  label = "选择素材",
  multiple,
  onSelect,
}: ProductFilePickerProps) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" disabled={disabled} onClick={() => setOpen(true)}>
        {label}
      </button>
      {open && (
        <FileBrowserPicker
          adapter={adapter}
          projectId={projectId}
          accept={accept}
          disabled={disabled}
          multiple={multiple}
          onChoose={onChoose}
          onSelect={onSelect}
          close={() => setOpen(false)}
        />
      )}
    </>
  );
}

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

export function createLibraryAttachmentPicker({
  adapter,
  useAccountId,
  useCanWrite,
  serviceOrigin,
}: LibraryAccess) {
  function useLibrary(
    onSelect: LibraryProps<SharedFileBrowserProps>["onSelect"],
  ) {
    const account = useAccountId();
    const writable = useCanWrite();
    const scoped = useMemo(
      () =>
        account && adapter.forScope
          ? adapter.forScope({
              accountId: account,
              serviceOrigin: new URL(
                serviceOrigin || "/",
                window.location.origin,
              ).origin,
            })
          : adapter,
      [account],
    );
    const select = onSelect
      ? (items: FileBrowserItem[], signal: AbortSignal) =>
          onSelect(items, signal, (item) =>
            readBrowserFile(scoped.request, item, signal),
          )
      : undefined;
    return { account, writable, scoped, select };
  }

  function BoundPicker({
    onSelect,
    ...props
  }: LibraryProps<ProductFilePickerProps>) {
    const { account, writable, scoped, select } = useLibrary(onSelect);
    if (!account || !writable) return null;
    return (
      <ProductFilePicker
        key={account}
        {...props}
        label={props.label || "选择素材"}
        adapter={scoped}
        onSelect={select}
      />
    );
  }

  function LibraryBrowser({
    onSelect,
    ...props
  }: LibraryProps<SharedFileBrowserProps>) {
    const { account, writable, scoped, select } = useLibrary(onSelect);
    if (!account) return null;
    return (
      <SharedFileBrowser
        key={account}
        compact
        {...props}
        adapter={scoped}
        writable={writable}
        onSelect={select}
      />
    );
  }
  return { ProductFilePicker: BoundPicker, LibraryBrowser };
}
