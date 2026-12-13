// Adaptive request contract exists in dev and the pinned backend OpenAPI.
// No new profile-selection parameters; the server chooses served targets.
import { useState } from 'react'
import { useSearchParams } from 'react-router'
import { Button, ErrorState, Select, TextField } from '../../core/ui'
import { useAiStatus } from '../../core/ai/useAiStatus'
import { useCatalog, useCandidateSet, useSearch } from './api'
import { ResultSet } from './ResultSet'

const intents=['auto','general','appearance','mood','visual','relationship','comprehensive','tags','structured'] as const
type Intent=typeof intents[number]
const dimensions=['appearance','clothing','actions','expression','objects'] as const
const split=(s:string)=>s.split(',').map(x=>x.trim()).filter(Boolean)
export function AdaptiveSearch() {
  const cat=useCatalog()
  const ai=useAiStatus()
  const search=useSearch()
  const [intent,setIntent]=useState<Intent>('auto')
  const [text,setText]=useState('')
  const [tags,setTags]=useState('')
  const [dimension,setDimension]=useState<typeof dimensions[number]>('appearance')
  const [feature,setFeature]=useState('')
  const [count,setCount]=useState(20)
  const [consent,setConsent]=useState(false)
  const [params,setParams]=useSearchParams()
  const results=useCandidateSet(params.get('set')??'')
  const [rerank,setRerank]=useState('')
  const [required,setRequired]=useState(false)
  const local=intent==='tags'||intent==='structured'
  const requiredTags=split(tags)
  const why=!cat.isSuccess||cat.isStale?'Server search catalog unavailable or stale.':!local&&(!ai.isSuccess||ai.isStale||!ai.data.enabled||!cat.data.spaces.some(s=>s.members.some(m=>(m.role==='query'||m.role==='both')&&m.input_scopes.includes('text'))))?'AI text queries are not currently reported ready.':
    !Number.isInteger(count)||count<1||count>100?'Choose 1–100 results.':requiredTags.length>8||requiredTags.some(t=>t.length>128)?'At most eight required tags, each at most 128 characters.':
    intent==='tags'&&!requiredTags.length?'Enter required tags.':intent==='structured'&&!feature.trim()?'Enter a required subject feature.':!local&&(!text.trim()||text.length>2048)?'Enter query text (up to 2048 characters).':!local&&!!rerank&&!cat.data.rerank_profiles.some(p=>p.id===rerank)?'Rerank profile is not in the current catalog.':!local&&!consent?'Confirm provider processing of this query.':''
  const submit=()=>{
    if(why||search.isPending)return
    setConsent(false)
    const adaptive={intent,...(requiredTags.length?{required_tags:requiredTags}:{}),...(intent==='structured'?{subject:{features:[{dimension,tag:feature.trim()}]}}:{})}
    search.mutate({path:'/v1/search/text',body:{...(local?{}:{text:text.trim()}),top_k:count,adaptive,...(!local&&rerank?{rerank:{strategy:'text_query',profile_id:rerank,required}}:{})}}, {onSuccess:r=>{if(r.candidate_set?.id){const next=new URLSearchParams(params);next.set('mode','adaptive');next.set('set',r.candidate_set.id);setParams(next)}}})
  }
  return <div className="cols-2"><form className="panel stack" aria-label="Adaptive search" onSubmit={e=>{e.preventDefault();submit()}}>
    <h2>Adaptive search</h2><p>Server-selected compatible representation roles. Local tag and structured intent do not embed a query. No browser-side provider request.</p>
    <Select label="Adaptive intent" value={intent} options={intents.map(value=>({value,label:value}))} onChange={e=>{setIntent(e.target.value as Intent);setConsent(false);setRerank('');setRequired(false)}}/>
    {!local&&<TextField label="Adaptive query" value={text} maxLength={2048} onChange={e=>{setText(e.target.value);setConsent(false)}}/>}
    <TextField label="Required tags (comma separated)" value={tags} onChange={e=>{setTags(e.target.value);setConsent(false)}}/>
    {intent==='structured'&&<><Select label="Subject feature dimension" value={dimension} options={dimensions.map(value=>({value,label:value}))} onChange={e=>setDimension(e.target.value as typeof dimension)}/>
      <TextField label="Required subject feature" value={feature} maxLength={128} onChange={e=>setFeature(e.target.value)}/></>}
    <TextField label="Adaptive result count" type="number" min={1} max={100} value={count} onChange={e=>{setCount(Number(e.target.value));setConsent(false)}}/>
    {!local&&<><Select label="Adaptive rerank profile" value={rerank} options={[{value:'',label:'No rerank'},...(cat.data?.rerank_profiles??[]).map(p=>({value:p.id,label:p.id}))]} onChange={e=>{setRerank(e.target.value);setConsent(false)}}/>{rerank&&<label><input type="checkbox" checked={required} onChange={e=>{setRequired(e.target.checked);setConsent(false)}}/> Required rerank (fail instead of degrading)</label>}</>}
    {!local&&<label><input type="checkbox" checked={consent} onChange={e=>setConsent(e.target.checked)}/> Authorize processing this query by the configured provider under server policy</label>}
    <p className="small muted">Fusion uses the backend’s default strategy. Scores are ranking evidence, not probabilities. Advanced calibrated weighting requires separate evaluated calibration inputs and is not exposed here.</p>
    {why&&<p role="status">{why}</p>}<Button type="submit" variant="primary" disabled={!!why||search.isPending}>{search.isPending?'Searching…':'Run adaptive search'}</Button>
    {search.isError&&<ErrorState error={search.error}/>}
  </form><div className="stack">{results.isError?<ErrorState error={results.error}/>:results.data?<ResultSet set={results.data}/>:<p>No adaptive result selected.</p>}</div></div>
}
