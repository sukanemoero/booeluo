import { bindings, validID, validRef, type Binding, type Kind, type Ref, type TestMode, type TestRequest } from './contract'

export interface TestIntent {
  kind: Kind; resource: Ref; mode: TestMode; discover: boolean; binding?: Binding; profile?: Ref; external: boolean; billable: boolean
}
export function testRequest(i: TestIntent): TestRequest {
  if(!validID(i.kind,i.resource.id)||!validRef(i.resource))throw new Error('invalid resource')
  if(i.mode!=='validate'&&!i.external)throw new Error('external consent required')
  if(i.discover&&(i.kind!=='connections'||i.mode!=='probe'))throw new Error('invalid discovery')
  const request:TestRequest={expected_revision:i.resource.revision,mode:i.mode,allow_external:i.mode!=='validate'}
  if(i.mode==='inference') {
    if(i.kind==='connections'||!i.binding||!bindings.includes(i.binding))throw new Error('inference binding required')
    request.fixture_id=i.binding+'-standard-v1'
    request.allow_billable=i.billable
    if(i.kind==='models') {
      if(!i.profile||!validRef(i.profile))throw new Error('exact test profile required')
      request.test_profile={id:i.profile.id,revision:i.profile.revision}
    }
  }
  return request
}
