import { useRef, useState } from 'react'
import { Button, Select, StatusBadge, TextField } from '../../../core/ui'
import { managed } from './api'
import { bindings, kinds, refLabel, running, sameRef, toRef, validID, validRef, type Kind, type Ref, type TestMode, type TestRecord, type TestRequest } from './contract'
import { testRequest } from './test-model'
import { ActionNotice, Confirm, GuardedButton, Notice, Paging, RefPicker, options, ready, reason, useAction, useCursor, useRead } from './shared'

export interface TestTarget {kind:Kind;ref:Ref}
interface Pending {kind:Kind;id:string;body:TestRequest;key:string;discover:boolean}
function TestSummary({test}:{test:TestRecord}) {
  return <div className="stack"><div className="row"><StatusBadge tone={test.status==='passed'?'ok':test.status==='failed'?'error':test.status==='inconclusive'?'warn':'neutral'} label={test.status}/>{test.stale&&<StatusBadge tone="warn" label="Stale evidence"/>}<span>{test.code??''}</span></div>
    <p className="small muted">{test.mode==='validate'?'Offline validation, not inference.':test.mode==='probe'?'Model metadata / connectivity; not inference capability.':'One synthetic fixture inference; not general model quality.'} {test.stale?'A pinned definition or credential generation has changed.':''}</p>
    <dl className="kv">
      <dt>Test ID</dt><dd>{test.test_id}</dd><dt>Resource</dt><dd>{test.resource_type}: {refLabel(test.resource)}</dd><dt>Connection</dt><dd>{refLabel(test.connection)}</dd><dt>Credential generation</dt><dd>{test.credential_generation}</dd>
      <dt>Mode</dt><dd>{test.discovery?'discovery':test.mode}</dd><dt>Actor</dt><dd>{test.actor}</dd><dt>Created</dt><dd>{test.created_at}</dd><dt>Started / finished</dt><dd>{test.started_at??'—'} / {test.finished_at??'—'}</dd>
      <dt>Fixture</dt><dd>{test.fixture_id??'—'}</dd><dt>Test profile</dt><dd>{test.test_profile?.id?refLabel(test.test_profile):'—'}</dd>
      <dt>Observed model</dt><dd>{test.observed_model??'Not reported'}</dd><dt>Latency</dt><dd>{test.duration_ms!==undefined?test.duration_ms+' ms':'Not reported'}</dd>
      <dt>Estimated USD</dt><dd>{test.estimated_usd??'Not reported'}</dd><dt>Actual USD</dt><dd>{test.cost_usd??'Unknown / not reported'}</dd><dt>Cost / settlement</dt><dd>{test.cost_status??'Not reported'} / {test.settlement??'Not reported'}</dd>
      <dt>Reservation ID</dt><dd className="mono break">{test.reservation_id??'—'}</dd><dt>Provider record ID</dt><dd className="mono break">{test.provider_record_id??'—'}</dd>
    </dl>
    {!!test.models?.length&&<details open><summary>Discovered model IDs ({test.models.length})</summary><ul>{test.models.map(m=><li key={m} className="mono break">{m}</li>)}</ul><p>Use test ID {test.test_id} in the model editor for this exact connection.</p></details>}
  </div>
}
function TestDetail({id}:{id:number}) {
  const q=useRead(['test',id],s=>managed.test(id,s),true,2500)
  const [cancel,setCancel]=useState(false)
  const action=useAction()
  const why=action.busy||action.blocked?'Request pending or requires review.':!ready(q)?reason(q)||'Test state unknown.':!q.data||!running(q.data)?'Test is no longer queued or running.':''
  return <section className="panel stack"><h3>Test {id}</h3><Notice q={q}/>{q.data&&<TestSummary test={q.data}/>}
    <GuardedButton danger why={why} onClick={()=>setCancel(true)}>Cancel test</GuardedButton>
    {cancel&&<Confirm title="Cancel test" disabled={!!why} onClose={()=>setCancel(false)} onConfirm={()=>{
      if(why)return;setCancel(false)
      void action.run(async()=>{const before=await managed.test(id);if(!running(before))return 'Test already reached '+before.status+'. No cancellation sent.';await managed.cancelTest(id);const after=await managed.test(id);return 'Server reports '+after.status+'. Cancellation does not recall a sent request or erase cost.'})
    }}><p>Cancel queued work or fence future dispatch and completion. An already sent request may still incur cost.</p></Confirm>}
    <ActionNotice action={action}/>
  </section>
}
function Consent({mode,disabled,onSubmit}:{mode:TestMode;disabled:boolean;onSubmit:(external:boolean,billable:boolean)=>void}) {
  const [external,setExternal]=useState(false)
  const [billable,setBillable]=useState(false)
  const allowed=mode==='validate'||external
  return <div className="stack">
    {mode!=='validate'&&<label><input type="checkbox" checked={external} disabled={disabled} onChange={e=>{setExternal(e.target.checked);setBillable(false)}}/> I authorize this exact test to send a request to the configured, deployment-approved provider.</label>}
    {mode==='inference'&&<><p>Only backend-generated synthetic fixtures. The server allows one call; a paid estimate must be positive and at most USD 0.10 and fit the account budget. No preflight quote is exposed. Actual cost may differ.</p>
      <label><input type="checkbox" checked={billable} disabled={disabled||!external} onChange={e=>setBillable(e.target.checked)}/> Also authorize a billable inference within the backend budget gate</label><p className="small muted">Without paid approval, a paid test is refused rather than silently charged.</p></>}
    <Button variant="primary" disabled={disabled||!allowed} onClick={()=>{if(disabled||!allowed)return;onSubmit(external,billable);setExternal(false);setBillable(false)}}>{mode==='validate'?'Queue offline validation':mode==='probe'?'Confirm and queue probe':'Confirm and queue inference'}</Button>
  </div>
}
export function TestsPage({initial,onIntentState}:{initial?:TestTarget;onIntentState:(pending:boolean)=>void}) {
  const page=useCursor<number>()
  const history=useRead(['tests',page.cursor],s=>managed.tests(page.cursor,s),true,5000)
  const readiness=useRead(['readiness'],s=>managed.readiness(s),true,15_000)
  const [kind,setKind]=useState<Kind>(initial?.kind??'connections')
  const [resource,setResource]=useState<Ref>(initial?.ref??{id:'',revision:1})
  const [mode,setMode]=useState<TestMode>('validate')
  const [discover,setDiscover]=useState(false)
  const [testProfile,setTestProfile]=useState<Ref>({id:'',revision:1})
  const [selected,setSelected]=useState<number|null>(null)
  const [lookup,setLookup]=useState('')
  const [pending,setPending]=useState<Pending|null>(null)
  const [discard,setDiscard]=useState(false)
  const intentLock=useRef(false)
  const action=useAction()
  const draft=useRead(['exact',kind,resource.id,resource.revision],s=>managed.draft(kind,resource,s),validRef(resource)&&validID(kind,resource.id))
  const current=useRead(['head',kind,resource.id],s=>managed.head(kind,resource.id,s),validID(kind,resource.id),15_000)
  const primary=draft.data?.definition.strategy?.primary_profile
  const chosen=kind==='models'?testProfile:kind==='strategies'?primary:undefined
  const prof=useRead(['exact','profiles',chosen?.id,chosen?.revision],s=>managed.draft('profiles',chosen!,s),mode==='inference'&&!!chosen&&validRef(chosen))
  const profile=kind==='profiles'?draft.data?.definition.profile:prof.data?.definition.profile
  const binding=profile?.binding
  const inferenceWhy=mode!=='inference'?'':kind==='connections'?'Connections support validation and metadata probe only.':
    !binding||!bindings.includes(binding)||(kind!=='profiles'&&!ready(prof))?'Select an exact saved inference profile.':kind==='models'&&!sameRef(profile?.model,resource)?'The profile must point to this exact model revision.':''
  const why=action.busy||action.blocked?'Request pending or requires review.':!ready(history)?reason(history)||'Test API unavailable.':
    !ready(draft)||!ready(current)||!sameRef(current.data,resource)?'Select the current saved resource revision (historical test results may become stale).':
    mode!=='validate'&&(!ready(readiness)||readiness.data?.enabled!==true)?'AI dispatch is disabled or unknown.':inferenceWhy
  function dispatch(intent:Pending) {
    if(intentLock.current||action.busy||action.blocked||!ready(history))return
    intentLock.current=true
    setPending(intent);onIntentState(true)
    void action.run(async()=>{
      const accepted=await managed.enqueue(intent.kind,intent.id,intent.body,intent.key,intent.discover)
      const after=await managed.test(accepted.test_id)
      if(after.resource_type!==intent.kind||after.resource.id!==intent.id||after.resource.revision!==intent.body.expected_revision||after.mode!==intent.body.mode||after.discovery!==intent.discover)throw new Error('test receipt mismatch')
      setSelected(after.test_id);setPending(null);onIntentState(false);page.reset()
      return 'Test '+after.test_id+' accepted; current status '+after.status+'.'
    }).finally(()=>{intentLock.current=false})
  }
  return <div className="stack"><section className="panel stack"><h2>AI testing center</h2><Notice q={history}/><Notice q={readiness}/>
    <p>All tests are durable backend jobs. They never use private collection images. Discovery, static validation and successful inference are separate evidence.</p>
    <fieldset className="stack managed-fieldset" disabled={!!pending||action.busy||action.blocked}>
      <legend>New test intent</legend>
      <Select label="Resource type" value={kind} options={options(kinds)} onChange={e=>{const k=e.target.value as Kind;setKind(k);setResource({id:'',revision:1});setMode('validate');setDiscover(false);setTestProfile({id:'',revision:1})}}/>
      <RefPicker kind={kind} label="Test resource" value={resource} onChange={setResource}/>
      <Select label="Test mode" value={mode} options={[{value:'validate',label:'Validate (offline)'},{value:'probe',label:'Probe (metadata / authentication)'},{value:'inference',label:'Inference (synthetic fixture)',disabled:kind==='connections'}]} onChange={e=>{setMode(e.target.value as TestMode);setDiscover(false)}}/>
      {kind==='connections'&&mode==='probe'&&<label><input type="checkbox" checked={discover} onChange={e=>setDiscover(e.target.checked)}/> Discover model IDs</label>}
      {mode==='inference'&&kind==='models'&&<RefPicker kind="profiles" label="Reviewed inference profile" value={testProfile} onChange={setTestProfile}/>}
      {mode==='inference'&&<p>Fixture: {binding?binding+'-standard-v1':'select a compatible profile'}. Exact profile: {kind==='profiles'?refLabel(resource):chosen?refLabel(chosen):'not selected'}.</p>}
      {why&&<p className="small muted">{why}</p>}
      <Consent key={JSON.stringify([kind,resource,mode,discover,testProfile,binding])} mode={mode} disabled={!!why||!!pending} onSubmit={(external,billable)=>{
        if(why||pending)return
        try {
          const body=testRequest({kind,resource,mode,discover,binding,profile:chosen,external,billable})
          dispatch({kind,id:resource.id,body,key:crypto.randomUUID(),discover})
        } catch { /* No request is sent for an invalid local intent. */ }
      }}/>
    </fieldset>
    {pending&&<div role="alert" className="stack"><p>Test submission has an unresolved receipt. Review test history. If needed, explicitly retry the SAME request with its original idempotency key. Do not create a new paid test for the same unknown outcome.</p>
      <p className="mono break">Idempotency key: {pending.key}</p>
      <GuardedButton why={why||(!ready(history)?'Test history unavailable.':'')} onClick={()=>dispatch(pending)}>Retry original test intent</GuardedButton>
      <Button disabled={action.busy} onClick={()=>setDiscard(true)}>Resolve intent manually</Button>
      {discard&&<Confirm title="Discard local receipt" disabled={action.busy} onClose={()=>setDiscard(false)} onConfirm={()=>{setPending(null);setDiscard(false);onIntentState(false)}}><p>Only discard after checking server test history. This does not cancel a queued test or authorize a repeated charge.</p></Confirm>}
    </div>}
    <ActionNotice action={action}/>
  </section>
  <section className="panel stack"><h3>Test history</h3><Notice q={history}/>
    <div className="form-row"><TextField label="Find test ID" value={lookup} onChange={e=>setLookup(e.target.value)}/><Button disabled={!ready(history)||!Number.isSafeInteger(Number(lookup))||Number(lookup)<=0} onClick={()=>setSelected(Number(lookup))}>Open test</Button></div>
    <div className="table-wrap"><table className="table compact"><thead><tr><th>Test</th><th>Resource revision</th><th>Mode</th><th>Status</th><th>Details</th></tr></thead><tbody>{(history.data?.items??[]).map(t=><tr key={t.test_id}><th scope="row">{t.test_id}</th><td>{refLabel(t.resource)}</td><td>{t.discovery?'discovery':t.mode}</td><td>{t.status}{t.stale?' · stale':''}</td><td><Button onClick={()=>setSelected(t.test_id)}>Open {t.test_id}</Button></td></tr>)}</tbody></table></div>
    {history.isSuccess&&history.data?.items.length===0&&<p>No tests recorded.</p>}<Paging page={page} next={history.data?.next_before} disabled={!ready(history)}/>
  </section>
  {selected!==null&&<TestDetail key={selected} id={selected}/>}
  </div>
}
