import { useState } from 'react'
import { Button, Select, TextField } from '../../../core/ui'
import { bindings, embeddingBindings, validID, validRef, type Binding, type Connection, type Definition, type Kind, type Model, type Prices, type Profile, type Ref, type Strategy } from './contract'
import { options, RefPicker, useRead, ready } from './shared'
import { managed } from './api'

const blankRef = (): Ref => ({id:'',revision:1})
export function emptyDefinition(kind: Kind): Definition {
  switch (kind) {
    case 'connections': return {connection:{dialect:'openai_compatible',target:'custom',base_url:'',auth:'api_key',billing:'estimated',budget_account_id:''}}
    case 'models': return {model:{connection:blankRef(),model_name:'',model_revision:'',bindings:[]}}
    case 'profiles': return {profile:{model:blankRef(),binding:'vision'}}
    case 'strategies': return {strategy:{binding:'vision',primary_profile:blankRef()}}
  }
}
const validInt = (v: number | undefined, min: number, max: number) => typeof v === 'number' && Number.isInteger(v) && v >= min && v <= max
const modelText = /^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$/
const decimal = /^[0-9]{1,5}(\.[0-9]{1,9})?$/
const upstream = /^[a-z0-9][a-z0-9._-]{0,63}(\/[a-z0-9][a-z0-9._-]{0,63}){0,3}$/
export function definitionError(kind: Kind, id: string, d: Definition): string {
  if (!validID(kind,id)) return 'Enter a valid resource ID.'
  if (kind === 'connections') {
    const c = d.connection
    if (!c || !validID('connections', c.budget_account_id) || !c.base_url || c.base_url.length > 1024) return 'Enter the base URL and deployment budget account ID.'
    try {
      const u = new URL(c.base_url)
      if (!['https:','http:'].includes(u.protocol) || u.username || u.password || u.hash || u.search) return 'Use an approved HTTP(S) base URL without credentials, query or fragment.'
    } catch {return 'Enter an absolute approved base URL.'}
    if ((c.target === 'openrouter') !== (c.dialect === 'openrouter') || (c.billing === 'reported' && c.dialect !== 'openrouter')) return 'Dialect, target and billing must be compatible.'
  } else if (kind === 'models') {
    const m = d.model
    if (!m || !validRef(m.connection) || !validID('connections',m.connection.id) || !modelText.test(m.model_name) || !modelText.test(m.model_revision) || !m.bindings.length) return 'Select an exact connection, model ID, upstream revision and declared bindings.'
  } else if (kind === 'profiles') {
    const p = d.profile
    if (!p || !validRef(p.model)) return 'Select an exact model revision.'
    if (embeddingBindings.includes(p.binding) && (!validID('profiles',p.vector_space_id ?? '') || !validInt(p.dimensions,1,16000))) return 'Embedding requires a vector-space ID and dimensions (1–16000).'
    if (p.binding === 'rerank' && !validInt(p.top_n,1,100)) return 'Rerank requires Top N (1–100).'
    if (p.temperature !== undefined && (!Number.isFinite(p.temperature) || p.temperature<0 || p.temperature>2)) return 'Temperature must be between 0 and 2.'
    if (p.max_output_tokens !== undefined && !validInt(p.max_output_tokens,0,32768)) return 'Maximum output tokens must be 0–32768.'
    const routes = p.routing_only ?? []
    if (routes.length>4 || new Set(routes).size!==routes.length || routes.some(v=>!upstream.test(v))) return 'Enter at most four distinct approved upstream names.'
    if (p.prices) {
      const {snapshot,...prices}=p.prices
      const values=Object.values(prices).filter((v): v is string => typeof v === 'string' && v.length > 0)
      if (!snapshot || snapshot.length>128 || !values.length || values.some(v=>!decimal.test(v))) return 'Pricing requires a snapshot and at least one nonnegative USD decimal (up to 9 fractional digits).'
    }
  } else {
    if (!d.strategy || !validRef(d.strategy.primary_profile)) return 'Select an exact primary profile.'
  }
  return ''
}
function ConnectionFields({v,onChange}:{v:Connection;onChange:(v:Connection)=>void}) {
  const patch=(p:Partial<Connection>)=>onChange({...v,...p})
  return <div className="stack">
    <Select label="Provider target" value={v.target} options={options(['openrouter','groq','litellm','ollama','vllm','openai','custom'] as const)} onChange={e=>{
      const target=e.target.value as Connection['target']
      patch({target,dialect:target==='openrouter'?'openrouter':'openai_compatible',billing:target!=='openrouter'&&v.billing==='reported'?'estimated':v.billing})
    }}/>
    <Select label="Dialect" value={v.dialect} disabled options={options(['openrouter','openai_compatible'] as const)}/>
    <TextField label="Approved base URL" value={v.base_url} maxLength={1024} onChange={e=>patch({base_url:e.target.value})} hint="Must match the deployment allowlist exactly. This form performs no provider request."/>
    <Select label="Authentication" value={v.auth} options={options(['api_key','none'] as const)} onChange={e=>patch({auth:e.target.value as Connection['auth']})}/>
    <Select label="Billing" value={v.billing} options={options(v.dialect==='openrouter'?['reported','estimated','free']:['estimated','free'])} onChange={e=>patch({billing:e.target.value as Connection['billing']})}/>
    <TextField label="Budget account ID" value={v.budget_account_id} onChange={e=>patch({budget_account_id:e.target.value})} hint="Provisioned by deployment, not created here."/>
    <p className="small muted">Set or rotate credentials only after saving an exact connection revision. Never put keys in a URL or definition.</p>
  </div>
}
function ModelFields({v,onChange}:{v:Model;onChange:(v:Model)=>void}) {
  const patch=(p:Partial<Model>)=>onChange({...v,...p})
  const [discoveryID,setDiscoveryID]=useState('')
  const [lookup,setLookup]=useState<number|null>(null)
  const discovery=useRead(['discovery',lookup],s=>managed.test(lookup!,s),lookup!==null)
  const match=discovery.data?.discovery===true && discovery.data.status==='passed' && !discovery.data.stale &&
    discovery.data.connection.id===v.connection.id && discovery.data.connection.revision===v.connection.revision
  return <div className="stack">
    <RefPicker kind="connections" label="Connection" value={v.connection} onChange={connection=>patch({connection})}/>
    <TextField label="Provider model ID" value={v.model_name} maxLength={128} onChange={e=>patch({model_name:e.target.value})}/>
    <div className="form-row"><TextField label="Discovery test ID (optional)" value={discoveryID} onChange={e=>setDiscoveryID(e.target.value)}/>
      <Button disabled={!/^[1-9][0-9]*$/.test(discoveryID)||!Number.isSafeInteger(Number(discoveryID))} onClick={()=>setLookup(Number(discoveryID))}>Load discovered models</Button></div>
    {lookup!==null && <><p className="small">{discovery.isError?'Discovery record unavailable.':discovery.isPending?'Loading discovery…':match?'Discovered IDs only; not proof of capability.':'Use a non-stale passed discovery for this exact connection.'}</p>
    {match && <Select label="Discovered model" value="" options={[{value:'',label:'Choose model…'},...(discovery.data?.models??[]).map(m=>({value:m,label:m}))]} disabled={!ready(discovery)} onChange={e=>{if(e.target.value)patch({model_name:e.target.value})}}/>}</>}
    <TextField label="Upstream model revision" value={v.model_revision} maxLength={128} onChange={e=>patch({model_revision:e.target.value})} hint="Use the real revision when known; a declared identifier is not remote verification."/>
    <fieldset className="stack managed-fieldset"><legend>Declared capabilities (not inference evidence)</legend>{bindings.map(b=><label key={b}><input type="checkbox" checked={v.bindings.includes(b)} onChange={e=>patch({bindings:e.target.checked?[...v.bindings,b]:v.bindings.filter(x=>x!==b)})}/> {b}</label>)}</fieldset>
  </div>
}
function PriceFields({v,onChange}:{v:Prices;onChange:(p:Prices)=>void}) {
  return <div className="stack">{(['snapshot','prompt_per_m','completion_per_m','image_per_m','request_usd'] as const).map(k=><TextField key={k} label={k==='snapshot'?'Price snapshot ID':k+' (USD)'} value={v[k]??''} onChange={e=>onChange({...v,[k]:e.target.value})}/>)}</div>
}
function ProfileFields({v,onChange}:{v:Profile;onChange:(v:Profile)=>void}) {
  const patch=(p:Partial<Profile>)=>onChange({...v,...p})
  const emb=embeddingBindings.includes(v.binding)
  const rerank=v.binding==='rerank'
  const model=useRead(['profile-model',v.model.id,v.model.revision],s=>managed.draft('models',v.model,s),validRef(v.model))
  return <div className="stack">
    <RefPicker kind="models" label="Model" value={v.model} onChange={model=>patch({model})}/>
    <Select label="Binding" value={v.binding} options={bindings.map(b=>({value:b,label:b,disabled:ready(model)&&!model.data?.definition.model?.bindings.includes(b)}))} onChange={e=>{
      const binding=e.target.value as Binding
      onChange({model:v.model,binding,routing_only:v.routing_only,prices:v.prices})
    }}/>
    {ready(model)&&!model.data?.definition.model?.bindings.includes(v.binding)&&<p role="alert">This model does not declare the selected binding.</p>}
    {emb && <><TextField label="Vector space ID" value={v.vector_space_id??''} onChange={e=>patch({vector_space_id:e.target.value})}/>
      <TextField label="Dimensions" type="number" min={1} max={16000} value={v.dimensions??''} onChange={e=>patch({dimensions:e.target.value===''?undefined:Number(e.target.value)})}/>
      <p role="note">Use a new compatible space for changed managed execution identities. Matching names or dimensions alone do not establish compatibility. The server enforces membership.</p></>}
    {rerank && <TextField label="Top N" type="number" min={1} max={100} value={v.top_n??''} onChange={e=>patch({top_n:e.target.value===''?undefined:Number(e.target.value)})}/>}
    {!emb&&!rerank && <div className="form-row"><TextField label="Temperature (optional)" type="number" min={0} max={2} step="any" value={v.temperature??''} onChange={e=>patch({temperature:e.target.value===''?undefined:Number(e.target.value)})}/>
      <TextField label="Max output tokens (optional)" type="number" min={0} max={32768} value={v.max_output_tokens??''} onChange={e=>patch({max_output_tokens:e.target.value===''?undefined:Number(e.target.value)})}/></div>}
    <TextField label="Approved upstreams (comma separated)" defaultValue={(v.routing_only??[]).join(', ')} onChange={e=>patch({routing_only:e.target.value.split(',').map(s=>s.trim()).filter(Boolean)})} hint="OpenRouter requires a deployment-approved routing list. No unrestricted fallback."/>
    <label><input type="checkbox" checked={!!v.prices} onChange={e=>patch({prices:e.target.checked?{snapshot:''}:undefined})}/> Configure reviewed prices</label>
    {v.prices&&<PriceFields v={v.prices} onChange={prices=>patch({prices})}/>}
  </div>
}
function StrategyFields({v,onChange}:{v:Strategy;onChange:(v:Strategy)=>void}) {
  return <div className="stack"><Select label="Binding" value={v.binding} options={options(bindings)} onChange={e=>onChange({...v,binding:e.target.value as Binding})}/>
    <RefPicker kind="profiles" label="Primary profile" value={v.primary_profile} onChange={primary_profile=>onChange({...v,primary_profile})}/>
    <p>Fixed primary only. No automatic execution fallback.</p><Button disabled>Configure fallback / failover</Button><p className="small muted">Not supported by the pinned backend.</p></div>
}
export function DefinitionFields({kind,value,onChange}:{kind:Kind;value:Definition;onChange:(v:Definition)=>void}) {
  switch(kind) {
    case 'connections':return value.connection?<ConnectionFields v={value.connection} onChange={connection=>onChange({connection})}/>:null
    case 'models':return value.model?<ModelFields v={value.model} onChange={model=>onChange({model})}/>:null
    case 'profiles':return value.profile?<ProfileFields v={value.profile} onChange={profile=>onChange({profile})}/>:null
    case 'strategies':return value.strategy?<StrategyFields v={value.strategy} onChange={strategy=>onChange({strategy})}/>:null
  }
}
