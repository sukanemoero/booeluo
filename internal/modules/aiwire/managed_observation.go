package aiwire

import (
    "context"
    "time"
)

// Observe returns a lifecycle task. Only successfully wired managed roles
// register; the separate readiness heartbeat remains the availability gate.
func(r *ManagedRuntime) Observe(role,id string)func(context.Context)error{
    return func(ctx context.Context)error{
        ticker:=time.NewTicker(5*time.Second);defer ticker.Stop()
        for{
            s:=r.Stats()
            call,cancel:=context.WithTimeout(ctx,3*time.Second)
            _=r.store.ObserveRole(call,role,id,map[string]int{"entries":s.Entries,"initializing":s.Initializing,"in_use":s.InUse,"idle":s.Idle,"waiters":s.Waiters,"closing":s.Closing})
            cancel()
            select{case <-ctx.Done():return nil;case <-ticker.C:}
        }
    }
}
