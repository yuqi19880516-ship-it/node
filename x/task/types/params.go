package types

import (
	"fmt"
	"strings"
	"time"

	shared "github.com/TrueOpen/node/x/shared/types"
)

const (
	TaskParamsSchemaVersion = uint32(1)
	PartsPerMillion         = uint32(1_000_000)
	BasisPointsMaximum      = uint32(10_000)
	TaskFeeRuleVersionV2    = uint64(2)
	TaskFeePolicyVersionV1  = uint64(1)
)

// ValidateFrozenSlashBps is the single bound on the Builder fault rate that
// TaskBuilderSelectionState freezes and that BuilderObjectiveEvidenceFactV2
// carries to the Hub fault kernel. Both sides check it, because the value
// crosses a keeper boundary and neither module may assume the other's read.
func ValidateFrozenSlashBps(bps uint32) error {
	if bps > BasisPointsMaximum {
		return fmt.Errorf("frozen builder_fault_slash_bps must be <= %d, got %d", BasisPointsMaximum, bps)
	}
	return nil
}

// DefaultMaxSessionKeyBlocks is the deployment default for genesis and the
// first block after activation; it is not a protocol-wide fixed limit.
const DefaultMaxSessionKeyBlocks = uint64(604_800)

// Local defaults require deployment review before a fresh network is started.
const (
	DefaultSessionWithdrawDelayBlocks  = uint64(100)
	DefaultSessionChangeDelayBlocks    = uint64(100)
	DefaultSessionMinPrefund           = uint64(1)
	DefaultMaxActiveSessionsPerAccount = uint32(16)
)

const (
	DefaultMaxOrderSequencesPerActiveSession           = uint32(4096)
	DefaultSessionIdleTTLBlocks                        = uint64(100)
	DefaultSessionCloseTTLBlocks                       = uint64(60_480)
	DefaultSessionOrderRetentionBlocks                 = uint64(60_480)
	DefaultMaxSessionHistoryPruneItemsPerBlock         = uint32(256)
	DefaultSessionTerminalSummaryRetentionBlocks       = uint64(60_480)
	DefaultMaxSessionTerminalSummaryPruneItemsPerBlock = uint32(256)
	DefaultMaxSessionSweepPerBlock                     = uint32(1024)
	DefaultCancelOrderMinGas                           = uint64(50_000)
	DefaultVerifyOpenDeadlineBlocks                    = uint64(400)
	DefaultCommitWindowBlocks                          = uint64(20)
	DefaultRevealWindowBlocks                          = uint64(10)
	DefaultCollectionWindowBlocks                      = uint64(40)
	DefaultSettleMarginBlocks                          = uint64(10)
	DefaultSelfRescueMarginBlocks                      = uint64(10)
	DefaultMaxDeadlineSweepPerBlock                    = uint32(1024)
	DefaultMaxCandidateHandraisesPerProposal           = uint32(210)
	DefaultMaxCandidateProposalBytes                   = uint64(512 << 10)
	DefaultMaxCandidateAcceptedProposalsPerStage       = uint32(16)
	DefaultMaxCandidateUnionMembersPerStage            = uint32(4096)
	DefaultMaxCandidateStageFinalizeTasksPerBlock      = uint32(16)
	DefaultMaxCandidateStageFinalizeMembersPerBlock    = uint32(4096)
	DefaultWorkerStakeWeightPPM                        = uint32(300_000)
	DefaultWorkerPerformanceWeightPPM                  = uint32(700_000)
	DefaultVerifierStakeWeightPPM                      = uint32(200_000)
	DefaultVerifierPerformanceWeightPPM                = uint32(800_000)
	DefaultVerifierCandidateRatioPPM                   = uint32(100_000)
	DefaultVerifierCandidateWindowMin                  = uint32(4)
	DefaultVerifierCandidateWindowMax                  = uint32(21)
	DefaultKStake                                      = uint32(3)
	DefaultCandidateWeightPPMMax                       = PartsPerMillion
	DefaultMaxWeightedDrawAttemptsPerSelection         = uint32(64)
	DefaultWorkerInferTimeoutSlashBPS                  = uint32(0)
	DefaultResultRevealMissingSlashBPS                 = uint32(0)
	DefaultBuilderFaultSlashBPS                        = uint32(0)
	// ADR-0040 v6: a REJECT anchor verdict takes this share of the slashable bond D fixed at sampling.
	DefaultAnchorRejectSlashBPS = uint32(2_500)
	// ADR-0040 v6: a Worker that never opened or never proved by the deadline loses this share of D.
	DefaultAnchorTimeoutSlashBPS = uint32(500)
	// ADR-0040 v6: opening window after sampling (blocks). Default* anchor windows
	// are the fallback read into a params body recorded before the windows existed
	// (ValidateHistoricalTaskParams) and the values of the frozen DefaultTaskParams
	// body; they are never changed. A chain is started or upgraded with the
	// Recommended* windows below (RecommendedAnchorWindowBlocks).
	DefaultAnchorOpenWindowBlocks = uint64(900)
	// ADR-0040 v6: proof window after the opening deadline. Kept at 6,600 as a
	// historical value only: it is too short for a loaded Worker, see
	// RecommendedAnchorProofWindowSeconds.
	DefaultAnchorProofWindowBlocks = uint64(6_600)
	// Suggested per-model brake rule for a chain that turns it on (it is off
	// while anchor_brake_min_cases is zero): three REJECT verdicts in a
	// settlement period, at three times the mean rate of the seven periods
	// before it.
	RecommendedAnchorBrakeMinCases        = uint32(3)
	RecommendedAnchorBrakeMultipleX1000   = uint32(3_000)
	RecommendedAnchorBrakeBaselinePeriods = uint32(7)
	// MaxAnchorBrakeBaselinePeriods bounds the periods read for a baseline.
	MaxAnchorBrakeBaselinePeriods = uint32(64)
	// RecommendedAnchorOpenWindowSeconds is the time a Worker has to open the
	// sampled rows: 15 minutes.
	RecommendedAnchorOpenWindowSeconds = uint64(900)
	// RecommendedAnchorProofWindowSeconds sizes the proof window for a fully loaded
	// single-GPU Worker that must wait for the previous epoch's proof before proving
	// its own: the production registration measured 51–67 min per epoch on an A40
	// with 61 cores, so two epochs plus the opening window and margin need
	// ~9,200 s; 10,000 s are given. The historical 6,600 blocks (sized for
	// 2×45 min) made the second epoch miss its deadline under load (audit D-F1,
	// 2026-11-09): an honest Worker would be slashed anchor_timeout.
	RecommendedAnchorProofWindowSeconds = uint64(10_000)
	// RecommendedAnchorVerdictWindowSeconds sizes the validator voting window: a
	// Worker may record its proof at the very end of the proof window, and a
	// validator (no GPU, no weights) measured 352 s for a one-task epoch and
	// 2,364 s for three tasks plus material fetches, so the historical 900 blocks
	// could expire mid-verification and pay a NO_VERDICT task (audit A-H1,
	// 2026-11-09). One hour.
	RecommendedAnchorVerdictWindowSeconds = uint64(3_600)
	// AnchorWindowReferenceBlockMillis is the block time the Recommended*Blocks
	// constants are stated for: 500 ms. The anchor windows are counted in blocks
	// while the work they bound (opening, proving, verifying) takes wall-clock
	// time, so the block counts hold only at this block time. A chain that
	// produces blocks slower than this gets proportionally longer windows, which
	// only gives an honest Worker more time; a network that wants the windows
	// to equal the recommended times must use RecommendedAnchorWindowBlocks with
	// its own block time and set the result through genesis or governance.
	AnchorWindowReferenceBlockMillis = uint64(500)
	// Recommended*WindowBlocks are the Recommended*WindowSeconds at the reference
	// block time. The anchor upgrade and the genesis cold start write these; a
	// stock genesis carries them (DefaultGenesis and the seeds under config/).
	RecommendedAnchorOpenWindowBlocks    = RecommendedAnchorOpenWindowSeconds * 1000 / AnchorWindowReferenceBlockMillis
	RecommendedAnchorProofWindowBlocks   = RecommendedAnchorProofWindowSeconds * 1000 / AnchorWindowReferenceBlockMillis
	RecommendedAnchorVerdictWindowBlocks = RecommendedAnchorVerdictWindowSeconds * 1000 / AnchorWindowReferenceBlockMillis
	// Two-step anchor sampling. There is no Default* value for either
	// parameter: both are zero unless a network sets them, and zero leaves every
	// Profile on one-step sampling. The Recommended* values are what a network
	// that enables the flow should start from, and what the chain itself falls
	// back to for a task of a two-step Profile whose frozen parameters carry
	// none (it never falls back to one-step sampling for such a task).
	//
	// RecommendedAnchorListWindowSeconds is the time a selected Worker has to
	// record its commitment list: the same as the opening window. The position
	// draw follows the list message, not the end of the window, so a long window
	// costs a Worker that records its list nothing.
	RecommendedAnchorListWindowSeconds = uint64(900)
	RecommendedAnchorListWindowBlocks  = RecommendedAnchorListWindowSeconds * 1000 / AnchorWindowReferenceBlockMillis
	// RecommendedAnchorPositionBeaconBlocks is the number of consecutive block
	// beacons aggregated for the position draw. It is a starting value for a
	// small validator set, not a derived bound: it must exceed the longest run of
	// consecutive proposer slots a group below the fault threshold can hold.
	RecommendedAnchorPositionBeaconBlocks = uint32(8)
	// AnchorPositionBeaconBlocksMinimum and Maximum bound that number whenever
	// two-step sampling is configured. Two is the least that makes the value
	// unknown to the proposer of the block that includes the list.
	AnchorPositionBeaconBlocksMinimum = uint32(2)
	AnchorPositionBeaconBlocksMaximum = uint32(256)
	// AnchorPositionDrawGraceBlocks is the slack the chain gives itself for the
	// position draw of a two-step audit, on top of the list window and the
	// beacon blocks. It is added to the verdict deadline fixed at selection, and
	// the draw is allowed as long as the full opening, proof and verdict windows
	// still end by that deadline. Without it a Worker that records its list in
	// the last block of the list window gets a draw only if EndBlock visits the
	// audit in exactly one block and every contributing beacon is good: one
	// block of delay would end the audit NO_VERDICT. The grace belongs to the
	// chain alone: it shortens no window of the Worker and does not depend on
	// the height the Worker chose for its list. It is a constant of the
	// protocol, not a governed parameter; it equals the largest beacon count, so
	// that one full restarted beacon window always fits, whatever the count.
	AnchorPositionDrawGraceBlocks = uint64(AnchorPositionBeaconBlocksMaximum)
	// ADR-0040 v5: floor of the per-task audit probability (5%). The floor must
	// be positive: with a floor of zero a task whose order is worth nothing to
	// cheat on would never be audited.
	DefaultAnchorAuditMinRateBPS = uint32(500)
	// ADR-0040 v5: risk margin k in s = kR/(D+kR); 10000 = 1x.
	DefaultAnchorAuditRiskMarginBPS = uint32(10_000)
	// ADR-0040 v6: validator voting window after the proof deadline (blocks).
	// Historical value only, see RecommendedAnchorVerdictWindowSeconds.
	DefaultAnchorVerdictWindowBlocks                = uint64(900)
	DefaultMaxEvidenceRetentionBlocks               = uint64(1000)
	DefaultMaxInferEvidenceCommitmentsPerReceipt    = uint32(32)
	DefaultMaxInferReceiptCommitmentBytes           = uint64(8 << 10)
	DefaultMaxSupportedEvidenceSchemaVersions       = uint32(16)
	DefaultMaxSupportedLeafOrderingVersions         = uint32(16)
	DefaultMaxOutputMMRLeaves                       = uint64(65_536)
	DefaultMinOutputStreamFrameBytes                = uint32(256)
	DefaultMaxWorkerEvidenceBytesV1                 = uint64(1 << 20)
	DefaultVerifierValueEvidenceWindowBlocks        = uint64(120)
	DefaultMaxVerifierValueEvidencePositions        = uint32(64)
	DefaultMaxVerifierValueEvidenceBytes            = uint64(1 << 20)
	DefaultMaxTaskCleanupItemsPerBlock              = uint32(1024)
	DefaultTaskTerminalSummaryRetentionBlocks       = uint64(60_480)
	DefaultMaxTaskTerminalSummaryPruneItemsPerBlock = uint32(256)
	DefaultMaxEpochTaskSummaryItemsPerBlock         = uint32(256)
	DefaultMaxEpochTaskSummarySupportCandidates     = uint32(64)
	DefaultMaxEpochTaskSummaryBytes                 = uint64(64 << 10)
	DefaultMaxTaskFailureClassPruneItemsPerBlock    = uint32(256)
	DefaultMaxBatchCommitItems                      = uint32(512)
	DefaultMaxBatchResultItems                      = uint32(512)
	DefaultMaxBatchCommitBytes                      = uint64(512 << 10)
	DefaultMaxBatchResultBytes                      = uint64(512 << 10)
	DefaultStopSequenceMaxItems                     = uint32(16)
	DefaultStopSequenceMaxBytesEach                 = uint32(128)
	DefaultStopSequenceMaxTotalBytes                = uint32(1024)
	DefaultStopTokenMaxItems                        = uint32(64)
	DefaultTopKMax                                  = uint32(1000)
	DefaultGenerationMaxOutputTokens                = uint64(131_072)
	DefaultMaxRoundEffectItemsPerBlock              = uint32(1024)
)

const (
	MaxSessionRowsLimit                       = uint32(1_000_000)
	MaxCancelOrderMinGasLimit                 = uint64(10_000_000)
	MaxSessionTTLLimit                        = uint64(31_536_000)
	MaxRetentionBlocksLimit                   = uint64(31_536_000)
	MaxVisitedItemsPerBlockLimit              = uint32(100_000)
	MaxVerificationWindowBlocksLimit          = uint64(1_000_000)
	MaxCandidateProposalBytesLimit            = uint64(4 << 20)
	MaxCandidateProposalItemsLimit            = uint32(65_536)
	MaxCandidateUnionMembersLimit             = uint32(65_536)
	MaxWeightedDrawAttemptsLimit              = uint32(4096)
	MaxEvidenceRetentionBlocksLimit           = uint64(31_536_000)
	MaxInferEvidenceCommitmentsLimit          = uint32(1024)
	MaxInferReceiptCommitmentBytesLimit       = uint64(1 << 20)
	MaxSupportedVersionCatalogEntriesLimit    = uint32(256)
	MaxSupportedVersionTokenBytes             = 64
	MaxBatchItemsLimit                        = uint32(10_000)
	MaxBatchBytesLimit                        = uint64(4 << 20)
	MaxGenerationCollectionItemsLimit         = uint32(4096)
	MaxGenerationElementBytesLimit            = uint32(4096)
	MaxGenerationTotalBytesLimit              = uint32(1 << 20)
	MaxGenerationTopKLimit                    = uint32(1_000_000)
	MaxGenerationOutputTokensLimit            = uint64(8_388_607)
	MaxEpochTaskSummarySupportCandidatesLimit = uint32(4096)
	MaxEpochTaskSummaryBytesLimit             = uint64(1 << 20)
)

func DefaultTaskParams() TaskParamsV1 {
	return TaskParamsV1{
		SchemaVersion: TaskParamsSchemaVersion,
		Session: SessionParamsV1{
			MaxOrderSequencesPerActiveSession:           DefaultMaxOrderSequencesPerActiveSession,
			SessionIdleTtlBlocks:                        DefaultSessionIdleTTLBlocks,
			SessionCloseTtlBlocks:                       DefaultSessionCloseTTLBlocks,
			SessionOrderRetentionBlocks:                 DefaultSessionOrderRetentionBlocks,
			MaxSessionHistoryPruneItemsPerBlock:         DefaultMaxSessionHistoryPruneItemsPerBlock,
			SessionTerminalSummaryRetentionBlocks:       DefaultSessionTerminalSummaryRetentionBlocks,
			MaxSessionTerminalSummaryPruneItemsPerBlock: DefaultMaxSessionTerminalSummaryPruneItemsPerBlock,
			MaxSessionSweepPerBlock:                     DefaultMaxSessionSweepPerBlock,
			CancelOrderMinGas:                           DefaultCancelOrderMinGas,
			MaxSessionKeyBlocks:                         DefaultMaxSessionKeyBlocks,
			SessionWithdrawDelayBlocks:                  DefaultSessionWithdrawDelayBlocks,
			SessionChangeDelayBlocks:                    DefaultSessionChangeDelayBlocks,
			SessionMinPrefund:                           shared.NewAmount(DefaultSessionMinPrefund),
			MaxActiveSessionsPerAccount:                 DefaultMaxActiveSessionsPerAccount,
		},
		Deadlines: TaskDeadlineParamsV1{
			VerifyOpenDeadlineBlocks: DefaultVerifyOpenDeadlineBlocks,
			CommitWindowBlocks:       DefaultCommitWindowBlocks,
			RevealWindowBlocks:       DefaultRevealWindowBlocks,
			CollectionWindowBlocks:   DefaultCollectionWindowBlocks,
			SettleMarginBlocks:       DefaultSettleMarginBlocks,
			SelfRescueMarginBlocks:   DefaultSelfRescueMarginBlocks,
			MaxDeadlineSweepPerBlock: DefaultMaxDeadlineSweepPerBlock,
		},
		Proposals: TaskProposalParamsV1{
			MaxCandidateHandraisesPerProposal:        DefaultMaxCandidateHandraisesPerProposal,
			MaxCandidateProposalBytes:                DefaultMaxCandidateProposalBytes,
			MaxCandidateAcceptedProposalsPerStage:    DefaultMaxCandidateAcceptedProposalsPerStage,
			MaxCandidateUnionMembersPerStage:         DefaultMaxCandidateUnionMembersPerStage,
			MaxCandidateStageFinalizeTasksPerBlock:   DefaultMaxCandidateStageFinalizeTasksPerBlock,
			MaxCandidateStageFinalizeMembersPerBlock: DefaultMaxCandidateStageFinalizeMembersPerBlock,
		},
		Weights: CandidateWeightParamsV1{
			WorkerStakeWeightPpm:                DefaultWorkerStakeWeightPPM,
			WorkerPerformanceWeightPpm:          DefaultWorkerPerformanceWeightPPM,
			VerifierStakeWeightPpm:              DefaultVerifierStakeWeightPPM,
			VerifierPerformanceWeightPpm:        DefaultVerifierPerformanceWeightPPM,
			VerifierCandidateRatioPpm:           DefaultVerifierCandidateRatioPPM,
			VerifierCandidateWindowMin:          DefaultVerifierCandidateWindowMin,
			VerifierCandidateWindowMax:          DefaultVerifierCandidateWindowMax,
			SelectedVerifierCount:               SelectedVerifierCountV1,
			KStake:                              DefaultKStake,
			CandidateWeightPpmMax:               DefaultCandidateWeightPPMMax,
			MaxWeightedDrawAttemptsPerSelection: DefaultMaxWeightedDrawAttemptsPerSelection,
		},
		Verification: VerificationParamsV1{
			WorkerInferTimeoutSlashBps:  DefaultWorkerInferTimeoutSlashBPS,
			ResultRevealMissingSlashBps: DefaultResultRevealMissingSlashBPS,
			BuilderFaultSlashBps:        DefaultBuilderFaultSlashBPS,
			AnchorRejectSlashBps:        DefaultAnchorRejectSlashBPS,
			AnchorVerdictWindowBlocks:   DefaultAnchorVerdictWindowBlocks,
			AnchorAuditMinRateBps:       DefaultAnchorAuditMinRateBPS,
			AnchorAuditRiskMarginBps:    DefaultAnchorAuditRiskMarginBPS,
			AnchorOpenWindowBlocks:      DefaultAnchorOpenWindowBlocks,
			AnchorProofWindowBlocks:     DefaultAnchorProofWindowBlocks,
			AnchorTimeoutSlashBps:       DefaultAnchorTimeoutSlashBPS,
		},
		Evidence: EvidenceLimitParamsV1{
			MaxEvidenceRetentionBlocks:            DefaultMaxEvidenceRetentionBlocks,
			MaxInferEvidenceCommitmentsPerReceipt: DefaultMaxInferEvidenceCommitmentsPerReceipt,
			MaxInferReceiptCommitmentBytes:        DefaultMaxInferReceiptCommitmentBytes,
			MaxSupportedEvidenceSchemaVersions:    DefaultMaxSupportedEvidenceSchemaVersions,
			MaxSupportedLeafOrderingVersions:      DefaultMaxSupportedLeafOrderingVersions,
			MaxOutputMmrLeaves:                    DefaultMaxOutputMMRLeaves,
			MinOutputStreamFrameBytes:             DefaultMinOutputStreamFrameBytes,
			MaxWorkerEvidenceBytesV1:              DefaultMaxWorkerEvidenceBytesV1,
			VerifierValueEvidenceWindowBlocks:     DefaultVerifierValueEvidenceWindowBlocks,
			MaxVerifierValueEvidencePositions:     DefaultMaxVerifierValueEvidencePositions,
			MaxVerifierValueEvidenceBytes:         DefaultMaxVerifierValueEvidenceBytes,
		},
		Cleanup: TaskCleanupParamsV1{
			MaxTaskCleanupItemsPerBlock:              DefaultMaxTaskCleanupItemsPerBlock,
			TaskTerminalSummaryRetentionBlocks:       DefaultTaskTerminalSummaryRetentionBlocks,
			MaxTaskTerminalSummaryPruneItemsPerBlock: DefaultMaxTaskTerminalSummaryPruneItemsPerBlock,
			MaxEpochTaskSummaryItemsPerBlock:         DefaultMaxEpochTaskSummaryItemsPerBlock,
			MaxEpochTaskSummarySupportCandidates:     DefaultMaxEpochTaskSummarySupportCandidates,
			MaxEpochTaskSummaryBytes:                 DefaultMaxEpochTaskSummaryBytes,
			MaxTaskFailureClassPruneItemsPerBlock:    DefaultMaxTaskFailureClassPruneItemsPerBlock,
		},
		Batch: BatchParamsV1{
			MaxBatchCommitItems: DefaultMaxBatchCommitItems,
			MaxBatchResultItems: DefaultMaxBatchResultItems,
			MaxBatchCommitBytes: DefaultMaxBatchCommitBytes,
			MaxBatchResultBytes: DefaultMaxBatchResultBytes,
		},
		Generation: GenerationLimitParamsV1{
			StopSequenceMaxItems:      DefaultStopSequenceMaxItems,
			StopSequenceMaxBytesEach:  DefaultStopSequenceMaxBytesEach,
			StopSequenceMaxTotalBytes: DefaultStopSequenceMaxTotalBytes,
			StopTokenMaxItems:         DefaultStopTokenMaxItems,
			TopKMax:                   DefaultTopKMax,
			MaxOutputTokens:           DefaultGenerationMaxOutputTokens,
		},
		Fee: TaskFeeParamsV1{
			FeeRuleVersion: TaskFeeRuleVersionV2, FeePolicyVersion: TaskFeePolicyVersionV1,
			MaxReimbursableFeePerGasDenominator: 1,
			MaxReimbursementPerTx:               shared.NewAmount(0), MaxReimbursementPerTask: shared.NewAmount(0),
		},
		Challenge: ChallengeParamsV1{
			MaxVerifyRound: 2, MaxOpenRoundPerTask: 1, ChallengeVerifierCount: SelectedVerifierCountV1,
			ChallengeOpenBond: shared.NewAmount(0), CandidateWindowDelayBlocks: 1, HandraiseWindowBlocks: 1,
			AssignmentDelayBlocks: 1, CommitWindowBlocks: DefaultCommitWindowBlocks,
			RevealWindowBlocks: DefaultRevealWindowBlocks, MaxRoundEffectItemsPerBlock: DefaultMaxRoundEffectItemsPerBlock,
		},
		Dispatch: DefaultDispatchParams(),
	}
}

// AnchorWindowBlockTime is the block time assumed by the anchor windows that
// the anchor upgrade and the genesis cold start write (WithAnchorDefaults): the
// reference block time of the Recommended*WindowBlocks constants. Both paths run
// inside consensus and cannot read a node's block time, so the assumption is
// fixed here; a network with another block time must replace the windows by
// governance before the first anchor Profile is registered.
const AnchorWindowBlockTime = time.Duration(AnchorWindowReferenceBlockMillis) * time.Millisecond

// RecommendedAnchorWindowBlocks converts the recommended opening, proof and
// verdict windows (Recommended*WindowSeconds) into blocks at blockTime, rounding
// up so a window is never shorter than the time it stands for. A non-positive
// blockTime reads as the reference block time. Each result is capped at
// AnchorWindowBlocksMaximum.
//
// The chain itself only ever calls it with AnchorWindowBlockTime (the upgrade
// and the cold start cannot read a node's block time). The parameter is the
// documented entry point for a network with another block time: its operators
// call this with their block time and put the three results into genesis or a
// governance params update.
func RecommendedAnchorWindowBlocks(blockTime time.Duration) (open, proof, verdict uint64) {
	if blockTime <= 0 {
		blockTime = AnchorWindowBlockTime
	}
	step := uint64(blockTime)
	blocks := func(seconds uint64) uint64 {
		// seconds are the small Recommended* constants: no overflow in nanoseconds.
		window := (seconds*uint64(time.Second) + step - 1) / step
		if window > AnchorWindowBlocksMaximum {
			return AnchorWindowBlocksMaximum
		}
		return window
	}
	return blocks(RecommendedAnchorOpenWindowSeconds), blocks(RecommendedAnchorProofWindowSeconds), blocks(RecommendedAnchorVerdictWindowSeconds)
}

// WithRecommendedAnchorWindows returns p with the three anchor windows set to
// the recommended sizes at AnchorWindowBlockTime, whatever p carried.
func (p TaskParamsV1) WithRecommendedAnchorWindows() TaskParamsV1 {
	v := &p.Verification
	v.AnchorOpenWindowBlocks, v.AnchorProofWindowBlocks, v.AnchorVerdictWindowBlocks = RecommendedAnchorWindowBlocks(AnchorWindowBlockTime)
	return p
}

// WithAnchorDefaults returns p with the ADR-0040 anchor parameters filled where
// the body predates them (the opening window is zero): the default slash shares,
// audit floor and risk margin, and the recommended windows at
// AnchorWindowBlockTime. The windows are deliberately not the Default*Window
// constants, which are too short for an honest Worker under load and are kept
// only as historical values. A body that already carries anchor windows is
// returned unchanged. Genesis validation and InitGenesis accept a pre-anchor
// body through it, and the anchor upgrade writes exactly this (audit F-P1-5,
// 2026-11-09).
func (p TaskParamsV1) WithAnchorDefaults() TaskParamsV1 {
	if p.Verification.AnchorOpenWindowBlocks != 0 {
		return p
	}
	d := DefaultTaskParams().Verification
	v := &p.Verification
	v.AnchorRejectSlashBps, v.AnchorTimeoutSlashBps = d.AnchorRejectSlashBps, d.AnchorTimeoutSlashBps
	v.AnchorAuditMinRateBps, v.AnchorAuditRiskMarginBps = d.AnchorAuditMinRateBps, d.AnchorAuditRiskMarginBps
	return p.WithRecommendedAnchorWindows()
}

// RepairAnchorParams fills the anchor parameters a pre-anchor body lacks
// (WithAnchorDefaults) and then applies the repairs an anchor upgrade may make
// on its own so that the body validates under the new rules; each repair is
// described in the returned notes. It never changes a governance-chosen anchor
// value that is valid. Run it offline on the live params before the upgrade
// height: a body it cannot repair would halt the upgrade (audit F-P1-4,
// 2026-11-09).
func RepairAnchorParams(p TaskParamsV1) (TaskParamsV1, []string) {
	p = p.WithAnchorDefaults()
	var notes []string
	if p.Verification.AnchorAuditMinRateBps == 0 {
		notes = append(notes, fmt.Sprintf("verification.anchor_audit_min_rate_bps 0 is not a valid audit floor: raised to %d", DefaultAnchorAuditMinRateBPS))
		p.Verification.AnchorAuditMinRateBps = DefaultAnchorAuditMinRateBPS
	}
	if total := p.AnchorAuditLifeBlocks(); total >= p.Cleanup.TaskTerminalSummaryRetentionBlocks {
		want := DefaultTaskTerminalSummaryRetentionBlocks
		if want <= total {
			want = total + 1
		}
		notes = append(notes, fmt.Sprintf("cleanup.task_terminal_summary_retention_blocks %d is not longer than the anchor windows (%d): raised to %d",
			p.Cleanup.TaskTerminalSummaryRetentionBlocks, total, want))
		p.Cleanup.TaskTerminalSummaryRetentionBlocks = want
	}
	return p, notes
}

// HasAnchorParams reports whether the body carries the ADR-0040 anchor
// parameters.
func (p TaskParamsV1) HasAnchorParams() bool {
	return p.Verification.AnchorOpenWindowBlocks != 0
}

func (p TaskParamsV1) Validate() error {
	return p.validate(p.AnchorAuditLifeBlocks())
}

// validate checks the body; anchorLife is the audit life the task retention
// must exceed: AnchorTotalWindowBlocks for a body that is to be put in force,
// the bound as it was recorded for a body kept as history
// (ValidateHistoricalTaskParams).
func (p TaskParamsV1) validate(anchorLife uint64) error {
	if p.SchemaVersion != TaskParamsSchemaVersion {
		return fmt.Errorf("schema_version must be %d", TaskParamsSchemaVersion)
	}
	if err := validateSessionParams(p.Session); err != nil {
		return err
	}
	if err := validateDeadlineParams(p.Deadlines); err != nil {
		return err
	}
	if err := validateProposalParams(p.Proposals); err != nil {
		return err
	}
	if err := validateWeightParams(p.Weights); err != nil {
		return err
	}
	if err := validateVerificationParams(p.Verification); err != nil {
		return err
	}
	if anchorLife >= p.Cleanup.TaskTerminalSummaryRetentionBlocks {
		return fmt.Errorf("verification anchor windows (%d blocks, the longest life of an anchor audit) must be shorter than cleanup.task_terminal_summary_retention_blocks",
			anchorLife)
	}
	if err := validateEvidenceParams(p.Evidence); err != nil {
		return err
	}
	if err := validateCleanupParams(p.Cleanup); err != nil {
		return err
	}
	if err := validateBatchParams(p.Batch); err != nil {
		return err
	}
	if err := validateGenerationParams(p.Generation); err != nil {
		return err
	}
	if err := validateFeeParams(p.Fee); err != nil {
		return err
	}
	if err := validateChallengeParams(p.Challenge, p.Weights.SelectedVerifierCount); err != nil {
		return err
	}
	if p.Evidence.MaxEvidenceRetentionBlocks < p.Dispatch.DispatchChallengeWindowBlocks {
		return fmt.Errorf("evidence.max_evidence_retention_blocks must cover the dispatch challenge window")
	}
	return validateDispatchParams(p.Dispatch, p.Session)
}

func validateFeeParams(p TaskFeeParamsV1) error {
	if p.FeeRuleVersion != TaskFeeRuleVersionV2 {
		return fmt.Errorf("fee.fee_rule_version must be %d", TaskFeeRuleVersionV2)
	}
	if p.FeePolicyVersion != TaskFeePolicyVersionV1 {
		return fmt.Errorf("fee.fee_policy_version must be %d", TaskFeePolicyVersionV1)
	}
	if p.MaintenanceRateBps > BasisPointsMaximum || p.MaxReimbursableFeePerGasDenominator == 0 {
		return fmt.Errorf("fee maintenance rate or reimbursement rate is invalid")
	}
	if _, err := shared.ParseAmount(p.MaxReimbursementPerTx); err != nil {
		return fmt.Errorf("fee.max_reimbursement_per_tx: %w", err)
	}
	if _, err := shared.ParseAmount(p.MaxReimbursementPerTask); err != nil {
		return fmt.Errorf("fee.max_reimbursement_per_task: %w", err)
	}
	return nil
}

func validateChallengeParams(p ChallengeParamsV1, selectedVerifierCount uint32) error {
	if p.MaxVerifyRound != ChallengeVerifyRoundV1 || p.MaxOpenRoundPerTask != 1 ||
		p.ChallengeVerifierCount < selectedVerifierCount || p.ChallengeVerifierCount == 0 {
		return fmt.Errorf("challenge round limits are invalid")
	}
	if _, err := shared.ParseAmount(p.ChallengeOpenBond); err != nil {
		return fmt.Errorf("challenge.challenge_open_bond: %w", err)
	}
	if p.ChallengeInconclusiveBondSlashBps > BasisPointsMaximum || p.ChallengeFaultSlashBps > BasisPointsMaximum {
		return fmt.Errorf("challenge slash bps exceeds %d", BasisPointsMaximum)
	}
	for _, item := range []struct {
		name  string
		value uint64
	}{
		{"candidate_window_delay_blocks", p.CandidateWindowDelayBlocks},
		{"handraise_window_blocks", p.HandraiseWindowBlocks},
		{"assignment_delay_blocks", p.AssignmentDelayBlocks},
		{"commit_window_blocks", p.CommitWindowBlocks},
		{"reveal_window_blocks", p.RevealWindowBlocks},
	} {
		if item.value == 0 || item.value > MaxVerificationWindowBlocksLimit {
			return fmt.Errorf("challenge.%s must be in 1..%d", item.name, MaxVerificationWindowBlocksLimit)
		}
	}
	if _, overflow := shared.CheckedSumUint64(
		p.CandidateWindowDelayBlocks, p.HandraiseWindowBlocks, p.AssignmentDelayBlocks,
		p.CommitWindowBlocks, p.RevealWindowBlocks,
	); overflow {
		return fmt.Errorf("challenge round window overflows")
	}
	return positiveUint32("challenge.max_round_effect_items_per_block", p.MaxRoundEffectItemsPerBlock, MaxVisitedItemsPerBlockLimit)
}

func validateSessionParams(p SessionParamsV1) error {
	if p.MaxSessionKeyBlocks == 0 {
		return fmt.Errorf("session.max_session_key_blocks must be positive")
	}
	if err := positiveUint32("session.max_order_sequences_per_active_session", p.MaxOrderSequencesPerActiveSession, MaxSessionRowsLimit); err != nil {
		return err
	}
	if err := positiveUint64("session.session_idle_ttl_blocks", p.SessionIdleTtlBlocks, MaxSessionTTLLimit); err != nil {
		return err
	}
	if err := positiveUint64("session.session_close_ttl_blocks", p.SessionCloseTtlBlocks, MaxSessionTTLLimit); err != nil {
		return err
	}
	if p.SessionCloseTtlBlocks <= p.SessionIdleTtlBlocks {
		return fmt.Errorf("session.session_close_ttl_blocks must be greater than session.session_idle_ttl_blocks")
	}
	if err := positiveUint64("session.session_order_retention_blocks", p.SessionOrderRetentionBlocks, MaxRetentionBlocksLimit); err != nil {
		return err
	}
	if err := positiveUint32("session.max_session_history_prune_items_per_block", p.MaxSessionHistoryPruneItemsPerBlock, MaxVisitedItemsPerBlockLimit); err != nil {
		return err
	}
	if err := positiveUint64("session.session_terminal_summary_retention_blocks", p.SessionTerminalSummaryRetentionBlocks, MaxRetentionBlocksLimit); err != nil {
		return err
	}
	if err := positiveUint32("session.max_session_terminal_summary_prune_items_per_block", p.MaxSessionTerminalSummaryPruneItemsPerBlock, MaxVisitedItemsPerBlockLimit); err != nil {
		return err
	}
	if err := positiveUint32("session.max_session_sweep_per_block", p.MaxSessionSweepPerBlock, MaxVisitedItemsPerBlockLimit); err != nil {
		return err
	}
	if err := positiveUint64("session.cancel_order_min_gas", p.CancelOrderMinGas, MaxCancelOrderMinGasLimit); err != nil {
		return err
	}
	if err := positiveUint64("session.session_withdraw_delay_blocks", p.SessionWithdrawDelayBlocks, MaxRetentionBlocksLimit); err != nil {
		return err
	}
	if err := positiveUint64("session.session_change_delay_blocks", p.SessionChangeDelayBlocks, MaxRetentionBlocksLimit); err != nil {
		return err
	}
	if amount, err := shared.ParseAmount(p.SessionMinPrefund); err != nil || amount == 0 {
		return fmt.Errorf("session.session_min_prefund must be a canonical positive amount")
	}
	return positiveUint32("session.max_active_sessions_per_account", p.MaxActiveSessionsPerAccount, MaxSessionRowsLimit)
}

func validateDeadlineParams(p TaskDeadlineParamsV1) error {
	for _, item := range []struct {
		name  string
		value uint64
	}{
		{"deadlines.verify_open_deadline_blocks", p.VerifyOpenDeadlineBlocks},
		{"deadlines.commit_window_blocks", p.CommitWindowBlocks},
		{"deadlines.reveal_window_blocks", p.RevealWindowBlocks},
		{"deadlines.collection_window_blocks", p.CollectionWindowBlocks},
		{"deadlines.settle_margin_blocks", p.SettleMarginBlocks},
		{"deadlines.self_rescue_margin_blocks", p.SelfRescueMarginBlocks},
	} {
		if err := positiveUint64(item.name, item.value, MaxVerificationWindowBlocksLimit); err != nil {
			return err
		}
	}
	collectionMinimum, overflow := shared.CheckedSumUint64(
		p.CommitWindowBlocks,
		p.RevealWindowBlocks,
		p.SettleMarginBlocks,
	)
	if overflow {
		return fmt.Errorf("deadlines collection window lower bound overflows")
	}
	if p.CollectionWindowBlocks < collectionMinimum {
		return fmt.Errorf(
			"deadlines.collection_window_blocks must be at least commit_window_blocks + reveal_window_blocks + settle_margin_blocks (%d)",
			collectionMinimum,
		)
	}
	return positiveUint32("deadlines.max_deadline_sweep_per_block", p.MaxDeadlineSweepPerBlock, MaxVisitedItemsPerBlockLimit)
}

// ValidateVerifyOpenClock checks the Task/Hub clock relation without importing
// Hub types into this package.
func ValidateVerifyOpenClock(p TaskDeadlineParamsV1, deltaWBlocks, builderProposalWindowBlocks uint64) error {
	return shared.ValidateVerifyOpenClock(p.VerifyOpenDeadlineBlocks, p.SelfRescueMarginBlocks, deltaWBlocks, builderProposalWindowBlocks)
}

func ValidateSessionCloseHorizon(p TaskParamsV1, challengeOpenWindowBlocks uint64) error {
	required, overflow := shared.CheckedSumUint64(
		p.Deadlines.VerifyOpenDeadlineBlocks,
		p.Deadlines.CommitWindowBlocks,
		p.Deadlines.RevealWindowBlocks,
		p.Deadlines.CollectionWindowBlocks,
		p.Deadlines.SettleMarginBlocks,
		challengeOpenWindowBlocks,
		p.Evidence.MaxEvidenceRetentionBlocks,
	)
	if overflow {
		return fmt.Errorf("session close horizon lower bound overflows")
	}
	if p.Session.SessionCloseTtlBlocks <= required {
		return fmt.Errorf("session.session_close_ttl_blocks must be greater than responsibility horizon %d", required)
	}
	return nil
}

func validateProposalParams(p TaskProposalParamsV1) error {
	if err := positiveUint32("proposals.max_candidate_handraises_per_proposal", p.MaxCandidateHandraisesPerProposal, MaxCandidateProposalItemsLimit); err != nil {
		return err
	}
	if err := positiveUint64("proposals.max_candidate_proposal_bytes", p.MaxCandidateProposalBytes, MaxCandidateProposalBytesLimit); err != nil {
		return err
	}
	if err := positiveUint32("proposals.max_candidate_accepted_proposals_per_stage", p.MaxCandidateAcceptedProposalsPerStage, MaxCandidateProposalItemsLimit); err != nil {
		return err
	}
	if err := positiveUint32("proposals.max_candidate_union_members_per_stage", p.MaxCandidateUnionMembersPerStage, MaxCandidateUnionMembersLimit); err != nil {
		return err
	}
	if p.MaxCandidateHandraisesPerProposal > p.MaxCandidateUnionMembersPerStage {
		return fmt.Errorf("proposals.max_candidate_handraises_per_proposal must not exceed proposals.max_candidate_union_members_per_stage")
	}
	if err := positiveUint32("proposals.max_candidate_stage_finalize_tasks_per_block", p.MaxCandidateStageFinalizeTasksPerBlock, MaxVisitedItemsPerBlockLimit); err != nil {
		return err
	}
	return positiveUint32("proposals.max_candidate_stage_finalize_members_per_block", p.MaxCandidateStageFinalizeMembersPerBlock, MaxVisitedItemsPerBlockLimit)
}

func validateWeightParams(p CandidateWeightParamsV1) error {
	if uint64(p.WorkerStakeWeightPpm)+uint64(p.WorkerPerformanceWeightPpm) != uint64(PartsPerMillion) {
		return fmt.Errorf("weights worker weights must sum to %d", PartsPerMillion)
	}
	if uint64(p.VerifierStakeWeightPpm)+uint64(p.VerifierPerformanceWeightPpm) != uint64(PartsPerMillion) {
		return fmt.Errorf("weights verifier weights must sum to %d", PartsPerMillion)
	}
	if p.VerifierCandidateRatioPpm == 0 || p.VerifierCandidateRatioPpm > PartsPerMillion {
		return fmt.Errorf("weights.verifier_candidate_ratio_ppm must be in 1..%d", PartsPerMillion)
	}
	if p.VerifierCandidateWindowMin == 0 || p.VerifierCandidateWindowMax < p.VerifierCandidateWindowMin {
		return fmt.Errorf("weights verifier candidate window is invalid")
	}
	if p.SelectedVerifierCount != SelectedVerifierCountV1 {
		return fmt.Errorf("weights.selected_verifier_count must be %d", SelectedVerifierCountV1)
	}
	if p.VerifierCandidateWindowMax < p.SelectedVerifierCount {
		return fmt.Errorf("weights.verifier_candidate_window_max must cover selected_verifier_count")
	}
	if p.KStake != DefaultKStake {
		return fmt.Errorf("weights.k_stake must be %d", DefaultKStake)
	}
	if p.CandidateWeightPpmMax != PartsPerMillion {
		return fmt.Errorf("weights.candidate_weight_ppm_max must be %d", PartsPerMillion)
	}
	return positiveUint32("weights.max_weighted_draw_attempts_per_selection", p.MaxWeightedDrawAttemptsPerSelection, MaxWeightedDrawAttemptsLimit)
}

func validateVerificationParams(p VerificationParamsV1) error {
	for _, item := range []struct {
		name  string
		value uint32
	}{
		{"verification.worker_infer_timeout_slash_bps", p.WorkerInferTimeoutSlashBps},
		{"verification.result_reveal_missing_slash_bps", p.ResultRevealMissingSlashBps},
		{"verification.builder_fault_slash_bps", p.BuilderFaultSlashBps},
		{"verification.anchor_reject_slash_bps", p.AnchorRejectSlashBps},
		{"verification.anchor_audit_min_rate_bps", p.AnchorAuditMinRateBps},
		{"verification.anchor_timeout_slash_bps", p.AnchorTimeoutSlashBps},
	} {
		if item.value > BasisPointsMaximum {
			return fmt.Errorf("%s must be <= %d", item.name, BasisPointsMaximum)
		}
	}
	if p.AnchorBrakeBaselinePeriods > MaxAnchorBrakeBaselinePeriods {
		return fmt.Errorf("verification.anchor_brake_baseline_periods must be <= %d", MaxAnchorBrakeBaselinePeriods)
	}
	// A floor of zero would let the audit rate itself be zero (no margin, or an
	// order worth nothing): such a task is never selected, so the floor would
	// switch the audit off instead of bounding it from below.
	if p.AnchorAuditMinRateBps == 0 {
		return fmt.Errorf("verification.anchor_audit_min_rate_bps must be greater than 0")
	}
	if p.AnchorAuditRiskMarginBps > AnchorAuditRiskMarginMaximum {
		return fmt.Errorf("verification.anchor_audit_risk_margin_bps must be <= %d", AnchorAuditRiskMarginMaximum)
	}
	for _, item := range []struct {
		name  string
		value uint64
	}{
		{"verification.anchor_open_window_blocks", p.AnchorOpenWindowBlocks},
		{"verification.anchor_proof_window_blocks", p.AnchorProofWindowBlocks},
		{"verification.anchor_verdict_window_blocks", p.AnchorVerdictWindowBlocks},
	} {
		if err := positiveUint64(item.name, item.value, AnchorWindowBlocksMaximum); err != nil {
			return err
		}
	}
	if err := p.validateAnchorPanel(); err != nil {
		return err
	}
	return validateAnchorTwoStepParams(p)
}

// RecommendedLogprobSlashBps is the recommended value of
// logprob_reject_slash_bps and logprob_verifier_wrong_vote_slash_bps. Both
// default to zero, which keeps the challenge fault share.
const RecommendedLogprobSlashBps = uint32(500)

const (
	// AnchorAuditModePanel is the audit mode in which a Verifier panel decides
	// an anchor audit. Modes 0 and 1 are the consensus validators' vote.
	AnchorAuditModePanel = uint32(2)
	// AnchorPanelSizeMaximum bounds a panel; every member's vote is kept on
	// the audit row.
	AnchorPanelSizeMaximum = uint32(15)
)

// validateAnchorPanel checks the Verifier-panel parameters. The audit mode is
// always bounded. The panel's own parameters are checked only when the panel
// mode is on, so the zero values a chain without it carries stay valid.
func (p VerificationParamsV1) validateAnchorPanel() error {
	if p.AnchorAuditMode > AnchorAuditModePanel {
		return fmt.Errorf("verification.anchor_audit_mode must be <= %d", AnchorAuditModePanel)
	}
	if p.LogprobRejectSlashBps > BasisPointsMaximum || p.LogprobVerifierWrongVoteSlashBps > BasisPointsMaximum {
		return fmt.Errorf("verification logprob slash basis points must be <= %d", BasisPointsMaximum)
	}
	if p.AnchorReauditRewardBps > BasisPointsMaximum || p.AnchorVerifierWrongVoteSlashBps > BasisPointsMaximum ||
		p.AnchorVerifierMissSlashBps > BasisPointsMaximum {
		return fmt.Errorf("verification anchor panel basis points must be <= %d", BasisPointsMaximum)
	}
	for _, item := range []struct {
		name  string
		value uint64
	}{
		{"verification.anchor_panel_vote_window_blocks", p.AnchorPanelVoteWindowBlocks},
		{"verification.anchor_publication_window_blocks", p.AnchorPublicationWindowBlocks},
	} {
		if item.value > AnchorWindowBlocksMaximum {
			return fmt.Errorf("%s must be <= %d", item.name, AnchorWindowBlocksMaximum)
		}
	}
	if p.AnchorAuditMode != AnchorAuditModePanel {
		return nil
	}
	if p.AnchorPanelSize == 0 || p.AnchorPanelSize > AnchorPanelSizeMaximum {
		return fmt.Errorf("verification.anchor_panel_size must be in [1, %d] in panel mode", AnchorPanelSizeMaximum)
	}
	// A threshold above half the panel is what makes two opposite decisions in
	// one round impossible.
	if p.AnchorPanelThreshold <= p.AnchorPanelSize/2 || p.AnchorPanelThreshold > p.AnchorPanelSize {
		return fmt.Errorf("verification.anchor_panel_threshold must be more than half of anchor_panel_size and at most anchor_panel_size")
	}
	if p.AnchorPanelVoteWindowBlocks == 0 {
		return fmt.Errorf("verification.anchor_panel_vote_window_blocks must be greater than 0 in panel mode")
	}
	return nil
}

// validateAnchorTwoStepParams checks the two parameters of two-step anchor
// sampling. They are set together or not at all: a list window without a
// beacon count could not draw, and a beacon count without a window is a
// configuration that does nothing.
func validateAnchorTwoStepParams(p VerificationParamsV1) error {
	if p.AnchorListWindowBlocks == 0 && p.AnchorPositionBeaconBlocks == 0 {
		return nil
	}
	if p.AnchorListWindowBlocks == 0 {
		return fmt.Errorf("verification.anchor_list_window_blocks must be set when verification.anchor_position_beacon_blocks is")
	}
	if p.AnchorListWindowBlocks > AnchorWindowBlocksMaximum {
		return fmt.Errorf("verification.anchor_list_window_blocks must be <= %d", AnchorWindowBlocksMaximum)
	}
	if p.AnchorPositionBeaconBlocks < AnchorPositionBeaconBlocksMinimum || p.AnchorPositionBeaconBlocks > AnchorPositionBeaconBlocksMaximum {
		return fmt.Errorf("verification.anchor_position_beacon_blocks must be in %d..%d when verification.anchor_list_window_blocks is set",
			AnchorPositionBeaconBlocksMinimum, AnchorPositionBeaconBlocksMaximum)
	}
	return nil
}

// AnchorTwoStepConfigured reports whether the body carries the parameters of
// two-step anchor sampling.
func (v VerificationParamsV1) AnchorTwoStepConfigured() bool {
	return v.AnchorListWindowBlocks != 0 && v.AnchorPositionBeaconBlocks >= AnchorPositionBeaconBlocksMinimum
}

// AnchorTwoStepWindows returns the list window and the beacon count a task of
// a two-step Profile runs with: the frozen parameters when they are set, the
// Recommended* values otherwise. The fallback exists so that such a task is
// never sampled in one step.
func (v VerificationParamsV1) AnchorTwoStepWindows() (listWindow uint64, beaconBlocks uint64) {
	if v.AnchorTwoStepConfigured() {
		return v.AnchorListWindowBlocks, uint64(v.AnchorPositionBeaconBlocks)
	}
	return RecommendedAnchorListWindowBlocks, uint64(RecommendedAnchorPositionBeaconBlocks)
}

// AnchorWindowBlocksMaximum caps each anchor window (ADR-0040 v6) so deadline
// arithmetic cannot overflow and an audit cannot outlive task retention.
const AnchorWindowBlocksMaximum = uint64(1_000_000)

// AnchorTotalWindowBlocks is the longest an anchor audit of a task frozen on
// this body may stay open, counted from the block that records its selection
// to its verdict deadline:
//
//	list window + beacon blocks + AnchorPositionDrawGraceBlocks
//	  + opening window + proof window + verdict window
//
// The list window and the beacon blocks are the ones a two-step audit really
// runs with (AnchorTwoStepWindows): the configured values, or the Recommended*
// fallback when the body carries none. The fallback is counted even though the
// body does not enable two-step sampling, because a task of a two-step Profile
// frozen on such a body is still audited in two steps, on the fallback
// windows; leaving them out let a body validate with a task retention shorter
// than the audit it has to outlive. A one-step audit is shorter than this.
// Each term is at most AnchorWindowBlocksMaximum, so the sum cannot overflow.
func (v VerificationParamsV1) AnchorTotalWindowBlocks() uint64 {
	listWindow, beaconBlocks := v.AnchorTwoStepWindows()
	return v.anchorOneStepWindowBlocks() + listWindow + beaconBlocks + AnchorPositionDrawGraceBlocks
}

// AnchorPanelRoundSpanBlocks is the longest one Verifier-panel round takes
// from its opening to the block that closes it after its vote deadline: the
// selection steps of a challenge round (candidate window delay, hand-raise
// window, assignment delay, and one more assignment delay of waiting for the
// draw beacon), the vote window and one block. It reports false when a
// selection step is zero or the sum overflows.
func (p TaskParamsV1) AnchorPanelRoundSpanBlocks() (uint64, bool) {
	c := p.Challenge
	if c.CandidateWindowDelayBlocks == 0 || c.HandraiseWindowBlocks == 0 || c.AssignmentDelayBlocks == 0 {
		return 0, false
	}
	return sumUint64(c.CandidateWindowDelayBlocks, c.HandraiseWindowBlocks, c.AssignmentDelayBlocks, c.AssignmentDelayBlocks,
		p.Verification.AnchorPanelVoteWindowBlocks, 1)
}

// AnchorEffectiveVerdictWindowBlocks is how long after the proof deadline the
// audit of a task frozen on this body may take. With the validator vote it is
// the verdict window. With a Verifier panel it also covers the first round,
// its re-assignment, the publication window and a re-audit, and, with late
// submission, the late window and the round a late submission opens. A body
// whose panel schedule cannot be computed falls back to the verdict window.
func (p TaskParamsV1) AnchorEffectiveVerdictWindowBlocks() uint64 {
	v := p.Verification
	if v.AnchorAuditMode != AnchorAuditModePanel {
		return v.AnchorVerdictWindowBlocks
	}
	span, ok := p.AnchorPanelRoundSpanBlocks()
	if !ok {
		return v.AnchorVerdictWindowBlocks
	}
	parts := []uint64{v.AnchorVerdictWindowBlocks, span, span, span, v.AnchorPublicationWindowBlocks}
	if v.AnchorLateWindowBlocks != 0 {
		parts = append(parts, v.AnchorLateWindowBlocks, span)
	}
	total, ok := sumUint64(parts...)
	if !ok {
		return v.AnchorVerdictWindowBlocks
	}
	return total
}

// AnchorAuditLifeBlocks is AnchorTotalWindowBlocks with the verdict window an
// audit of this body really has (AnchorEffectiveVerdictWindowBlocks): the
// bound the task retention must exceed.
func (p TaskParamsV1) AnchorAuditLifeBlocks() uint64 {
	total, ok := sumUint64(p.Verification.AnchorTotalWindowBlocks()-p.Verification.AnchorVerdictWindowBlocks, p.AnchorEffectiveVerdictWindowBlocks())
	if !ok {
		return ^uint64(0)
	}
	return total
}

func sumUint64(values ...uint64) (uint64, bool) {
	var total uint64
	for _, value := range values {
		next := total + value
		if next < total {
			return 0, false
		}
		total = next
	}
	return total, true
}

func (v VerificationParamsV1) anchorOneStepWindowBlocks() uint64 {
	return v.AnchorOpenWindowBlocks + v.AnchorProofWindowBlocks + v.AnchorVerdictWindowBlocks
}

// anchorRecordedTotalWindowBlocks is the retention bound as it was enforced
// before AnchorTotalWindowBlocks counted the whole life of a two-step audit.
// Bodies recorded under it are history and stay valid as recorded
// (ValidateHistoricalTaskParams); it is never applied to a body that is put in
// force.
func (v VerificationParamsV1) anchorRecordedTotalWindowBlocks() uint64 {
	total := v.anchorOneStepWindowBlocks()
	if v.AnchorTwoStepConfigured() {
		total += v.AnchorListWindowBlocks + uint64(v.AnchorPositionBeaconBlocks)
	}
	return total
}

// AnchorAuditRiskMarginMaximum caps the risk margin k at 100x (ADR-0040 v5).
const AnchorAuditRiskMarginMaximum = uint32(1_000_000)

func validateEvidenceParams(p EvidenceLimitParamsV1) error {
	if err := positiveUint64("evidence.max_evidence_retention_blocks", p.MaxEvidenceRetentionBlocks, MaxEvidenceRetentionBlocksLimit); err != nil {
		return err
	}
	if err := positiveUint32("evidence.max_infer_evidence_commitments_per_receipt", p.MaxInferEvidenceCommitmentsPerReceipt, MaxInferEvidenceCommitmentsLimit); err != nil {
		return err
	}
	if err := positiveUint64("evidence.max_infer_receipt_commitment_bytes", p.MaxInferReceiptCommitmentBytes, MaxInferReceiptCommitmentBytesLimit); err != nil {
		return err
	}
	if err := positiveUint32("evidence.max_supported_evidence_schema_versions", p.MaxSupportedEvidenceSchemaVersions, MaxSupportedVersionCatalogEntriesLimit); err != nil {
		return err
	}
	if err := positiveUint32("evidence.max_supported_leaf_ordering_versions", p.MaxSupportedLeafOrderingVersions, MaxSupportedVersionCatalogEntriesLimit); err != nil {
		return err
	}
	if uint32(len(p.EvidenceSchemaVersionSupported)) > p.MaxSupportedEvidenceSchemaVersions {
		return fmt.Errorf("evidence.evidence_schema_version_supported exceeds its count cap")
	}
	if uint32(len(p.LeafOrderingVersionSupported)) > p.MaxSupportedLeafOrderingVersions {
		return fmt.Errorf("evidence.leaf_ordering_version_supported exceeds its count cap")
	}
	if err := validateCanonicalTokens("evidence.evidence_schema_version_supported", p.EvidenceSchemaVersionSupported); err != nil {
		return err
	}
	if err := validateCanonicalTokens("evidence.leaf_ordering_version_supported", p.LeafOrderingVersionSupported); err != nil {
		return err
	}
	if p.MaxOutputMmrLeaves == 0 {
		return fmt.Errorf("evidence.max_output_mmr_leaves must be positive")
	}
	if p.MinOutputStreamFrameBytes == 0 {
		return fmt.Errorf("evidence.min_output_stream_frame_bytes must be positive")
	}
	if p.MaxWorkerEvidenceBytesV1 == 0 {
		return fmt.Errorf("evidence.max_worker_evidence_bytes_v1 must be positive")
	}
	if err := positiveUint64("evidence.verifier_value_evidence_window_blocks", p.VerifierValueEvidenceWindowBlocks, p.MaxEvidenceRetentionBlocks); err != nil {
		return err
	}
	if err := positiveUint32("evidence.max_verifier_value_evidence_positions", p.MaxVerifierValueEvidencePositions, MaxCandidateProposalItemsLimit); err != nil {
		return err
	}
	return positiveUint64("evidence.max_verifier_value_evidence_bytes", p.MaxVerifierValueEvidenceBytes, MaxBatchBytesLimit)
}

func validateCleanupParams(p TaskCleanupParamsV1) error {
	if err := positiveUint32("cleanup.max_task_cleanup_items_per_block", p.MaxTaskCleanupItemsPerBlock, MaxVisitedItemsPerBlockLimit); err != nil {
		return err
	}
	if err := positiveUint64("cleanup.task_terminal_summary_retention_blocks", p.TaskTerminalSummaryRetentionBlocks, MaxRetentionBlocksLimit); err != nil {
		return err
	}
	if err := positiveUint32("cleanup.max_task_terminal_summary_prune_items_per_block", p.MaxTaskTerminalSummaryPruneItemsPerBlock, MaxVisitedItemsPerBlockLimit); err != nil {
		return err
	}
	if err := positiveUint32("cleanup.max_epoch_task_summary_items_per_block", p.MaxEpochTaskSummaryItemsPerBlock, MaxVisitedItemsPerBlockLimit); err != nil {
		return err
	}
	if err := positiveUint32("cleanup.max_epoch_task_summary_support_candidates", p.MaxEpochTaskSummarySupportCandidates, MaxEpochTaskSummarySupportCandidatesLimit); err != nil {
		return err
	}
	if err := positiveUint64("cleanup.max_epoch_task_summary_bytes", p.MaxEpochTaskSummaryBytes, MaxEpochTaskSummaryBytesLimit); err != nil {
		return err
	}
	return positiveUint32("cleanup.max_task_failure_class_prune_items_per_block", p.MaxTaskFailureClassPruneItemsPerBlock, MaxVisitedItemsPerBlockLimit)
}

func validateBatchParams(p BatchParamsV1) error {
	if err := positiveUint32("batch.max_batch_commit_items", p.MaxBatchCommitItems, MaxBatchItemsLimit); err != nil {
		return err
	}
	if err := positiveUint32("batch.max_batch_result_items", p.MaxBatchResultItems, MaxBatchItemsLimit); err != nil {
		return err
	}
	if err := positiveUint64("batch.max_batch_commit_bytes", p.MaxBatchCommitBytes, MaxBatchBytesLimit); err != nil {
		return err
	}
	return positiveUint64("batch.max_batch_result_bytes", p.MaxBatchResultBytes, MaxBatchBytesLimit)
}

func validateGenerationParams(p GenerationLimitParamsV1) error {
	if err := positiveUint32("generation.stop_sequence_max_items", p.StopSequenceMaxItems, MaxGenerationCollectionItemsLimit); err != nil {
		return err
	}
	if err := positiveUint32("generation.stop_sequence_max_bytes_each", p.StopSequenceMaxBytesEach, MaxGenerationElementBytesLimit); err != nil {
		return err
	}
	if err := positiveUint32("generation.stop_sequence_max_total_bytes", p.StopSequenceMaxTotalBytes, MaxGenerationTotalBytesLimit); err != nil {
		return err
	}
	product := uint64(p.StopSequenceMaxItems) * uint64(p.StopSequenceMaxBytesEach)
	if uint64(p.StopSequenceMaxTotalBytes) > product {
		return fmt.Errorf("generation.stop_sequence_max_total_bytes must not exceed items times bytes_each")
	}
	if err := positiveUint32("generation.stop_token_max_items", p.StopTokenMaxItems, MaxGenerationCollectionItemsLimit); err != nil {
		return err
	}
	if err := positiveUint32("generation.top_k_max", p.TopKMax, MaxGenerationTopKLimit); err != nil {
		return err
	}
	return positiveUint64("generation.max_output_tokens", p.MaxOutputTokens, MaxGenerationOutputTokensLimit)
}

func validateCanonicalTokens(name string, values []string) error {
	for i, value := range values {
		if value == "" || value != strings.TrimSpace(value) || len(value) > MaxSupportedVersionTokenBytes {
			return fmt.Errorf("%s entries must be non-empty canonical tokens of at most %d bytes", name, MaxSupportedVersionTokenBytes)
		}
		if i > 0 && values[i-1] >= value {
			return fmt.Errorf("%s must be sorted and unique", name)
		}
	}
	return nil
}

func positiveUint32(name string, value, maximum uint32) error {
	if value == 0 || value > maximum {
		return fmt.Errorf("%s must be in 1..%d", name, maximum)
	}
	return nil
}

func positiveUint64(name string, value, maximum uint64) error {
	if value == 0 || value > maximum {
		return fmt.Errorf("%s must be in 1..%d", name, maximum)
	}
	return nil
}

// GenesisOnlyTaskParamsChanged identifies V1 geometry frozen at genesis.
func GenesisOnlyTaskParamsChanged(current, next TaskParamsV1) (string, bool) {
	switch {
	case current.Weights.SelectedVerifierCount != next.Weights.SelectedVerifierCount:
		return "weights.selected_verifier_count", true
	case current.Weights.KStake != next.Weights.KStake:
		return "weights.k_stake", true
	case current.Weights.CandidateWeightPpmMax != next.Weights.CandidateWeightPpmMax:
		return "weights.candidate_weight_ppm_max", true
	case current.Fee.FeeRuleVersion != next.Fee.FeeRuleVersion:
		return "fee.fee_rule_version", true
	case current.Challenge.MaxVerifyRound != next.Challenge.MaxVerifyRound:
		return "challenge.max_verify_round", true
	case current.Challenge.MaxOpenRoundPerTask != next.Challenge.MaxOpenRoundPerTask:
		return "challenge.max_open_round_per_task", true
	case current.Evidence.MaxOutputMmrLeaves != next.Evidence.MaxOutputMmrLeaves:
		return "evidence.max_output_mmr_leaves", true
	case current.Evidence.MinOutputStreamFrameBytes != next.Evidence.MinOutputStreamFrameBytes:
		return "evidence.min_output_stream_frame_bytes", true
	case current.Evidence.MaxWorkerEvidenceBytesV1 != next.Evidence.MaxWorkerEvidenceBytesV1:
		return "evidence.max_worker_evidence_bytes_v1", true
	default:
		return "", false
	}
}

// RuntimeImmutableTaskParamsChanged rejects live changes of the values that one
// running process consumes across many blocks and that therefore cannot be frozen
// per Task or Session. Everything else a Task or Session reads is frozen when it
// is created (ParamsForTask, ParamsForSession), so a change only takes effect for
// work that starts after it.
// Session key registration is separately live-bound: its maximum duration is
// checked only when the owner sets a grant, never retroactively on an old grant.
//
// The EpochTaskSummary budgets are the exception: a summary accumulates over
// several blocks, and lowering a budget below what the summary already holds would
// leave it unfinishable.
func RuntimeImmutableTaskParamsChanged(current, next TaskParamsV1) (string, bool) {
	switch {
	case current.Cleanup.MaxEpochTaskSummarySupportCandidates != next.Cleanup.MaxEpochTaskSummarySupportCandidates:
		return "cleanup.max_epoch_task_summary_support_candidates", true
	case current.Cleanup.MaxEpochTaskSummaryBytes != next.Cleanup.MaxEpochTaskSummaryBytes:
		return "cleanup.max_epoch_task_summary_bytes", true
	default:
		return "", false
	}
}

// CanonicalTaskParamsTypedFields is the H_FIELDS_V1 field vector of TaskParamsV1:
// schema_version as a scalar of the outer message, then one nested FRAME_V1 per
// submessage in ascending proto field-number order (fields 2 to 13).
//
// It is the only view of this encoding. The domain used to carry a second,
// hand-written []byte projection alongside it; keeping two orderings of one
// schema in sync by hand is what let a repeated field land in the
// wrong shape here while the flat view looked untouched, so the projection is
// gone rather than re-derived.
func CanonicalTaskParamsTypedFields(p TaskParamsV1) []shared.CanonicalFieldV1 {
	sections := canonicalTaskParamsSectionFields(p)
	fields := make([]shared.CanonicalFieldV1, 0, len(sections)+1)
	fields = append(fields, shared.RawCanonicalFieldV1(shared.Uint32BE(p.SchemaVersion)))
	for _, section := range sections {
		fields = append(fields, shared.NestedCanonicalFieldV1(
			shared.NewCanonicalFrameBuilderV1().Field(section...).Build(),
		))
	}
	return fields
}

// canonicalTaskParamsStringList encodes one `repeated string` field as the
// canonical REPEATED_V1 container:
// FRAME_V1(uint32_be(count), ENC(e_1), ..., ENC(e_n)), where ENC of a string
// element is its own UTF-8 bytes.
//
// The container is a field of the enclosing submessage, not a run of siblings
// inside it. Writing the count and then the elements straight into the parent
// frame -- which is what EvidenceLimitParamsV1 did for both of its repeated
// fields -- puts no boundary in the preimage between "this list ended" and "the
// next field began", so two different evidence catalogs, or a catalog and the
// scalar that follows it, can produce the same digest. The count is synthesised
// from the slice by the shared encoder, so it cannot disagree with the elements,
// and a nil list and an empty list are the same value.
func canonicalTaskParamsStringList(values []string) shared.CanonicalFieldV1 {
	elements := make([]shared.CanonicalFieldV1, len(values))
	for index, value := range values {
		elements[index] = shared.RawCanonicalFieldV1([]byte(value))
	}
	return shared.NestedCanonicalFieldV1(shared.CanonicalRepeatedFieldsV1(elements))
}

// canonicalTaskParamsSectionFields is the single source of canonical field order
// for TaskParamsV1's twelve submessages, each listed in ascending proto
// field-number order.
func canonicalTaskParamsSectionFields(p TaskParamsV1) [][]shared.CanonicalFieldV1 {
	return [][]shared.CanonicalFieldV1{
		// field 2: SessionParamsV1
		append(shared.RawCanonicalFieldsV1(
			shared.Uint32BE(p.Session.MaxOrderSequencesPerActiveSession),
			shared.Uint64BE(p.Session.SessionIdleTtlBlocks),
			shared.Uint64BE(p.Session.SessionCloseTtlBlocks),
			shared.Uint64BE(p.Session.SessionOrderRetentionBlocks),
			shared.Uint32BE(p.Session.MaxSessionHistoryPruneItemsPerBlock),
			shared.Uint64BE(p.Session.SessionTerminalSummaryRetentionBlocks),
			shared.Uint32BE(p.Session.MaxSessionTerminalSummaryPruneItemsPerBlock),
			shared.Uint32BE(p.Session.MaxSessionSweepPerBlock),
			shared.Uint64BE(p.Session.CancelOrderMinGas),
			shared.Uint64BE(p.Session.MaxSessionKeyBlocks),
			shared.Uint64BE(p.Session.SessionWithdrawDelayBlocks),
			shared.Uint64BE(p.Session.SessionChangeDelayBlocks),
		), append(canonicalTaskParamsAmountFields(p.Session.SessionMinPrefund), shared.RawCanonicalFieldV1(shared.Uint32BE(p.Session.MaxActiveSessionsPerAccount)))...),
		// field 3: TaskDeadlineParamsV1
		shared.RawCanonicalFieldsV1(
			shared.Uint64BE(p.Deadlines.VerifyOpenDeadlineBlocks),
			shared.Uint64BE(p.Deadlines.CommitWindowBlocks),
			shared.Uint64BE(p.Deadlines.RevealWindowBlocks),
			shared.Uint64BE(p.Deadlines.CollectionWindowBlocks),
			shared.Uint64BE(p.Deadlines.SettleMarginBlocks),
			shared.Uint64BE(p.Deadlines.SelfRescueMarginBlocks),
			shared.Uint32BE(p.Deadlines.MaxDeadlineSweepPerBlock),
		),
		// field 4: TaskProposalParamsV1
		shared.RawCanonicalFieldsV1(
			shared.Uint32BE(p.Proposals.MaxCandidateHandraisesPerProposal),
			shared.Uint64BE(p.Proposals.MaxCandidateProposalBytes),
			shared.Uint32BE(p.Proposals.MaxCandidateAcceptedProposalsPerStage),
			shared.Uint32BE(p.Proposals.MaxCandidateUnionMembersPerStage),
			shared.Uint32BE(p.Proposals.MaxCandidateStageFinalizeTasksPerBlock),
			shared.Uint32BE(p.Proposals.MaxCandidateStageFinalizeMembersPerBlock),
		),
		// field 5: CandidateWeightParamsV1
		shared.RawCanonicalFieldsV1(
			shared.Uint32BE(p.Weights.WorkerStakeWeightPpm),
			shared.Uint32BE(p.Weights.WorkerPerformanceWeightPpm),
			shared.Uint32BE(p.Weights.VerifierStakeWeightPpm),
			shared.Uint32BE(p.Weights.VerifierPerformanceWeightPpm),
			shared.Uint32BE(p.Weights.VerifierCandidateRatioPpm),
			shared.Uint32BE(p.Weights.VerifierCandidateWindowMin),
			shared.Uint32BE(p.Weights.VerifierCandidateWindowMax),
			shared.Uint32BE(p.Weights.SelectedVerifierCount),
			shared.Uint32BE(p.Weights.KStake),
			shared.Uint32BE(p.Weights.CandidateWeightPpmMax),
			shared.Uint32BE(p.Weights.MaxWeightedDrawAttemptsPerSelection),
		),
		// field 6: VerificationParamsV1
		verificationParamsCanonicalFields(p.Verification),
		// field 7: EvidenceLimitParamsV1, whose fields 7 and 8 are repeated.
		append(
			shared.RawCanonicalFieldsV1(
				shared.Uint64BE(p.Evidence.MaxEvidenceRetentionBlocks),
				shared.Uint32BE(p.Evidence.MaxInferEvidenceCommitmentsPerReceipt),
				shared.Uint64BE(p.Evidence.MaxInferReceiptCommitmentBytes),
				shared.Uint32BE(p.Evidence.MaxSupportedEvidenceSchemaVersions),
				shared.Uint32BE(p.Evidence.MaxSupportedLeafOrderingVersions),
			),
			canonicalTaskParamsStringList(p.Evidence.EvidenceSchemaVersionSupported),
			canonicalTaskParamsStringList(p.Evidence.LeafOrderingVersionSupported),
			shared.RawCanonicalFieldV1(shared.Uint64BE(p.Evidence.MaxOutputMmrLeaves)),
			shared.RawCanonicalFieldV1(shared.Uint32BE(p.Evidence.MinOutputStreamFrameBytes)),
			shared.RawCanonicalFieldV1(shared.Uint64BE(p.Evidence.MaxWorkerEvidenceBytesV1)),
			shared.RawCanonicalFieldV1(shared.Uint64BE(p.Evidence.EncryptionActivationHeight)),
			shared.RawCanonicalFieldV1(shared.Uint64BE(p.Evidence.VerifierValueEvidenceWindowBlocks)),
			shared.RawCanonicalFieldV1(shared.Uint32BE(p.Evidence.MaxVerifierValueEvidencePositions)),
			shared.RawCanonicalFieldV1(shared.Uint64BE(p.Evidence.MaxVerifierValueEvidenceBytes)),
		),
		// field 8: TaskCleanupParamsV1
		shared.RawCanonicalFieldsV1(
			shared.Uint32BE(p.Cleanup.MaxTaskCleanupItemsPerBlock),
			shared.Uint64BE(p.Cleanup.TaskTerminalSummaryRetentionBlocks),
			shared.Uint32BE(p.Cleanup.MaxTaskTerminalSummaryPruneItemsPerBlock),
			shared.Uint32BE(p.Cleanup.MaxEpochTaskSummaryItemsPerBlock),
			shared.Uint32BE(p.Cleanup.MaxEpochTaskSummarySupportCandidates),
			shared.Uint64BE(p.Cleanup.MaxEpochTaskSummaryBytes),
			shared.Uint32BE(p.Cleanup.MaxTaskFailureClassPruneItemsPerBlock),
		),
		// field 9: BatchParamsV1
		shared.RawCanonicalFieldsV1(
			shared.Uint32BE(p.Batch.MaxBatchCommitItems),
			shared.Uint32BE(p.Batch.MaxBatchResultItems),
			shared.Uint64BE(p.Batch.MaxBatchCommitBytes),
			shared.Uint64BE(p.Batch.MaxBatchResultBytes),
		),
		// field 10: GenerationLimitParamsV1
		shared.RawCanonicalFieldsV1(
			shared.Uint32BE(p.Generation.StopSequenceMaxItems),
			shared.Uint32BE(p.Generation.StopSequenceMaxBytesEach),
			shared.Uint32BE(p.Generation.StopSequenceMaxTotalBytes),
			shared.Uint32BE(p.Generation.StopTokenMaxItems),
			shared.Uint32BE(p.Generation.TopKMax),
			shared.Uint64BE(p.Generation.MaxOutputTokens),
		),
		// field 11: TaskFeeParamsV1
		canonicalTaskFeeParamsFields(p.Fee),
		// field 12: ChallengeParamsV1
		canonicalChallengeParamsFields(p.Challenge),
		// field 13: DispatchParamsV1
		canonicalDispatchParamsFields(p.Dispatch),
	}
}

func canonicalTaskFeeParamsFields(p TaskFeeParamsV1) []shared.CanonicalFieldV1 {
	fields := shared.RawCanonicalFieldsV1(
		shared.Uint64BE(p.FeeRuleVersion), shared.Uint32BE(p.MaintenanceRateBps),
		shared.Uint64BE(p.FeePolicyVersion), shared.Uint64BE(p.MaxReimbursableFeePerGasNumerator),
		shared.Uint64BE(p.MaxReimbursableFeePerGasDenominator),
	)
	return append(fields, canonicalTaskParamsAmountFields(p.MaxReimbursementPerTx, p.MaxReimbursementPerTask)...)
}

func canonicalChallengeParamsFields(p ChallengeParamsV1) []shared.CanonicalFieldV1 {
	fields := shared.RawCanonicalFieldsV1(
		shared.Uint32BE(p.MaxVerifyRound), shared.Uint32BE(p.MaxOpenRoundPerTask), shared.Uint32BE(p.ChallengeVerifierCount),
	)
	fields = append(fields, canonicalTaskParamsAmountFields(p.ChallengeOpenBond)...)
	return append(fields, shared.RawCanonicalFieldsV1(
		shared.Uint32BE(p.ChallengeInconclusiveBondSlashBps), shared.Uint32BE(p.ChallengeFaultSlashBps),
		shared.Uint64BE(p.CandidateWindowDelayBlocks), shared.Uint64BE(p.HandraiseWindowBlocks),
		shared.Uint64BE(p.AssignmentDelayBlocks), shared.Uint64BE(p.CommitWindowBlocks),
		shared.Uint64BE(p.RevealWindowBlocks), shared.Uint32BE(p.MaxRoundEffectItemsPerBlock),
	)...)
}

func canonicalTaskParamsAmountFields(amounts ...shared.Amount) []shared.CanonicalFieldV1 {
	fields := make([]shared.CanonicalFieldV1, len(amounts))
	for i, amount := range amounts {
		frame, _ := shared.CanonicalAmountFrameV1(amount)
		fields[i] = shared.NestedCanonicalFieldV1(frame)
	}
	return fields
}

// TaskParamsHashV1 is the single producer of TaskParamsMetaState.params_hash and
// of the value echoed by MsgUpdateTaskParamsResponse and event 111.
func TaskParamsHashV1(chainID string, version uint64, params TaskParamsV1) ([]byte, error) {
	// A pre-anchor body (ADR-0040) keeps a defined hash: history rows and a
	// pre-anchor genesis are committed to as recorded.
	if err := ValidateHistoricalTaskParams(params); err != nil {
		return nil, err
	}
	body := shared.NewCanonicalFrameBuilderV1().Field(CanonicalTaskParamsTypedFields(params)...).Build()
	return shared.NewCanonicalHashBuilderV1(shared.MustDomain(shared.DomainTaskParamsV1)).
		Raw([]byte(chainID), shared.Uint64BE(version)).
		Nested(body).
		Sum()
}

func (s TaskParamsMetaState) Validate() error {
	if s.ParamsVersion == 0 {
		return fmt.Errorf("params meta params_version must be greater than 0")
	}
	if len(s.ParamsHash) != 32 {
		return fmt.Errorf("params meta params_hash must be 32 bytes")
	}
	return nil
}

// ValidateHistoricalTaskParams validates a parameter body that may have been
// recorded before the ADR-0040 anchor parameters existed: the body in a
// retained history row, or the one a pre-anchor genesis carries until
// InitGenesis fills it. The missing anchor fields are read as the frozen
// Default* values for validation only; the body itself, and therefore its
// hash, is unchanged. New genesis bodies and live updates use Validate.
func ValidateHistoricalTaskParams(params TaskParamsV1) error {
	// Bodies recorded before ADR-0040 v6 carry no anchor windows.
	if params.Verification.AnchorOpenWindowBlocks == 0 {
		params.Verification.AnchorOpenWindowBlocks = DefaultAnchorOpenWindowBlocks
	}
	if params.Verification.AnchorProofWindowBlocks == 0 {
		params.Verification.AnchorProofWindowBlocks = DefaultAnchorProofWindowBlocks
	}
	if params.Verification.AnchorVerdictWindowBlocks == 0 {
		params.Verification.AnchorVerdictWindowBlocks = DefaultAnchorVerdictWindowBlocks
	}
	// The audit floor had no lower bound when those bodies were recorded, and a
	// pre-anchor body has none at all; live code treats a zero rate as unselected.
	if params.Verification.AnchorAuditMinRateBps == 0 {
		params.Verification.AnchorAuditMinRateBps = DefaultAnchorAuditMinRateBPS
	}
	// The retention bound is the one the body was recorded under: the full
	// life of a two-step audit (fallback windows, draw grace) was not counted
	// then, and a recorded body is not made invalid afterwards.
	return params.validate(params.Verification.anchorRecordedTotalWindowBlocks())
}

// verificationParamsCanonicalFields frames VerificationParamsV1 for the params
// hash: every field, in field-number order.
func verificationParamsCanonicalFields(v VerificationParamsV1) []shared.CanonicalFieldV1 {
	return shared.RawCanonicalFieldsV1(
		shared.Uint32BE(v.WorkerInferTimeoutSlashBps),
		shared.Uint32BE(v.ResultRevealMissingSlashBps),
		shared.Uint32BE(v.BuilderFaultSlashBps),
		shared.Uint32BE(v.AnchorRejectSlashBps),
		shared.Uint64BE(v.AnchorVerdictWindowBlocks),
		shared.Uint32BE(v.AnchorAuditMinRateBps),
		shared.Uint32BE(v.AnchorAuditRiskMarginBps),
		shared.Uint64BE(v.AnchorOpenWindowBlocks),
		shared.Uint64BE(v.AnchorProofWindowBlocks),
		shared.Uint32BE(v.AnchorTimeoutSlashBps),
		// 18..41: Verifier-panel audit, late submission, batch settlement.
		shared.Uint32BE(v.AnchorAuditMode),
		shared.Uint32BE(v.AnchorPanelSize),
		shared.Uint32BE(v.AnchorPanelThreshold),
		shared.Uint64BE(v.AnchorPanelVoteWindowBlocks),
		shared.Uint64BE(v.AnchorPublicationWindowBlocks),
		shared.Uint64BE(v.AnchorLateWindowBlocks),
		shared.Uint32BE(v.AnchorTimeoutFreeCount),
		shared.Uint64BE(v.AnchorTimeoutRollingWindowBlocks),
		shared.Uint32BE(v.AnchorReauditRewardBps),
		shared.Uint32BE(v.AnchorVerifierWrongVoteSlashBps),
		shared.Uint32BE(v.AnchorVerifierMissTriggerCount),
		shared.Uint64BE(v.AnchorVerifierMissWindowBlocks),
		shared.Uint32BE(v.AnchorVerifierMissSlashFromTrigger),
		shared.Uint32BE(v.AnchorVerifierMissSlashBps),
		shared.Uint32BE(v.AnchorVerifierBondMultiple),
		shared.Uint64BE(v.AnchorVerifierAllowanceWindowBlocks),
		shared.Uint32BE(v.AnchorBrakeMinCases),
		shared.Uint32BE(v.AnchorBrakeMultipleX1000),
		shared.Uint32BE(v.AnchorBrakeBaselinePeriods),
		shared.Uint64BE(v.BatchSettlementPeriodBlocks),
		shared.Uint32BE(v.BatchSettlementMaxWorkersPerBlock),
		shared.Uint32BE(v.LogprobRejectSlashBps),
		shared.Uint32BE(v.LogprobVerifierWrongVoteSlashBps),
		shared.Uint64BE(v.InputTokenTolerance),
		// 42..43: two-step anchor sampling.
		shared.Uint64BE(v.AnchorListWindowBlocks),
		shared.Uint32BE(v.AnchorPositionBeaconBlocks),
	)
}
