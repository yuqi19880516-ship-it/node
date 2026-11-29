package keeper

import (
	"context"

	"github.com/TrueOpen/node/x/hub/types"
)

// auditCapabilityDeactivated asks the Task module whether the operator was
// deactivated as a panel Verifier. A keeper that is not wired to the Task
// module (it holds no such fact) answers false.
func (k Keeper) auditCapabilityDeactivated(ctx context.Context, operatorAddress string) (bool, error) {
	gate, ok := k.roleFaultConsumers.(types.AuditDeactivationGate)
	if !ok {
		return false, nil
	}
	return gate.AuditCapabilityDeactivated(ctx, operatorAddress)
}
