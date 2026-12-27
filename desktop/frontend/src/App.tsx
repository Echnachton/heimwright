import { Button, Field, Notice, type Workspace } from "@heimwright/ui";
import { useCallback, useEffect, useState } from "react";
import { core, type PlaybookInfo, type Status } from "./core";
import { Playbook } from "./Playbook";

export function App() {
  const [status, setStatus] = useState<Status>();
  const [error, setError] = useState("");
  const start = useCallback(() => { setError(""); core.start().then(setStatus, (e: Error) => setError(e.message)); }, []);
  useEffect(start, [start]);

  if (error) return <main className="page"><div className="stack"><Notice error>{error}</Notice><Button className="start" onClick={start}>Try again</Button></div></main>;
  if (!status) return <main className="page muted">Connecting…</main>;
  const problem = status.problem && <Notice error>{status.problem}. You can browse playbooks, but not run them.</Notice>;
  if (!status.signedIn) return <main className="page"><div className="content stack wide">{problem}<SignIn server={status.server} onDone={setStatus} /></div></main>;
  const workspace = status.workspaces[0];
  if (!workspace) return <main className="page"><Notice error>Your account has no workspace.</Notice></main>;
  return <Library workspace={workspace} status={status} problem={problem} onSignedOut={() => setStatus({ ...status, signedIn: false })} />;
}

function SignIn({ server, onDone }: { server: string; onDone: (s: Status) => void }) {
  const [address, setAddress] = useState(server);
  const [waiting, setWaiting] = useState(false);
  const [error, setError] = useState("");
  const submit = async () => {
    setWaiting(true);
    setError("");
    try { onDone(await core.signIn(address)); } catch (e) { setError((e as Error).message); setWaiting(false); }
  };
  return (
    <form className="card" onSubmit={(e) => { e.preventDefault(); void submit(); }}>
      <h1>Connect to Heimwright</h1>
      <Field label="Server address" hint="https://heimwright.example.com" value={address} onChange={setAddress} problem={error} />
      <Button type="submit" look="primary" className="start" disabled={waiting || !address}>{waiting ? "Finish signing in using your browser…" : "Sign in"}</Button>
    </form>
  );
}

function Library({ workspace, status, problem, onSignedOut }: { workspace: Workspace; status: Status; problem: React.ReactNode; onSignedOut: () => void }) {
  const [list, setList] = useState<PlaybookInfo[]>();
  const [open, setOpen] = useState<PlaybookInfo>();
  const [error, setError] = useState("");
  const load = useCallback(() => { core.playbooks(workspace.id).then((l) => { setList(l); setError(""); }, (e: Error) => setError(e.message)); }, [workspace.id]);
  useEffect(load, [load]);
  const signOut = async () => {
    try { await core.signOut(); onSignedOut(); } catch (e) { setError((e as Error).message); }
  };
  return <>
    <header className="bar">
      <strong style={{ fontSize: 16 }}>Heimwright</strong>
      <span className="muted grow">{status.server}</span>
      <span className="muted">{status.user.name}</span>
      <Button onClick={() => void signOut()}>Sign out</Button>
    </header>
    <main className="page"><div className="content stack wide">
      {problem}
      {error && <Notice error>{error}</Notice>}
      {open ? <Playbook workspace={workspace.id} info={open} onClose={() => { setOpen(undefined); load(); }} />
        : <>
          <div className="row"><h1 className="grow">Your playbooks</h1><Button onClick={load}>Refresh</Button></div>
          {list && !list.length && <p className="muted">Nothing here yet. Create a playbook in the web app.</p>}
          <div className="tiles">{list?.map((p) => (
            <Button key={p.id} className="card" style={{ textAlign: "left", gap: 8, padding: 20, borderColor: "var(--line)" }} onClick={() => setOpen(p)}>
              <strong style={{ fontSize: 16 }}>{p.name}</strong><span className="muted">{p.description}</span>
            </Button>
          ))}</div>
        </>}
    </div></main>
  </>;
}
