import { useState } from "react";
import { jsonMembers, jsonPointer } from "./jsonSource.ts";

export interface InlineField {
  path: string;
  source: string;
}

export function DocumentTree({ source, parent = "", editable, field, select, stage }: {
  source: string; parent?: string; editable: boolean; field: InlineField | null;
  select: (field: InlineField | null) => void; stage: () => void;
}) {
  const members = jsonMembers(source);
  return <ul className="document-tree">
    {members.slice(0, 50).map((member) => {
      const path = jsonPointer(parent, member.key);
      return <TreeMember key={path} name={member.key} path={path} source={member.source}
        editable={editable && path !== "/_id"} field={field} select={select} stage={stage} />;
    })}
    {members.length > 50 && <li>See the remaining fields in JSON source.</li>}
  </ul>;
}

function TreeMember({ name, path, source, editable, field, select, stage }: {
  name: string; path: string; source: string; editable: boolean; field: InlineField | null;
  select: (field: InlineField | null) => void; stage: () => void;
}) {
  const [expanded, setExpanded] = useState(false);
  const container = source.startsWith("{") || source.startsWith("[");
  return <li>
    <div className="document-field">
      {container ? <button type="button" className="secondary document-field-toggle" aria-expanded={expanded}
        onClick={() => setExpanded(!expanded)}>{name || '""'}</button>
        : <><strong>{name || '""'}</strong><code>{source.length > 160 ? source.slice(0, 160) + "…" : source}</code></>}
      {editable && <button type="button" className="secondary" aria-label={`Edit ${path}`}
        onClick={() => select({ path, source })}>Edit field</button>}
    </div>
    {field?.path === path && <div className="inline-field">
      <label htmlFor="field-value">Field JSON value</label>
      <textarea id="field-value" rows={2} value={field.source} onChange={(event) => select({ path, source: event.target.value })} />
      <div className="form-actions">
        <button type="button" onClick={stage}>Stage replacement</button>
        <button type="button" className="secondary" onClick={() => select(null)}>Cancel field edit</button>
      </div>
    </div>}
    {container && expanded && <DocumentTree source={source} parent={path} editable={editable}
      field={field} select={select} stage={stage} />}
  </li>;
}
