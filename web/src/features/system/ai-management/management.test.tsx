import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AIManagement } from './Management'
import { Credentials } from './credentials'
import type { Draft } from './contract'

const auth=vi.hoisted(()=>({role:'admin'}))
vi.mock('../../../core/auth/session',()=>({useCurrentSession:()=>({principal:'test',role:auth.role}),isAdmin:(s:{role:string})=>s.role==='admin'}))
const mock=vi.fn<(url:string,init?:RequestInit)=>Promise<Response>>()
const json=(v:unknown,status=200)=>new Response(JSON.stringify(v),{status,headers:{'Content-Type':'application/json'}})
const ref={id:'demo',revision:1}
const draft:Draft={...ref,kind:'connections',updated_at:'2026-12-13T00:00:00Z',definition:{connection:{dialect:'openai_compatible',target:'custom',base_url:'https://example.test/v1',auth:'api_key',billing:'estimated',budget_account_id:'demo'}}}
let client:QueryClient
beforeEach(()=>{
  auth.role='admin';mock.mockReset();vi.stubGlobal('fetch',mock)
  client=new QueryClient({defaultOptions:{queries:{retry:false,gcTime:0},mutations:{retry:false}}})
})
afterEach(()=>{cleanup();client.clear();vi.unstubAllGlobals()})
const writes=()=>mock.mock.calls.filter(([,init])=>init?.method&&init.method!=='GET')
describe('AI management UI safety',()=>{
  it('does not mount or read management resources for a client session',()=>{
    auth.role='client'
    render(<QueryClientProvider client={client}><AIManagement overview={<p>Overview</p>}/></QueryClientProvider>)
    expect(screen.getByText(/Administrators only/)).toBeTruthy()
    expect(mock).not.toHaveBeenCalled()
  })
  it('keeps the create control disabled on an older backend and sends no mutation',async()=>{
    mock.mockResolvedValue(json({error:{code:'not_enabled',message:'disabled'}},503))
    render(<QueryClientProvider client={client}><AIManagement overview={<p>Legacy overview</p>}/></QueryClientProvider>)
    expect(screen.getByText('Legacy overview')).toBeTruthy()
    fireEvent.click(screen.getByRole('tab',{name:'Connections'}))
    expect((await screen.findAllByText(/Operation unavailable on this server/)).length).toBeGreaterThan(0)
    const button=screen.getByRole('button',{name:'Create draft'}) as HTMLButtonElement
    expect(button.disabled).toBe(true)
    fireEvent.click(button)
    expect(writes()).toHaveLength(0)
  })
  it('shows empty registry as a normal state and opens a real editor',async()=>{
    mock.mockImplementation(async()=>json({items:[]}))
    render(<QueryClientProvider client={client}><AIManagement overview={<p>Overview</p>}/></QueryClientProvider>)
    fireEvent.click(screen.getByRole('tab',{name:'Connections'}))
    await screen.findByText('No matching saved drafts on this page.')
    const button=screen.getByRole('button',{name:'Create draft'}) as HTMLButtonElement
    await waitFor(()=>expect(button.disabled).toBe(false))
    fireEvent.click(button)
    expect(screen.getByLabelText('Approved base URL')).toBeTruthy()
    expect((screen.getByRole('button',{name:'Save draft'}) as HTMLButtonElement).disabled).toBe(true)
    expect(writes()).toHaveLength(0)
  })
  it('clears the credential input and never stores the submitted key in query or mutation cache',async()=>{
    let generation=0
    mock.mockImplementation(async(_url,init)=>{
      if(init?.method==='PUT'){generation++;return json({connection:ref,generation,configured:true,revoked:false})}
      return json({connection:ref,generation,configured:generation>0,revoked:false})
    })
    render(<QueryClientProvider client={client}><Credentials draft={draft} current/></QueryClientProvider>)
    await screen.findByText(/Not configured · generation 0/)
    const secret=screen.getByLabelText('New API key') as HTMLInputElement
    fireEvent.change(secret,{target:{value:'test-only-password'}})
    fireEvent.click(screen.getByLabelText(/Confirm write-only set/))
    fireEvent.click(screen.getByRole('button',{name:'Set credential'}))
    await screen.findByText(/Credential metadata read back: configured/)
    expect(secret.value).toBe('')
    expect(writes()).toHaveLength(1)
    expect(JSON.stringify(client.getQueryCache().getAll().map(q=>q.state.data))).not.toContain('test-only-password')
    expect(client.getMutationCache().getAll()).toHaveLength(0)
    expect(document.body.textContent).not.toContain('test-only-password')
  })
})
