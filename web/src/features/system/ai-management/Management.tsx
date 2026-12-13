import { useEffect, useState, type ReactNode } from 'react'
import { Tabs } from '../../../core/ui'
import { useCurrentSession, isAdmin } from '../../../core/auth/session'
import { backendContract, kinds, type Kind, type Ref } from './contract'
import { BindingsPage } from './bindings'
import { Catalog } from './catalog'
import { ConfigurationsPage } from './configurations'
import { RuntimePage, UsagePage } from './runtime'
import { TestsPage, type TestTarget } from './tests-page'
import './management.css'

const tabs=[{id:'overview',label:'Overview'},{id:'connections',label:'Connections'},{id:'models',label:'Models'},{id:'profiles',label:'Profiles'},{id:'strategies',label:'Strategies'},{id:'bindings',label:'Defaults & bindings'},{id:'configurations',label:'Configurations'},{id:'tests',label:'Tests'},{id:'runtime',label:'Runtime'},{id:'usage',label:'Usage'}]
function AdminManagement({overview}:{overview:ReactNode}) {
  const [tab,setTab]=useState('overview')
  const [target,setTarget]=useState<TestTarget|undefined>()
  const [pending,setPending]=useState(false)
  const [published,setPublished]=useState<number[]>([])
  useEffect(()=>{
    if(!pending)return
    const warn=(e:BeforeUnloadEvent)=>{e.preventDefault();e.returnValue=''}
    window.addEventListener('beforeunload',warn)
    return ()=>window.removeEventListener('beforeunload',warn)
  },[pending])
  const test=(kind:Kind,ref:Ref)=>{setTarget({kind,ref});setTab('tests')}
  return <div className="managed-ai stack">
    <p className="small muted">AI configuration · managed contract {backendContract.slice(0,12)}. A disabled or missing management API does not disable the legacy overview, upload or Booru browsing.</p>
    <Tabs label="AI configuration sections" value={tab} tabs={tabs.map(t=>({...t,disabled:pending&&t.id!=='tests'}))} onChange={id=>{if(!pending){setTarget(undefined);setTab(id)}}}>
      {tab==='overview'&&overview}
      {kinds.includes(tab as Kind)&&<Catalog key={tab} kind={tab as Kind} onTest={test}/>}
      {tab==='bindings'&&<BindingsPage/>}
      {tab==='configurations'&&<ConfigurationsPage published={published} onPublished={r=>setPublished(p=>[...new Set([...p,r])])}/>}
      {tab==='tests'&&<TestsPage key={target?target.kind+':'+target.ref.id+'@'+target.ref.revision:'new'} initial={target} onIntentState={setPending}/>}
      {tab==='runtime'&&<RuntimePage/>}
      {tab==='usage'&&<UsagePage/>}
    </Tabs>
    {pending&&<p role="alert">Resolve the test receipt before switching management tabs. Navigating away or signing out loses this in-memory retry key; inspect server history before resubmitting.</p>}
  </div>
}
export function AIManagement({overview}:{overview:ReactNode}) {
  const s=useCurrentSession()
  // Keep this guard even when embedded under the existing admin-only SystemPage.
  return isAdmin(s)?<AdminManagement key={s.principal} overview={overview}/>:<p role="alert">Administrators only. No management request was sent.</p>
}
