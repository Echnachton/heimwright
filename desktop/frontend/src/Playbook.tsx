import { Button, Field, HostResults, Notice, Yaml } from "@heimwright/ui";
import { useCallback, useEffect, useState } from "react";
import { core, type FileChange, type Mode, type Opened, type Outcome, type PlaybookInfo, type Progress } from "./core";

export function Playbook({ workspace, info, onClose }: { workspace: string; info: PlaybookInfo; onClose: () => void }) {
  const [opened, setOpened] = useState<Opened>();
  const [error, setError] = useState("");
  const [sudo, setSudo] = useState("");
  const [secrets, setSecrets] = useState<Record<string, string>>({});
  const [running, setRunning] = useState<Mode>();
  const [last, setLast] = useState<{ mode: Mode; outcome: Outcome }>();
  const [previewed, setPreviewed] = useState(false);
  const [log, setLog] = useState<Progress[]>([]);

  const load = useCallback(() => {
    setError("");
    setPreviewed(false);
    setLast(undefined);
    core.open(workspace, info.id).then(setOpened, (e: Error) => setError(e.message));
  }, [workspace, info.id]);
  useEffect(load, [load]);
  useEffect(() => core.onProgress((p) => setLog((l) => [...l, p])), []);

  const attempt = async (work: () => Promise<void>) => {
    setError("");
    try { await work(); } catch (e) { setError((e as Error).message); }
  };
  const back = <button className="link start" disabled={!!running} onClick={onClose}>← All playbooks</button>;
  if (!opened) return <>{back}<h1>{info.name}</h1>{error ? <><Notice error>{error}</Notice><Button className="start" onClick={load}>Try again</Button></> : <p className="muted">Downloading…</p>}</>;

  const approve = () => attempt(async () => {
    await core.approve(opened.hash);
    setOpened({ ...opened, approved: true });
  });
  const saveSecrets = () => attempt(async () => {
    await core.saveSecrets(secrets);
    setOpened({ ...opened, secrets: opened.secrets.map((s) => ({ ...s, saved: s.saved || !!secrets[s.key] })) });
    setSecrets({});
  });
  const run = (mode: Mode) => attempt(async () => {
    setRunning(mode);
    setLog([]);
    setLast(undefined);
    try {
      const outcome = await core.run(mode, opened.hash, sudo);
      setLast({ mode, outcome });
      if (mode === "preview" && !outcome.stopped) setPreviewed(true);
    } finally {
      setRunning(undefined);
    }
  });
  const failed = last?.outcome.hosts.some((h) => h.status !== "ok") ?? false;
  const missing = opened.secrets.some((s) => !s.saved);
  const blocked = !!running || missing;

  return <>
    {back}
    <h1>{opened.name}</h1>
    <p className="muted">Runs on {opened.hosts.join(", ")}</p>
    {error && <Notice error><span style={{ whiteSpace: "pre-wrap" }}>{error}</span></Notice>}

    {!opened.approved ? (
      <div className="card">
        <h2>{opened.firstTime ? "Check this playbook before using it" : "This playbook changed since you last approved it"}</h2>
        <p>Playbooks can run commands on your machines and on this computer. Approve only what you or people you trust wrote.</p>
        {opened.changes.map((c) => <Diff key={c.name} change={c} />)}
        <Button look="primary" className="start" onClick={() => void approve()}>Approve this version</Button>
      </div>
    ) : <>
      {opened.secrets.length > 0 && (
        <form className="card" onSubmit={(e) => { e.preventDefault(); void saveSecrets(); }}>
          <h2>Secrets</h2>
          <p className="muted">Stored encrypted on this computer only.</p>
          {opened.secrets.map((s) => <Field key={s.key} type="password" label={s.key.replaceAll("_", " ")} hint={s.saved ? "Saved. Type to replace it." : ""} value={secrets[s.key] ?? ""} onChange={(v) => setSecrets({ ...secrets, [s.key]: v })} />)}
          <Button type="submit" className="start" disabled={!!running || !Object.values(secrets).some(Boolean)}>Save secrets</Button>
        </form>
      )}
      <div className="card">
        <Field type="password" label="Sudo password on the machines (if they need one)" value={sudo} onChange={setSudo} />
        <p className="muted small">Kept only until you leave this page.</p>
        {missing && <p className="warn">Enter the secrets above first.</p>}
        <div className="row">
          <Button look="outline" disabled={blocked} onClick={() => void run("preview")}>1. Preview changes</Button>
          <Button look="primary" disabled={blocked || !previewed} onClick={() => void run("run")}>2. Run for real</Button>
          {running && <Button onClick={() => void core.stop()}>Stop</Button>}
        </div>
      </div>
    </>}

    {(running || log.length > 0) && <ProgressLog log={log} running={!!running} preview={(running ?? last?.mode) === "preview"} />}
    {last && (
      <div className="card" role="status">
        <h2>{last.outcome.stopped ? "Stopped" : last.mode === "preview" ? "Preview (nothing changed)" : "Run results"}</h2>
        {last.outcome.stopped && <p>Steps that had already finished {last.mode === "preview" ? "changed nothing." : "were not undone."}</p>}
        {last.outcome.hosts.length > 0 && <HostResults hosts={last.outcome.hosts} preview={last.mode === "preview"} />}
        {failed && last.mode === "preview" && <Notice>Some steps couldn't be previewed. This is normal on a new machine, where later steps depend on earlier ones having really run. Check the messages above before you go on.</Notice>}
        {failed && last.mode !== "preview" && <Button look="outline" className="start" disabled={!!running} onClick={() => void run("retry")}>Retry failed machines</Button>}
      </div>
    )}
    {opened.approved && <Yaml title="playbook.yml" text={opened.playbook} />}
  </>;
}

function Diff({ change }: { change: FileChange }) {
  const color = { "+": "#86efac", "-": "#fca5a5" } as Record<string, string>;
  return (
    <section className="yaml" aria-label={change.name}><strong>{change.name}</strong>
      <pre tabIndex={0}>{change.lines.map((l, i) => <div key={i} style={{ color: color[l.kind] }}>{l.kind} {l.text}</div>)}</pre>
    </section>
  );
}

const label: Record<string, [string, string]> = {
  ok: ["No change needed", "muted"], changed: ["Changed", "warn"], skipped: ["Skipped", "muted"], ignored: ["Failed, and ignored", "warn"],
  failed: ["Failed", "bad"], unreachable: ["Could not connect", "bad"],
};

function explain(p: Progress): string {
  if (p.message.includes("Host key verification failed")) return `This computer hasn't connected to ${p.host} before. Connect once with ssh in a terminal, check its fingerprint, then try again.\n${p.message}`;
  if (/missing sudo password|incorrect sudo password/i.test(p.message)) return `Check the sudo password above.\n${p.message}`;
  return p.message;
}

function ProgressLog({ log, running, preview }: { log: Progress[]; running: boolean; preview: boolean }) {
  const current = log.findLast((p) => p.event === "task");
  return (
    <div className="card">
      <h2>{running ? current ? `Now: ${current.task}` : "Starting…" : "What happened"}</h2>
      <div className="stack tight">
        {log.filter((p) => p.event !== "task").map((p, i) => {
          const [text, look] = preview && p.status === "changed" ? ["Would change", "warn"] : label[p.status] ?? ["Details", "muted"];
          return (
            <div key={i}>
              <strong>{p.host}</strong> · {p.task} <span className={look}>{text}</span>
              {p.message && <pre className="small" style={{ margin: "4px 0", whiteSpace: "pre-wrap" }}>{explain(p)}</pre>}
            </div>
          );
        })}
      </div>
    </div>
  );
}
