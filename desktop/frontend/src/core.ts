import { Call, Events } from "@wailsio/runtime";
import type { Opened, Outcome, PlaybookInfo, Status } from "../../../packages/ui/src/types/desktop";
import type { Event as Progress } from "../../../packages/ui/src/types/runner";

export type { FileChange, Opened, Outcome, PlaybookInfo, Status } from "../../../packages/ui/src/types/desktop";
export type { Progress };

const call = async <T>(method: string, ...args: unknown[]): Promise<T> => {
  try {
    return await Call.ByName(`github.com/Echnachton/heimwright/internal/desktop.App.${method}`, ...args) as T;
  } catch (e) {
    const text = e instanceof Error ? e.message : String(e);
    throw new Error(text.charAt(0).toUpperCase() + text.slice(1));
  }
};

export type Mode = "preview" | "run" | "retry";

/** The Go side of the app: internal/desktop. */
export const core = {
  start: () => call<Status>("Start"),
  signIn: (server: string) => call<Status>("SignIn", server),
  signOut: () => call<void>("SignOut"),
  playbooks: (workspace: string) => call<PlaybookInfo[]>("Playbooks", workspace),
  open: (workspace: string, id: string) => call<Opened>("Open", workspace, id),
  approve: (hash: string) => call<void>("Approve", hash),
  saveSecrets: (values: Record<string, string>) => call<void>("SaveSecrets", values),
  run: (mode: Mode, hash: string, sudo: string) => call<Outcome>("Run", mode, hash, sudo),
  stop: () => call<void>("Stop"),
  onProgress: (f: (p: Progress) => void) => Events.On("progress", (e) => f(e.data as Progress)),
};
