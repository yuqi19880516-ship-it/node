package keeper_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TrueOpen/node/x/hub/types"
	shared "github.com/TrueOpen/node/x/shared/types"
)

// The sequence the Task module runs at settlement for a panel member whose
// revealed verdict a challenge round overturned, against the Hub itself: the
// member's reservation, taken with the panel mark, is slashed through the
// round-effect entry, which records the round-divergence fault; the task role
// fault entry called afterwards with the same facts returns that fault and
// takes nothing more; the pool then repays the opener and the rest goes to the
// treasury. Every step is safe to repeat, and the Hub's invariants hold.
func TestPanelMemberDivergenceEffectIsAppliedOnce(t *testing.T) {
	f, identity, request := seedJailAdmissionLiabilityFixture(t, 4)
	setPanelCapability(t, f, request, false, true)
	request.AuditPanel = true
	_, err := f.keeper.ReserveTaskLiabilityFromFrozenFact(f.ctx, request)
	require.NoError(t, err)
	before, err := f.keeper.GetServiceBondState(f.ctx, identity.Address)
	require.NoError(t, err)
	jailBefore, err := f.keeper.GetJail(f.ctx, identity.Address, types.ServiceBondRoleVerifier)
	require.NoError(t, err)

	session := hubHashBytes("panel-divergence-session")
	evidence := hubHashBytes("panel-divergence-evidence")
	roundID := bytes.Repeat([]byte{0xb7}, shared.Hash32KeySize)
	requested := request.RequiredTaskLiability / 5
	require.NotZero(t, requested)
	slash := types.RoundEconomicEffectApplyRequest{
		SessionID: session, TaskID: request.TaskID, RoundID: roundID,
		VerifyRound: 2, Duty: shared.DutyVerifier, Height: 5,
		EvidenceDigest: evidence, EffectPoolBalance: shared.NewAmount(0),
		Effect: shared.RoundEconomicEffectV1{
			EffectIndex:     1,
			EffectKind:      shared.RoundEconomicEffectKindV1_ROUND_ECONOMIC_EFFECT_KIND_V1_SERVICE_SLASH,
			XSourceAddress:  &shared.RoundEconomicEffectV1_SourceAddress{SourceAddress: identity.Address},
			RequestedAmount: shared.NewAmount(requested), AppliedAmount: shared.NewAmount(0),
			UnfilledAmount: shared.NewAmount(0),
			Status:         shared.RoundEconomicEffectStatusV1_ROUND_ECONOMIC_EFFECT_STATUS_V1_PENDING,
		},
	}
	receipt, err := f.keeper.ApplyRoundEconomicEffect(f.ctx, slash)
	require.NoError(t, err)
	require.Equal(t, shared.NewAmount(requested), receipt.AppliedAmount)
	require.Equal(t, shared.NewAmount(requested), receipt.EffectPoolBalance)
	after, err := f.keeper.GetServiceBondState(f.ctx, identity.Address)
	require.NoError(t, err)
	require.Equal(t, before.ActiveBond-requested, after.ActiveBond)
	require.Zero(t, after.ReservedLiability)

	fact := types.TaskRoleFaultFact{
		SessionID: session, TaskID: request.TaskID, OperatorAddress: identity.Address,
		Duty: shared.DutyVerifier, FaultType: types.FaultTypeRoundDivergence,
		ClassificationSource: shared.FailureClassificationSource_FAILURE_CLASSIFICATION_SOURCE_VERIFICATION_ROUND,
		EvidenceDigest:       evidence, SlashBps: 0, Height: 5,
	}
	state, err := f.keeper.ApplyTaskRoleFault(f.ctx, fact)
	require.NoError(t, err, "the fault the round-effect entry recorded is returned")
	require.Equal(t, identity.Address, state.OperatorAddress)
	again, err := f.keeper.ApplyTaskRoleFault(f.ctx, fact)
	require.NoError(t, err)
	require.Equal(t, state.FaultId, again.FaultId)
	replayed, err := f.keeper.ApplyRoundEconomicEffect(f.ctx, slash)
	require.NoError(t, err)
	require.Equal(t, receipt, replayed)

	final, err := f.keeper.GetServiceBondState(f.ctx, identity.Address)
	require.NoError(t, err)
	require.Equal(t, after.ActiveBond, final.ActiveBond, "the stake is taken once")
	jailAfter, err := f.keeper.GetJail(f.ctx, identity.Address, types.ServiceBondRoleVerifier)
	require.NoError(t, err)
	require.Equal(t, jailBefore.JailCount+uint64(state.JailDelta), jailAfter.JailCount, "the jail count moves once")
	require.Equal(t, requested, f.bank.moduleBalance(shared.TaskChallengeEffectModuleName))

	opener := hubAddress(t, 248)
	recovery := requested / 2
	recovered, err := f.keeper.ApplyRoundEconomicEffect(f.ctx, types.RoundEconomicEffectApplyRequest{
		SessionID: session, TaskID: request.TaskID, RoundID: roundID, VerifyRound: 2, Height: 5,
		EffectPoolBalance: shared.NewAmount(requested),
		Effect: shared.RoundEconomicEffectV1{
			EffectIndex:         2,
			EffectKind:          shared.RoundEconomicEffectKindV1_ROUND_ECONOMIC_EFFECT_KIND_V1_OPENER_COST_RECOVERY,
			XDestinationAddress: &shared.RoundEconomicEffectV1_DestinationAddress{DestinationAddress: opener},
			RequestedAmount:     shared.NewAmount(recovery), AppliedAmount: shared.NewAmount(0),
			UnfilledAmount: shared.NewAmount(0),
			Status:         shared.RoundEconomicEffectStatusV1_ROUND_ECONOMIC_EFFECT_STATUS_V1_PENDING,
		},
	})
	require.NoError(t, err)
	require.Equal(t, recovery, f.bank.accountBalance(opener))
	left := requested - recovery
	require.Equal(t, shared.NewAmount(left), recovered.EffectPoolBalance)
	_, err = f.keeper.ApplyRoundEconomicEffect(f.ctx, types.RoundEconomicEffectApplyRequest{
		SessionID: session, TaskID: request.TaskID, RoundID: roundID, VerifyRound: 2, Height: 5,
		EffectPoolBalance: shared.NewAmount(left),
		Effect: shared.RoundEconomicEffectV1{
			EffectIndex:     3,
			EffectKind:      shared.RoundEconomicEffectKindV1_ROUND_ECONOMIC_EFFECT_KIND_V1_TREASURY_RESIDUAL,
			RequestedAmount: shared.NewAmount(left), AppliedAmount: shared.NewAmount(0),
			UnfilledAmount: shared.NewAmount(0),
			Status:         shared.RoundEconomicEffectStatusV1_ROUND_ECONOMIC_EFFECT_STATUS_V1_PENDING,
		},
	})
	require.NoError(t, err)
	require.Zero(t, f.bank.moduleBalance(shared.TaskChallengeEffectModuleName))

	requirePanelLiabilityInvariants(t, f)
}
