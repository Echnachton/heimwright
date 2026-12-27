import type { Block, CompiledBlock, Content, Inventory, Playbook, Result, Run, Saved, Session } from "@heimwright/ui";

export class ApiError extends Error {
  constructor(readonly status: number, message: string) { super(message); }
}

async function call<T>(method: string, path: string, body?: unknown, headers: Record<string, string> = {}): Promise<T> {
  const res = await fetch(path, {
    method, headers: body === undefined ? headers : { "Content-Type": "application/json", ...headers },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!res.ok) {
    const reason = await res.json().catch(() => null) as { error?: string } | null;
    throw new ApiError(res.status, reason?.error ?? `The server answered with an error (${res.status}).`);
  }
  return (res.status === 204 ? undefined : await res.json()) as T;
}

const expect = (etag: string | undefined): Record<string, string> => etag ? { "If-Match": `"${etag}"` } : { "If-None-Match": "*" };

export const getSession = () => call<Session>("GET", "/api/session");
export const signOut = () => call<void>("POST", "/auth/logout");

/** Calls for one workspace. A write takes the ETag it replaces, or undefined to create. */
export function workspaceApi(id: string) {
  const at = (path: string) => `/api/w/${id}/${path}`;
  const put = (path: string, v: unknown, etag?: string) => call<Saved>("PUT", at(path), v, expect(etag));
  return {
    content: () => call<Content>("GET", at("content")),
    putBlock: (b: Block, etag?: string) => put(`blocks/${b.id}`, b, etag),
    putPlaybook: (p: Playbook, etag?: string) => put(`playbooks/${p.id}`, p, etag),
    putFile: (name: string, text: string, etag?: string) => put(`files/${encodeURIComponent(name)}`, text, etag),
    putInventory: (v: Inventory, etag?: string) => put("inventory", v, etag),
    remove: (item: string, etag?: string) => call<void>("DELETE", at(item), undefined, expect(etag)),
    compileBlock: (b: Block) => call<CompiledBlock>("POST", at("compile/block"), b),
    compilePlaybook: (p: Playbook) => call<Result>("POST", at("compile/playbook"), p),
    runs: () => call<Run[]>("GET", at("runs")),
  };
}
export type WorkspaceApi = ReturnType<typeof workspaceApi>;
