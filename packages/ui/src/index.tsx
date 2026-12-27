import { useId, type ButtonHTMLAttributes, type ReactNode } from "react";
import type { HostResult } from "./types/store";

export type { Action, Choice, Field as ActionField } from "./types/catalog";
export type { ActionStep, Block, CompiledBlock, Group, Host, Input, Inventory, Param, Playbook, Problem, Result, Setting, Step } from "./types/playbook";
export type { Content, HostResult, Run, User, Workspace } from "./types/store";
export type { Saved, Session } from "./types/api";

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & { look?: string };

export function Button({ look = "", className = "", ...rest }: ButtonProps) {
  return <button type="button" className={`btn ${look} ${className}`} {...rest} />;
}

export function Notice({ error, children }: { error?: boolean; children: ReactNode }) {
  return <div className={error ? "notice error" : "notice"} role={error ? "alert" : "status"}>{children}</div>;
}

interface FieldProps {
  label: string;
  value: string;
  onChange: (value: string) => void;
  problem?: string;
  hint?: string;
  type?: string;
  options?: [value: string, label: string][];
  rows?: number;
  className?: string;
  numeric?: boolean;
}

/** A labelled text box, or a select when given options, or a text area when given rows. */
export function Field({ label, value, onChange, problem, hint, type = "text", options, rows, className = "", numeric }: FieldProps) {
  const id = useId();
  const shared = {
    id, value, placeholder: hint,
    "aria-invalid": problem ? true : undefined,
    "aria-describedby": problem ? id + "-problem" : undefined,
    onChange: (e: { target: { value: string } }) => onChange(e.target.value),
  };
  return (
    <div className={`field ${className}`}>
      <label htmlFor={id}>{label}</label>
      {options ? <select {...shared}>{options.map(([v, l]) => <option key={v} value={v}>{l}</option>)}</select>
        : rows ? <textarea {...shared} rows={rows} spellCheck={false} />
        : <input {...shared} type={type} inputMode={numeric ? "numeric" : undefined} autoComplete="off" />}
      {problem && <span className="bad" id={id + "-problem"}>{problem}</span>}
    </div>
  );
}

export function Yaml({ title, text }: { title: string; text: string }) {
  return <section className="yaml" aria-label={title}><strong>{title}</strong><pre tabIndex={0}>{text}</pre></section>;
}

const words: Record<string, [string, string]> = {
  ok: ["Succeeded", "good"], failed: ["Failed", "bad"], unreachable: ["Could not connect", "bad"],
};

/** Per-machine outcome of a preview or a run. */
export function HostResults({ hosts, preview }: { hosts: HostResult[]; preview: boolean }) {
  return (
    <div className="scroll"><table>
      <thead><tr><th>Machine</th><th>Result</th><th>Changes</th></tr></thead>
      <tbody>{hosts.map((h) => {
        const [text, look] = words[h.status] ?? [h.status, ""];
        return <tr key={h.name}><td><strong>{h.name}</strong></td><td className={look}>{text}</td>
          <td>{h.changed === 0 ? "None" : `${preview ? "Would change" : "Changed"} ${h.changed} ${h.changed === 1 ? "step" : "steps"}`}</td></tr>;
      })}</tbody>
    </table></div>
  );
}
