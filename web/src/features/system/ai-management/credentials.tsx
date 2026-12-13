import { useState } from 'react'
import { Button } from '../../../core/ui'
import { managed } from './api'
import { ActionNotice, Confirm, GuardedButton, Notice, ready, reason, useAction, useRead } from './shared'
import { refLabel, type Draft } from './contract'

export function Credentials({draft, current}: {draft: Draft; current: boolean}) {
  const q=useRead(['credential',draft.id,draft.revision],s=>managed.credential(draft,s),true,20_000)
  const action=useAction()
  const [revoke,setRevoke]=useState(false)
  const [confirm,setConfirm]=useState(false)
  const [present,setPresent]=useState(false)
  const data=q.data
  const why=action.busy?'Request in progress.':action.blocked?'Review the result before proceeding.':!current?'Select the current connection revision.':!ready(q)?reason(q)||'Credential contract unknown.':''
  const setWhy=why || (draft.definition.connection?.auth!=='api_key'?'This connection does not use API keys.':'')
  return <section className="panel stack"><h3>Write-only credential — {refLabel(draft)}</h3>
    <Notice q={q}/>
    {data&&<p role="status">{data.revoked?'Revoked':data.configured?'Configured':'Not configured'} · generation {data.generation}</p>}
    <form autoComplete="off" className="stack" onSubmit={e=>{
      e.preventDefault()
      if(setWhy||!data||!confirm)return
      const input=e.currentTarget.elements.namedItem('credential')
      if(!(input instanceof HTMLInputElement)||!input.value||input.value.length>4096)return
      const secret=input.value
      input.value=''
      setPresent(false)
      setConfirm(false)
      void action.run(async()=>{
        await managed.setCredential(draft,data.generation,secret)
        const after=await managed.credential(draft)
        return 'Credential metadata read back: '+(after.configured&&!after.revoked?'configured':'not configured')+', generation '+after.generation+'.'
      })
    }}>
      <label>New API key <input className="input" type="password" name="credential" autoComplete="new-password" spellCheck={false} maxLength={4096} disabled={!!setWhy} onChange={e=>{setPresent(!!e.target.value);setConfirm(false)}}/></label>
      <label><input type="checkbox" checked={confirm} disabled={!!setWhy||!present} onChange={e=>setConfirm(e.target.checked)}/> Confirm write-only set / rotation for this revision and generation</label>
      <Button type="submit" disabled={!!setWhy||!present||!confirm}>{data?.configured?'Rotate credential':'Set credential'}</Button>
      {setWhy&&<p className="small muted">{setWhy}</p>}
    </form>
    <GuardedButton danger why={why||(!data?.configured||data.revoked?'No active credential to revoke.':'')} onClick={()=>setRevoke(true)}>Revoke credential</GuardedButton>
    {revoke&&<Confirm title="Revoke credential" disabled={!!why||!data?.configured||data.revoked} onClose={()=>setRevoke(false)} onConfirm={()=>{
      if(why||!data?.configured||data.revoked)return
      setRevoke(false)
      void action.run(async()=>{await managed.revokeCredential(draft,data.generation);const after=await managed.credential(draft);return 'Credential readback: '+(after.revoked?'revoked':'not revoked')+', generation '+after.generation+'.'})
    }}><p>This can block jobs pinned to the same connection revision. It cannot recall an already dispatched request.</p></Confirm>}
    <ActionNotice action={action}/>
    <p className="small muted">Keys are never read back, cached or exported. The master key and endpoint policy are deployment-owned.</p>
  </section>
}
