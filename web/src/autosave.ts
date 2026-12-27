export type SaveState = "saved" | "saving" | { error: Error };

/**
 * Saves the latest value a moment after it stops changing. Saves never
 * overlap, so each one can use the ETag that the one before returned.
 */
export class Autosave<T> {
  private pending: { value: T } | undefined;
  private timer: ReturnType<typeof setTimeout> | undefined;
  private running: Promise<void> | undefined;

  constructor(private save: (value: T) => Promise<void>, private report: (s: SaveState) => void, private delay = 600) {}

  set(value: T) {
    this.pending = { value };
    this.report("saving");
    clearTimeout(this.timer);
    this.timer = setTimeout(() => void this.flush(), this.delay);
  }

  /** Saves now and waits until nothing is left to save, or a save fails. */
  async flush(): Promise<void> {
    clearTimeout(this.timer);
    this.running ??= this.drain().finally(() => { this.running = undefined; });
    return this.running;
  }

  private async drain() {
    while (this.pending) {
      const next = this.pending;
      this.pending = undefined;
      try {
        await this.save(next.value);
      } catch (e) {
        this.pending ??= next; // kept for the next edit or flush
        this.report({ error: e as Error });
        return;
      }
    }
    this.report("saved");
  }
}
