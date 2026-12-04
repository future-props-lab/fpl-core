export function readDisclosure(key?: string) {
  try {
    return (
      !!key &&
      (localStorage.getItem(key) ?? sessionStorage.getItem(key)) === "open"
    );
  } catch {
    return false;
  }
}

export function saveDisclosure(key: string | undefined, open: boolean) {
  if (!key) return;
  try {
    localStorage.setItem(key, open ? "open" : "closed");
  } catch {
    // The disclosure also works without browser storage.
  }
}
