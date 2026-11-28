package keeper_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TrueOpen/node/x/hub/types"
	shared "github.com/TrueOpen/node/x/shared/types"
)

func panelFaultFact(operator, faultType string, source shared.FailureClassificationSource, digest byte, bps uint32) types.TaskRoleFaultFact {
	return types.TaskRoleFaultFact{
		SessionID: bytes.Repeat([]byte{0x61}, 32), TaskID: bytes.Repeat([]byte{0x41}, 32),
		OperatorAddress: operator, Duty: shared.DutyVerifier, FaultType: faultType, ClassificationSource: source,
		EvidenceDigest: bytes.Repeat([]byte{digest}, 32), SlashBps: bps, Height: batchTestHeight,
	}
}

// A panel Verifier's fault takes the stated share of its bond as it stands,
// without a task-liability reservation, without a jail, once: a repetition
// takes nothing. The slash summary and bond invariants hold afterwards.
func TestPanelVerifierFaultSlashesTheBondOnce(t *testing.T) {
	f, operator, _ := auditFixture(t, nil)
	before, err := f.keeper.GetServiceBondState(f.ctx, operator)
	require.NoError(t, err)
	require.NotZero(t, before.ActiveBond)
	jailBefore, err := f.keeper.GetJail(f.ctx, operator, types.ServiceBondRoleVerifier)
	require.NoError(t, err)

	wrong := panelFaultFact(operator, types.FaultTypeAnchorVerifierWrongVote, shared.FailureClassificationSource_FAILURE_CLASSIFICATION_SOURCE_SETTLEMENT, 0x71, 2_500)
	state, taken, err := f.keeper.ApplyPanelVerifierFault(f.ctx, wrong)
	require.NoError(t, err)
	require.Equal(t, before.ActiveBond/4, taken)
	require.Equal(t, shared.FaultKind_FAULT_KIND_ANCHOR_VERIFIER_WRONG_VOTE, state.FaultClass)
	require.Zero(t, state.JailDelta)
	after, err := f.keeper.GetServiceBondState(f.ctx, operator)
	require.NoError(t, err)
	require.Equal(t, before.ActiveBond-taken, after.ActiveBond)
	jailAfter, err := f.keeper.GetJail(f.ctx, operator, types.ServiceBondRoleVerifier)
	require.NoError(t, err)
	require.Equal(t, jailBefore.JailCount, jailAfter.JailCount, "no jail for a Verifier fault")

	replay, again, err := f.keeper.ApplyPanelVerifierFault(f.ctx, wrong)
	require.NoError(t, err)
	require.Zero(t, again, "a recorded fault takes nothing again")
	require.Equal(t, state.FaultId, replay.FaultId)

	missed := panelFaultFact(operator, types.FaultTypeAnchorVerifierMissed, shared.FailureClassificationSource_FAILURE_CLASSIFICATION_SOURCE_DEADLINE, 0x72, 500)
	missedState, missedTaken, err := f.keeper.ApplyPanelVerifierFault(f.ctx, missed)
	require.NoError(t, err)
	require.Equal(t, after.ActiveBond/20, missedTaken)
	require.Equal(t, shared.FaultKind_FAULT_KIND_ANCHOR_VERIFIER_MISSED, missedState.FaultClass)
	require.NotEqual(t, state.FaultId, missedState.FaultId)

	require.NoError(t, f.keeper.EnsureSlashSummaryInvariant(f.ctx))
	require.NoError(t, f.keeper.EnsureServiceBondInvariant(f.ctx))

	// Only the two panel fault types go through this entry, for the Verifier duty.
	other := wrong
	other.FaultType = types.FaultTypeAnchorReject
	_, _, err = f.keeper.ApplyPanelVerifierFault(f.ctx, other)
	require.Error(t, err)
	worker := wrong
	worker.Duty = shared.DutyWorker
	_, _, err = f.keeper.ApplyPanelVerifierFault(f.ctx, worker)
	require.Error(t, err)
	stranger := wrong
	stranger.OperatorAddress = hubAddress(t, 0x6f)
	_, _, err = f.keeper.ApplyPanelVerifierFault(f.ctx, stranger)
	require.Error(t, err, "an operator without a bond cannot be slashed")
}

// The share paid out of the treasury is bounded by what the treasury holds.
func TestTreasurySharePayoutIsBoundedByTheTreasury(t *testing.T) {
	f, operator, _ := auditFixture(t, nil)
	wrong := panelFaultFact(operator, types.FaultTypeAnchorVerifierWrongVote, shared.FailureClassificationSource_FAILURE_CLASSIFICATION_SOURCE_SETTLEMENT, 0x71, 2_500)
	_, taken, err := f.keeper.ApplyPanelVerifierFault(f.ctx, wrong)
	require.NoError(t, err)
	treasury, err := f.keeper.Treasury.Get(f.ctx)
	require.NoError(t, err)
	held, err := shared.ParseAmount(treasury.Balance)
	require.NoError(t, err)
	require.GreaterOrEqual(t, held, taken, "the slash went to the treasury")

	recipient := hubAddress(t, 0x7a)
	paid, err := f.keeper.PayTreasuryShare(f.ctx, recipient, taken/20)
	require.NoError(t, err)
	require.Equal(t, taken/20, paid)
	paid, err = f.keeper.PayTreasuryShare(f.ctx, recipient, held)
	require.NoError(t, err)
	require.Equal(t, held-taken/20, paid, "no more than the treasury holds")
	paid, err = f.keeper.PayTreasuryShare(f.ctx, recipient, 1)
	require.NoError(t, err)
	require.Zero(t, paid)
	_, err = f.keeper.PayTreasuryShare(f.ctx, "not-an-address", 1)
	require.Error(t, err)
}
