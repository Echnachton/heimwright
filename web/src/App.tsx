import { Button, Notice, Yaml, type Block, type Content, type Playbook, type Result, type Session } from "@heimwright/ui";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ApiError, getSession, signOut, workspaceApi, type WorkspaceApi } from "./api";
import { Autosave, type SaveState } from "./autosave";
import { emptyPlaybook } from "./model";
import { Blocks } from "./screens/Blocks";
import { Build } from "./screens/Build";
import { Configure } from "./screens/Configure";
import { Files } from "./screens/Files";
import { Library } from "./screens/Library";
import { Machines } from "./screens/Machines";
import { Review } from "./screens/Review";

export function App() {
  const [session, setSession] = useState<Session | "out">();
  const [error, setError] = useState("");
  useEffect(() => {
    getSession().then(setSession, (e: Error) => e instanceof ApiError && e.status === 401 ? setSession("out") : setError(e.message));
  }, []);

  if (error) return <main className="page"><Notice error>{error}</Notice></main>;
  if (!session) return <main className="page muted">Loading…</main>;
  if (session === "out") return (
    <main className="page"><div className="card">
      <h1>Heimwright</h1>
      <p>Build Ansible playbooks from simple blocks, then run them from the desktop app.</p>
      <Button look="primary" className="start" onClick={() => location.assign("/auth/login?next=/")}>Sign in</Button>
    </div></main>
  );
  const workspace = session.workspaces[0];
  if (!workspace) return <main className="page"><Notice error>Your account has no workspace.</Notice></main>;
  return <Workspace session={session} id={workspace.id} />;
}

/** What each screen can use. */
export interface Studio {
  api: WorkspaceApi;
  session: Session;
  content: Content;
  /** Applies a finished save to the local copy. */
  patch: (item: string, etag: string | undefined, change: (c: Content) => Partial<Content>) => void;
  go: (path: string) => void;
}

const parse = () => {
  const [screen = "library", id = "", tab = "build"] = location.hash.replace(/^#\/?/, "").split("/");
  return { screen: screen || "library", id, tab };
};

function Workspace({ session, id }: { session: Session; id: string }) {
  const api = useMemo(() => workspaceApi(id), [id]);
  const [content, setContent] = useState<Content>();
  const [error, setError] = useState("");
  const [route, setRoute] = useState(parse);
  const [showYaml, setShowYaml] = useState(() => localStorage.getItem("yaml") !== "off");

  useEffect(() => {
    api.content().then(setContent, (e: Error) => setError(e.message));
    const changed = () => setRoute(parse());
    addEventListener("hashchange", changed);
    return () => removeEventListener("hashchange", changed);
  }, [api]);

  const patch = useCallback<Studio["patch"]>((item, etag, change) => setContent((c) => {
    if (!c) return c;
    const etags = { ...c.etags };
    if (etag) etags[item] = etag; else delete etags[item];
    return { ...c, ...change(c), etags };
  }), []);

  if (error) return <main className="page"><Notice error>{error}</Notice></main>;
  if (!content) return <main className="page muted">Loading…</main>;

  const studio: Studio = { api, session, content, patch, go: (path) => { location.hash = "/" + path; } };
  const open = route.screen === "playbook" ? content.playbooks.find((p) => p.id === route.id) : undefined;
  const newPlaybook = async () => {
    const p = emptyPlaybook();
    try {
      const { etag } = await api.putPlaybook(p);
      patch(`playbooks/${p.id}`, etag, (c) => ({ playbooks: [...c.playbooks, p] }));
      studio.go(`playbook/${p.id}/build`);
    } catch (e) {
      setError((e as Error).message);
    }
  };

  const tabs: [path: string, label: string][] = [["library", "Library"], ["blocks", "Blocks"], ["files", "Files"], ["machines", "Machines"]];
  return <>
    <header className="bar">
      <strong style={{ fontSize: 16 }}>Heimwright</strong>
      <nav aria-label="Main">{tabs.map(([path, label]) =>
        <button key={path} className="tab" aria-current={route.screen === path ? "page" : undefined} onClick={() => studio.go(path)}>{label}</button>)}</nav>
      <Button aria-pressed={showYaml} onClick={() => { localStorage.setItem("yaml", showYaml ? "off" : "on"); setShowYaml(!showYaml); }}>{showYaml ? "Hide YAML" : "Show YAML"}</Button>
      <span className="muted">{session.user.name}</span>
      <Button onClick={() => void signOut().then(() => location.assign("/"), (e: Error) => setError(e.message))}>Sign out</Button>
    </header>
    {open ? <PlaybookEditor key={open.id} studio={studio} initial={open} tab={route.tab} showYaml={showYaml} />
      : route.screen === "blocks" ? <Blocks studio={studio} id={route.id} showYaml={showYaml} />
      : <main className="page"><div className="content stack wide">
          {route.screen === "files" ? <Files studio={studio} />
            : route.screen === "machines" ? <Machines studio={studio} />
            : <Library studio={studio} onNew={newPlaybook} />}
        </div></main>}
  </>;
}

function PlaybookEditor({ studio, initial, tab, showYaml }: { studio: Studio; initial: Playbook; tab: string; showYaml: boolean }) {
  const { api, patch } = studio;
  const [book, setBook] = useState(initial);
  const [state, setState] = useState<SaveState>("saved");
  const etag = useRef(studio.content.etags[`playbooks/${initial.id}`]);
  const saver = useMemo(() => new Autosave<Playbook>(async (p) => {
    const saved = await api.putPlaybook(p, etag.current);
    etag.current = saved.etag;
    patch(`playbooks/${p.id}`, saved.etag, (c) => ({ playbooks: c.playbooks.map((x) => x.id === p.id ? p : x) }));
  }, setState), [api, patch]);
  useEffect(() => () => void saver.flush(), [saver]);
  useEffect(() => {
    if (state === "saved") return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    addEventListener("beforeunload", warn);
    return () => removeEventListener("beforeunload", warn);
  }, [state]);

  const result = useLatest(book, api.compilePlaybook);
  const change = (o: Partial<Playbook>) => { const next = { ...book, ...o }; setBook(next); saver.set(next); };
  const props = { studio, book, change, result: result.value };
  const go = (t: string) => studio.go(`playbook/${book.id}/${t}`);
  const steps: [string, string][] = [["build", "1. Build"], ["configure", "2. Configure"], ["review", "3. Review"]];
  return (
    <main className="page">
      <div className="content stack wide">
        <div className="row"><nav className="row grow" aria-label="Playbook">{steps.map(([t, label]) =>
          <button key={t} className="tab" aria-current={tab === t ? "step" : undefined} onClick={() => go(t)}>{label}</button>)}</nav>
          <span className="muted" role="status">{state === "saved" ? "All changes saved" : state === "saving" ? "Saving…" : "Not saved"}</span></div>
        {typeof state === "object" && <Notice error>
          {state.error.message}{" "}
          {state.error instanceof ApiError && state.error.status === 412
            ? <button className="link" onClick={() => location.reload()}>Reload</button>
            : <button className="link" onClick={() => void saver.flush()}>Try again</button>}
        </Notice>}
        {result.error && <Notice error>{result.error}</Notice>}
        {tab === "configure" ? <Configure {...props} onNext={() => go("review")} />
          : tab === "review" ? <Review {...props} saved={state === "saved"} />
          : <Build {...props} onNext={() => go("configure")} />}
      </div>
      {showYaml && <Yaml title="playbook.yml (live)" text={result.value?.yaml ?? ""} />}
    </main>
  );
}

export interface PlaybookProps {
  studio: Studio;
  book: Playbook;
  change: (o: Partial<Playbook>) => void;
  result: Result | undefined;
}

/** Calls the server shortly after the input settles, ignoring answers that arrive late. */
export function useLatest<I extends Playbook | Block, O>(input: I, load: (v: I) => Promise<O>) {
  const [out, setOut] = useState<{ value?: O; error?: string }>({});
  useEffect(() => {
    let live = true;
    const timer = setTimeout(() => load(input).then(
      (value) => { if (live) setOut({ value }); },
      (e: Error) => { if (live) setOut((o) => ({ ...o, error: e.message })); }), 150);
    return () => { live = false; clearTimeout(timer); };
  }, [input, load]);
  return out;
}
