import { Button, Field } from "@heimwright/ui";
import type { PlaybookProps } from "../App";

export function Configure({ studio, book, change, result, onNext }: PlaybookProps & { onNext: () => void }) {
  const { groups } = studio.content.inventory;
  const toggle = (name: string) => change({ targets: book.targets.includes(name) ? book.targets.filter((t) => t !== name) : [...book.targets, name] });
  const gone = book.targets.filter((t) => !groups.some((g) => g.name === t));
  return <>
    <h1>Configure</h1>
    <div className="card">
      <h2>Where should it run?</h2>
      <div className="row">
        {groups.map((g) => {
          const on = book.targets.includes(g.name);
          return <Button key={g.name} aria-pressed={on} onClick={() => toggle(g.name)}>{on ? "✓" : "+"} {g.name} ({g.hosts.length})</Button>;
        })}
        {gone.map((t) => <Button key={t} aria-pressed onClick={() => toggle(t)}>✕ {t} (no longer exists)</Button>)}
        <button className="link" onClick={() => studio.go("machines")}>{groups.length ? "Edit machines" : "Add your machines first"}</button>
      </div>
      <p className="muted">{result?.hosts.length ? `${result.hosts.length} ${result.hosts.length === 1 ? "machine" : "machines"}: ${result.hosts.join(", ")}` : "No machines selected."}</p>
    </div>
    <div className="card">
      <h2>Settings</h2>
      {result && !result.settings.length && <p className="muted">These blocks have no settings.</p>}
      {result?.settings.map((s) => {
        // The typed value is shown at once; the server's check follows.
        const value = book.values[s.key] ?? s.value;
        const set = (v: string) => change({ values: { ...book.values, [s.key]: v } });
        if (s.type === "secret") return <p key={s.key}>{s.label}: <span className="muted">you'll enter this in the desktop app, and it stays on your computer</span></p>;
        if (s.type === "boolean") return <label className="check" key={s.key}><input type="checkbox" checked={value === "true"} onChange={(e) => set(String(e.target.checked))} />{s.label}</label>;
        return <Field key={s.key} label={s.label} value={value} onChange={set} problem={s.problem} numeric={s.type !== "text"} />;
      })}
    </div>
    <Button look="primary" className="start" onClick={onNext}>Next: review</Button>
  </>;
}
