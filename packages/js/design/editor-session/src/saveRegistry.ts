export type EditorSave = (signal: AbortSignal) => Promise<unknown>;

/** One registry belongs to one application/account scope, never a module singleton. */
export class EditorSaveRegistry {
  private participants = new Map<symbol, EditorSave>();
  private revision = 0;
  get version() {
    return this.revision;
  }
  get size() {
    return this.participants.size;
  }
  register(save: EditorSave) {
    const id = Symbol();
    this.participants.set(id, save);
    this.revision++;
    return () => {
      if (this.participants.delete(id)) this.revision++;
    };
  }
  async flush(signal: AbortSignal) {
    const completed = new Set<symbol>();
    for (;;) {
      signal.throwIfAborted();
      const next = [...this.participants].find(([id]) => !completed.has(id));
      if (!next) return;
      const [id, save] = next;
      await save(signal);
      signal.throwIfAborted();
      completed.add(id);
    }
  }
}
