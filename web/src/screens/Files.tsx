import { Button, Field, Notice } from "@heimwright/ui";
import { useState } from "react";
import type { Studio } from "../App";

export function Files({ studio }: { studio: Studio }) {
  const { api, content, patch } = studio;
  const names = Object.keys(content.files).sort();
  const [name, setName] = useState(names[0] ?? "");
  const [isNew, setNew] = useState(!names.length);
  const [text, setText] = useState(content.files[names[0] ?? ""] ?? "");
  const [message, setMessage] = useState<{ error?: boolean; text: string }>();
  const dirty = isNew ? name !== "" || text !== "" : text !== content.files[name];

  const open = (n: string | undefined) => { setNew(n === undefined); setName(n ?? ""); setText(n === undefined ? "" : content.files[n] ?? ""); setMessage(undefined); };
  const act = async (work: () => Promise<void>) => {
    try { await work(); } catch (e) { setMessage({ error: true, text: (e as Error).message }); }
  };
  const save = () => act(async () => {
    const { etag } = await api.putFile(name, text, isNew ? undefined : content.etags[`files/${name}`]);
    patch(`files/${name}`, etag, (c) => ({ files: { ...c.files, [name]: text } }));
    setNew(false);
    setMessage({ text: "Saved." });
  });
  const remove = () => act(async () => {
    await api.remove(`files/${name}`, content.etags[`files/${name}`]);
    patch(`files/${name}`, undefined, (c) => ({ files: Object.fromEntries(Object.entries(c.files).filter(([n]) => n !== name)) }));
    open(undefined);
  });
  return <>
    <h1>Files and templates</h1>
    <p className="muted">Templates can use settings such as {"{{ domain }}"}. Each one becomes a field when you configure a playbook.</p>
    <div className="columns">
      <div className="side stack tight">
        <Button look="dashed" disabled={dirty} onClick={() => open(undefined)}>+ New file</Button>
        {names.map((n) => <Button key={n} look="left" aria-current={!isNew && n === name} disabled={dirty && n !== name} onClick={() => open(n)}>{n}</Button>)}
      </div>
      <div className="main card">
        {isNew ? <Field label="File name" hint="site.conf.j2" value={name} onChange={setName} /> : <h2>{name}</h2>}
        <Field className="full" label="Content" rows={16} value={text} onChange={setText} />
        {message && <Notice error={message.error}>{message.text}</Notice>}
        <div className="row">
          <Button look="primary" disabled={!dirty || !name} onClick={() => void save()}>Save file</Button>
          {dirty && <Button onClick={() => open(isNew ? undefined : name)}>Discard changes</Button>}
          {!isNew && !dirty && <Button onClick={() => void remove()}>Delete file</Button>}
        </div>
      </div>
    </div>
  </>;
}
