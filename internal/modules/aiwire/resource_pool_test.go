package aiwire

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestResourcePoolLeaseBounds(t *testing.T){
	var created,closed atomic.Int32
	p,err:=NewResourcePool[string,int](1,4,time.Minute,time.Second,func(context.Context,string)(int,error){return int(created.Add(1)),nil},func(int){closed.Add(1)})
	if err!=nil{t.Fatal(err)}
	ctx:=context.Background()
	a,err:=p.Acquire(ctx,"one");if err!=nil{t.Fatal(err)}
	b,err:=p.Acquire(ctx,"one");if err!=nil||b.Value!=a.Value{t.Fatal("same key was not reused")}
	if _,err:=p.Acquire(ctx,"two");!errors.Is(err,ErrRuntimeCapacity){t.Fatalf("pool bound: %v",err)}
	a.Release();a.Release()
	if _,err:=p.Acquire(ctx,"two");!errors.Is(err,ErrRuntimeCapacity){t.Fatal("active lease evicted")}
	b.Release()
	c,err:=p.Acquire(ctx,"two");if err!=nil{t.Fatal(err)}
	if created.Load()!=2||closed.Load()!=1{t.Fatal("eviction count")}
	p.Close()
	if closed.Load()!=1{t.Fatal("in-flight resource closed")}
	c.Release()
	if closed.Load()!=2{t.Fatal("close did not drain")}
	if _,err:=p.Acquire(ctx,"one");!errors.Is(err,ErrRuntimeClosed){t.Fatal("closed pool accepted lease")}
}

func TestResourcePoolSingleInitialization(t *testing.T){
	var calls atomic.Int32
	started,finish:=make(chan struct{}),make(chan struct{})
	p,err:=NewResourcePool[string,int](1,2,time.Minute,time.Second,func(ctx context.Context,key string)(int,error){
		calls.Add(1);close(started)
		select{case <-ctx.Done():return 0,ctx.Err();case <-finish:return 1,nil}
	},func(int){})
	if err!=nil{t.Fatal(err)}
	defer p.Close()
	ctx,cancel:=context.WithTimeout(context.Background(),time.Second)
	defer cancel()
	results:=make(chan error,2)
	get:=func(){l,err:=p.Acquire(ctx,"same");if l!=nil{l.Release()};results<-err}
	go get();<-started;go get();close(finish)
	for i:=0;i<2;i++{if err:=<-results;err!=nil{t.Fatal(err)}}
	if calls.Load()!=1{t.Fatalf("initializations=%d",calls.Load())}
}
