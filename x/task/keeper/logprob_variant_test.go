package keeper

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	hubtypes "github.com/TrueOpen/node/x/hub/types"
	shared "github.com/TrueOpen/node/x/shared/types"
	"github.com/TrueOpen/node/x/task/types"
)

// The slash share of a subject a diverged challenge disproved: the logprob
// parameter of its duty when set, the share frozen with the funding otherwise.
func TestLogprobChallengeSlashShareRows(t *testing.T) {
	const frozen = uint32(1_000)
	var off types.TaskParamsV1
	require.Equal(t, frozen, logprobChallengeSlashBps(off, shared.DutyWorker, frozen))
	require.Equal(t, frozen, logprobChallengeSlashBps(off, shared.DutyVerifier, frozen))
	on := off
	on.Verification.LogprobRejectSlashBps = 500
	require.Equal(t, uint32(500), logprobChallengeSlashBps(on, shared.DutyWorker, frozen))
	require.Equal(t, frozen, logprobChallengeSlashBps(on, shared.DutyVerifier, frozen), "each duty has its own parameter")
	on.Verification.LogprobVerifierWrongVoteSlashBps = 300
	require.Equal(t, uint32(300), logprobChallengeSlashBps(on, shared.DutyVerifier, frozen))
}

// Only a challenge round that overturned a passed round one forfeits the
// Worker's batch, and only with the rule on and on a task without an anchor
// audit.
func TestLogprobForfeitureRows(t *testing.T) {
	pass, fail, none := types.TaskVerdict_TASK_VERDICT_PASS, types.TaskVerdict_TASK_VERDICT_FAIL, types.TaskVerdict_TASK_VERDICT_NO_CONSENSUS
	var on types.TaskParamsV1
	on.Verification.LogprobRejectSlashBps = 500
	inputs := func(effective uint32, round1, final types.TaskVerdict) settlementInputs {
		in := settlementInputs{EffectiveRound: effective, EffectiveResult: roundCloseResult{Verdict: final}}
		in.Round1.XVerdict = &types.VerificationRoundState_Verdict{Verdict: round1}
		return in
	}
	no := types.WorkerBatchStatusV1_WORKER_BATCH_STATUS_V1_UNSPECIFIED
	overturned := inputs(types.ChallengeVerifyRoundV1, pass, fail)
	require.Equal(t, batchForfeitedCheat, logprobForfeitureOf(overturned, on))
	require.Equal(t, no, logprobForfeitureOf(overturned, types.TaskParamsV1{}), "off by default")
	require.Equal(t, no, logprobForfeitureOf(inputs(types.VerifyRoundV1, fail, fail), on), "a round one that failed on its own")
	require.Equal(t, no, logprobForfeitureOf(inputs(types.VerifyRoundV1, none, none), on), "no consensus")
	require.Equal(t, no, logprobForfeitureOf(inputs(types.ChallengeVerifyRoundV1, pass, pass), on), "a challenge that confirmed round one")
	require.Equal(t, no, logprobForfeitureOf(inputs(types.ChallengeVerifyRoundV1, pass, none), on), "a challenge without consensus")
	require.Equal(t, no, logprobForfeitureOf(inputs(types.ChallengeVerifyRoundV1, fail, pass), on), "a challenge that cleared the Worker")
	audited := overturned
	audited.Anchor = &types.AnchorAuditState{}
	require.Equal(t, no, logprobForfeitureOf(audited, on), "an audited task follows its audit")
	anchorOnly := overturned
	anchorOnly.AnchorOnly = true
	require.Equal(t, no, logprobForfeitureOf(anchorOnly, on))
}

// stageDisprovedRoundOne closes a passed round one with three Verifiers and
// returns what a diverged challenge round would slash from the Worker and
// from one round-one Verifier, each holding a reservation of 100,000.
func stageDisprovedRoundOne(t *testing.T, tune func(*types.TaskParamsV1)) (workerSlash, verifierSlash uint64) {
	t.Helper()
	f := newVerificationFixture(t)
	params, err := f.keeper.Params.Get(f.ctx)
	require.NoError(t, err)
	tune(&params)
	require.NoError(t, params.Validate())
	require.NoError(t, f.keeper.Params.Set(f.ctx, params))
	worker := sdk.AccAddress(bytes32(0x45)[:20]).String()
	f.keeper.hubKeeper = roundLiabilityHub{verificationHubStub: f.hub, worker: worker, status: hubtypes.TaskLiabilityStatusReserved}
	assignment, err := f.keeper.ReadTaskAssignment(f.ctx, f.taskKey)
	require.NoError(t, err)
	assignment.WinnerWorker = worker
	require.NoError(t, f.keeper.WriteTaskAssignment(f.ctx, f.taskKey, assignment))
	require.NoError(t, f.keeper.TaskBudget.Set(f.ctx, f.taskKey, types.TaskBudgetState{TaskId: f.taskID, MaxOutputTokens: 1}))
	summary := types.MetricSummaryV1{FiniteCount: 1}
	hash, err := types.MetricSummaryHash(summary)
	require.NoError(t, err)
	for i, operator := range f.operators {
		key, err := types.DeriveCommitKey(sdkChainID(f.ctx), f.taskID, 1, operator)
		require.NoError(t, err)
		require.NoError(t, f.keeper.WriteCommit(f.ctx, key[:], types.CommitState{CommitKey: key[:], TaskId: f.taskID, VerifyRound: 1, VerifierOperatorAddress: operator, Status: types.CommitStatusV1_COMMIT_STATUS_V1_ACCEPTED}))
		require.NoError(t, f.keeper.WriteResultReceipt(f.ctx, key[:], types.ResultReceiptState{CommitKey: key[:], TaskId: f.taskID, VerifyRound: 1, VerifierOperatorAddress: operator, SelectedVerifierIndex: uint32(i), MetricSummary: summary, MetricSummaryHash: hash[:], ResultReceiptSigningDigest: bytes32(byte(i + 1)), AcceptedHeight: 10}))
	}
	core, err := f.keeper.TaskCore.Get(f.ctx, f.taskKey)
	require.NoError(t, err)
	samples, err := f.keeper.collectRoundSamples(f.ctx, sdkContextFrom(f.ctx), core, f.assignment, 1, 100)
	require.NoError(t, err)
	consensus, err := types.AggregateVerifierConsensus(3, samples)
	require.NoError(t, err)
	refs, err := types.ResultReceiptRefsHash(sdkChainID(f.ctx), f.taskID, 1, consensus.Members)
	require.NoError(t, err)
	cluster, err := types.ConsensusClusterHash(sdkChainID(f.ctx), f.taskID, 1, consensus.Members)
	require.NoError(t, err)
	closed := types.VerificationRoundState{TaskId: f.taskID, VerifyRound: 1, RoundId: bytes32(0x90), GeneratedTokenCount: consensus.GeneratedTokenCount, XClosedHeight: &types.VerificationRoundState_ClosedHeight{ClosedHeight: 100}, XVerdict: &types.VerificationRoundState_Verdict{Verdict: consensus.Verdict}, XFailureClass: &types.VerificationRoundState_FailureClass{FailureClass: consensus.FailureClass}, XResultReceiptRefsHash: &types.VerificationRoundState_ResultReceiptRefsHash{ResultReceiptRefsHash: refs[:]}, XConsensusClusterHash: &types.VerificationRoundState_ConsensusClusterHash{ConsensusClusterHash: cluster[:]}}
	require.NoError(t, f.keeper.WriteVerificationRound(f.ctx, types.NewVerifyRoundKey(f.taskKey, 1), closed))
	zero := shared.NewAmount(0)
	funding := types.RoundFundingState{TaskId: f.taskID, VerifyRound: 2, OpenerAddress: f.operators[2], ChallengeOpenBond: shared.NewAmount(100), ChallengeSlotFee: shared.NewAmount(10), ChallengeVerifierCount: 1, VerifierBudget: shared.NewAmount(10), TotalLock: shared.NewAmount(110), BondLockedAmount: shared.NewAmount(100), VerifierBudgetRemaining: shared.NewAmount(10), VerifierPaid: zero, BondRefund: zero, BondSlash: zero, OpenerRecovery: zero, TreasuryResidual: zero, FundingLockHash: bytes32(0x91), ChallengeFaultSlashBpsSnapshot: 1000}
	require.NoError(t, f.keeper.WriteRoundFunding(f.ctx, types.NewVerifyRoundKey(f.taskKey, 2), funding))
	round := types.VerificationRoundState{TaskId: f.taskID, VerifyRound: 2, RoundId: bytes32(0x92), XClosedHeight: &types.VerificationRoundState_ClosedHeight{ClosedHeight: 100}}
	require.NoError(t, f.keeper.freezeRoundEconomicEffects(f.ctx, f.taskKey, round, roundCloseResult{Verdict: types.TaskVerdict_TASK_VERDICT_FAIL}, shared.RoundOutcomeV1_ROUND_OUTCOME_V1_DIVERGED, 200))
	stored, err := f.keeper.ReadVerificationRound(f.ctx, types.NewVerifyRoundKey(f.taskKey, 2))
	require.NoError(t, err)
	for i := uint32(0); i < stored.RoundEffectCount; i++ {
		effect, err := f.keeper.RoundEconomicEffect.Get(f.ctx, types.NewRoundEconomicEffectKey(f.taskKey, 2, i))
		require.NoError(t, err)
		if effect.Effect.EffectKind != shared.RoundEconomicEffectKindV1_ROUND_ECONOMIC_EFFECT_KIND_V1_SERVICE_SLASH {
			continue
		}
		amount, err := shared.ParseAmount(effect.Effect.RequestedAmount)
		require.NoError(t, err)
		switch effect.Effect.GetSourceAddress() {
		case worker:
			workerSlash = amount
		case f.operators[0]:
			verifierSlash = amount
		}
	}
	return workerSlash, verifierSlash
}

// A diverged challenge round slashes the disproved Worker and round-one
// Verifiers by the challenge fault share as before; each logprob parameter,
// when set, replaces that share for its duty.
func TestDivergedChallengeUsesTheLogprobSlashShares(t *testing.T) {
	worker, verifier := stageDisprovedRoundOne(t, func(*types.TaskParamsV1) {})
	require.Equal(t, uint64(10_000), worker, "unchanged at the default parameters")
	require.Equal(t, uint64(10_000), verifier)

	worker, verifier = stageDisprovedRoundOne(t, func(p *types.TaskParamsV1) {
		p.Verification.LogprobRejectSlashBps = types.RecommendedLogprobSlashBps
	})
	require.Equal(t, uint64(5_000), worker)
	require.Equal(t, uint64(10_000), verifier)

	worker, verifier = stageDisprovedRoundOne(t, func(p *types.TaskParamsV1) {
		p.Verification.LogprobRejectSlashBps = types.RecommendedLogprobSlashBps
		p.Verification.LogprobVerifierWrongVoteSlashBps = types.RecommendedLogprobSlashBps
	})
	require.Equal(t, uint64(5_000), worker)
	require.Equal(t, uint64(5_000), verifier)
}

func TestLogprobSlashParametersAreBounded(t *testing.T) {
	params := types.DefaultTaskParams()
	require.Zero(t, params.Verification.LogprobRejectSlashBps)
	require.Zero(t, params.Verification.LogprobVerifierWrongVoteSlashBps)
	params.Verification.LogprobRejectSlashBps = types.BasisPointsMaximum + 1
	require.Error(t, params.Validate())
	params.Verification.LogprobRejectSlashBps = 0
	params.Verification.LogprobVerifierWrongVoteSlashBps = types.BasisPointsMaximum + 1
	require.Error(t, params.Validate())
}
