import { Button, Field, Notice } from "@heimwright/ui";
import { useState } from "react";
import type { PlaybookProps } from "../App";
import { move, newId } from "../model";

export function Build({ studio, book, change, onNext }: PlaybookProps & { onNext: () => void }) {
  const [asking, setAsking] = useState(false);
  const [error, setError] = useState("");
  const { blocks } = studio.content;
  const remove = async () => {
    const item = `playbooks/${book.id}`;
    try {
      await studio.api.remove(item, studio.content.etags[item]);
      studio.go("library");
      studio.patch(item, undefined, (c) => ({ playbooks: c.playbooks.filter((p) => p.id !== book.id) }));
    } catch (e) {
      setError((e as Error).message);
    }
  };
  return <>
    <h1>Assemble the steps</h1>
    <div className="card">
      <Field label="Playbook name" value={book.name} onChange={(name) => change({ name })} />
      <Field className="full" label="What it's for" value={book.description} onChange={(description) => change({ description })} />
    </div>
    <div className="columns">
      <div className="side stack tight">
        <h2>Blocks</h2>
        {blocks.map((b) => <Button key={b.id} look="left" onClick={() => change({ steps: [...book.steps, { id: newId(), block: b.id, overrides: {} }] })}>+ {b.name}</Button>)}
        <Button look="dashed" onClick={() => studio.go("blocks/new")}>Create your own block</Button>
      </div>
      <div className="main stack tight">
        <h2>This playbook, in run order</h2>
        {!book.steps.length && <p className="muted card">Add a block from the list to start.</p>}
        {book.steps.map((s, i) => {
          const b = blocks.find((x) => x.id === s.block);
          const name = b?.name ?? "Missing block";
          return (
            <div className="step" key={s.id}>
              <strong style={{ width: 22 }}>{i + 1}</strong>
              <div className="grow"><strong>{name}</strong><div className="muted small">{b?.description ?? "This block was deleted. Remove this step."}</div></div>
              {b && <Button onClick={() => studio.go(`blocks/${b.id}`)}>Edit</Button>}
              <Button look="icon" aria-label={`Move ${name} up`} disabled={i === 0} onClick={() => change({ steps: move(book.steps, i, -1) })}>↑</Button>
              <Button look="icon" aria-label={`Move ${name} down`} disabled={i === book.steps.length - 1} onClick={() => change({ steps: move(book.steps, i, 1) })}>↓</Button>
              <Button look="icon" aria-label={`Remove ${name}`} onClick={() => change({ steps: book.steps.filter((x) => x.id !== s.id) })}>✕</Button>
            </div>
          );
        })}
        <Button look="primary" className="start" onClick={onNext}>Next: configure</Button>
      </div>
    </div>
    {error && <Notice error>{error}</Notice>}
    {asking
      ? <div className="row"><span>Delete “{book.name}” for good?</span><Button onClick={() => void remove()}>Delete</Button><Button onClick={() => setAsking(false)}>Keep it</Button></div>
      : <button className="link start" onClick={() => setAsking(true)}>Delete this playbook</button>}
  </>;
}
