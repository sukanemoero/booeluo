import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { setCsrfToken } from '../../../core/api/client'
import { managed, managedError } from './api'
import type { Definition, TestRecord, TestRequest } from './contract'

const ref={id:'example',revision:2}
const empty={revision:0,profiles:[],strategies:[],bindings:[]}
const draft={kind:'connections',...ref,updated_at:'2026-12-13T00:00:00Z',definition:{connection:{dialect:'openai_compatible',target:'custom',base_url:'https://example.test/v1',auth:'api_key',billing:'estimated',budget_account_id:'test'}}}
const receipt:TestRecord={test_id:7,actor:'admin',resource_type:'connections',resource:ref,connection:ref,credential_generation:1,mode:'probe',allow_external:true,discovery:true,status:'queued',stale:false,created_at:'2026-12-13T00:00:00Z'}
const mock=vi.fn<(url:string,init?:RequestInit)=>Promise<Response>>()
const json=(data:unknown,status=200)=>new Response(JSON.stringify(data),{status,headers:{'Content-Type':'application/json'}})
beforeEach(()=>{mock.mockReset();vi.stubGlobal('fetch',mock);setCsrfToken('csrf-test')})
afterEach(()=>{vi.unstubAllGlobals();setCsrfToken(null)})
function call(index=0) {
  const args=mock.mock.calls[index]
  if(!args)throw new Error('expected request')
  return {url:args[0],init:args[1],body:args[1]?.body?JSON.parse(String(args[1].body)):undefined}
}
describe('pinned managed API',()=>{
  it('uses a safe cursor GET and accepts an empty collection',async()=>{
    mock.mockResolvedValueOnce(json({items:[],next_after:'z'}))
    expect((await managed.list('connections','example')).items).toEqual([])
    expect(call().url).toBe('/v1/ai/connections?after=example&limit=20')
    expect(call().init?.method).toBe('GET')
  })
  it('rejects unexpected response shape and unsafe ID without a mutation',async()=>{
    mock.mockResolvedValueOnce(json({}))
    await expect(managed.list('profiles')).rejects.toMatchObject({code:'managed_contract_unknown'})
    await expect(managed.draft('connections',{id:'../escape',revision:1})).rejects.toMatchObject({code:'managed_contract_unknown'})
    expect(mock).toHaveBeenCalledTimes(1)
  })
  it('uses exact CAS for revise and removal with CSRF',async()=>{
    mock.mockResolvedValueOnce(json(draft)).mockResolvedValueOnce(new Response(null,{status:204}))
    await managed.revise('connections',ref,draft.definition as Definition)
    expect(call().url).toBe('/v1/ai/connections/example')
    expect(call().body.expected_revision).toBe(2)
    expect(call().init?.method).toBe('PATCH')
    expect(new Headers(call().init?.headers).get('X-CSRF-Token')).toBe('csrf-test')
    await managed.remove('connections',ref)
    expect(call(1).url).toBe('/v1/ai/connections/example?expected_revision=2')
  })
  it('projects credential metadata and never caches or returns a key',async()=>{
    mock.mockResolvedValueOnce(json({connection:ref,generation:1,configured:true,revoked:false,api_key:'not-returned',ciphertext:'not-returned'}))
    const result=await managed.credential(ref)
    expect(result).toEqual({connection:ref,generation:1,configured:true,revoked:false,updated_at:undefined})
    expect(JSON.stringify(result)).not.toContain('not-returned')
  })
  it('sends write-only credentials only to same-origin API with exact generation',async()=>{
    mock.mockResolvedValueOnce(json({connection:ref,generation:2,configured:true,revoked:false,api_key:'ignored'}))
    const result=await managed.setCredential(ref,1,'dummy-test-secret')
    expect(result).toBeUndefined()
    expect(call().url).toBe('/v1/ai/connections/example/credential')
    expect(call().init?.method).toBe('PUT')
    expect(call().body).toEqual({revision:2,expected_generation:1,api_key:'dummy-test-secret'})
    expect(new Headers(call().init?.headers).get('X-CSRF-Token')).toBe('csrf-test')
  })
  it('keeps an identical key and body when explicitly replaying an uncertain test',async()=>{
    mock.mockResolvedValueOnce(json(receipt,202)).mockResolvedValueOnce(json(receipt))
    const body:TestRequest={expected_revision:2,mode:'probe',allow_external:true}
    await managed.enqueue('connections',ref.id,body,'fixed-intent',true)
    await managed.enqueue('connections',ref.id,body,'fixed-intent',true)
    expect(call().url).toBe('/v1/ai/connections/example/discover')
    expect(call(1).body).toEqual(call().body)
    expect(new Headers(call().init?.headers).get('Idempotency-Key')).toBe('fixed-intent')
    expect(new Headers(call(1).init?.headers).get('Idempotency-Key')).toBe('fixed-intent')
  })
  it('posts cancellation without a fabricated request body',async()=>{
    mock.mockResolvedValueOnce(json({...receipt,status:'canceled'}))
    await managed.cancelTest(7)
    expect(call().url).toBe('/v1/ai/tests/7/cancel')
    expect(call().init?.method).toBe('POST')
    expect(call().body).toBeUndefined()
  })
  it('saves empty candidate, defaults, and uses exact active CAS for publish and rollback',async()=>{
    mock.mockResolvedValueOnce(json(empty)).mockResolvedValueOnce(json(empty)).mockResolvedValueOnce(json({revision:3,source_revision:1,previous_revision:2,action:'activate',runtime_verified:false})).mockResolvedValueOnce(json({revision:4,source_revision:2,previous_revision:3,action:'rollback',runtime_verified:false}))
    await managed.saveConfiguration(0,[],[],[])
    expect(call().body).toEqual({expected_revision:0,profiles:[],strategies:[],bindings:[]})
    await managed.saveDefaults(1,[])
    expect(call(1).body).toEqual({expected_revision:1,bindings:[]})
    await managed.publish('activate',1,2)
    await managed.publish('rollback',2,3)
    expect(call(2).body).toEqual({source_revision:1,expected_active_revision:2})
    expect(call(3).url).toBe('/v1/ai/configurations/rollback')
    expect(call(3).body).toEqual({source_revision:2,expected_active_revision:3})
  })
  it('distinguishes conflict, unavailable, and ambiguous result without exposing server message',async()=>{
    mock.mockResolvedValueOnce(json({error:{code:'configuration_conflict',message:'dummy-secret'}},409))
    try {await managed.revise('connections',ref,draft.definition as Definition);throw new Error('unexpected success')}catch(e){expect(managedError(e,true)).toMatch(/conflict/);expect(managedError(e,true)).not.toContain('dummy-secret')}
    mock.mockResolvedValueOnce(json({error:{code:'not_enabled',message:'disabled'}},503))
    await expect(managed.list('connections')).rejects.toMatchObject({code:'not_enabled'})
    mock.mockRejectedValueOnce(new TypeError('offline'))
    try {await managed.publish('activate',1,0);throw new Error('unexpected success')}catch(e){expect(managedError(e,true)).toMatch(/unknown/)}
  })
})
