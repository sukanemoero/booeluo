import { Link } from 'react-router'
import { StatusBadge } from '../../../core/ui'
import { blockedCodeInfo, budgetTone } from '../../../core/ai/status'
import { managed } from './api'
import { Notice, Paging, ready, useCursor, useRead } from './shared'
import type { Observation } from './contract'

function RoleTable({observations,active}:{observations:Observation[];active:number}) {
  return <div className="table-wrap"><table className="table compact"><thead><tr><th>Role</th><th>Instance</th><th>Observed release</th><th>Seen</th><th>Reported client counters</th></tr></thead><tbody>
    {observations.map((r,i)=><tr key={r.instance_id??i}><th scope="row">{r.role??'Not reported'}</th><td className="mono break">{r.instance_id??'—'}</td>
      <td>{r.observed_revision??'Not reported'} {r.observed_revision===active?' · matches active':' · differs from active'}</td><td>{r.seen_at??'—'}</td>
      <td>{Object.entries(r.clients??{}).length?<dl className="kv">{Object.entries(r.clients??{}).map(([name,value])=><div className="managed-counter" key={name}><dt>{name}</dt><dd>{value}</dd></div>)}</dl>:'No counters reported'}</td></tr>)}
    {!observations.length&&<tr><td colSpan={5}>No current role observations reported.</td></tr>}
  </tbody></table></div>
}
export function RuntimePage() {
  const readiness=useRead(['readiness'],s=>managed.readiness(s),true,10000)
  const runtime=useRead(['runtime'],s=>managed.active(s,true),true,10000)
  const clients=useRead(['clients'],s=>managed.clients(s),true,10000)
  const d=readiness.data
  const active=runtime.data?.configuration.revision
  return <div className="stack">
    <section className="panel stack"><h2>Managed runtime readiness</h2><Notice q={readiness}/><Notice q={runtime}/>
      <dl className="kv"><dt>Global AI</dt><dd>{d?d.enabled?'Enabled':'Disabled':'Unknown'}</dd><dt>Managed API</dt><dd>{ready(runtime)?'Responding':runtime.isError?'Unavailable':'Checking'}</dd><dt>Active release</dt><dd>{active===undefined?'Unknown':active||'None (empty registry)'}</dd><dt>Candidate revision</dt><dd>{runtime.data?.draft_revision??'Unknown'}</dd><dt>Runtime verified</dt><dd>{runtime.data?runtime.data.runtime_verified?'Reported verified by server':'Not verified':'Unknown'}</dd></dl>
      <p>Readiness is local configuration, credential, budget and worker evidence. It does not send a model request or verify inference. The deployment kill switch, endpoint allowlist, master key and budget policies are not writable here.</p>
      {d&&<div className="table-wrap"><table className="table compact"><thead><tr><th>Capability</th><th>Configured</th><th>State</th><th>Profile / model</th><th>Blocked reason</th></tr></thead><tbody>
        {d.capabilities.map(c=>{const b=blockedCodeInfo(c.ready?'':c.blocked_code||'unknown');return <tr key={c.capability}><th scope="row">{c.capability}</th><td>{c.configured?'Yes':'No'}</td><td><StatusBadge tone={b.tone} label={b.label}/></td><td className="break">{c.profile_id||'—'}<br/>{c.model||'—'} · {c.connection||'—'}</td><td>{c.blocked_reason||c.blocked_code||'—'}</td></tr>})}
      </tbody></table></div>}
    </section>
    <section className="panel stack"><h3>Role observations</h3><Notice q={runtime}/>{runtime.data&&<RoleTable observations={runtime.data.observations} active={runtime.data.configuration.revision}/>}
      <p className="small muted">API, worker-vision and worker-embedding report their observed release when ready. No fresh observation is not proof of provider failure. See <Link to="/system">System health</Link> for heartbeats.</p>
    </section>
    <section className="panel stack"><h3>Client pool counters</h3><Notice q={clients}/>
      {clients.data&&<><p>Observed active revision {clients.data.active_revision}. Only aggregate counters returned by the server are shown.</p><RoleTable observations={clients.data.items} active={clients.data.active_revision}/></>}
      <p className="small muted">Per-client endpoint/cache details and manual eviction are not supported by this contract.</p>
    </section>
  </div>
}
export function UsagePage() {
  const page=useCursor<string>()
  const q=useRead(['usage',page.cursor],s=>managed.usage(page.cursor,s),true,15000)
  return <section className="panel stack"><h2>Managed AI usage and budgets</h2><Notice q={q}/>
    <p>Native account ledger, in USD as reported. Unknown settlements are not free. Deployment owns account creation and caps; use <Link to="/processing/usage">Processing usage</Link> for request history and existing usage views.</p>
    <div className="table-wrap"><table className="table compact"><thead><tr><th>Account</th><th>Availability</th><th>Cap</th><th>Settled</th><th>Reserved</th><th>Unresolved</th><th>Remaining</th><th>Attempts</th><th>Open / unknown</th><th>Reason</th></tr></thead><tbody>
      {(q.data?.items??[]).map(a=><tr key={a.account}><th scope="row">{a.account}</th><td><StatusBadge tone={budgetTone(a)} label={a.available?'Available':'Blocked'}/></td>
        <td className="num">{a.cap_usd}</td><td className="num">{a.settled_usd}</td><td className="num">{a.reserved_usd}</td><td className="num">{a.unresolved_usd}</td><td className="num">{a.remaining_usd}</td>
        <td>{a.attempts} / {a.max_attempts}</td><td>{a.open_reservations} / {a.unknown_reservations}</td><td>{a.blocked_reason||'—'}</td></tr>)}
    </tbody></table></div>{q.isSuccess&&!q.data?.items.length&&<p>No budget accounts reported.</p>}<Paging page={page} next={q.data?.next_after} disabled={!ready(q)}/>
  </section>
}
