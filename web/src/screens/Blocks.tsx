import { Button, Field, Notice, Yaml, type Action, type ActionField, type ActionStep, type Block, type Param } from "@heimwright/ui";
import { useEffect, useRef, useState } from "react";
import { useLatest, type Studio } from "../App";
import { askedVars, emptyBlock, freshVar, inputOf, newActionStep, searchActions } from "../model";

export function Blocks({ studio, id, showYaml }: { studio: Studio; id: string; showYaml: boolean }) {
  const { blocks } = studio.content;
  const stored = blocks.find((b) => b.id === id);
  const [dirty, setDirty] = useState(false);
  // Kept here because saving a new block remounts the editor under its own ID.
  const [savedId, setSavedId] = useState("");
  return (
    <Editor key={stored?.id ?? "new"} studio={studio} stored={stored} showYaml={showYaml} onDirty={setDirty} savedId={savedId} onSaved={setSavedId}>
      <Button look="dashed" disabled={dirty} onClick={() => studio.go("blocks/new")}>+ New block</Button>
      {blocks.map((b) => <Button key={b.id} look="left" aria-current={b.id === id} disabled={dirty && b.id !== id} onClick={() => studio.go(`blocks/${b.id}`)}>{b.name}</Button>)}
      {dirty && <span className="muted small">Save or discard your changes to open another block.</span>}
    </Editor>
  );
}

interface EditorProps { studio: Studio; stored: Block | undefined; showYaml: boolean; onDirty: (d: boolean) => void; savedId: string; onSaved: (id: string) => void; children: React.ReactNode }

function Editor({ studio, stored, showYaml, onDirty, savedId, onSaved, children }: EditorProps) {
  const [draft, setDraft] = useState<Block>(() => stored ?? emptyBlock());
  const [original, setOriginal] = useState(draft);
  const [error, setError] = useState("");
  const { value: compiled, error: compileError } = useLatest(draft, studio.api.compileBlock);
  const dirty = draft !== original;
  useEffect(() => { onDirty(dirty); return () => onDirty(false); }, [dirty, onDirty]);

  const edit = (o: Partial<Block>) => { setDraft((d) => ({ ...d, ...o })); onSaved(""); };
  const item = `blocks/${draft.id}`;
  const save = async () => {
    try {
      const block = draft.raw ? draft : { ...draft, tasks: compiled?.tasks ?? "" };
      const { etag } = await studio.api.putBlock(block, studio.content.etags[item]);
      setDraft(block);
      setOriginal(block);
      onSaved(block.id);
      setError("");
      studio.patch(item, etag, (c) => ({ blocks: c.blocks.some((b) => b.id === block.id) ? c.blocks.map((b) => b.id === block.id ? block : b) : [...c.blocks, block] }));
      if (!stored) studio.go(item);
    } catch (e) {
      setError((e as Error).message);
    }
  };
  const remove = async () => {
    try {
      await studio.api.remove(item, studio.content.etags[item]);
      studio.go("blocks");
      studio.patch(item, undefined, (c) => ({ blocks: c.blocks.filter((b) => b.id !== draft.id) }));
    } catch (e) {
      setError((e as Error).message);
    }
  };
  const files = Object.keys(studio.content.files).sort();
  const problems = compiled?.problems ?? [];
  return (
    <main className="page">
      <div className="content stack wide">
        <h1>Your blocks</h1>
        <div className="columns">
          <div className="side stack tight">{children}</div>
          <div className="main card">
            <Field className="full" label="Block name" value={draft.name} onChange={(name) => edit({ name })} />
            <Field className="full" label="What it does, in plain words" value={draft.description} onChange={(description) => edit({ description })} />
            <h2>What should this block do?</h2>
            {draft.raw
              ? <Field className="full" label="Tasks (YAML)" rows={12} value={draft.tasks} onChange={(tasks) => edit({ tasks })} />
              : <Actions actions={studio.session.actions} files={files} block={draft} edit={edit} />}
            <h2>Form fields people will see</h2>
            {compiled && !compiled.vars.length && <p className="muted">No variables found, so this block has no settings.</p>}
            {compiled?.vars.map((key) => {
              const input = inputOf(draft, key);
              const put = (o: Partial<typeof input>) => edit({ inputs: { ...draft.inputs, [key]: { ...input, ...o } } });
              return (
                <div className="step" key={key} style={{ alignItems: "flex-end" }}>
                  <strong style={{ flex: "1 1 100%", fontFamily: "ui-monospace, monospace" }}>{key}</strong>
                  <Field className="grow" label="Label" value={input.label} onChange={(label) => put({ label })} />
                  <Field className="grow" label="Type" value={input.type} onChange={(type) => put({ type, default: type === "secret" ? "" : type === "boolean" ? "false" : input.default })}
                    options={[["text", "Text"], ["number", "Number"], ["port", "Port"], ["boolean", "Yes or no"], ["secret", "Secret"]]} />
                  {input.type === "boolean"
                    ? <Field className="grow" label="Default" value={input.default || "false"} onChange={(v) => put({ default: v })} options={[["true", "Yes"], ["false", "No"]]} />
                    : input.type !== "secret" && <Field className="grow" label="Default" value={input.default} onChange={(v) => put({ default: v })} />}
                </div>
              );
            })}
            {dirty && problems.length > 0 && <ul className="bad" style={{ margin: 0, paddingLeft: 20 }}>{problems.map((p, i) => <li key={i}>{p.message}</li>)}</ul>}
            {(error || compileError) && <Notice error>{error || compileError}</Notice>}
            {savedId === draft.id && <Notice>Saved. Playbooks that use this block will use the new version.</Notice>}
            <div className="row">
              <Button look="primary" disabled={!dirty || !compiled || problems.length > 0} onClick={() => void save()}>Save block</Button>
              {dirty && <Button onClick={() => { setDraft(original); setError(""); }}>Discard changes</Button>}
              {stored && !dirty && <Button onClick={() => void remove()}>Delete block</Button>}
            </div>
          </div>
        </div>
      </div>
      {showYaml && <Yaml title="This block (live)" text={compiled?.tasks ?? ""} />}
    </main>
  );
}

function Actions({ actions, files, block, edit }: { actions: Action[]; files: string[]; block: Block; edit: (o: Partial<Block>) => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [query, setQuery] = useState("");
  const set = (i: number, o: Partial<ActionStep>) => edit({ actions: block.actions.map((s, j) => j === i ? { ...s, ...o } : s) });
  const add = (a: Action) => { edit({ actions: [...block.actions, newActionStep(a)] }); dialog.current?.close(); };
  const found = searchActions(actions, query);
  return <>
    {block.actions.map((s, i) => {
      const action = actions.find((a) => a.id === s.action);
      return (
        <div className="card" key={i} style={{ padding: 14 }}>
          <div className="row"><strong className="grow">{i + 1}. {action?.label ?? s.action}</strong>
            <Button look="icon" aria-label={`Remove action ${i + 1}`} onClick={() => edit({ actions: block.actions.filter((_, j) => j !== i) })}>✕</Button></div>
          <Field className="full" label="Step title" value={s.title} onChange={(title) => set(i, { title })} />
          {action?.fields.map((f) => {
            const param = s.params[f.key] ?? { value: "", ask: "" };
            const put = (p: Param) => ({ params: { ...s.params, [f.key]: p } });
            return <ParamField key={f.key} field={f} files={files} param={param} onChange={(p) => set(i, put(p))}
              onAsk={() => {
                const ask = freshVar(`${s.action}_${f.key}`, askedVars(block));
                edit({
                  actions: block.actions.map((x, j) => j === i ? { ...x, ...put({ ...param, ask }) } : x),
                  inputs: { ...block.inputs, [ask]: { label: f.label.replace("?", ""), type: "text", default: param.value } },
                });
              }} />;
          })}
        </div>
      );
    })}
    <Button look="dashed" aria-haspopup="dialog" onClick={() => { setQuery(""); dialog.current?.showModal(); }}>+ Add an action</Button>
    <dialog ref={dialog} aria-label="Add an action" onClick={(e) => { if (e.target === dialog.current) dialog.current?.close(); }}>
      <form method="dialog" className="stack wide" onSubmit={(e) => { e.preventDefault(); const first = found[0]?.[1][0]; if (first) add(first); }}>
        <div className="row end"><Field className="grow" type="search" label="Search actions" hint="install, service, template" value={query} onChange={setQuery} /><Button onClick={() => dialog.current?.close()}>Cancel</Button></div>
        {!found.length && <p className="muted">No match. Try another word.</p>}
        {found.map(([category, list]) => (
          <div className="stack tight" key={category}><h2>{category}</h2><div className="tiles" style={{ gap: 8 }}>
            {list.map((a) => <Button key={a.id} look="left" onClick={() => add(a)}><strong>{a.label}</strong><br /><span className="muted small">{a.description}</span></Button>)}
          </div></div>
        ))}
      </form>
    </dialog>
  </>;
}

interface ParamProps { field: ActionField; files: string[]; param: Param; onChange: (p: Param) => void; onAsk: () => void }

function ParamField({ field, files, param, onChange, onAsk }: ParamProps) {
  if (field.choices.length) return (
    <div role="group" aria-label={field.label} className="stack tight"><span>{field.label}</span><div className="row">
      {field.choices.map((c) => <Button key={String(c.value)} aria-pressed={param.value === String(c.value)} onClick={() => onChange({ value: String(c.value), ask: "" })}>{c.label}</Button>)}
    </div></div>
  );
  if (field.file) return <Field label={field.label} value={param.value} onChange={(value) => onChange({ value, ask: "" })}
    options={[["", "Choose a file…"], ...(param.value && !files.includes(param.value) ? [[param.value, `${param.value} (missing)`] as [string, string]] : []), ...files.map((f) => [f, f] as [string, string])]} />;
  return (
    <div className="row end">
      {param.ask
        ? <p className="grow"><span>{field.label}</span><br /><span className="muted">Filled in by the person running it</span></p>
        : <Field className="grow" label={field.label} hint={field.hint} value={param.value} onChange={(value) => onChange({ value, ask: "" })} />}
      <label className="check"><input type="checkbox" checked={!!param.ask} onChange={(e) => e.target.checked ? onAsk() : onChange({ ...param, ask: "" })} />Ask when run</label>
    </div>
  );
}
