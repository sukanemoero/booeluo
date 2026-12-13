import { useState } from 'react'
import { Button, Select, TextField } from '../../../core/ui'
import { managed } from './api'
import { bindings, refLabel, type Binding, type Configuration, type Ref, type Requirement, type Resolution, type Selection, type Validation } from './contract'
import { content, requiredRoles } from './config-model'
import { ActionNotice, Confirm, GuardedButton, JsonView, Notice, Paging, RefPicker, options, ready, reason, useAction, useCursor, useRead } from './shared'

function Resolver({configuration,available}:{configuration:Configuration;available:boolean}) {
  const [requirement,setRequirement]=useState<Requirement>({capability:'vision',contract:''})
  const [choice,setChoice]=useState<'default'|'profile'|'strategy'>('default')
  const [ref,setRef]=useState<Ref>({id:'',revision:1})
  const [result,setResult]=useState<Resolution|null>(null)
  const action=useAction()
  const patch=(p:Partial<Requirement>)=>{setRequirement(r=>({...r,...p}));setResult(null)}
  const validChoice=choice==='default'||(choice==='profile'?configuration.profiles.some(p=>p.profile.id===ref.id&&p.profile.revision===ref.revision):configuration.strategies.some(p=>p.id===ref.id&&p.revision===ref.revision))
  const why=action.busy?'Request pending.':!available?'Saved configuration unavailable.':!requirement.contract.trim()?'Enter the exact adapter contract.':!validChoice?'Select a reference included in this revision.':''
  return <section className="panel stack"><h3>Resolver preview — revision {configuration.revision}</h3><p>Offline selection only. The backend evaluates exact compatibility and policy; this is not a provider call.</p>
    <Select label="Capability" value={requirement.capability} options={options(bindings)} onChange={e=>patch({capability:e.target.value as Binding})}/>
    <TextField label="Required adapter contract" value={requirement.contract} onChange={e=>patch({contract:e.target.value})} hint="Use the exact contract declared by the adapter. The server does not resolve a blank or guessed contract."/>
    <TextField label="Space (optional)" value={requirement.space??''} onChange={e=>patch({space:e.target.value||undefined})}/>
    <Select label="Input scope" value={requirement.scope??''} options={[{value:'',label:'Not restricted'},...options(['full','text','region','enriched'])]} onChange={e=>patch({scope:e.target.value||undefined})}/>
    <Select label="Vector role" value={requirement.role??''} options={[{value:'',label:'Not restricted'},...options(['query','document'])]} onChange={e=>patch({role:(e.target.value||undefined) as Requirement['role']})}/>
    <Select label="Requested selection" value={choice} options={[{value:'default',label:'Use canonical default / auto-first'},{value:'profile',label:'Explicit profile'},{value:'strategy',label:'Explicit strategy'}]} onChange={e=>{setChoice(e.target.value as typeof choice);setRef({id:'',revision:1});setResult(null)}}/>
    {choice!=='default'&&<RefPicker kind={choice==='profile'?'profiles':'strategies'} label={choice} value={ref} onChange={r=>{setRef(r);setResult(null)}}/>}
    <GuardedButton why={why} onClick={()=>{
      if(why)return
      const requested:Selection=choice==='profile'?{profile:ref}:choice==='strategy'?{strategy:ref}:{}
      setResult(null)
      void action.run(async()=>{const response=await managed.resolve(configuration.revision,requirement,requested);setResult(response);return 'Resolved offline. No provider request.'},{readOnly:true})
    }}>Resolve preview</GuardedButton>
    {result&&<dl className="kv"><dt>Release</dt><dd>{result.release}</dd><dt>Logical profile</dt><dd>{refLabel(result.profile)}</dd><dt>Physical execution ID</dt><dd className="break mono">{result.execution_profile_id}</dd><dt>Strategy</dt><dd>{result.strategy?.id?refLabel(result.strategy):'Direct profile'}</dd><dt>Source</dt><dd>{result.source}</dd></dl>}
    <ActionNotice action={action}/>
  </section>
}
function ReleaseActions({source,activeRevision,candidateRevision,observedRoles,enabled,available,knownPublished,onPublished}:{source:Configuration;activeRevision:number;candidateRevision:number;observedRoles:string[];enabled:boolean;available:boolean;knownPublished:boolean;onPublished:(revision:number)=>void}) {
  const [validation,setValidation]=useState<Validation|null>(null)
  const [rollbackAcknowledged,setRollbackAcknowledged]=useState(false)
  const [confirm,setConfirm]=useState<{mode:'activate'|'rollback';active:number;source:number}|null>(null)
  const action=useAction()
  const roles=useRead(['source-roles',source.revision,source.profiles],async signal=>{
    const names:Binding[]=[]
    for(let i=0;i<source.profiles.length;i+=4) {
      const profiles=await Promise.all(source.profiles.slice(i,i+4).map(p=>managed.draft('profiles',p.profile,signal)))
      for(const p of profiles){if(!p.definition.profile)throw new Error('invalid profile');names.push(p.definition.profile.binding)}
    }
    return requiredRoles(names)
  },available&&source.revision>0)
  const missing=roles.data?.filter(r=>!observedRoles.includes(r))??[]
  const baseWhy=action.busy||action.blocked?'Operation pending or requires review.':!available?'Current candidate / active state unavailable.':source.revision<=0?'No saved source revision.':''
  const publishWhy=baseWhy||(!enabled?'AI is disabled or readiness unknown.':validation?.revision!==source.revision||validation?.valid!==true?'Validate this exact source first.':!ready(roles)?'Checking required role observations.':missing.length?'No fresh observation for: '+missing.join(', '):'')
  const activationWhy=publishWhy||(source.revision!==candidateRevision?'Activation requires the current canonical candidate.':'')
  const rollbackWhy=publishWhy||(activeRevision<=0?'No active release to roll back.':source.revision===activeRevision?'Select a historical release.':!knownPublished&&!rollbackAcknowledged?'History does not advertise publication status. Confirm a previously published revision.':'')
  function publish(mode:'activate'|'rollback') {
    if((mode==='activate'?activationWhy:rollbackWhy)||!confirm||confirm.active!==activeRevision||confirm.source!==source.revision||confirm.mode!==mode)return
    setConfirm(null);setRollbackAcknowledged(false)
    void action.run(async()=>{
      const before=await managed.active()
      if(before.configuration.revision!==activeRevision||(mode==='activate'&&before.draft_revision!==source.revision))throw new Error('publication conflict')
      const result=await managed.publish(mode,source.revision,activeRevision)
      const after=await managed.active()
      if(after.configuration.revision!==result.revision)throw new Error('active readback mismatch')
      onPublished(result.revision)
      return result.action+' published new active revision '+result.revision+'. Runtime inference is not verified; inspect role observations.'
    })
  }
  return <section className="panel stack"><h3>Validate / publish revision {source.revision}</h3>
    <GuardedButton why={baseWhy} onClick={()=>{if(baseWhy)return;setValidation(null);void action.run(async()=>{
      const v=await managed.validate(source.revision);if(v.revision!==source.revision||typeof v.valid!=='boolean'||!Array.isArray(v.execution_profiles))throw new Error('invalid validation');setValidation(v);return v.valid?'Static validation passed; no runtime inference verified.':'Static validation did not pass.'
    },{readOnly:true})}}>Validate source revision</GuardedButton>
    {validation&&<><p>{validation.valid?'Static validation passed':'Static validation failed'} · Runtime verified: {validation.runtime_verified?'yes (server reported)':'no'}</p><details><summary>Immutable execution profile IDs</summary><JsonView value={validation.execution_profiles}/></details></>}
    <Notice q={roles}/>{roles.data&&<p>Required role observations: {roles.data.join(', ')}. Observations are not provider readiness; the server rechecks all live peers.</p>}
    <GuardedButton why={activationWhy} onClick={()=>setConfirm({mode:'activate',active:activeRevision,source:source.revision})}>Activate candidate</GuardedButton>
    {!knownPublished&&source.revision>0&&source.revision!==activeRevision&&<label><input type="checkbox" checked={rollbackAcknowledged} disabled={!!baseWhy} onChange={e=>setRollbackAcknowledged(e.target.checked)}/> I have independently verified this revision was previously published, not merely a candidate.</label>}
    <GuardedButton danger why={rollbackWhy} onClick={()=>setConfirm({mode:'rollback',active:activeRevision,source:source.revision})}>Roll back to this release</GuardedButton>
    {confirm&&<Confirm title={confirm.mode==='activate'?'Activate candidate':'Rollback'} disabled={!!(confirm.mode==='activate'?activationWhy:rollbackWhy)||confirm.active!==activeRevision||confirm.source!==source.revision} onClose={()=>setConfirm(null)} onConfirm={()=>publish(confirm.mode)}>
      <p>Source revision {confirm.source}, expected active revision {confirm.active}.{confirm.active!==activeRevision?' Active revision changed; close and review again.':''} This creates a new active revision. Existing accepted jobs and execution pins remain unchanged; no provider inference is initiated by publication.</p>
    </Confirm>}
    <ActionNotice action={action}/>
  </section>
}
export function ConfigurationsPage({onPublished,published}:{onPublished:(revision:number)=>void;published:readonly number[]}) {
  const candidate=useRead(['candidate'],s=>managed.configuration(false,s),true,15_000)
  const active=useRead(['active'],s=>managed.active(s),true,15_000)
  const readiness=useRead(['readiness'],s=>managed.readiness(s),true,15_000)
  const page=useCursor<number>()
  const history=useRead(['history',page.cursor],s=>managed.history(page.cursor,s),true,15_000)
  const [sourceMode,setSourceMode]=useState<'candidate'|'active'|'history'>('candidate')
  const [selected,setSelected]=useState<Configuration|null>(null)
  const source=sourceMode==='candidate'?candidate.data:sourceMode==='active'?active.data?.configuration:selected
  const ar=active.data?.configuration.revision??0
  const cr=candidate.data?.revision??0
  const available=ready(active)&&ready(candidate)&&active.data?.draft_revision===cr&&!!source&&(sourceMode!=='history'||ready(history))
  const observedRoles=(active.data?.observations??[]).map(r=>r.role??'')
  return <div className="stack">
    <section className="panel stack"><h2>Configuration lifecycle</h2><Notice q={candidate}/><Notice q={active}/><Notice q={readiness}/>
      <dl className="kv"><dt>Candidate revision</dt><dd>{candidate.data?cr:'unknown'}</dd><dt>Active revision</dt><dd>{active.data?ar||'none':'unknown'}</dd><dt>Candidate / active contents</dt><dd>{candidate.data&&active.data?JSON.stringify(content(candidate.data))===JSON.stringify(content(active.data.configuration))?'Equal contents':'Different contents':'Unknown'}</dd><dt>AI dispatch</dt><dd>{readiness.data?readiness.data.enabled?'Enabled by deployment':'Disabled':'Unknown'}</dd></dl>
      <p>Candidate validation is offline; activation and rollback create immutable releases. Neither changes an accepted job. Empty registry is a valid state for storage.</p>
      <div className="row"><Button onClick={()=>setSourceMode('candidate')}>Review candidate</Button><Button onClick={()=>setSourceMode('active')}>Review active release</Button></div>
      <details><summary>Compare active and candidate contents</summary><div className="cols"><div><h3>Active {ar}</h3>{active.data&&<JsonView value={content(active.data.configuration)}/>}</div><div><h3>Candidate {cr}</h3>{candidate.data&&<JsonView value={content(candidate.data)}/>}</div></div></details>
    </section>
    <section className="panel stack"><h3>Configuration history</h3><Notice q={history}/><p className="small muted">History includes sealed candidates and releases. The server does not expose a publication flag for each historical entry.</p>
      <div className="table-wrap"><table className="table compact"><thead><tr><th>Revision</th><th>Actor</th><th>Created</th><th>Status</th><th>Review</th></tr></thead><tbody>{(history.data?.items??[]).map(c=><tr key={c.revision}><th scope="row">{c.revision}</th><td>{c.actor??'—'}</td><td>{c.created_at??'—'}</td><td>{c.revision===ar?'Active':c.revision===cr?'Candidate':published.includes(c.revision)?'Observed published':'Historical; publication unknown'}</td><td><Button onClick={()=>{setSelected(c);setSourceMode('history')}}>Review {c.revision}</Button></td></tr>)}</tbody></table></div>
      {history.isSuccess&&!history.data?.items.length&&<p>No saved configuration history.</p>}<Paging page={page} next={history.data?.next_before} disabled={!ready(history)}/>
    </section>
    {source&&source.revision>0?<><section className="panel stack"><h3>Selected source: {source.revision} ({sourceMode})</h3><details><summary>Exact selected contents</summary><JsonView value={content(source)}/></details><details><summary>Compare selected source against active</summary><div className="cols"><div><h4>Active {ar}</h4>{active.data&&<JsonView value={content(active.data.configuration)}/>}</div><div><h4>Source {source.revision}</h4><JsonView value={content(source)}/></div></div></details></section>
      <ReleaseActions key={source.revision} source={source} activeRevision={ar} candidateRevision={cr} observedRoles={observedRoles} enabled={ready(readiness)&&readiness.data?.enabled===true} available={available} knownPublished={published.includes(source.revision)||source.revision===ar} onPublished={onPublished}/>
      <Resolver key={'resolve-'+source.revision} configuration={source} available={available}/>
    </>:<section className="panel"><h3>No source saved</h3><p>Save a candidate in Defaults &amp; bindings before validation, resolution or publication.</p><Button disabled>Validate / activate</Button></section>}
  </div>
}
