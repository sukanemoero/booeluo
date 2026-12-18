import { useState } from 'react'
import { Button, Select, TextField } from '../../../core/ui'
import { managed } from './api'
import { refLabel, toRef, validID, validRef, type Draft, type Kind, type Ref } from './contract'
import { DefinitionFields, definitionError, emptyDefinition } from './forms'
import { Credentials } from './credentials'
import { ActionNotice, Confirm, GuardedButton, JsonView, Notice, Paging, ready, reason, useAction, useCursor, useRead } from './shared'

function Editor({kind, initial, available, onSaved, onClose}: {kind:Kind;initial?:Draft;available:boolean;onSaved:(d:Draft)=>void;onClose:()=>void}) {
  const [id,setID]=useState(initial?.id??'')
  const [definition,setDefinition]=useState(initial?.definition??emptyDefinition(kind))
  const action=useAction()
  const head=useRead(['head',kind,initial?.id],s=>managed.head(kind,initial!.id,s),!!initial,20_000)
  const dependencyKind:Kind=kind==='models'?'connections':kind==='profiles'?'models':'profiles'
  const dependency=definition.model?.connection??definition.profile?.model??definition.strategy?.primary_profile
  const dep=useRead(['editor-dependency',dependencyKind,dependency?.id,dependency?.revision],signal=>managed.draft(dependencyKind,dependency!,signal),!!dependency&&validRef(dependency)&&validID(dependencyKind,dependency.id))
  const compatible=kind==='connections'||(ready(dep)&&!!dep.data&&(kind==='models'||(kind==='profiles'&&!!definition.profile&&dep.data.definition.model?.bindings.includes(definition.profile.binding))||(kind==='strategies'&&dep.data.definition.profile?.binding===definition.strategy?.binding)))
  const stale=!!initial&&head.data?.revision!==initial.revision
  const problem=!available?'Catalog unavailable.':initial&&(!ready(head)||stale)?'Original revision is not confirmed current. Close and reopen the latest draft.':action.blocked?'Review the result first.':definitionError(kind,id,definition)||(!compatible?'Verify a compatible exact dependency revision before saving.':'')
  return <section className="panel stack"><h3>{initial?'Revise '+refLabel(initial):'Create '+(kind==='strategies'?'strategy':kind.slice(0,-1))+' draft'}</h3>
    <form className="stack" onSubmit={e=>{
      e.preventDefault();if(problem||action.busy)return
      void action.run(async()=>{
        if(initial){const current=await managed.head(kind,initial.id);if(current.revision!==initial.revision)throw new Error('stale')}
        if(dependency){await managed.draft(dependencyKind,dependency)}
        const saved=initial?await managed.revise(kind,initial,definition):await managed.create(kind,id,definition)
        const after=await managed.head(kind,id)
        if(after.revision!==saved.revision)throw new Error('readback mismatch')
        onSaved(after)
        return 'Saved immutable draft revision '+refLabel(after)+'. Not active.'
      })
    }}>
      <fieldset className="stack managed-fieldset" disabled={action.busy||action.blocked||!available}>
        <legend>Offline definition</legend><TextField label="Resource ID" value={id} disabled={!!initial} onChange={e=>setID(e.target.value)}/>
        <DefinitionFields kind={kind} value={definition} onChange={setDefinition}/>
        {dependency&&validRef(dependency)&&!ready(dep)&&<Notice q={dep}/>}
      </fieldset>
      <div className="row"><Button variant="primary" type="submit" disabled={!!problem||action.busy}>Save draft</Button><Button disabled={action.busy} onClick={onClose}>Close editor</Button></div>
      {problem&&<p className="small muted">{problem}</p>}
    </form><ActionNotice action={action}/>
  </section>
}
function Detail({kind, id, onTest, onEdit, onRemoved}: {kind:Kind;id:string;onTest:(kind:Kind,ref:Ref)=>void;onEdit:(d:Draft)=>void;onRemoved:()=>void}) {
  const [historical,setHistorical]=useState<number|null>(null)
  const [remove,setRemove]=useState<number|null>(null)
  const page=useCursor<number>()
  const head=useRead(['head',kind,id],s=>managed.head(kind,id,s),true,20_000)
  const revision=useRead(['revisions',kind,id,page.cursor],s=>managed.revisions(kind,id,page.cursor,s))
  const deps=useRead(['dependencies',kind,id],s=>managed.dependencies(kind,id,s),true,20_000)
  const old=useRead(['exact',kind,id,historical],s=>managed.draft(kind,{id,revision:historical!},s),historical!==null)
  const selected=historical===null?head.data:old.data
  const action=useAction()
  const current=historical===null&&ready(head)
  const exactReady=historical===null?ready(head):ready(old)
  const why=action.busy||action.blocked?'Operation pending or requires review.':!current?'Select a confirmed current revision.':''
  const deleteWhy=why||(!ready(deps)||deps.data?.head_revision!==head.data?.revision?'Dependency evidence unavailable or stale.':!deps.data?.deletable||deps.data.truncated?'Resource in use, or dependency inspection incomplete.':'')
  return <section className="panel stack">
    <h3>{id}</h3><Notice q={head}/><p>Latest saved revision: {head.data?.revision??'unknown'}. Saved definitions are not active releases.</p>
    <div className="row"><Button onClick={()=>setHistorical(null)}>Current revision</Button><Select label="Historical revision (current page)" value={historical===null?'':String(historical)} options={[{value:'',label:'Current'},...(revision.data?.items??[]).map(d=>({value:String(d.revision),label:refLabel(d)}))]} onChange={e=>setHistorical(e.target.value?Number(e.target.value):null)}/></div>
    <Notice q={revision}/><Paging page={page} next={revision.data?.next_before} disabled={!ready(revision)}/>
    {historical!==null&&<Notice q={old}/>}
    {selected&&<><h4>Definition — {refLabel(selected)}</h4><JsonView value={selected.definition}/>
    <GuardedButton why={why} onClick={()=>{if(head.data)onEdit(head.data)}}>Edit current draft</GuardedButton>
    <GuardedButton why={why} onClick={()=>onTest(kind,toRef(selected))}>Validate / probe / test</GuardedButton>
    {kind==='connections'&&<Credentials key={refLabel(selected)} draft={selected} current={exactReady}/>}</>}
    <details open><summary>Dependency inspection</summary><Notice q={deps}/>{deps.data&&<JsonView value={deps.data}/>}</details>
    <GuardedButton danger why={deleteWhy} onClick={()=>{if(head.data)setRemove(head.data.revision)}}>Remove unused draft</GuardedButton>
    {remove!==null&&<Confirm title="Remove draft" disabled={!!deleteWhy||remove!==head.data?.revision} onClose={()=>setRemove(null)} onConfirm={()=>{
      if(deleteWhy||!head.data||remove!==head.data.revision)return
      const ref=toRef(head.data)
      setRemove(null)
      void action.run(async()=>{
        const report=await managed.dependencies(kind,id)
        if(!report.deletable||report.truncated||report.head_revision!==ref.revision)throw new Error('dependency changed')
        await managed.remove(kind,ref)
        onRemoved()
        return 'Removal accepted; history retained.'
      })
    }}><p>Remove {id} revision {remove} from the catalog? Historical revisions are retained. The server rechecks dependencies and the exact revision.</p></Confirm>}
    <ActionNotice action={action}/>
  </section>
}
export function Catalog({kind,onTest}:{kind:Kind;onTest:(kind:Kind,ref:Ref)=>void}) {
  const page=useCursor<string>()
  const q=useRead(['catalog',kind,page.cursor],s=>managed.list(kind,page.cursor,s),true,20_000)
  const [filter,setFilter]=useState('')
  const [selected,setSelected]=useState('')
  const [editor,setEditor]=useState<'new'|Draft|null>(null)
  const rows=(q.data?.items??[]).filter(d=>JSON.stringify({id:d.id,definition:d.definition}).toLowerCase().includes(filter.toLowerCase()))
  const [lookup,setLookup]=useState('')
  return <div className="stack">
    <section className="panel stack"><h2>{kind[0]?.toUpperCase()}{kind.slice(1)}</h2><Notice q={q}/>
      <div className="form-row"><TextField label="Filter current page" value={filter} onChange={e=>setFilter(e.target.value)}/><TextField label="Open exact resource ID" value={lookup} onChange={e=>setLookup(e.target.value)}/><Button disabled={!ready(q)||!validID(kind,lookup)} onClick={()=>{setSelected(lookup);setEditor(null)}}>Open</Button></div>
      <GuardedButton why={ready(q)?'':reason(q)||'Catalog unavailable.'} onClick={()=>setEditor('new')}>Create draft</GuardedButton>
      <div className="table-wrap"><table className="table compact"><thead><tr><th scope="col">ID</th><th scope="col">Revision</th><th scope="col">Updated</th><th scope="col">Details</th></tr></thead><tbody>
      {rows.map(d=><tr key={d.id}><th scope="row">{d.id}</th><td>{d.revision}</td><td>{d.updated_at}</td><td><Button onClick={()=>{setSelected(d.id);setEditor(null)}}>Open {d.id}</Button></td></tr>)}
      {q.isSuccess&&rows.length===0&&<tr><td colSpan={4}>No matching saved drafts on this page.</td></tr>}</tbody></table></div>
      <Paging page={page} next={q.data?.next_after} disabled={!ready(q)}/>
    </section>
    {editor&&<Editor key={editor==='new'?'new':refLabel(editor)} kind={kind} initial={editor==='new'?undefined:editor} available={ready(q)} onSaved={d=>{setSelected(d.id);setEditor(null);page.reset()}} onClose={()=>setEditor(null)}/>}
    {selected&&<Detail key={selected} kind={kind} id={selected} onEdit={setEditor} onTest={onTest} onRemoved={()=>{setSelected('');setEditor(null);page.reset()}}/>}
  </div>
}
