package keeper_test

import (
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TrueOpen/node/x/hub/types"
	shared "github.com/TrueOpen/node/x/shared/types"
)

// setPanelCapability rewrites the operator's capability booleans for the
// request's model, keeping its version.
func setPanelCapability(t *testing.T, f *fixture, request types.FrozenFactLiabilityRequest, verification, audit bool) {
	t.Helper()
	key := types.NewModelCapabilityKey(request.OperatorAddress, request.ModelID)
	capability, err := f.keeper.ModelCapability.Get(f.ctx, key)
	require.NoError(t, err)
	capability.VerificationCapability, capability.AuditCapability = verification, audit
	require.NoError(t, capability.Validate())
	require.NoError(t, f.keeper.ModelCapability.Set(f.ctx, key, capability))
}

func requirePanelLiabilityInvariants(t *testing.T, f *fixture) {
	t.Helper()
	require.NoError(t, f.keeper.EnsureServiceBondInvariant(f.ctx))
	require.NoError(t, f.keeper.EnsureTaskLiabilityIndexInvariant(f.ctx))
	require.NoError(t, f.keeper.EnsureSlashSummaryInvariant(f.ctx))
	require.NoError(t, f.keeper.EnsureRoleFaultByTaskIndexInvariant(f.ctx))
}

// A panel member reserves the Verifier liability against its audit
// capability. Without the panel mark the same request is judged as before,
// against the verification capability, in both directions.
func TestPanelMemberReservesAgainstItsAuditCapability(t *testing.T) {
	f, _, request := seedJailAdmissionLiabilityFixture(t, 1)
	// An audit-only operator.
	setPanelCapability(t, f, request, false, true)
	_, err := f.keeper.ReserveTaskLiabilityFromFrozenFact(f.ctx, request)
	require.ErrorContains(t, err, "verifier liability requires verification capability", "a verification round is unchanged")
	panel := request
	panel.AuditPanel = true
	reservation, err := f.keeper.ReserveTaskLiabilityFromFrozenFact(f.ctx, panel)
	require.NoError(t, err)
	require.Equal(t, types.TaskLiabilityStatusReserved, reservation.Status)
	require.Equal(t, request.RequiredTaskLiability, reservation.ReservedAmount)
	bond, err := f.keeper.GetServiceBondState(f.ctx, request.OperatorAddress)
	require.NoError(t, err)
	require.Equal(t, request.RequiredTaskLiability, bond.ReservedLiability)
	requirePanelLiabilityInvariants(t, f)

	// A verification-only operator cannot take a panel seat's liability.
	g, _, plain := seedJailAdmissionLiabilityFixture(t, 2)
	setPanelCapability(t, g, plain, true, false)
	panel = plain
	panel.AuditPanel = true
	_, err = g.keeper.ReserveTaskLiabilityFromFrozenFact(g.ctx, panel)
	require.ErrorContains(t, err, "panel member liability requires audit capability")
	_, err = g.keeper.ReserveTaskLiabilityFromFrozenFact(g.ctx, plain)
	require.NoError(t, err)
}

// The faults of a panel member go through the task role fault entry on its
// reservation, like those of the Verifier of a verification round:
// verifier_miss closes the reservation without taking money and moves the jail
// count; commit_no_result takes its share of the reserved amount.
func TestPanelMemberFaultsUseTheTaskRoleFaultEntry(t *testing.T) {
	for _, tc := range []struct {
		name, faultType string
		bps             uint32
	}{
		{"verifier miss", types.FaultTypeVerifierMiss, 0},
		{"commit without result", types.FaultTypeCommitNoResult, 2_500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, identity, request := seedJailAdmissionLiabilityFixture(t, 3)
			setPanelCapability(t, f, request, false, true)
			request.AuditPanel = true
			_, err := f.keeper.ReserveTaskLiabilityFromFrozenFact(f.ctx, request)
			require.NoError(t, err)
			before, err := f.keeper.GetServiceBondState(f.ctx, identity.Address)
			require.NoError(t, err)
			jailBefore, err := f.keeper.GetJail(f.ctx, identity.Address, types.ServiceBondRoleVerifier)
			require.NoError(t, err)

			fact := types.TaskRoleFaultFact{
				SessionID: hubHashBytes("panel-member-session"), TaskID: request.TaskID,
				OperatorAddress: identity.Address, Duty: shared.DutyVerifier, FaultType: tc.faultType,
				ClassificationSource: shared.FailureClassificationSource_FAILURE_CLASSIFICATION_SOURCE_SETTLEMENT,
				EvidenceDigest:       hubHashBytes("panel-member-evidence"), SlashBps: tc.bps, Height: 3,
			}
			state, err := f.keeper.ApplyTaskRoleFault(f.ctx, fact)
			require.NoError(t, err)
			require.Equal(t, identity.Address, state.OperatorAddress)

			row, err := f.keeper.ReadTaskLiabilityValue(f.ctx, types.NewTaskLiabilityReservationKey(request.TaskID, shared.DutyVerifier, identity.Address))
			require.NoError(t, err)
			require.Equal(t, types.TaskLiabilityStatusSlashed, row.Status)
			after, err := f.keeper.GetServiceBondState(f.ctx, identity.Address)
			require.NoError(t, err)
			require.Zero(t, after.ReservedLiability)
			taken := types.SlashByFraction(request.RequiredTaskLiability, uint64(tc.bps), types.ObjectiveForgerySlashDenom)
			require.Equal(t, before.ActiveBond-taken, after.ActiveBond)
			jailAfter, err := f.keeper.GetJail(f.ctx, identity.Address, types.ServiceBondRoleVerifier)
			require.NoError(t, err)
			require.Equal(t, jailBefore.JailCount+uint64(state.JailDelta), jailAfter.JailCount)
			require.NotZero(t, state.JailDelta, "the fault counts toward the jail ladder like a verification round's")

			// The same fact again changes nothing.
			again, err := f.keeper.ApplyTaskRoleFault(f.ctx, fact)
			require.NoError(t, err)
			require.Equal(t, state.FaultId, again.FaultId)
			final, err := f.keeper.GetServiceBondState(f.ctx, identity.Address)
			require.NoError(t, err)
			require.Equal(t, after.ActiveBond, final.ActiveBond)
			requirePanelLiabilityInvariants(t, f)
		})
	}
}

// One reservation can be released ahead of the task's settlement. Releasing
// it twice, or releasing one that does not exist, changes nothing; the task's
// own release afterwards still goes through.
func TestReleaseOneTaskLiability(t *testing.T) {
	f, identity, request := seedJailAdmissionLiabilityFixture(t, 4)
	require.NoError(t, f.keeper.ReleaseTaskLiability(f.ctx, request.TaskID, shared.DutyVerifier, identity.Address, 3), "nothing reserved yet")
	_, err := f.keeper.ReserveTaskLiabilityFromFrozenFact(f.ctx, request)
	require.NoError(t, err)
	require.Error(t, f.keeper.ReleaseTaskLiability(f.ctx, request.TaskID, shared.DutyVerifier, identity.Address, 0))
	require.NoError(t, f.keeper.ReleaseTaskLiability(f.ctx, request.TaskID, shared.DutyVerifier, identity.Address, 3))
	row, err := f.keeper.ReadTaskLiabilityValue(f.ctx, types.NewTaskLiabilityReservationKey(request.TaskID, shared.DutyVerifier, identity.Address))
	require.NoError(t, err)
	require.Equal(t, types.TaskLiabilityStatusReleased, row.Status)
	bond, err := f.keeper.GetServiceBondState(f.ctx, identity.Address)
	require.NoError(t, err)
	require.Zero(t, bond.ReservedLiability)
	require.NoError(t, f.keeper.ReleaseTaskLiability(f.ctx, request.TaskID, shared.DutyVerifier, identity.Address, 4))
	require.NoError(t, f.keeper.ReleaseTaskLiabilities(f.ctx, "panel-member-session", hex.EncodeToString(request.TaskID), 5))
	requirePanelLiabilityInvariants(t, f)
}
