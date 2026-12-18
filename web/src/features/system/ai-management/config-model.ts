import { bindings, sameRef, validRef, type Binding, type Configuration, type ConfigurationBinding, type Ref } from './contract'

export const emptyConfiguration = (): Configuration => ({revision:0, profiles:[], strategies:[], bindings:[]})
export const content = (c: Configuration) => ({profiles:c.profiles,strategies:c.strategies,bindings:c.bindings})
export const memberKey = (ref: Ref) => ref.id+'@'+ref.revision
export function setBinding(current: ConfigurationBinding[], value: ConfigurationBinding): ConfigurationBinding[] {
  return [...current.filter(b=>b.capability!==value.capability),value].sort((a,b)=>bindings.indexOf(a.capability)-bindings.indexOf(b.capability))
}
export function removeMember(c: Configuration, kind: 'profiles'|'strategies', ref: Ref): Configuration {
  return {...c, profiles:kind==='profiles'?c.profiles.filter(p=>!sameRef(p.profile,ref)):c.profiles,
    strategies:kind==='strategies'?c.strategies.filter(s=>!sameRef(s,ref)):c.strategies,
    bindings:c.bindings.map(b=>({...b,
      default_profile:kind==='profiles'&&sameRef(b.default_profile,ref)?undefined:b.default_profile,
      default_strategy:kind==='strategies'&&sameRef(b.default_strategy,ref)?undefined:b.default_strategy}))}
}
export function configurationError(c: Configuration): string {
  if(c.profiles.length>128||c.strategies.length>128||c.bindings.length>11)return 'Configuration exceeds server limits.'
  const ps=c.profiles.map(p=>p.profile), st=c.strategies
  if(ps.some(p=>!validRef(p))||st.some(p=>!validRef(p))||new Set(ps.map(p=>p.id)).size!==ps.length||new Set(st.map(s=>s.id)).size!==st.length)return 'Each logical resource must have one exact included revision.'
  if(c.profiles.some(p=>!Number.isInteger(p.priority)||p.priority<0||p.priority>1000000))return 'Priority must be an integer from 0 to 1000000.'
  if(new Set(c.bindings.map(b=>b.capability)).size!==c.bindings.length)return 'Duplicate capability binding.'
  for(const b of c.bindings) {
    if(b.default_profile&&b.default_strategy)return 'Choose either a profile or a strategy for '+b.capability+'.'
    if(b.default_profile&&!ps.some(p=>sameRef(p,b.default_profile)))return 'Default profile must be included for '+b.capability+'.'
    if(b.default_strategy&&!st.some(s=>sameRef(s,b.default_strategy)))return 'Default strategy must be included for '+b.capability+'.'
  }
  return ''
}
export function requiredRoles(all: Binding[]): string[] {
  const roles=['api']
  if(all.some(b=>['vision','content_rating','regions','compare'].includes(b)))roles.push('worker-vision')
  if(all.some(b=>['embedding','semantic','affective','subject','region_embedding','enriched'].includes(b)))roles.push('worker-embedding')
  return roles
}
