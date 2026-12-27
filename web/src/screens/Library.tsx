import { Button } from "@heimwright/ui";
import type { Studio } from "../App";

export function Library({ studio, onNew }: { studio: Studio; onNew: () => void }) {
  return <>
    <h1>What do you want to do?</h1>
    <div className="tiles">
      {studio.content.playbooks.map((p) => (
        <Button key={p.id} className="card" onClick={() => studio.go(`playbook/${p.id}/${p.steps.length ? "configure" : "build"}`)} style={{ textAlign: "left", gap: 8, padding: 20, borderColor: "var(--line)" }}>
          <strong style={{ fontSize: 16 }}>{p.name}</strong>
          <span className="muted">{p.description}</span>
          <span className="muted small">{p.steps.length} {p.steps.length === 1 ? "step" : "steps"}</span>
        </Button>
      ))}
      <Button look="dashed" onClick={onNew}>+ New playbook from blocks</Button>
    </div>
  </>;
}
