import { describe, expect, it } from 'vitest'
import { validID, validRef } from './contract'
import { configurationError, emptyConfiguration, removeMember, requiredRoles, setBinding } from './config-model'
import { testRequest, type TestIntent } from './test-model'
import { definitionError, emptyDefinition } from './forms'

const ref={id:'profile-one',revision:2}
const strategy={id:'strategy-one',revision:4}
describe('managed AI control-plane models',()=>{
  it('requires exact safe revisions and stricter connection IDs',()=>{
    expect(validID('connections','my.provider')).toBe(false)
    expect(validID('profiles','my.provider')).toBe(true)
    expect(validRef({id:'../x',revision:1})).toBe(false)
    expect(validRef({id:'ok',revision:0})).toBe(false)
    expect(validRef({id:'ok',revision:Number.MAX_SAFE_INTEGER+1})).toBe(false)
    expect(validRef(ref)).toBe(true)
  })
  it('accepts empty registry; validates exact members and priorities',()=>{
    const empty=emptyConfiguration()
    expect(configurationError(empty)).toBe('')
    const cfg={...empty,profiles:[{profile:ref,priority:100}]}
    expect(configurationError(cfg)).toBe('')
    expect(configurationError({...cfg,profiles:[...cfg.profiles,{profile:{...ref,revision:3},priority:2}]})).toMatch(/one exact/)
    expect(configurationError({...cfg,profiles:[{profile:ref,priority:-1}]})).toMatch(/Priority/)
    expect(configurationError({...empty,bindings:[{capability:'vision',default_profile:ref,auto_first_eligible:false}]})).toMatch(/included/)
  })
  it('never leaves a default pinned to a removed profile',()=>{
    const cfg={...emptyConfiguration(),profiles:[{profile:ref,priority:0}],strategies:[strategy],
      bindings:setBinding([], {capability:'vision',default_profile:ref,auto_first_eligible:false})}
    const next=removeMember(cfg,'profiles',ref)
    expect(next.profiles).toEqual([])
    expect(next.bindings[0]?.default_profile).toBeUndefined()
    expect(next.strategies).toEqual([strategy])
    expect(cfg.profiles).toHaveLength(1)
  })
  it('matches publication role prerequisites without claiming provider readiness',()=>{
    expect(requiredRoles([])).toEqual(['api'])
    expect(requiredRoles(['rerank'])).toEqual(['api'])
    expect(requiredRoles(['vision','region_embedding'])).toEqual(['api','worker-vision','worker-embedding'])
  })
  it('constructs only the supported offline test body',()=>{
    const i:TestIntent={kind:'connections',resource:{id:'demo',revision:1},mode:'validate',discover:false,external:false,billable:false}
    expect(testRequest(i)).toEqual({expected_revision:1,mode:'validate',allow_external:false})
    expect(()=>testRequest({...i,mode:'probe'})).toThrow(/consent/)
    expect(()=>testRequest({...i,mode:'inference',external:true,binding:'vision'})).toThrow()
    expect(testRequest({...i,mode:'probe',external:true,discover:true})).toEqual({expected_revision:1,mode:'probe',allow_external:true})
  })
  it('requires exact inference profile, fixture and explicit billing opt-in',()=>{
    const intent:TestIntent={kind:'models',resource:{id:'model-one',revision:5},mode:'inference',discover:false,external:true,billable:false,binding:'embedding'}
    expect(()=>testRequest(intent)).toThrow(/profile/)
    expect(testRequest({...intent,profile:ref})).toEqual({expected_revision:5,mode:'inference',allow_external:true,fixture_id:'embedding-standard-v1',allow_billable:false,test_profile:ref})
    expect(testRequest({...intent,profile:ref,billable:true}).allow_billable).toBe(true)
  })
  it('rejects URL credentials and mismatched provider billing before a save',()=>{
    const definition=emptyDefinition('connections')
    const conn=definition.connection!
    expect(definitionError('connections','demo',{connection:{...conn,base_url:'https://user:secret@example.test/v1',budget_account_id:'demo'}})).toMatch(/without credentials/)
    expect(definitionError('connections','demo',{connection:{...conn,base_url:'https://example.test/v1',budget_account_id:'demo',billing:'reported'}})).toMatch(/compatible/)
    expect(definitionError('connections','demo',{connection:{...conn,base_url:'https://example.test/v1',budget_account_id:'demo'}})).toBe('')
  })
  it('requires dimensions for embeddings and top-N for rerank',()=>{
    expect(definitionError('profiles','demo',{profile:{model:ref,binding:'embedding'}})).toMatch(/dimensions/)
    expect(definitionError('profiles','demo',{profile:{model:ref,binding:'rerank',top_n:101}})).toMatch(/Top N/)
    expect(definitionError('profiles','demo',{profile:{model:ref,binding:'embedding',vector_space_id:'space-one',dimensions:1536}})).toBe('')
  })
})
