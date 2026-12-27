import { Button, Field, Notice, type Group, type Host } from "@heimwright/ui";
import { useState } from "react";
import type { Studio } from "../App";

export function Machines({ studio }: { studio: Studio }) {
  const { api, content, patch } = studio;
  const [groups, setGroups] = useState<Group[]>(content.inventory.groups);
  const [message, setMessage] = useState<{ error?: boolean; text: string }>();
  const edit = (i: number, change: Partial<Group>) => setGroups(groups.map((g, j) => j === i ? { ...g, ...change } : g));
  const editHost = (i: number, k: number, change: Partial<Host>) => edit(i, { hosts: groups[i]!.hosts.map((h, j) => j === k ? { ...h, ...change } : h) });
  const save = async () => {
    try {
      const inventory = { groups };
      const { etag } = await api.putInventory(inventory, content.etags["inventory"]);
      patch("inventory", etag, () => ({ inventory }));
      setMessage({ text: "Saved." });
    } catch (e) {
      setMessage({ error: true, text: (e as Error).message });
    }
  };
  return <>
    <h1>Your machines</h1>
    <p className="muted">Group machines that do the same job. SSH keys and passwords are never stored here.</p>
    {groups.map((g, i) => (
      <div className="card" key={i}>
        <div className="row end">
          <Field className="grow" label="Group name" hint="web" value={g.name} onChange={(name) => edit(i, { name })} />
          <Button onClick={() => setGroups(groups.filter((_, j) => j !== i))}>Remove group</Button>
        </div>
        {g.hosts.map((h, k) => (
          <div className="row end" key={k}>
            <Field className="grow" label="Machine name" hint="web-01" value={h.name} onChange={(name) => editHost(i, k, { name })} />
            <Field className="grow" label="Address (if different)" hint="10.0.0.5" value={h.address} onChange={(address) => editHost(i, k, { address })} />
            <Field className="grow" label="SSH user (optional)" value={h.user} onChange={(user) => editHost(i, k, { user })} />
            <Field className="grow" label="SSH port (optional)" hint="22" numeric value={h.port ? String(h.port) : ""} onChange={(v) => /^\d{0,5}$/.test(v) && editHost(i, k, { port: Number(v) })} />
            <Button look="icon" aria-label={`Remove ${h.name || "machine"}`} onClick={() => edit(i, { hosts: g.hosts.filter((_, j) => j !== k) })}>✕</Button>
          </div>
        ))}
        <Button look="dashed" onClick={() => edit(i, { hosts: [...g.hosts, { name: "", address: "", user: "", port: 0 }] })}>+ Add a machine</Button>
      </div>
    ))}
    <Button look="dashed" onClick={() => setGroups([...groups, { name: "", hosts: [] }])}>+ Add a group</Button>
    {message && <Notice error={message.error}>{message.text}</Notice>}
    <Button look="primary" className="start" disabled={groups === content.inventory.groups} onClick={() => void save()}>Save machines</Button>
  </>;
}
