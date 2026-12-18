// Browser contract tests. Every /v1 request is intercepted: no live tokens,
// collection data, provider requests, migrations or billable tests.
import { expect, test, type Page } from '@playwright/test'

const empty={revision:0,profiles:[],strategies:[],bindings:[]}
const status={enabled:true,generated_at:'2026-12-13T00:00:00Z',capabilities:[],plans:[{version:'p1-storage-v2',ai:false,available:true,reason:''}],default_plan:'p1-storage-v2',search:{text_query:false,space_id:'',query_profile_id:'',rerank_profile_id:''},budget:[]}
async function mockSession(page:Page,role:'admin'|'client',legacy=false) {
  const mutations:{path:string;body:unknown}[]=[]
  let active=0
  const candidate={...empty,revision:1}
  await page.route('**/v1/**',async route=>{
    const req=route.request(),path=new URL(req.url()).pathname,method=req.method()
    const send=(data:unknown,code=200)=>route.fulfill({status:code,json:data})
    if(path==='/v1/session')return send({principal:'mock-admin',role,auth:'session',csrf_token:'mock-csrf',features:{uploads:false,booru:false,knowledge:false,regions:false,writeback:false,lifecycle:false,media_artifacts:false}})
    if(path==='/v1/system/ai')return send(status)
    if(path.startsWith('/v1/ai/')&&method!=='GET')mutations.push({path,body:req.postDataJSON()})
    if(legacy||!path.startsWith('/v1/ai/')||role!=='admin')return send({error:{code:'not_enabled',message:'Unavailable in fixture'}},503)
    if(method==='GET'){
      if(path==='/v1/ai/connections')return send({items:[]})
      if(path==='/v1/ai/bindings'||path==='/v1/ai/defaults')return send(candidate)
      if(path==='/v1/ai/readiness')return send(status)
      if(path==='/v1/ai/configurations/active')return send({configuration:{...empty,revision:active},draft_revision:1,observations:[{role:'api',instance_id:'mock-api',observed_revision:active,seen_at:'2026-12-13T00:00:00Z',clients:{}}],runtime_verified:false})
      if(path==='/v1/ai/configurations/history')return send({items:active?[{...empty,revision:active},candidate]:[candidate]})
    }
    if(path==='/v1/ai/configurations/validate'&&method==='POST')return send({revision:1,valid:true,execution_profiles:[],runtime_verified:false})
    if(path==='/v1/ai/configurations/activate'&&method==='POST'){active=2;return send({revision:2,source_revision:1,previous_revision:0,action:'activate',runtime_verified:false})}
    return send({error:{code:'not_enabled',message:'Not part of this browser fixture'}},503)
  })
  await page.goto('/system/ai')
  return mutations
}

test('client direct URL cannot mount management UI',async({page})=>{
  let reads=0
  page.on('request',r=>{if(new URL(r.url()).pathname.startsWith('/v1/ai/'))reads++})
  const mutations=await mockSession(page,'client')
  await expect(page.getByText('Administrators only',{exact:true})).toBeVisible()
  expect(reads).toBe(0)
  expect(mutations).toHaveLength(0)
})
test('legacy API leaves management controls disabled at narrow viewport',async({page})=>{
  await page.setViewportSize({width:390,height:844})
  const mutations=await mockSession(page,'admin',true)
  await page.getByRole('tab',{name:'Connections'}).click()
  await expect(page.getByRole('button',{name:'Create draft'})).toBeDisabled()
  await expect(page.getByText(/Operation unavailable on this server/).first()).toBeVisible()
  expect(mutations).toHaveLength(0)
})
test('candidate validation then explicit activation carries exact CAS',async({page})=>{
  const mutations=await mockSession(page,'admin')
  await page.getByRole('tab',{name:'Configurations',exact:true}).click()
  await expect(page.getByRole('button',{name:'Activate candidate',exact:true})).toBeDisabled()
  await page.getByRole('button',{name:'Validate source revision'}).click()
  await expect(page.getByText('Static validation passed · Runtime verified: no')).toBeVisible()
  await page.getByRole('button',{name:'Activate candidate',exact:true}).click()
  const dialog=page.getByRole('dialog',{name:'Activate candidate'})
  await expect(dialog).toBeVisible()
  await dialog.getByRole('button',{name:'Confirm activate candidate'}).click()
  await expect(page.getByText(/activate published new active revision 2/)).toBeVisible()
  expect(mutations.map(x=>x.path)).toEqual(['/v1/ai/configurations/validate','/v1/ai/configurations/activate'])
  expect(mutations[1]?.body).toEqual({source_revision:1,expected_active_revision:0})
})
