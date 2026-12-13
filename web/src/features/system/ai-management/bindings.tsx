import { useState } from 'react'
import { Button, Select, TextField } from '../../../core/ui'
import { managed } from './api'
import { bindings, refLabel, toRef, validRef, type Binding, type Configuration, type ConfigurationBinding, type Draft, type Ref } from './contract'
import { configurationError, content, emptyConfiguration, memberKey, removeMember, setBinding } from './config-model'
import { ActionNotice, Confirm, GuardedButton, JsonView, Notice, RefPicker, ready, reason, useAction, useRead } from './shared'

function MemberAdder({kind,used,onAdd}: {kind:'profiles'|'strategies';used:Ref[];onAdd:(ref:Ref)=>void}) {
  const [ref,setRef]=useState<Ref>({id:'',revision:1})
  const q=useRead(['exact',kind,ref.id,ref.revision],s=>managed.draft(kind,ref,s),validRef(ref))
  const exists=used.some(p=>p.id===ref.id)
  return <div className="stack"><RefPicker kind={kind} label={kind==='profiles'?'Profile to include':'Strategy to include'} value={ref} onChange={setRef}/>
    <GuardedButton why={exists?'One revision per logical ID. Remove the current pin before adding another.':!ready(q)?'Select a verified saved revision.':used.length>=128?'Maximum 128 entries.':''} onClick={()=>{if(ready(q)&&!exists&&used.length<128){onAdd(toRef(ref));setRef({id:'',revision:1})}}}>Include {kind==='profiles'?'profile':'strategy'}</GuardedButton>
  </div>
}
async function readPins(c: Configuration, signal: AbortSignal) {
  const tasks=[...c.profiles.map(p=>({kind:'profiles' as const,ref:p.profile})),...c.strategies.map(ref=>({kind:'strategies' as const,ref}))]
  const results:Draft[]=[]
  for(let i=0;i<tasks.length;i+=4) {
    results.push(...await Promise.all(tasks.slice(i,i+4).map(t=>managed.draft(t.kind,t.ref,signal))))
  }
  return results
}
function pinBinding(d:Draft):Binding|undefined {return d.definition.profile?.binding??d.definition.strategy?.binding}

function BindingRow({capability,catalog,value,onChange}:{capability:Binding;catalog:Draft[]|undefined;value:ConfigurationBinding;onChange:(v:ConfigurationBinding)=>void}) {
  const choices=(catalog??[]).filter(d=>pinBinding(d)===capability)
  const chosen=value.default_profile?'profiles:'+memberKey(value.default_profile):value.default_strategy?'strategies:'+memberKey(value.default_strategy):''
  const items=choices.map(d=>({value:d.kind+':'+memberKey(d),label:(d.kind==='profiles'?'Profile ':'Strategy ')+refLabel(d)}))
  if(chosen&&!items.some(i=>i.value===chosen))items.push({value:chosen,label:chosen+' (not confirmed compatible)'})
  return <tr><th scope="row">{capability}</th><td><Select label={'Default for '+capability} value={chosen} disabled={!catalog} options={[{value:'',label:'No explicit default'},...items]} onChange={e=>{
    const d=choices.find(d=>d.kind+':'+memberKey(d)===e.target.value)
    onChange({...value,default_profile:d?.kind==='profiles'?toRef(d):undefined,default_strategy:d?.kind==='strategies'?toRef(d):undefined})
  }}/></td><td><label><input type="checkbox" checked={value.auto_first_eligible} onChange={e=>onChange({...value,auto_first_eligible:e.target.checked})}/> Auto-first eligible</label></td></tr>
}
export function BindingsPage() {
  const q=useRead(['candidate'],s=>managed.configuration(false,s),true,20_000)
  const defaults=useRead(['defaults'],s=>managed.configuration(true,s),true,20_000)
  const [local,setLocal]=useState<Configuration|null>(null)
  const [base,setBase]=useState<Configuration|null>(null)
  const [confirmation,setConfirmation]=useState<{mode:'full'|'defaults';revision:number;contents:string}|null>(null)
  const action=useAction()
  const cfg=local??q.data??emptyConfiguration()
  const snapshot=base??q.data??emptyConfiguration()
  const pins=useRead(['candidate-pins',cfg.profiles.map(p=>p.profile),cfg.strategies],s=>readPins(cfg,s),!!q.data)
  const stale=!!base&&q.data?.revision!==base.revision
  const membersChanged=JSON.stringify([cfg.profiles,cfg.strategies])!==JSON.stringify([snapshot.profiles,snapshot.strategies])
  const compatibilityProblem=ready(pins)?cfg.bindings.find(b=>{
    const ref=b.default_profile??b.default_strategy
    return !!ref&&!pins.data?.some(d=>sameRef(d,ref)&&pinBinding(d)===b.capability&&d.kind===(b.default_profile?'profiles':'strategies'))
  }):undefined
  const missingPrimary=ready(pins)?pins.data?.find(d=>d.kind==='strategies'&&!cfg.profiles.some(p=>sameRef(p.profile,d.definition.strategy?.primary_profile))):undefined
  const why=action.busy||action.blocked?'Operation pending or requires review.':!ready(q)?reason(q)||'Candidate API unavailable.':stale?'Candidate changed on the server. Load latest before applying edits.':
    configurationError(cfg)||(!ready(pins)?'Waiting for exact included definitions.':compatibilityProblem?'A selected default is not compatible with its binding.':missingPrimary?'Included strategy requires its exact primary profile in this configuration.':'')
  const defaultsWhy=why||(!ready(defaults)||defaults.data?.revision!==snapshot.revision?'Defaults API unavailable or stale.':membersChanged?'Profile/strategy membership or priority changed; save full bindings instead.':'')
  const update=(next:Configuration)=>{if(!local)setBase(snapshot);setLocal(next)}
  function save(mode:'full'|'defaults') {
    if((mode==='full'?why:defaultsWhy)||!confirmation||confirmation.revision!==snapshot.revision||confirmation.contents!==JSON.stringify(content(cfg)))return
    setConfirmation(null)
    void action.run(async()=>{
      const before=await managed.configuration(mode==='defaults')
      if(before.revision!==snapshot.revision)throw new Error('candidate changed')
      const saved=mode==='defaults'?await managed.saveDefaults(snapshot.revision,cfg.bindings):await managed.saveConfiguration(snapshot.revision,cfg.profiles,cfg.strategies,cfg.bindings)
      const after=await managed.configuration()
      if(after.revision!==saved.revision)throw new Error('candidate readback mismatch')
      setLocal(after);setBase(after)
      return 'Saved sealed candidate '+after.revision+'. No activation or provider request.'
    })
  }
  return <div className="stack">
    <section className="panel stack"><h2>Defaults &amp; bindings</h2><Notice q={q}/><p>Canonical candidate revision: {q.data?.revision??'unknown'} · editing against {snapshot.revision}. Revision 0 is an empty registry.</p>
      <p>Include exact saved profiles and fixed-primary strategies, then choose defaults for each capability. Lower priority numbers are considered first when auto-first is explicitly enabled. The server resolves, validates, and materializes the configuration.</p>
      <Button disabled={!ready(q)||action.busy} onClick={()=>{setBase(null);setLocal(null)}}>Discard local changes and load latest</Button>
      {stale&&<p role="alert">Candidate revision changed. Local edits have not been applied.</p>}
    </section>
    <fieldset className="stack managed-fieldset" disabled={!ready(q)||action.busy||action.blocked||stale}>
      <legend>Candidate contents</legend>
      <section className="panel stack"><h3>Included profiles</h3>
        <div className="table-wrap"><table className="table compact"><thead><tr><th>Exact profile</th><th>Binding</th><th>Priority</th><th>Remove</th></tr></thead><tbody>
        {cfg.profiles.map((p,i)=><tr key={memberKey(p.profile)}><th scope="row">{refLabel(p.profile)}</th><td>{pins.data?.find(d=>d.kind==='profiles'&&sameRef(d,p.profile))?.definition.profile?.binding??'not verified'}</td><td><TextField label={'Priority for '+p.profile.id} type="number" min={0} max={1000000} value={p.priority} onChange={e=>update({...cfg,profiles:cfg.profiles.map((x,j)=>j===i?{...x,priority:Number(e.target.value)}:x)})}/></td><td><Button onClick={()=>update(removeMember(cfg,'profiles',p.profile))}>Remove pin</Button></td></tr>)}</tbody></table></div>
        {cfg.profiles.length===0&&<p>No profiles included.</p>}
        <MemberAdder kind="profiles" used={cfg.profiles.map(p=>p.profile)} onAdd={profile=>update({...cfg,profiles:[...cfg.profiles,{profile,priority:100}]})}/>
      </section>
      <section className="panel stack"><h3>Included strategies</h3>{cfg.strategies.map(s=><div className="row" key={memberKey(s)}><span>{refLabel(s)} · {pins.data?.find(d=>d.kind==='strategies'&&sameRef(d,s))?.definition.strategy?.binding??'not verified'}</span><Button onClick={()=>update(removeMember(cfg,'strategies',s))}>Remove pin</Button></div>)}
      {cfg.strategies.length===0&&<p>No strategies included.</p>}
      <MemberAdder kind="strategies" used={cfg.strategies} onAdd={ref=>update({...cfg,strategies:[...cfg.strategies,ref]})}/></section>
      <section className="panel stack"><h3>Capability defaults</h3><Notice q={pins}/>
        <div className="table-wrap"><table className="table compact"><thead><tr><th>Capability</th><th>Default</th><th>Selection policy</th></tr></thead><tbody>
        {bindings.map(b=><BindingRow key={b} capability={b} catalog={ready(pins)?pins.data:undefined} value={cfg.bindings.find(v=>v.capability===b)??{capability:b,auto_first_eligible:false}} onChange={value=>update({...cfg,bindings:setBinding(cfg.bindings,value)})}/>)}
        </tbody></table></div>
        <p className="small muted">A broken explicit default does not fall back. Auto-first is opt-in and does not authorize egress or prove inference readiness.</p>
      </section>
    </fieldset>
    <div className="panel stack"><h3>Save candidate</h3><GuardedButton why={why} onClick={()=>setConfirmation({mode:'full',revision:snapshot.revision,contents:JSON.stringify(content(cfg))})}>Save full candidate</GuardedButton>
      <GuardedButton why={defaultsWhy} onClick={()=>setConfirmation({mode:'defaults',revision:snapshot.revision,contents:JSON.stringify(content(cfg))})}>Save defaults only</GuardedButton><Notice q={defaults}/>
      <details><summary>Preview exact configuration contents</summary><JsonView value={content(cfg)}/></details>
      {confirmation&&<Confirm title="Save candidate" disabled={!!(confirmation.mode==='full'?why:defaultsWhy)||confirmation.revision!==snapshot.revision||confirmation.contents!==JSON.stringify(content(cfg))} onClose={()=>setConfirmation(null)} onConfirm={()=>save(confirmation.mode)}><p>Replace candidate contents using expected revision {confirmation.revision}. This saves a new sealed candidate, not an active release.</p></Confirm>}
      <ActionNotice action={action}/>
    </div>
  </div>
}
