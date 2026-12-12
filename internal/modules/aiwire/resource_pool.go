package aiwire

import (
	"context"
	"errors"
	"sync"
	"time"
)

var (
	ErrRuntimeCapacity=errors.New("capacity_exhausted")
	ErrRuntimeClosed=errors.New("runtime_closed")
	ErrRuntimePoolConfig=errors.New("invalid_runtime_pool_config")
)

// ResourcePool is role-local, lazy and bounded. K must identify the exact
// connection revision, credential generation and transport policy. Callers
// still need the shared budget/admission authority for actual requests.
type ResourcePool[K comparable,V any] struct {
	mu sync.Mutex
	entries map[K]*poolEntry[V]
	maxEntries,maxWaiters int
	waiters,closing int
	idleTTL,failureTTL time.Duration
	closed bool
	factory func(context.Context,K)(V,error)
	closeValue func(V)
}

type poolEntry[V any] struct {
	ready chan struct{}
	creating bool
	value V
	err error
	refs int
	idleSince time.Time
}

type ResourceLease[K comparable,V any] struct {
	Value V
	pool *ResourcePool[K,V]
	key K
	entry *poolEntry[V]
	once sync.Once
}

type ResourcePoolStats struct{ Entries,Initializing,InUse,Idle,Waiters,Closing int }

func NewResourcePool[K comparable,V any](maxEntries,maxWaiters int,idleTTL,failureTTL time.Duration,factory func(context.Context,K)(V,error),closeValue func(V))(*ResourcePool[K,V],error){
	if maxEntries<1||maxEntries>256||maxWaiters<0||maxWaiters>1024||idleTTL<=0||failureTTL<=0||factory==nil||closeValue==nil{return nil,ErrRuntimePoolConfig}
	return &ResourcePool[K,V]{entries:make(map[K]*poolEntry[V]),maxEntries:maxEntries,maxWaiters:maxWaiters,idleTTL:idleTTL,failureTTL:failureTTL,factory:factory,closeValue:closeValue},nil
}

func(p *ResourcePool[K,V]) Acquire(ctx context.Context,key K)(*ResourceLease[K,V],error){
	for{
		if err:=ctx.Err();err!=nil{return nil,err}
		p.mu.Lock()
		if p.closed{p.mu.Unlock();return nil,ErrRuntimeClosed}
		now:=time.Now()
		if e:=p.entries[key];e!=nil{
			switch{
			case e.creating:
				if p.waiters>=p.maxWaiters{p.mu.Unlock();return nil,ErrRuntimeCapacity}
				p.waiters++
				done:=e.ready
				p.mu.Unlock()
				select{case <-ctx.Done():case <-done:}
				p.mu.Lock()
				p.waiters--
				err:=e.err
				p.mu.Unlock()
				if ctx.Err()!=nil{return nil,ctx.Err()}
				if err!=nil{return nil,err}
				continue
			case e.err!=nil:
				if now.Sub(e.idleSince)<p.failureTTL{err:=e.err;p.mu.Unlock();return nil,err}
				delete(p.entries,key)
			case e.refs==0&&now.Sub(e.idleSince)>=p.idleTTL:
				p.removeLocked(key,e)
				p.mu.Unlock()
				p.finishClose(e)
				continue
			default:
				e.refs++
				lease:=&ResourceLease[K,V]{Value:e.value,pool:p,key:key,entry:e}
				p.mu.Unlock()
				return lease,nil
			}
		}
		if len(p.entries)+p.closing>=p.maxEntries{
			var victim K
			var oldest *poolEntry[V]
			for k,e:=range p.entries{
				if e.creating||e.refs!=0{continue}
				if oldest==nil||e.idleSince.Before(oldest.idleSince){victim,oldest=k,e}
			}
			if oldest==nil{p.mu.Unlock();return nil,ErrRuntimeCapacity}
			p.removeLocked(victim,oldest)
			p.mu.Unlock()
			p.finishClose(oldest)
			continue
		}
		e:=&poolEntry[V]{ready:make(chan struct{}),creating:true,refs:1}
		p.entries[key]=e
		p.mu.Unlock()
		// Factory is outside the lock; it must honor the caller context.
		value,err:=p.factory(ctx,key)
		p.mu.Lock()
		e.value,e.err,e.creating=value,err,false
		if err!=nil{
			e.refs=0;e.idleSince=time.Now()
			if p.closed{delete(p.entries,key)}
			close(e.ready);p.mu.Unlock()
			return nil,err
		}
		if p.closed||ctx.Err()!=nil{
			e.refs=0;e.idleSince=time.Now()
			closed:=p.closed
			if closed{p.removeLocked(key,e)}
			close(e.ready);p.mu.Unlock()
			if closed{p.finishClose(e);return nil,ErrRuntimeClosed}
			return nil,ctx.Err()
		}
		close(e.ready)
		lease:=&ResourceLease[K,V]{Value:value,pool:p,key:key,entry:e}
		p.mu.Unlock()
		return lease,nil
	}
}

// removeLocked reserves capacity for a resource until its close callback
// returns. Failed initializations have no value to close.
func(p *ResourcePool[K,V]) removeLocked(key K,e *poolEntry[V]){
	delete(p.entries,key)
	if e.err==nil{p.closing++}
}

func(p *ResourcePool[K,V]) finishClose(e *poolEntry[V]){
	if e.err!=nil{return}
	p.closeValue(e.value)
	p.mu.Lock();p.closing--;p.mu.Unlock()
}

func(l *ResourceLease[K,V]) Release(){
	if l==nil{return}
	l.once.Do(func(){
		p,e:=l.pool,l.entry
		p.mu.Lock()
		e.refs--
		remove:=false
		if e.refs==0{
			e.idleSince=time.Now()
			if p.closed{p.removeLocked(l.key,e);remove=true}
		}
		p.mu.Unlock()
		if remove{p.finishClose(e)}
	})
}

// EvictIdle removes only expired, unreferenced entries. A periodic role
// task can call this, but status reads never initialize or probe anything.
func(p *ResourcePool[K,V]) EvictIdle(){
	p.mu.Lock()
	now:=time.Now()
	var victims []*poolEntry[V]
	for k,e:=range p.entries{
		if e.creating||e.refs!=0{continue}
		ttl:=p.idleTTL
		if e.err!=nil{ttl=p.failureTTL}
		if now.Sub(e.idleSince)>=ttl{p.removeLocked(k,e);victims=append(victims,e)}
	}
	p.mu.Unlock()
	for _,e:=range victims{p.finishClose(e)}
}

func(p *ResourcePool[K,V]) Stats()ResourcePoolStats{
	p.mu.Lock();defer p.mu.Unlock()
	s:=ResourcePoolStats{Entries:len(p.entries),Waiters:p.waiters,Closing:p.closing}
	for _,e:=range p.entries{
		switch{case e.creating:s.Initializing++;case e.refs>0:s.InUse++;default:s.Idle++}
	}
	return s
}

// Close is non-destructive to in-flight leases. Initialization and active
// ownership clean up on their normal completion/release paths.
func(p *ResourcePool[K,V]) Close(){
	p.mu.Lock()
	p.closed=true
	var victims []*poolEntry[V]
	for k,e:=range p.entries{
		if !e.creating&&e.refs==0{p.removeLocked(k,e);victims=append(victims,e)}
	}
	p.mu.Unlock()
	for _,e:=range victims{p.finishClose(e)}
}
