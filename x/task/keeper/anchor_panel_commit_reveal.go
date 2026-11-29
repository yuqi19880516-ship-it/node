package keeper

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"

	errorsmod "cosmossdk.io/errors"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/TrueOpen/node/x/task/types"
)

// A panel round is a verification round: its three Verifiers commit, then
// reveal, with the messages, the commit key, the commitment hash and the rows
// of the logprob flow. What they reveal is a proof verdict
// (ProofVerdictResultV1) instead of a metric summary.
//
//	drawn ── commit phase ──► reveal phase ──► closed
//	          │ every member committed, or the commit deadline passed
//	          └─ fewer than ceil(2N/3) commits at the commit deadline: closed
//	             without a decision
//
// The round's clock is derived from the audit row and the members' commit
// rows; nothing else is stored for it:
//
//   - verify deadline = vote_deadline_height (assignment height + the panel
//     vote window);
//   - commit deadline = verify deadline - reveal window, where the reveal
//     window is deadlines.reveal_window_blocks, at most half of the panel vote
//     window;
//   - the reveal phase starts in the block the last member's commit is
//     accepted (reveal deadline = that height + reveal window, never past the
//     verify deadline), or after the commit deadline (reveal deadline = verify
//     deadline).
//
// The task's phase and verification status are not touched: they belong to the
// task's own verification round.

// anchorPanelRevealWindow is the length of a panel round's reveal phase.
func anchorPanelRevealWindow(params types.TaskParamsV1) uint64 {
	reveal := params.Deadlines.RevealWindowBlocks
	if half := params.Verification.AnchorPanelVoteWindowBlocks / 2; reveal > half {
		reveal = half
	}
	return reveal
}

// anchorPanelClock is where a drawn panel round stands at a height.
type anchorPanelClock struct {
	// CommitDeadline is the last height a commit is accepted at.
	CommitDeadline uint64
	// RevealDeadline is the last height a result is accepted at; zero while
	// the round is still in its commit phase.
	RevealDeadline uint64
	// VerifyDeadline is the round's last height.
	VerifyDeadline uint64
	// Commits counts the members with an accepted commit.
	Commits uint32
	// AllCommitted reports that every member committed.
	AllCommitted bool
}

func (c anchorPanelClock) revealing() bool { return c.RevealDeadline != 0 }

// anchorPanelRoundClock derives the clock of a drawn round at height from the
// audit row and the members' commit rows.
func (k Keeper) anchorPanelRoundClock(
	ctx context.Context,
	taskID []byte,
	round types.AnchorPanelRoundState,
	params types.TaskParamsV1,
	height uint64,
) (anchorPanelClock, error) {
	reveal := anchorPanelRevealWindow(params)
	clock := anchorPanelClock{VerifyDeadline: round.VoteDeadlineHeight, CommitDeadline: round.VoteDeadlineHeight}
	if round.VoteDeadlineHeight >= reveal && round.VoteDeadlineHeight-reveal >= round.AssignmentHeight {
		clock.CommitDeadline = round.VoteDeadlineHeight - reveal
	}
	var lastCommit uint64
	for _, member := range round.Members {
		key, err := types.DeriveCommitKey(sdkChainID(ctx), taskID, round.PanelRound, member)
		if err != nil {
			return clock, err
		}
		commit, found, err := k.getCommitStateIfExists(ctx, types.NewCommitKey(key[:]))
		if err != nil {
			return clock, err
		}
		if !found {
			continue
		}
		clock.Commits++
		if commit.CommitHeight > lastCommit {
			lastCommit = commit.CommitHeight
		}
	}
	clock.AllCommitted = len(round.Members) != 0 && clock.Commits == uint32(len(round.Members))
	switch {
	case clock.AllCommitted:
		deadline, overflow := checkedHeightAdd(lastCommit, reveal)
		if overflow || deadline > clock.VerifyDeadline {
			deadline = clock.VerifyDeadline
		}
		clock.RevealDeadline = deadline
	case height > clock.CommitDeadline:
		clock.RevealDeadline = clock.VerifyDeadline
	}
	return clock, nil
}

// anchorPanelRoundOf returns the audit of a task decided by a Verifier panel
// and the index of its round numbered verifyRound.
func (k Keeper) anchorPanelRoundOf(ctx context.Context, taskID []byte, verifyRound uint32) (types.AnchorAuditState, int, bool) {
	if len(taskID) != types.Hash32Len || !isAnchorPanelRound(verifyRound) {
		return types.AnchorAuditState{}, 0, false
	}
	audit, err := k.AnchorAudit.Get(ctx, types.NewTaskKey(taskID))
	if err != nil || !isAnchorPanelAudit(audit) {
		return types.AnchorAuditState{}, 0, false
	}
	for index := range audit.PanelRounds {
		if audit.PanelRounds[index].PanelRound == verifyRound {
			return audit, index, true
		}
	}
	return types.AnchorAuditState{}, 0, false
}

// anchorPanelAssignment is a drawn panel round in the shape the verification
// round code reads: the members as the selected Verifiers in draw order and
// the round's clock at height. It is derived, not stored.
func (k Keeper) anchorPanelAssignment(
	ctx context.Context,
	taskID []byte,
	round types.AnchorPanelRoundState,
	params types.TaskParamsV1,
	height uint64,
) (types.VerifierAssignmentState, anchorPanelClock, error) {
	clock, err := k.anchorPanelRoundClock(ctx, taskID, round, params, height)
	if err != nil {
		return types.VerifierAssignmentState{}, clock, err
	}
	assignment := types.VerifierAssignmentState{
		TaskId: append([]byte(nil), taskID...), VerifyRound: round.PanelRound,
		SelectedVerifierCount: uint32(len(round.Members)),
		SelectedVerifiersHash: append([]byte(nil), round.SelectedVerifiersHash...),
		CommitDeadlineHeight:  clock.CommitDeadline, RevealDeadlineHeight: clock.RevealDeadline,
		VerifyDeadlineHeight: clock.VerifyDeadline,
	}
	for index, member := range round.Members {
		assignment.SelectedVerifiers = append(assignment.SelectedVerifiers, types.SelectedVerifierV1{
			OperatorAddress: member, Slot: uint32(index), SlotVersion: 1,
		})
	}
	return assignment, clock, nil
}

// anchorPanelDeadlineFacts classifies the members of a closed or closing panel
// round with the classification of a verification round: no commit is a
// verifier miss, a commit without a result is a commit without result.
func (k Keeper) anchorPanelDeadlineFacts(
	ctx context.Context,
	taskID []byte,
	round types.AnchorPanelRoundState,
	params types.TaskParamsV1,
) (VerificationDeadlineFacts, error) {
	assignment, _, err := k.anchorPanelAssignment(ctx, taskID, round, params, round.VoteDeadlineHeight+1)
	if err != nil {
		return VerificationDeadlineFacts{}, err
	}
	if len(assignment.SelectedVerifiers) == 0 {
		return VerificationDeadlineFacts{}, nil
	}
	return k.BuildVerificationDeadlineFacts(ctx, assignment)
}

func validateAnchorPanelCommitEnvelope(chainID string, commit types.VerifyCommitV1) error {
	if commit.SchemaVersion != 1 || commit.ChainId != chainID || len(commit.TaskId) != types.Hash32Len ||
		!isAnchorPanelRound(commit.VerifyRound) || len(commit.CommitHash) != types.Hash32Len || len(commit.ServiceSignature) != 64 ||
		commit.ExpiryHeight == 0 {
		return fmt.Errorf("verify commit envelope is invalid")
	}
	_, err := types.CanonicalOperatorAddressBytes("verifier_operator_address", commit.VerifierOperatorAddress)
	return err
}

// planAnchorPanelCommit is planVerifyCommitWithAuthority for a panel round. It
// applies the same checks in the same order; the stage check reads the panel
// round instead of the task's verification status.
func (k Keeper) planAnchorPanelCommit(
	ctx context.Context,
	commit types.VerifyCommitV1,
	submitter string,
	builderRelay bool,
	audit types.AnchorAuditState,
	roundIndex int,
) (verifyCommitPlan, error) {
	var plan verifyCommitPlan
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	height, err := currentBlockHeight(ctx)
	if err != nil {
		return plan, err
	}
	if err := validateAnchorPanelCommitEnvelope(sdkCtx.ChainID(), commit); err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, err.Error())
	}
	if err := k.requireVerificationSubmitter(ctx, commit.TaskId, commit.VerifierOperatorAddress, submitter, builderRelay); err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidSignature, err.Error())
	}
	digest, err := types.VerifyCommitSigningDigest(commit)
	if err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, err.Error())
	}
	commitKey, err := types.DeriveCommitKey(commit.ChainId, commit.TaskId, commit.VerifyRound, commit.VerifierOperatorAddress)
	if err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, err.Error())
	}
	key := types.NewCommitKey(commitKey[:])
	signatureDigest := sha256.Sum256(commit.ServiceSignature)
	existing, found, err := k.getCommitStateIfExists(ctx, key)
	if err != nil {
		return plan, err
	}
	if found {
		if !commitReplayMatches(existing, commit, commitKey[:], digest[:], signatureDigest[:]) {
			return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "conflicting verify commit replay")
		}
		return verifyCommitPlan{key: key, keyBytes: commitKey[:], digest: digest[:], state: existing, isReplay: true, panel: true}, nil
	}
	if height > commit.ExpiryHeight {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "verify commit credential has expired")
	}
	operatorBytes, operator, err := k.canonicalAddress("verifier_operator_address", commit.VerifierOperatorAddress)
	if err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, err.Error())
	}
	taskKey := types.NewTaskKey(commit.TaskId)
	core, err := k.TaskCore.Get(ctx, taskKey)
	if err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "task core unavailable")
	}
	if !bytes.Equal(core.TaskId, commit.TaskId) {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "task is not accepting verifier commits")
	}
	round := audit.PanelRounds[roundIndex]
	if audit.ResultHeight != 0 || round.ClosedHeight != 0 || round.AssignmentHeight == 0 || len(round.Members) == 0 ||
		height < round.AssignmentHeight {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "task is not accepting verifier commits")
	}
	if !anchorPanelMember(round, operator) {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "verifier is not selected for this round")
	}
	params, err := k.ParamsForTask(ctx, taskKey)
	if err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "task parameters unavailable")
	}
	clock, err := k.anchorPanelRoundClock(ctx, commit.TaskId, round, params, height)
	if err != nil {
		return plan, err
	}
	if height > clock.CommitDeadline {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "commit deadline has passed")
	}
	if err := k.requireCurrentCortexAuthorization(ctx, sdkCtx, operatorBytes, operator, commit.ServiceAuthorizationNonce); err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidSignature, err.Error())
	}
	if err := k.hubKeeper.VerifyCurrentCortexServiceDigest(ctx, operator, commit.ServiceSignature, digest[:], height); err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidSignature, err.Error())
	}
	state := types.CommitState{
		CommitKey:               append([]byte(nil), commitKey[:]...),
		TaskId:                  append([]byte(nil), commit.TaskId...),
		VerifyRound:             commit.VerifyRound,
		VerifierOperatorAddress: operator,
		CommitHash:              append([]byte(nil), commit.CommitHash...),
		CommitSigningDigest:     append([]byte(nil), digest[:]...),
		SignatureDigest:         append([]byte(nil), signatureDigest[:]...),
		CommitHeight:            height,
		Status:                  types.CommitStatusV1_COMMIT_STATUS_V1_ACCEPTED,
	}
	return verifyCommitPlan{key: key, keyBytes: commitKey[:], digest: digest[:], state: state, core: core, panel: true}, nil
}

// applyAnchorPanelCommit stores an accepted panel commit. When it is the last
// member's, the reveal phase starts in this block.
func (k Keeper) applyAnchorPanelCommit(ctx context.Context, plan verifyCommitPlan) error {
	if plan.isReplay {
		return nil
	}
	if err := k.WriteCommit(ctx, plan.key, plan.state); err != nil {
		return err
	}
	if err := emitTypedEvent(ctx, &types.EventCommitAccepted{
		SessionId: plan.core.SessionId, TaskId: plan.state.TaskId, VerifyRound: plan.state.VerifyRound,
		Verifier: plan.state.VerifierOperatorAddress, CommitHash: plan.state.CommitHash,
	}); err != nil {
		return err
	}
	audit, index, ok := k.anchorPanelRoundOf(ctx, plan.state.TaskId, plan.state.VerifyRound)
	if !ok {
		return errorsmod.Wrap(types.ErrInvariantBroken, "panel round of an accepted commit is unavailable")
	}
	taskKey := types.NewTaskKey(plan.state.TaskId)
	params, err := k.ParamsForTask(ctx, taskKey)
	if err != nil {
		return err
	}
	height, err := currentBlockHeight(ctx)
	if err != nil {
		return err
	}
	clock, err := k.anchorPanelRoundClock(ctx, plan.state.TaskId, audit.PanelRounds[index], params, height)
	if err != nil {
		return err
	}
	if !clock.AllCommitted {
		return nil
	}
	if err := k.emitAnchorPanelRevealStarted(ctx, plan.core, plan.state.VerifyRound, clock,
		types.RevealPhaseTrigger_REVEAL_PHASE_TRIGGER_ALL_COMMITS, uint32(len(audit.PanelRounds[index].Members))); err != nil {
		return err
	}
	return k.setAnchorPanelDue(ctx, taskKey, clock.RevealDeadline+1)
}

func (k Keeper) emitAnchorPanelRevealStarted(
	ctx context.Context,
	core types.TaskCoreState,
	verifyRound uint32,
	clock anchorPanelClock,
	trigger types.RevealPhaseTrigger,
	members uint32,
) error {
	if err := emitTypedEvent(ctx, &types.EventRevealPhaseStarted{
		SessionId: append([]byte(nil), core.SessionId...), TaskId: append([]byte(nil), core.TaskId...),
		VerifyRound: verifyRound, RevealDeadlineHeight: clock.RevealDeadline, Trigger: trigger,
	}); err != nil {
		return err
	}
	return emitTypedEvent(ctx, &types.EventCommitDeadlineClosed{
		SessionId: append([]byte(nil), core.SessionId...), TaskId: append([]byte(nil), core.TaskId...),
		VerifyRound: verifyRound, MissingVerifierCount: members - clock.Commits,
		RevealDeadlineHeight: clock.RevealDeadline,
	})
}

// validateAnchorPanelResultEnvelope is validateVerifyResultEnvelope for a
// receipt that reveals a proof verdict: the logprob fields are present with
// their empty values.
func validateAnchorPanelResultEnvelope(chainID string, receipt types.ResultReceiptV3) error {
	if receipt.SchemaVersion != types.ResultReceiptSchemaVersionV3 || receipt.ChainId != chainID || len(receipt.TaskId) != types.Hash32Len ||
		!isAnchorPanelRound(receipt.VerifyRound) || len(receipt.GenerationParamsDigest) != types.Hash32Len ||
		len(receipt.Salt) != types.Hash32Len || isZeroHash32(receipt.Salt) ||
		len(receipt.ServiceSignature) != 64 || receipt.ExpiryHeight == 0 ||
		len(receipt.VerifierValueRoot) != types.Hash32Len || receipt.ProofVerdict == nil {
		return fmt.Errorf("verify result envelope is invalid")
	}
	for _, empty := range [][]byte{receipt.MetricRoot, receipt.AggregateProofHash, receipt.VerifierEvidenceBundleHash, receipt.VerifierEvidenceKeyCommitment} {
		if !isZeroHash32(empty) {
			return fmt.Errorf("a proof verdict receipt carries no logprob commitments")
		}
	}
	if receipt.VerifierEvidenceManifestSizeBytes != 0 || receipt.MetricLeafCount != 0 || receipt.MetricSummary.Size() != 0 {
		return fmt.Errorf("a proof verdict receipt carries no logprob metrics")
	}
	if len(receipt.ProofVerdict.OpeningHash) != types.Hash32Len || len(receipt.ProofVerdict.ProofHash) != types.Hash32Len {
		return fmt.Errorf("proof verdict names no opening and proof")
	}
	_, err := types.CanonicalOperatorAddressBytes("verifier_operator_address", receipt.VerifierOperatorAddress)
	return err
}

// planAnchorPanelResult is planVerifyResultWithAuthority for a panel round.
func (k Keeper) planAnchorPanelResult(
	ctx context.Context,
	receipt types.ResultReceiptV3,
	submitter string,
	builderRelay bool,
	audit types.AnchorAuditState,
	roundIndex int,
) (verifyResultPlan, error) {
	var plan verifyResultPlan
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	height, err := currentBlockHeight(ctx)
	if err != nil {
		return plan, err
	}
	if err := validateAnchorPanelResultEnvelope(sdkCtx.ChainID(), receipt); err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, err.Error())
	}
	if err := k.requireVerificationSubmitter(ctx, receipt.TaskId, receipt.VerifierOperatorAddress, submitter, builderRelay); err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidSignature, err.Error())
	}
	digest, err := types.ResultReceiptSigningDigest(receipt)
	if err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, err.Error())
	}
	metricSummaryHash, err := types.MetricSummaryHash(receipt.MetricSummary)
	if err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, err.Error())
	}
	commitKey, err := types.DeriveCommitKey(receipt.ChainId, receipt.TaskId, receipt.VerifyRound, receipt.VerifierOperatorAddress)
	if err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, err.Error())
	}
	key := types.NewCommitKey(commitKey[:])
	signatureDigest := sha256.Sum256(receipt.ServiceSignature)
	existing, found, err := k.getResultReceiptStateIfExists(ctx, key)
	if err != nil {
		return plan, err
	}
	if found {
		if !resultReplayMatches(existing, receipt, commitKey[:], metricSummaryHash[:], digest[:], signatureDigest[:]) {
			return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "conflicting verify result replay")
		}
		return verifyResultPlan{
			key: key, digest: digest[:], payloadHash: existing.ResultPayloadHash, state: existing,
			round: receipt.VerifyRound, verifier: receipt.VerifierOperatorAddress, isReplay: true, panel: true,
		}, nil
	}
	if height > receipt.ExpiryHeight {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "verify result credential has expired")
	}
	operatorBytes, operator, err := k.canonicalAddress("verifier_operator_address", receipt.VerifierOperatorAddress)
	if err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, err.Error())
	}
	taskKey := types.NewTaskKey(receipt.TaskId)
	core, err := k.TaskCore.Get(ctx, taskKey)
	if err != nil || !bytes.Equal(core.TaskId, receipt.TaskId) {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "task core unavailable")
	}
	round := audit.PanelRounds[roundIndex]
	if audit.ResultHeight != 0 || round.ClosedHeight != 0 || round.AssignmentHeight == 0 || len(round.Members) == 0 {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "task is not accepting verifier results")
	}
	selectedIndex := -1
	for index, member := range round.Members {
		if member == operator {
			selectedIndex = index
		}
	}
	if selectedIndex < 0 {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "verifier is not selected for this round")
	}
	params, err := k.ParamsForTask(ctx, taskKey)
	if err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "task parameters unavailable")
	}
	clock, err := k.anchorPanelRoundClock(ctx, receipt.TaskId, round, params, height)
	if err != nil {
		return plan, err
	}
	if !clock.revealing() {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "task is not accepting verifier results")
	}
	if height > clock.RevealDeadline {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "reveal deadline has passed")
	}
	commit, found, err := k.getCommitStateIfExists(ctx, key)
	if err != nil {
		return plan, err
	}
	if !found || commit.Status != types.CommitStatusV1_COMMIT_STATUS_V1_ACCEPTED ||
		!bytes.Equal(commit.CommitKey, commitKey[:]) || !bytes.Equal(commit.TaskId, receipt.TaskId) ||
		commit.VerifyRound != receipt.VerifyRound || commit.VerifierOperatorAddress != operator {
		return plan, errorsmod.Wrap(types.ErrCommitNotFound, "accepted verifier commit is required before result")
	}
	taskAssignment, err := k.ReadTaskAssignment(ctx, taskKey)
	if err != nil || !bytes.Equal(taskAssignment.GenerationParamsDigest, receipt.GenerationParamsDigest) {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "generation_params_digest does not match task assignment")
	}
	infer, err := k.ReadInferReceipt(ctx, taskKey)
	if err != nil || !bytes.Equal(infer.TaskId, receipt.TaskId) || len(infer.InferReceiptHash) != types.Hash32Len {
		return plan, errorsmod.Wrap(types.ErrInvariantBroken, "accepted infer receipt is unavailable")
	}
	verdict := *receipt.ProofVerdict
	if _, err := validateAnchorPanelVote(audit, round, &types.MsgSubmitAnchorPanelVote{
		TaskId: receipt.TaskId, PanelRound: round.PanelRound, OpeningHash: verdict.OpeningHash, ProofHash: verdict.ProofHash,
		Verdict: verdict.Verdict, Verdicts: verdict.Verdicts, VerifierOperatorAddress: operator,
	}, height); err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, err.Error())
	}
	valueRoot, err := types.ProofVerdictResultDigest(receipt.ChainId, receipt.TaskId, receipt.VerifyRound, operator, verdict)
	if err != nil || !bytes.Equal(valueRoot[:], receipt.VerifierValueRoot) {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "verifier_value_root is not the digest of the proof verdict")
	}
	payloadHash, err := types.VerifierResultPayloadHash(types.VerifierResultPayloadInput{
		ChainID: receipt.ChainId, TaskID: receipt.TaskId, TaskHash: core.AcceptedTaskHash,
		VerifyRound: receipt.VerifyRound, SelectedVerifierIndex: uint32(selectedIndex),
		VerifierOperatorAddress: operator, InferReceiptHash: infer.InferReceiptHash,
		ProfileExecutionSnapshotHash: taskAssignment.ProfileExecutionSnapshotHash,
		GenerationParamsDigest:       receipt.GenerationParamsDigest, VerifierValueRoot: receipt.VerifierValueRoot,
		MetricRoot:      receipt.MetricRoot,
		MetricLeafCount: 0, MetricSummaryHash: metricSummaryHash[:],
		AggregateProofHash:                receipt.AggregateProofHash,
		VerifierEvidenceBundleHash:        receipt.VerifierEvidenceBundleHash,
		VerifierEvidenceManifestSizeBytes: 0,
		VerifierEvidenceKeyCommitment:     receipt.VerifierEvidenceKeyCommitment,
	})
	if err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, err.Error())
	}
	commitment, err := types.ResultCommitmentHash(
		receipt.ChainId, receipt.TaskId, core.AcceptedTaskHash, receipt.VerifyRound,
		operator, receipt.VerifierValueRoot, receipt.Salt,
	)
	if err != nil || !bytes.Equal(commit.CommitHash, commitment[:]) {
		return plan, errorsmod.Wrap(types.ErrInvalidOpenVerify, "result receipt does not open verifier commitment")
	}
	if err := k.requireCurrentCortexAuthorization(ctx, sdkCtx, operatorBytes, operator, receipt.ServiceAuthorizationNonce); err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidSignature, err.Error())
	}
	if err := k.hubKeeper.VerifyCurrentCortexServiceDigest(ctx, operator, receipt.ServiceSignature, digest[:], height); err != nil {
		return plan, errorsmod.Wrap(types.ErrInvalidSignature, err.Error())
	}
	stored := verdict
	stored.Verdicts = append([]types.AnchorPositionVerdictV1(nil), verdict.Verdicts...)
	state := types.ResultReceiptState{
		CommitKey: commitKey[:], TaskId: append([]byte(nil), receipt.TaskId...), VerifyRound: receipt.VerifyRound,
		VerifierOperatorAddress: operator, SelectedVerifierIndex: uint32(selectedIndex),
		MetricRoot:                    append([]byte(nil), receipt.MetricRoot...),
		VerifierEvidenceKeyCommitment: bytes.Clone(receipt.VerifierEvidenceKeyCommitment),
		VerifierValueRoot:             bytes.Clone(receipt.VerifierValueRoot),
		MetricSummary:                 receipt.MetricSummary, MetricSummaryHash: metricSummaryHash[:],
		AggregateProofHash:         append([]byte(nil), receipt.AggregateProofHash...),
		VerifierEvidenceBundleHash: append([]byte(nil), receipt.VerifierEvidenceBundleHash...),
		Salt:                       append([]byte(nil), receipt.Salt...), ResultPayloadHash: payloadHash[:],
		ResultReceiptSigningDigest: digest[:], SignatureDigest: signatureDigest[:], AcceptedHeight: height,
		ProofVerdict: &stored,
	}
	return verifyResultPlan{
		key: key, digest: digest[:], payloadHash: payloadHash[:], state: state, core: core,
		round: receipt.VerifyRound, verifier: operator, panel: true,
	}, nil
}

// applyAnchorPanelResult stores a revealed proof verdict, records it as the
// member's vote of the round, and closes the round when no further result can
// arrive.
func (k Keeper) applyAnchorPanelResult(ctx context.Context, plan verifyResultPlan) error {
	if plan.isReplay {
		return nil
	}
	commit, err := k.ReadCommit(ctx, plan.key)
	if err != nil {
		return err
	}
	commit.XVerifierValueRoot = &types.CommitState_VerifierValueRoot{VerifierValueRoot: bytes.Clone(plan.state.VerifierValueRoot)}
	if err = k.WriteCommit(ctx, plan.key, commit); err != nil {
		return err
	}
	if err := k.WriteResultReceipt(ctx, plan.key, plan.state); err != nil {
		return err
	}
	if err := emitTypedEvent(ctx, &types.EventResultAccepted{
		SessionId: plan.core.SessionId, TaskId: plan.core.TaskId,
		VerifyRound: plan.round, Verifier: plan.verifier,
		ResultReceiptSigningDigest: plan.state.ResultReceiptSigningDigest,
		VerifierValueRoot:          plan.state.VerifierValueRoot,
	}); err != nil {
		return err
	}
	audit, index, ok := k.anchorPanelRoundOf(ctx, plan.state.TaskId, plan.round)
	if !ok || audit.PanelRounds[index].ClosedHeight != 0 || plan.state.ProofVerdict == nil {
		return errorsmod.Wrap(types.ErrInvariantBroken, "panel round of an accepted result is unavailable")
	}
	height, err := currentBlockHeight(ctx)
	if err != nil {
		return err
	}
	taskKey := types.NewTaskKey(plan.state.TaskId)
	round := &audit.PanelRounds[index]
	if _, voted := anchorPanelVoteOf(*round, plan.verifier); voted {
		return errorsmod.Wrap(types.ErrInvariantBroken, "panel member has a recorded vote without a result receipt")
	}
	round.Votes = append(round.Votes, types.AnchorPanelVoteState{
		VerifierOperatorAddress: plan.verifier, Verdict: plan.state.ProofVerdict.Verdict, Height: height,
		Verdicts: append([]types.AnchorPositionVerdictV1(nil), plan.state.ProofVerdict.Verdicts...),
	})
	if err := emitTypedEvent(ctx, &types.EventAnchorPanelVote{
		TaskId: append([]byte(nil), plan.state.TaskId...), PanelRound: round.PanelRound,
		VerifierOperatorAddress: plan.verifier, Verdict: plan.state.ProofVerdict.Verdict,
	}); err != nil {
		return err
	}
	params, err := k.ParamsForTask(ctx, taskKey)
	if err != nil {
		return err
	}
	clock, err := k.anchorPanelRoundClock(ctx, plan.state.TaskId, *round, params, height)
	if err != nil {
		return err
	}
	// Every member that can still reveal has revealed: all members, or, once
	// the commit phase is over, all that committed.
	if uint32(len(round.Votes)) >= clock.Commits && (clock.AllCommitted || height > clock.CommitDeadline) {
		if err := k.closeAnchorPanelRound(ctx, taskKey, &audit, anchorPanelRevealedResult(*round), height); err != nil {
			return err
		}
	}
	return k.AnchorAudit.Set(ctx, taskKey, audit)
}

// anchorPanelRevealedResult is the result of a round from the verdicts its
// members revealed: the verdict that ceil(2N/3) of the N drawn members
// revealed, or no decision.
func anchorPanelRevealedResult(round types.AnchorPanelRoundState) types.AnchorVerdictV1 {
	noDecision := types.AnchorVerdictV1_ANCHOR_VERDICT_V1_NO_VERDICT
	threshold, err := types.ConsensusThreshold(uint32(len(round.Members)))
	if err != nil {
		return noDecision
	}
	pass, reject, unavailable := anchorPanelTally(round)
	switch {
	case reject >= threshold && pass >= threshold:
		return noDecision
	case reject >= threshold:
		return types.AnchorVerdictV1_ANCHOR_VERDICT_V1_REJECT
	case unavailable >= threshold:
		return types.AnchorVerdictV1_ANCHOR_VERDICT_V1_UNAVAILABLE
	case pass >= threshold:
		return types.AnchorVerdictV1_ANCHOR_VERDICT_V1_PASS
	}
	return noDecision
}

// advanceAnchorPanelRound is the sweep's step for a drawn, open round: it
// starts the reveal phase at the commit deadline, closes a round that too few
// members committed to, and closes the round at its reveal deadline. It
// reports the height of the next visit while the round stays open.
func (k Keeper) advanceAnchorPanelRound(
	ctx context.Context,
	taskKey types.TaskKey,
	audit *types.AnchorAuditState,
	index int,
	height uint64,
) error {
	noDecision := types.AnchorVerdictV1_ANCHOR_VERDICT_V1_NO_VERDICT
	round := audit.PanelRounds[index]
	params, err := k.ParamsForTask(ctx, taskKey)
	if err != nil {
		return k.closeAnchorPanelRound(ctx, taskKey, audit, noDecision, height)
	}
	clock, err := k.anchorPanelRoundClock(ctx, audit.TaskId, round, params, height)
	if err != nil {
		return k.closeAnchorPanelRound(ctx, taskKey, audit, noDecision, height)
	}
	if !clock.revealing() {
		return k.setAnchorPanelDue(ctx, taskKey, clock.CommitDeadline+1)
	}
	if height > clock.RevealDeadline {
		return k.closeAnchorPanelRound(ctx, taskKey, audit, anchorPanelRevealedResult(round), height)
	}
	if clock.AllCommitted {
		return k.setAnchorPanelDue(ctx, taskKey, clock.RevealDeadline+1)
	}
	// The commit deadline passed with a member missing.
	threshold, err := types.ConsensusThreshold(uint32(len(round.Members)))
	if err != nil || clock.Commits < threshold {
		return k.closeAnchorPanelRound(ctx, taskKey, audit, noDecision, height)
	}
	if uint32(len(round.Votes)) >= clock.Commits {
		return k.closeAnchorPanelRound(ctx, taskKey, audit, anchorPanelRevealedResult(round), height)
	}
	if core, err := k.TaskCore.Get(ctx, taskKey); err == nil && height == clock.CommitDeadline+1 {
		if err := k.emitAnchorPanelRevealStarted(ctx, core, round.PanelRound, clock,
			types.RevealPhaseTrigger_REVEAL_PHASE_TRIGGER_COMMIT_DEADLINE, uint32(len(round.Members))); err != nil {
			return err
		}
	}
	return k.setAnchorPanelDue(ctx, taskKey, clock.RevealDeadline+1)
}

// removeAnchorPanelRoundRow deletes one commit or result row of the audit's
// panel rounds and reports whether it deleted one.
func (k Keeper) removeAnchorPanelRoundRow(ctx context.Context, taskKey types.TaskKey, audit types.AnchorAuditState) (bool, error) {
	for _, round := range audit.PanelRounds {
		for _, member := range round.Members {
			commit, err := types.DeriveCommitKey(sdkChainID(ctx), taskKey, round.PanelRound, member)
			if err != nil {
				continue
			}
			key := types.NewCommitKey(commit[:])
			if has, err := k.ResultReceiptState.Has(ctx, key); err != nil {
				return false, err
			} else if has {
				return true, k.ResultReceiptState.Remove(ctx, key)
			}
			if has, err := k.CommitState.Has(ctx, key); err != nil {
				return false, err
			} else if has {
				return true, k.CommitState.Remove(ctx, key)
			}
		}
	}
	return false, nil
}
