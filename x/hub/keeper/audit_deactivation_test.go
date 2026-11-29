package keeper_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TrueOpen/node/x/hub/keeper"
	"github.com/TrueOpen/node/x/hub/types"
)

// deactivationGate answers the Task module's two questions for the Hub.
type deactivationGate struct{ deactivated map[string]bool }

func (deactivationGate) RoleFaultConsumersClosed(context.Context, []byte, []byte, []byte) (bool, error) {
	return true, nil
}

func (g deactivationGate) AuditCapabilityDeactivated(_ context.Context, operator string) (bool, error) {
	return g.deactivated[operator], nil
}

// An operator deactivated as a panel Verifier is reported without audit
// capability, although its declaration is stored, and cannot declare the
// capability again. Other capabilities and other operators are untouched.
func TestDeactivatedVerifierShowsNoAuditCapabilityAndCannotRedeclare(t *testing.T) {
	f, operator, modelID := auditFixture(t, consensusIdentityStub{})
	gate := deactivationGate{deactivated: map[string]bool{}}
	f.keeper = f.keeper.WithRuntimeDependencies(nil, nil, gate)
	_, err := f.keeper.DeclareModelSupport(f.ctx, operator, modelID, false, false, true, batchTestHeight)
	require.NoError(t, err)
	query := func() types.ModelCapabilityState {
		response, err := keeper.NewQueryServerImpl(f.keeper).ModelCapability(f.ctx, &types.QueryModelCapabilityRequest{OperatorAddress: operator, ModelId: modelID})
		require.NoError(t, err)
		return response.Capability
	}
	require.True(t, query().AuditCapability)

	gate.deactivated[operator] = true
	require.False(t, query().AuditCapability, "the query shows the capability as it is in effect")
	_, err = f.keeper.DeclareModelSupport(f.ctx, operator, modelID, false, false, true, batchTestHeight+1)
	require.ErrorContains(t, err, "deactivated")
	_, err = f.keeper.DeclareModelSupport(f.ctx, operator, modelID, true, false, true, batchTestHeight+1)
	require.ErrorContains(t, err, "deactivated", "not together with another capability either")

	gate.deactivated[operator] = false
	require.True(t, query().AuditCapability)
}
