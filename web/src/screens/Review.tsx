import { HostResults, Notice, type Run } from "@heimwright/ui";
import { useEffect, useState } from "react";
import type { PlaybookProps } from "../App";

export function Review({ studio, book, result, saved }: PlaybookProps & { saved: boolean }) {
  const [runs, setRuns] = useState<Run[]>();
  const [error, setError] = useState("");
  const { api } = studio;
  useEffect(() => {
    const load = () => api.runs().then((all) => { setRuns(all); setError(""); }, (e: Error) => setError(e.message));
    void load();
    addEventListener("focus", load); // back from the desktop app
    return () => removeEventListener("focus", load);
  }, [api]);
  const mine = runs?.filter((r) => r.playbookId === book.id) ?? [];
  return <>
    <h1>Review</h1>
    <div className="card">
      <p>{book.steps.length} {book.steps.length === 1 ? "step" : "steps"} on {result?.hosts.length ?? 0} {result?.hosts.length === 1 ? "machine" : "machines"}.</p>
      {result && result.problems.length > 0
        ? <Notice error><strong>Fix these first</strong><ul>{result.problems.map((p, i) => <li key={i}>{p.message}</li>)}</ul></Notice>
        : result && saved && <Notice><strong>Ready to run.</strong> Open the Heimwright desktop app, choose “{book.name}”, preview the changes, then run it. Your SSH keys and secrets stay on your computer.</Notice>}
    </div>
    <div className="card">
      <h2>Recent runs</h2>
      {error && <Notice error>{error}</Notice>}
      {runs && !mine.length && <p className="muted">This playbook hasn't been run yet.</p>}
      {mine.map((r) => (
        <details key={r.id}>
          <summary>{r.mode === "preview" ? "Preview" : "Run"} by {r.user}, {new Date(r.startedAt).toLocaleString()}: {r.hosts.every((h) => h.status === "ok") ? <span className="good">succeeded</span> : <span className="bad">had failures</span>}</summary>
          <HostResults hosts={r.hosts} preview={r.mode === "preview"} />
        </details>
      ))}
    </div>
  </>;
}
