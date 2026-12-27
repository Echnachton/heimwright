import type { Action, ActionStep, Block, Input, Playbook } from "@heimwright/ui";

export const newId = () => crypto.randomUUID().slice(0, 13);

export const emptyBlock = (): Block => ({ id: newId(), name: "", description: "", raw: false, actions: [], tasks: "", inputs: {} });

export const emptyPlaybook = (): Playbook => ({ id: newId(), name: "New playbook", description: "", steps: [], targets: [], values: {} });

export function newActionStep(a: Action): ActionStep {
  return {
    action: a.id, title: a.label,
    params: Object.fromEntries(a.fields.map((f) => [f.key, { value: f.choices[0] ? String(f.choices[0].value) : "", ask: "" }])),
  };
}

/** A variable name for an action field that isn't used in the block yet. */
export function freshVar(base: string, taken: string[]): string {
  let name = base;
  for (let n = 2; taken.includes(name); n++) name = `${base}_${n}`;
  return name;
}

/** Every variable the block's form asks for. */
export const askedVars = (b: Block) => b.actions.flatMap((s) => Object.values(s.params).map((p) => p.ask).filter(Boolean));

export function inputOf(b: Block, key: string): Input {
  const i = b.inputs[key];
  return { label: i?.label || key.replaceAll("_", " "), type: i?.type || "text", default: i?.default ?? "" };
}

export function move<T>(list: T[], from: number, by: number): T[] {
  const to = from + by;
  if (to < 0 || to >= list.length) return list;
  const out = list.slice();
  out.splice(to, 0, ...out.splice(from, 1));
  return out;
}

export function searchActions(actions: Action[], query: string): [category: string, actions: Action[]][] {
  const q = query.trim().toLowerCase();
  const groups = new Map<string, Action[]>();
  for (const a of actions) {
    if (![a.category, a.label, a.description, a.module].join(" ").toLowerCase().includes(q)) continue;
    groups.set(a.category, [...(groups.get(a.category) ?? []), a]);
  }
  return [...groups];
}
