package keeper_test

import (
	"bytes"
	"testing"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"
	proto "github.com/cosmos/gogoproto/proto"
	"github.com/stretchr/testify/require"

	shared "github.com/TrueOpen/node/x/shared/types"
	"github.com/TrueOpen/node/x/task/types"
)

func TestGenesisRejectsTaskAssignmentWithoutMinimumStakeSnapshot(t *testing.T) {
	f := initFixture(t)
	genesis := taskGenesisV1(t, genesisChainID(f))
	genesis.TaskAssignments[0].MinStakeSnapshot = shared.NewAmount(0)
	require.ErrorContains(t, genesis.Validate(), "min_stake_snapshot must be positive")
}

func TestGenesisRoundTripRebuildsPhase1Indexes(t *testing.T) {
	source := initFixture(t)
	input := taskGenesisV1(t, genesisChainID(source))
	require.NoError(t, source.keeper.InitGenesis(source.ctx, *input))
	owner, err := sdk.AccAddressFromBech32(genesisUser)
	require.NoError(t, err)
	worker, err := sdk.AccAddressFromBech32(genesisWorker)
	require.NoError(t, err)
	builder, err := sdk.AccAddressFromBech32(genesisBuilder)
	require.NoError(t, err)
	stream, err := source.keeper.Stream.Get(source.ctx, input.Streams[0].SessionId)
	require.NoError(t, err)
	require.Equal(t, []byte(owner), stream.OwnerUserAddress)
	require.Equal(t, []byte(builder), stream.BoundBuilder)
	taskID := input.TaskCores[0].TaskId
	assignment, err := source.keeper.TaskAssignment.Get(source.ctx, taskID)
	require.NoError(t, err)
	require.Equal(t, []byte(worker), assignment.WinnerWorker)
	record, err := source.keeper.DispatchRecord.Get(source.ctx, taskID)
	require.NoError(t, err)
	require.Equal(t, []byte(builder), record.BuilderAddress)
	require.Equal(t, []byte(worker), record.Winner.OperatorAddress)
	require.NoError(t, source.keeper.EnsureDispatchInvariant(source.ctx))
	has, err := source.keeper.InferDeadlineIndex.Has(source.ctx, types.NewDeadlineIndexKey(input.TaskAssignments[0].InferDeadlineHeight, taskID))
	require.NoError(t, err)
	require.True(t, has)
	has, err = source.keeper.WorkerActiveTaskIndex.Has(source.ctx, types.NewWorkerActiveTaskKey(worker, taskID))
	require.NoError(t, err)
	require.True(t, has)
	has, err = source.keeper.SessionByOwnerIndex.Has(source.ctx, types.NewSessionByOwnerKey(owner, input.Streams[0].SessionId))
	require.NoError(t, err)
	require.True(t, has)
	exported, err := source.keeper.ExportGenesis(source.ctx)
	require.NoError(t, err)
	require.True(t, proto.Equal(input, exported))
	restarted := initFixture(t)
	require.NoError(t, restarted.keeper.InitGenesis(restarted.ctx, *exported))
	again, err := restarted.keeper.ExportGenesis(restarted.ctx)
	require.NoError(t, err)
	require.True(t, proto.Equal(exported, again))
}

func TestSettlementReceiptAddressesStoreRawBytesAndRoundTrip(t *testing.T) {
	f := initFixture(t)
	genesis := taskGenesisV1(t, genesisChainID(f))
	genesis.TaskCores[0].FinalityStatus = shared.TaskFinalityStatusV1_TASK_FINALITY_STATUS_V1_FINAL
	genesis.TaskCores[0].XTaskFinalityHeight = &types.TaskCoreState_TaskFinalityHeight{TaskFinalityHeight: 10}
	payout := types.VerifierPayoutState{
		TaskId:                append([]byte(nil), genesis.TaskCores[0].TaskId...),
		SettlementId:          bytes.Repeat([]byte{0x92}, types.Hash32Len),
		OperatorAddress:       genesisVerifier,
		SelectedVerifierIndex: 1,
		Gross:                 shared.NewAmount(3),
		Maintenance:           shared.NewAmount(1),
		Net:                   shared.NewAmount(2),
	}
	genesis.TaskSettlements = []types.TaskSettlementState{{
		TaskId:                 append([]byte(nil), payout.TaskId...),
		SettlementId:           append([]byte(nil), payout.SettlementId...),
		XWorkerOperatorAddress: &types.TaskSettlementState_WorkerOperatorAddress{WorkerOperatorAddress: genesisWorker},
		WorkerGross:            shared.NewAmount(0),
		WorkerMaintenance:      shared.NewAmount(0),
		WorkerNet:              shared.NewAmount(0),
		VerifierSlotGross:      shared.NewAmount(0),
		MaintenanceFee:         shared.NewAmount(0),
		RefundAmount:           shared.NewAmount(0),
		OriginalReservedAmount: shared.NewAmount(0),
		GasReimbursedTotal:     shared.NewAmount(0),
	}}
	genesis.VerifierPayouts = []types.VerifierPayoutState{payout}
	reimbursement := types.TaskGasReimbursementV1{
		TaskId:            append([]byte(nil), payout.TaskId...),
		TxHash:            bytes.Repeat([]byte{0x93}, types.Hash32Len),
		ReimbursementKind: types.TaskReimbursementKindV1_TASK_REIMBURSEMENT_KIND_V1_VERIFY_COMMIT,
		FeePayer:          genesisUser,
		GasBasis:          2,
		ActualFeePaid:     shared.NewAmount(2),
		NecessaryFee:      shared.NewAmount(2),
		ReimbursedAmount:  shared.NewAmount(2),
		FeePolicyVersion:  1,
		AcceptedHeight:    7,
	}
	genesis.TaskGasReimbursements = []types.TaskGasReimbursementV1{reimbursement}
	genesis.TaskSettlements[0].GasReimbursedTotal = shared.NewAmount(2)
	factsHash := bytes.Repeat([]byte{0x9b}, types.Hash32Len)
	genesis.TaskSettlements[0].SettlementFactsHash = factsHash
	facts := types.SettlementFactsRetainedState{
		TaskId:                        append([]byte(nil), payout.TaskId...),
		TaskHash:                      append([]byte(nil), genesis.TaskCores[0].AcceptedTaskHash...),
		SettlementId:                  append([]byte(nil), payout.SettlementId...),
		SettlementFactsHash:           factsHash,
		SettlementDutyBuilderOperator: genesisBuilder,
		RecomputedVerdict:             types.TaskVerdict_TASK_VERDICT_PASS,
		FailureClass:                  types.TaskFailureClass_TASK_FAILURE_CLASS_NONE,
	}
	genesis.SettlementFactsRetained = []types.SettlementFactsRetainedState{facts}
	genesis.VerificationRounds = []types.VerificationRoundState{{
		TaskId:         append([]byte(nil), payout.TaskId...),
		VerifyRound:    types.ChallengeVerifyRoundV1,
		RoundId:        bytes.Repeat([]byte{0x9c}, types.Hash32Len),
		XOpenerAddress: &types.VerificationRoundState_OpenerAddress{OpenerAddress: genesisUser},
	}}
	funding := types.RoundFundingState{
		TaskId:                  append([]byte(nil), payout.TaskId...),
		VerifyRound:             types.ChallengeVerifyRoundV1,
		OpenerAddress:           genesisUser,
		ChallengeOpenBond:       shared.NewAmount(0),
		ChallengeSlotFee:        shared.NewAmount(0),
		VerifierBudget:          shared.NewAmount(0),
		TotalLock:               shared.NewAmount(0),
		BondLockedAmount:        shared.NewAmount(0),
		VerifierBudgetRemaining: shared.NewAmount(0),
		VerifierPaid:            shared.NewAmount(0),
		BondRefund:              shared.NewAmount(0),
		BondSlash:               shared.NewAmount(0),
		OpenerRecovery:          shared.NewAmount(0),
		TreasuryResidual:        shared.NewAmount(0),
		FundingLockHash:         bytes.Repeat([]byte{0x9d}, types.Hash32Len),
		XRoundOutcome:           &types.RoundFundingState_RoundOutcome{RoundOutcome: shared.RoundOutcomeV1_ROUND_OUTCOME_V1_CONCURRED},
		XFundingResolutionHash:  &types.RoundFundingState_FundingResolutionHash{FundingResolutionHash: bytes.Repeat([]byte{0x9e}, types.Hash32Len)},
		XClosedHeight:           &types.RoundFundingState_ClosedHeight{ClosedHeight: 9},
	}
	genesis.RoundFundings = []types.RoundFundingState{funding}
	require.NoError(t, genesis.Validate())
	require.NoError(t, f.keeper.InitGenesis(f.ctx, *genesis))
	key := types.NewVerifierPayoutKey(types.NewTaskKey(payout.TaskId), payout.SelectedVerifierIndex)
	stored, err := f.keeper.VerifierPayout.Get(f.ctx, key)
	require.NoError(t, err)
	raw, err := sdk.AccAddressFromBech32(payout.OperatorAddress)
	require.NoError(t, err)
	require.Equal(t, []byte(raw), stored.OperatorAddress)
	gasKey := types.NewTaskGasReimbursementKey(types.NewTaskKey(reimbursement.TaskId), reimbursement.TxHash, reimbursement.ItemIndex)
	gasStore, err := f.keeper.TaskGasReimbursement.Get(f.ctx, gasKey)
	require.NoError(t, err)
	rawPayer, err := sdk.AccAddressFromBech32(reimbursement.FeePayer)
	require.NoError(t, err)
	require.Equal(t, []byte(rawPayer), gasStore.FeePayer)
	factsStore, err := f.keeper.SettlementFactsRetained.Get(f.ctx, types.NewTaskKey(facts.TaskId))
	require.NoError(t, err)
	builderAddress, err := sdk.AccAddressFromBech32(facts.SettlementDutyBuilderOperator)
	require.NoError(t, err)
	require.Equal(t, []byte(builderAddress), factsStore.SettlementDutyBuilderOperator)
	settlementStore, err := f.keeper.TaskSettlement.Get(f.ctx, types.NewTaskKey(payout.TaskId))
	require.NoError(t, err)
	workerAddress, err := sdk.AccAddressFromBech32(genesisWorker)
	require.NoError(t, err)
	require.True(t, settlementStore.HasWorkerOperatorAddress)
	require.Equal(t, []byte(workerAddress), settlementStore.WorkerOperatorAddress)
	fundingKey := types.NewVerifyRoundKey(types.NewTaskKey(funding.TaskId), funding.VerifyRound)
	fundingStore, err := f.keeper.RoundFunding.Get(f.ctx, fundingKey)
	require.NoError(t, err)
	openerAddress, err := sdk.AccAddressFromBech32(funding.OpenerAddress)
	require.NoError(t, err)
	require.Equal(t, []byte(openerAddress), fundingStore.OpenerAddress)
	require.True(t, fundingStore.HasRoundOutcome)
	require.True(t, fundingStore.HasFundingResolutionHash)
	require.True(t, fundingStore.HasClosedHeight)
	roundStore, err := f.keeper.VerificationRound.Get(f.ctx, fundingKey)
	require.NoError(t, err)
	require.Equal(t, []byte(openerAddress), roundStore.GetOpenerAddress())
	exported, err := f.keeper.ExportGenesis(f.ctx)
	require.NoError(t, err)
	require.True(t, proto.Equal(genesis, exported))
	restarted := initFixture(t)
	require.NoError(t, restarted.keeper.InitGenesis(restarted.ctx, *exported))
	reexported, err := restarted.keeper.ExportGenesis(restarted.ctx)
	require.NoError(t, err)
	require.True(t, proto.Equal(exported, reexported))
}

func TestGenesisV03RebuildsVerifierWindowIndexes(t *testing.T) {
	f := initFixture(t)
	input := verifierSourceGenesisV1(t, genesisChainID(f))
	receipt := types.WorkerEvidenceReceiptState{
		SchemaVersion:            types.WorkerEvidenceSchemaVersionV1,
		TaskId:                   append([]byte(nil), input.TaskCores[0].TaskId...),
		WorkerOperatorAddress:    genesisWorker,
		EvidenceKind:             types.WorkerEvidenceKindV1_WORKER_EVIDENCE_KIND_V1_OUTPUT_CHUNK_EQUIVOCATION,
		AcceptedInferReceiptHash: append([]byte(nil), input.InferReceipts[0].InferReceiptHash...),
		EvidenceDigest:           bytes.Repeat([]byte{0x96}, types.Hash32Len),
		FaultId:                  bytes.Repeat([]byte{0x97}, types.Hash32Len),
		AcceptedHeight:           11,
	}
	input.WorkerEvidenceReceipts = []types.WorkerEvidenceReceiptState{receipt}
	require.NoError(t, f.keeper.InitGenesis(f.ctx, *input))
	infer := input.InferReceipts[0]
	inferStore, err := f.keeper.InferReceipt.Get(f.ctx, types.NewTaskKey(infer.TaskId))
	require.NoError(t, err)
	winnerAddress, err := sdk.AccAddressFromBech32(infer.WinnerWorker)
	require.NoError(t, err)
	require.Equal(t, []byte(winnerAddress), inferStore.WinnerWorker)
	receiptKey := types.NewWorkerEvidenceReceiptKey(types.NewTaskKey(receipt.TaskId), receipt.WorkerOperatorAddress, receipt.EvidenceKind, receipt.Seq)
	storedReceipt, err := f.keeper.WorkerEvidenceReceipt.Get(f.ctx, receiptKey)
	require.NoError(t, err)
	workerAddress, err := sdk.AccAddressFromBech32(receipt.WorkerOperatorAddress)
	require.NoError(t, err)
	require.Equal(t, []byte(workerAddress), storedReceipt.WorkerOperatorAddress)
	exported, err := f.keeper.ExportGenesis(f.ctx)
	require.NoError(t, err)
	require.True(t, proto.Equal(input, exported))
	restarted := initFixture(t)
	require.NoError(t, restarted.keeper.InitGenesis(restarted.ctx, *exported))
	reexported, err := restarted.keeper.ExportGenesis(restarted.ctx)
	require.NoError(t, err)
	require.True(t, proto.Equal(exported, reexported))

	window := input.VerifierCandidateWindows[0]
	taskKey := types.NewTaskKey(window.TaskId)
	has, err := f.keeper.VerifierWindowBuildIndex.Has(f.ctx,
		types.NewVerifyRoundIndexKey(window.WindowRandomnessHeight, taskKey, window.VerifyRound))
	require.NoError(t, err)
	require.True(t, has)
	has, err = f.keeper.VerifierHandraiseCloseIndex.Has(f.ctx,
		types.NewVerifyRoundIndexKey(window.HandraiseCloseHeight, taskKey, window.VerifyRound))
	require.NoError(t, err)
	require.True(t, has)
	has, err = f.keeper.VerifyOpenDeadlineIndex.Has(f.ctx,
		types.NewDeadlineIndexKey(window.AssignmentDeadlineHeight, taskKey))
	require.NoError(t, err)
	require.True(t, has)
}

func TestVerifierWindowMemberAddressStoresRawBytesAndRoundTrips(t *testing.T) {
	f := initFixture(t)
	input := verifierReadyGenesisV1(t, genesisChainID(f))
	require.NoError(t, f.keeper.InitGenesis(f.ctx, *input))
	member := input.VerifierCandidateWindowMembers[0]
	key := types.NewVerifierWindowMemberKey(types.NewTaskKey(member.TaskId), member.VerifyRound, member.RankIndex)
	stored, err := f.keeper.VerifierCandidateWindowMember.Get(f.ctx, key)
	require.NoError(t, err)
	raw, err := sdk.AccAddressFromBech32(member.OperatorAddress)
	require.NoError(t, err)
	require.Equal(t, []byte(raw), stored.OperatorAddress)
	assignment := input.VerifierAssignments[0]
	assignmentKey := types.NewVerifyRoundKey(types.NewTaskKey(assignment.TaskId), assignment.VerifyRound)
	storedAssignment, err := f.keeper.VerifierAssignment.Get(f.ctx, assignmentKey)
	require.NoError(t, err)
	require.Len(t, storedAssignment.SelectedVerifiers, len(assignment.SelectedVerifiers))
	for i, selected := range assignment.SelectedVerifiers {
		selectedRaw, err := sdk.AccAddressFromBech32(selected.OperatorAddress)
		require.NoError(t, err)
		require.Equal(t, []byte(selectedRaw), storedAssignment.SelectedVerifiers[i].OperatorAddress)
	}
	exported, err := f.keeper.ExportGenesis(f.ctx)
	require.NoError(t, err)
	require.True(t, proto.Equal(input, exported))
	restarted := initFixture(t)
	require.NoError(t, restarted.keeper.InitGenesis(restarted.ctx, *exported))
	reexported, err := restarted.keeper.ExportGenesis(restarted.ctx)
	require.NoError(t, err)
	require.True(t, proto.Equal(exported, reexported))
}

func TestVerificationReceiptAddressesStoreRawBytesAndRoundTrip(t *testing.T) {
	f := initFixture(t)
	input := verifierReadyGenesisV1(t, genesisChainID(f))
	taskID := input.TaskCores[0].TaskId
	verifier := input.VerifierAssignments[0].SelectedVerifiers[0].OperatorAddress
	commitHash, err := types.DeriveCommitKey(genesisChainID(f), taskID, types.VerifyRoundV1, verifier)
	require.NoError(t, err)
	commit := types.CommitState{
		CommitKey: commitHash[:], TaskId: taskID, VerifyRound: types.VerifyRoundV1,
		VerifierOperatorAddress: verifier,
		CommitHash:              bytes.Repeat([]byte{0x98}, types.Hash32Len),
		CommitSigningDigest:     bytes.Repeat([]byte{0x99}, types.Hash32Len),
		SignatureDigest:         bytes.Repeat([]byte{0x9a}, types.Hash32Len),
		CommitHeight:            29,
		Status:                  types.CommitStatusV1_COMMIT_STATUS_V1_ACCEPTED,
	}
	result := types.ResultReceiptState{
		CommitKey: commitHash[:], TaskId: taskID, VerifyRound: types.VerifyRoundV1,
		VerifierOperatorAddress: verifier,
		MetricSummary: types.MetricSummaryV1{
			FiniteCount:            1,
			XTopkJaccardMeanFp_1E6: &types.MetricSummaryV1_TopkJaccardMeanFp_1E6{TopkJaccardMeanFp_1E6: 0},
		},
		AcceptedHeight: 31,
	}
	input.Commits = []types.CommitState{commit}
	input.ResultReceipts = []types.ResultReceiptState{result}
	require.NoError(t, f.keeper.InitGenesis(f.ctx, *input))
	key := types.NewCommitKey(commitHash[:])
	storedCommit, err := f.keeper.CommitState.Get(f.ctx, key)
	require.NoError(t, err)
	storedResult, err := f.keeper.ResultReceiptState.Get(f.ctx, key)
	require.NoError(t, err)
	raw, err := sdk.AccAddressFromBech32(verifier)
	require.NoError(t, err)
	require.Equal(t, []byte(raw), storedCommit.VerifierOperatorAddress)
	require.Equal(t, []byte(raw), storedResult.VerifierOperatorAddress)
	require.True(t, storedResult.MetricSummary.HasTopkJaccardMeanFp_1E6)
	require.False(t, storedResult.MetricSummary.HasUnionJsP99Fp_1E6)
	exported, err := f.keeper.ExportGenesis(f.ctx)
	require.NoError(t, err)
	require.True(t, proto.Equal(input, exported))
	restarted := initFixture(t)
	require.NoError(t, restarted.keeper.InitGenesis(restarted.ctx, *exported))
	reexported, err := restarted.keeper.ExportGenesis(restarted.ctx)
	require.NoError(t, err)
	require.True(t, proto.Equal(exported, reexported))
}

func TestInferReceiptPrivateProjectionPreservesEvidenceOrder(t *testing.T) {
	f := initFixture(t)
	taskID := bytes.Repeat([]byte{0xa8}, types.Hash32Len)
	state := types.InferReceiptState{
		TaskId:       taskID,
		WinnerWorker: genesisWorker,
		RequiredEvidenceCommitments: []types.EvidenceCommitmentV1{
			{EvidenceKind: shared.EvidenceKind_EVIDENCE_KIND_WORKER_VALUE_OPENING, EvidenceHashOrRoot: bytes.Repeat([]byte{0xa9}, types.Hash32Len), EncodedSizeBytes: 7},
			{EvidenceKind: shared.EvidenceKind_EVIDENCE_KIND_VERIFIER_VALUE_OPENING, EvidenceHashOrRoot: bytes.Repeat([]byte{0xaa}, types.Hash32Len), EncodedSizeBytes: 9},
		},
		EvidenceCommitmentCount: 2,
	}
	key := types.NewTaskKey(taskID)
	require.NoError(t, f.keeper.WriteInferReceipt(f.ctx, key, state))
	stored, err := f.keeper.InferReceipt.Get(f.ctx, key)
	require.NoError(t, err)
	require.Len(t, stored.RequiredEvidenceCommitments, 2)
	require.Equal(t, int32(shared.EvidenceKind_EVIDENCE_KIND_WORKER_VALUE_OPENING), stored.RequiredEvidenceCommitments[0].EvidenceKind)
	require.Equal(t, int32(shared.EvidenceKind_EVIDENCE_KIND_VERIFIER_VALUE_OPENING), stored.RequiredEvidenceCommitments[1].EvidenceKind)
	projected, err := f.keeper.ReadInferReceipt(f.ctx, key)
	require.NoError(t, err)
	require.True(t, proto.Equal(&state, &projected))
}

func TestVerificationRoundPrivateProjectionPreservesOptionalFields(t *testing.T) {
	f := initFixture(t)
	taskID := bytes.Repeat([]byte{0xab}, types.Hash32Len)
	hash := bytes.Repeat([]byte{0xac}, types.Hash32Len)
	state := types.VerificationRoundState{
		TaskId: taskID, TaskHash: hash, VerifyRound: types.ChallengeVerifyRoundV1,
		RoundId: hash, RoundOpenHeight: 1, RoundCloseDeadlineHeight: 2,
		InferReceiptRef: hash, GeneratedTokenCount: 3,
		ProfileExecutionSnapshotHash: hash, GenerationParamsDigest: hash,
		RoundEffectCount:       4,
		XOpenerAddress:         &types.VerificationRoundState_OpenerAddress{OpenerAddress: genesisUser},
		XPrevRoundFactsHash:    &types.VerificationRoundState_PrevRoundFactsHash{PrevRoundFactsHash: hash},
		XPrevRoundVerdict:      &types.VerificationRoundState_PrevRoundVerdict{PrevRoundVerdict: types.TaskVerdict_TASK_VERDICT_PASS},
		XClosedHeight:          &types.VerificationRoundState_ClosedHeight{ClosedHeight: 0},
		XResultReceiptRefsHash: &types.VerificationRoundState_ResultReceiptRefsHash{ResultReceiptRefsHash: hash},
		XConsensusClusterHash:  &types.VerificationRoundState_ConsensusClusterHash{ConsensusClusterHash: hash},
		XVerdict:               &types.VerificationRoundState_Verdict{Verdict: types.TaskVerdict_TASK_VERDICT_PASS},
		XFailureClass:          &types.VerificationRoundState_FailureClass{FailureClass: types.TaskFailureClass_TASK_FAILURE_CLASS_NONE},
		XRoundOutcome:          &types.VerificationRoundState_RoundOutcome{RoundOutcome: shared.RoundOutcomeV1_ROUND_OUTCOME_V1_CONCURRED},
		XRoundFactsHash:        &types.VerificationRoundState_RoundFactsHash{RoundFactsHash: hash},
		XRoundEffectPlanRoot:   &types.VerificationRoundState_RoundEffectPlanRoot{RoundEffectPlanRoot: hash},
		XRoundEffectRoot:       &types.VerificationRoundState_RoundEffectRoot{RoundEffectRoot: hash},
		XFundingLockHash:       &types.VerificationRoundState_FundingLockHash{FundingLockHash: hash},
		XFundingResolutionHash: &types.VerificationRoundState_FundingResolutionHash{FundingResolutionHash: hash},
	}
	key := types.NewVerifyRoundKey(types.NewTaskKey(taskID), state.VerifyRound)
	require.NoError(t, f.keeper.WriteVerificationRound(f.ctx, key, state))
	stored, err := f.keeper.VerificationRound.Get(f.ctx, key)
	require.NoError(t, err)
	raw, err := sdk.AccAddressFromBech32(genesisUser)
	require.NoError(t, err)
	require.Equal(t, []byte(raw), stored.GetOpenerAddress())
	projected, err := f.keeper.ReadVerificationRound(f.ctx, key)
	require.NoError(t, err)
	require.True(t, proto.Equal(&state, &projected))
}

func TestTaskTerminalSummaryAddressStoresRawBytesAndRoundTrips(t *testing.T) {
	f := initFixture(t)
	input := types.DefaultGenesis()
	summary := types.TaskTerminalSummaryState{
		TaskId:           bytes.Repeat([]byte{0xad}, types.Hash32Len),
		SessionId:        bytes.Repeat([]byte{0xae}, types.Hash32Len),
		TaskHash:         bytes.Repeat([]byte{0xaf}, types.Hash32Len),
		TerminalPhase:    types.TaskPhase_TASK_PHASE_SETTLED,
		Verdict:          types.TaskVerdict_TASK_VERDICT_PASS,
		FailureClass:     types.TaskFailureClass_TASK_FAILURE_CLASS_NONE,
		SettlementStatus: types.SettlementStatus_SETTLEMENT_STATUS_FINALIZED,
		FinalityStatus:   shared.TaskFinalityStatusV1_TASK_FINALITY_STATUS_V1_FINAL,
		XWinnerWorker:    &types.TaskTerminalSummaryState_WinnerWorker{WinnerWorker: genesisWorker},
		XRound2Outcome:   &types.TaskTerminalSummaryState_Round2Outcome{Round2Outcome: shared.RoundOutcomeV1_ROUND_OUTCOME_V1_CONCURRED},
		CreatedHeight:    1,
		CompactedHeight:  2,
	}
	input.TaskTerminalSummaries = []types.TaskTerminalSummaryState{summary}
	require.NoError(t, f.keeper.InitGenesis(f.ctx, *input))
	stored, err := f.keeper.TaskTerminalSummary.Get(f.ctx, types.NewTaskKey(summary.TaskId))
	require.NoError(t, err)
	raw, err := sdk.AccAddressFromBech32(genesisWorker)
	require.NoError(t, err)
	require.Equal(t, []byte(raw), stored.GetWinnerWorker())
	require.NotNil(t, stored.XRound2Outcome)
	exported, err := f.keeper.ExportGenesis(f.ctx)
	require.NoError(t, err)
	require.True(t, proto.Equal(input, exported))
	restarted := initFixture(t)
	require.NoError(t, restarted.keeper.InitGenesis(restarted.ctx, *exported))
	reexported, err := restarted.keeper.ExportGenesis(restarted.ctx)
	require.NoError(t, err)
	require.True(t, proto.Equal(exported, reexported))
}

func TestGenesisV03RejectedImportLeavesNoTaskWrites(t *testing.T) {
	f := initFixture(t)
	input := taskGenesisV1(t, genesisChainID(f))
	input.TaskCores = append(input.TaskCores, input.TaskCores[0])

	err := f.keeper.InitGenesis(f.ctx, *input)
	require.ErrorContains(t, err, "duplicate task core")
	_, err = f.keeper.Params.Get(f.ctx)
	require.ErrorIs(t, err, collections.ErrNotFound)
	has, err := f.keeper.TaskCore.Has(f.ctx, types.NewTaskKey(input.TaskCores[0].TaskId))
	require.NoError(t, err)
	require.False(t, has)
}

// The commit and result rows of an anchor-audit panel round are scoped by the
// audit row: genesis accepts them for a drawn member of that round without a
// stored Verifier assignment, refuses them otherwise, and the revealed proof
// verdict survives the round trip.
func TestPanelRoundCommitRowsAreScopedByTheAuditRow(t *testing.T) {
	f := initFixture(t)
	input := verifierReadyGenesisV1(t, genesisChainID(f))
	taskID := input.TaskCores[0].TaskId
	member := input.VerifierAssignments[0].SelectedVerifiers[0].OperatorAddress
	const panelRound = uint32(3)
	commitHash, err := types.DeriveCommitKey(genesisChainID(f), taskID, panelRound, member)
	require.NoError(t, err)
	input.Commits = []types.CommitState{{
		CommitKey: commitHash[:], TaskId: taskID, VerifyRound: panelRound, VerifierOperatorAddress: member,
		CommitHash:          bytes.Repeat([]byte{0x98}, types.Hash32Len),
		CommitSigningDigest: bytes.Repeat([]byte{0x99}, types.Hash32Len),
		SignatureDigest:     bytes.Repeat([]byte{0x9a}, types.Hash32Len),
		CommitHeight:        29, Status: types.CommitStatusV1_COMMIT_STATUS_V1_ACCEPTED,
	}}
	input.ResultReceipts = []types.ResultReceiptState{{
		CommitKey: commitHash[:], TaskId: taskID, VerifyRound: panelRound, VerifierOperatorAddress: member,
		AcceptedHeight: 31,
		ProofVerdict: &types.ProofVerdictResultV1{
			OpeningHash: bytes.Repeat([]byte{0x0c}, types.Hash32Len), ProofHash: bytes.Repeat([]byte{0x0d}, types.Hash32Len),
			Verdict:  types.AnchorVerdictV1_ANCHOR_VERDICT_V1_REJECT,
			Verdicts: []types.AnchorPositionVerdictV1{{Position: 4, Verdict: types.AnchorVerdictV1_ANCHOR_VERDICT_V1_REJECT, Reason: "band"}},
		},
	}}
	require.ErrorContains(t, input.Validate(), "references missing verifier assignment")

	audit := types.AnchorAuditState{
		TaskId: taskID, AuditMode: types.AnchorAuditModePanel,
		PanelRounds: []types.AnchorPanelRoundState{{PanelRound: panelRound, Members: []string{genesisWorker}}},
	}
	input.AnchorAudits = []types.AnchorAuditState{audit}
	require.ErrorContains(t, input.Validate(), "references missing verifier assignment", "the operator is not a member of the round")
	input.AnchorAudits[0].PanelRounds[0].Members = []string{member}
	input.AnchorAudits[0].AuditMode = 1
	require.ErrorContains(t, input.Validate(), "references missing verifier assignment", "the audit is not decided by a panel")
	input.AnchorAudits[0].AuditMode = types.AnchorAuditModePanel
	require.NoError(t, input.Validate())

	key := types.NewCommitKey(commitHash[:])
	require.NoError(t, f.keeper.WriteResultReceipt(f.ctx, key, input.ResultReceipts[0]))
	stored, err := f.keeper.ReadResultReceipt(f.ctx, key)
	require.NoError(t, err)
	require.True(t, proto.Equal(input.ResultReceipts[0].ProofVerdict, stored.ProofVerdict))
}
