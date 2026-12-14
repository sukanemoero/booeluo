package budget

import (
	"context"
	"math/big"
	"sync/atomic"
)

type dispatchPermitKey struct{}

type dispatchPermit struct {
	account, connection, profile, model string
	free bool
	reserved string
	available atomic.Bool
}

// withDispatchPermit is called only after a native ledger reservation and
// durable provider request recording have both succeeded. The call's
// context carries a single-use permit, never a credential or payload.
func withDispatchPermit(ctx context.Context, g *Gate, r RequestRecord, st Settlement) (context.Context, func()) {
	native, ok := g.ledger.(interface{ CapacityAccount() string })
	if !ok || native.CapacityAccount() == "" || st.RecordID == "" || st.ReservationID == "" {
		return ctx, func() {}
	}
	p := &dispatchPermit{account:native.CapacityAccount(), connection:r.Connection, profile:r.ProfileID, model:r.Model, free:r.Free, reserved:st.ReservedUSD}
	p.available.Store(true)
	return context.WithValue(ctx,dispatchPermitKey{},p),func(){p.available.Store(false)}
}

// ConsumeDispatchPermit is the final managed inference dispatch fence. A
// reservation for another model/profile/account cannot authorize this
// call, and one recorded attempt cannot authorize multiple HTTP calls.
// Paid managed requests cannot use a zero estimate.
func ConsumeDispatchPermit(ctx context.Context, account, connection, profile, model string, allowFree bool) bool {
	p,ok:=ctx.Value(dispatchPermitKey{}).(*dispatchPermit)
	if !ok || p.account!=account || p.connection!=connection || p.profile!=profile || p.model!=model {
		return false
	}
	if p.free {
		if !allowFree {return false}
	}else{
		n,ok:=new(big.Rat).SetString(p.reserved)
		if !ok||n.Sign()<=0{return false}
	}
	return p.available.CompareAndSwap(true,false)
}
