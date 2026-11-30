package keeper

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"sort"
	"strconv"

	errorsmod "cosmossdk.io/errors"
	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	hubtypes "github.com/TrueOpen/node/x/hub/types"
	shared "github.com/TrueOpen/node/x/shared/types"
	"github.com/TrueOpen/node/x/task/types"
)

// The challenge of a panel verdict.
//
// While the verdict of a panel round is published, any account may open one
// challenge round on it with MsgOpenChallengeRound, the message that opens the
// challenge round of a verification round. The opener locks challenge_open_bond
// plus one slot fee per challenge Verifier. The round takes the next round
// number of the task, is staffed by Verifiers that were on no earlier round of
// the task, and runs commit then reveal like every panel round.
//
//	CONCURRED   the challenge Verifiers reveal the published verdict: it stands,
//	            the bond is slashed.
//	DIVERGED    they reveal the opposite verdict: it replaces the published one,
//	            the bond is returned, and at settlement the members that revealed
//	            the overturned verdict take the round-divergence fault; what is
//	            slashed from them repays the slot fees the opener paid.
//	UNRESOLVED, EXPIRED, UNAVAILABLE
//	            no decision, no reveal, or no challenge Verifiers could be
//	            assigned: the published verdict stands and
//	            challenge_inconclusive_bond_slash_bps of the bond is slashed.
//
// Every challenge Verifier that revealed is paid its slot fee from the
// opener's lock when the round closes; unspent slot fees return to the opener.

// anchorChallengeEffectRound is the round marker the Hub's round-effect entry
// accepts. The round itself is identified by its round id.
const anchorChallengeEffectRound = types.ChallengeVerifyRoundV1

// anchorChallengeHubVerifierLimit is the number of Verifier liability
// reservations the Hub holds for one task.
const anchorChallengeHubVerifierLimit = 8

// anchorChallengeRoundID is the round id of a panel challenge round. The
// round id of a verification round is defined for rounds 1 and 2 only, so a
// panel challenge round, whose number is 3 or more, has its own:
// SHA-256("TRUEOPEN_ANCHOR_CHALLENGE_ROUND_ID_V1" || 0x00 || chain_id || 0x00 ||
// task_hash || uint32_be(round)).
func anchorChallengeRoundID(chainID string, taskHash []byte, round uint32) ([32]byte, error) {
	if len(taskHash) != types.Hash32Len || chainID == "" {
		return [32]byte{}, fmt.Errorf("challenge round id needs a chain id and a Hash32 task hash")
	}
	preimage := append([]byte("TRUEOPEN_ANCHOR_CHALLENGE_ROUND_ID_V1\x00"), chainID...)
	preimage = append(preimage, 0)
	preimage = append(preimage, taskHash...)
	preimage = append(preimage, shared.Uint32BE(round)...)
	return sha256.Sum256(preimage), nil
}

// anchorChallengeSlashSource returns the round id under which the Hub keeps
// the slashes of the task's panel challenge round, if its audit has one.
func (k Keeper) anchorChallengeSlashSource(ctx context.Context, taskKey types.TaskKey) ([]byte, types.AnchorAuditState, bool) {
	audit, err := k.AnchorAudit.Get(ctx, taskKey)
	if err != nil || !isAnchorPanelAudit(audit) {
		return nil, audit, false
	}
	round, found := anchorChallengeRound(audit)
	if !found {
		return nil, audit, false
	}
	core, err := k.TaskCore.Get(ctx, taskKey)
	if err != nil {
		return nil, audit, false
	}
	roundID, err := anchorChallengeRoundID(sdkChainID(ctx), core.AcceptedTaskHash, round.PanelRound)
	if err != nil {
		return nil, audit, false
	}
	return roundID[:], audit, true
}

// AnchorPanelChallengeSlash reports whether a slash the Hub recorded for
// taskID under the challenge-effect source sourceID against operator is the
// divergence slash of that task's panel challenge: the source is the round id
// of the audit's challenge round and operator revealed the verdict that round
// overturned. Such a slash has no round-effect row in this module.
func (k Keeper) AnchorPanelChallengeSlash(ctx context.Context, taskID, sourceID []byte, operator string) bool {
	if len(taskID) != types.Hash32Len {
		return false
	}
	roundID, audit, found := k.anchorChallengeSlashSource(ctx, types.NewTaskKey(taskID))
	if !found || !bytes.Equal(roundID, sourceID) {
		return false
	}
	for _, voter := range anchorOverturnedVoters(audit) {
		if voter == operator {
			return true
		}
	}
	return false
}

// AnchorPanelOverturnedMember reports whether operator revealed, on a panel
// round of taskID's audit, the verdict that the audit's challenge round
// overturned. The round-divergence fault of such a member is recorded by the
// Hub's round-effect entry, with the classification digest of the task's own
// class row.
func (k Keeper) AnchorPanelOverturnedMember(ctx context.Context, taskID []byte, operator string) bool {
	if len(taskID) != types.Hash32Len {
		return false
	}
	audit, err := k.AnchorAudit.Get(ctx, types.NewTaskKey(taskID))
	if err != nil || !isAnchorPanelAudit(audit) {
		return false
	}
	if _, found := anchorChallengeRound(audit); !found {
		return false
	}
	for _, voter := range anchorOverturnedVoters(audit) {
		if voter == operator {
			return true
		}
	}
	return false
}

func isAnchorChallengeKind(kind types.AnchorPanelRoundKindV1) bool {
	return kind == types.AnchorPanelRoundKindV1_ANCHOR_PANEL_ROUND_KIND_V1_REAUDIT
}

// anchorChallengeRound returns the audit's challenge round, if it has one.
func anchorChallengeRound(audit types.AnchorAuditState) (types.AnchorPanelRoundState, bool) {
	for _, round := range audit.PanelRounds {
		if isAnchorChallengeKind(round.Kind) {
			return round, true
		}
	}
	return types.AnchorPanelRoundState{}, false
}

// anchorChallengeRoundSize is the number of Verifiers of the audit's challenge
// round: challenge_verifier_count, lowered so that the members of the earlier
// rounds that still hold a reservation and the challenge Verifiers together
// stay within the Hub's limit. Zero when fewer than a full panel would fit.
func (k Keeper) anchorChallengeRoundSize(ctx context.Context, audit types.AnchorAuditState, params types.TaskParamsV1) uint32 {
	held := uint32(0)
	seen := map[string]struct{}{}
	for _, round := range audit.PanelRounds {
		if isAnchorChallengeKind(round.Kind) {
			continue
		}
		for _, member := range round.Members {
			if _, dup := seen[member]; dup {
				continue
			}
			seen[member] = struct{}{}
			reservation, err := k.hubKeeper.GetTaskLiabilityReservation(ctx, audit.TaskId, shared.DutyVerifier, member)
			if err == nil && (reservation.Status == hubtypes.TaskLiabilityStatusReserved ||
				reservation.Status == hubtypes.TaskLiabilityStatusSlashed) {
				held++
			}
		}
	}
	if held >= anchorChallengeHubVerifierLimit {
		return 0
	}
	size := params.Challenge.ChallengeVerifierCount
	if room := anchorChallengeHubVerifierLimit - held; size > room {
		size = room
	}
	if size < params.Verification.AnchorPanelSize {
		return 0
	}
	return size
}

// anchorPanelRoundSize is the number of members drawn for the audit's newest
// round.
func (k Keeper) anchorPanelRoundSize(ctx context.Context, audit types.AnchorAuditState, params types.TaskParamsV1) uint32 {
	if n := len(audit.PanelRounds); n > 0 && isAnchorChallengeKind(audit.PanelRounds[n-1].Kind) {
		return k.anchorChallengeRoundSize(ctx, audit, params)
	}
	return params.Verification.AnchorPanelSize
}

// anchorChallengeQuote is the lock of a challenge round of size Verifiers.
func anchorChallengeQuote(taskID []byte, panelRound uint32, base types.RoundFundingState, size uint32) (shared.RoundFundingQuoteV1, uint64, bool) {
	slotFee := mustAmountValue(base.ChallengeSlotFee)
	bond := mustAmountValue(base.ChallengeOpenBond)
	budget, overflow := checkedMulUint64(slotFee, uint64(size))
	if overflow {
		return shared.RoundFundingQuoteV1{}, 0, false
	}
	total, overflow := checkedAddUint64(bond, budget)
	if overflow {
		return shared.RoundFundingQuoteV1{}, 0, false
	}
	return shared.RoundFundingQuoteV1{
		TaskId: append([]byte(nil), taskID...), VerifyRound: panelRound,
		ChallengeOpenBond: shared.NewAmount(bond), ChallengeSlotFee: shared.NewAmount(slotFee),
		ChallengeVerifierCount: size, VerifierBudget: shared.NewAmount(budget), TotalLock: shared.NewAmount(total),
	}, total, true
}

// openAnchorPanelChallenge opens the challenge round of a published panel
// verdict. It is the MsgOpenChallengeRound path of a task whose audit is
// decided by a Verifier panel.
func (m msgServer) openAnchorPanelChallenge(
	ctx context.Context,
	req *types.MsgOpenChallengeRound,
	core types.TaskCoreState,
	audit types.AnchorAuditState,
	openerBytes []byte,
	opener string,
	maxDebit uint64,
	height uint64,
) (*types.MsgOpenChallengeRoundResponse, error) {
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	taskKey := types.NewTaskKey(req.TaskId)
	params, err := m.k.ParamsForTask(ctx, taskKey)
	if err != nil {
		return nil, err
	}
	budget, err := m.k.TaskBudget.Get(ctx, taskKey)
	if err != nil {
		return nil, errorsmod.Wrap(types.ErrInvalidOpenVerify, "task budget is unavailable")
	}
	infer, err := m.k.ReadInferReceipt(ctx, taskKey)
	if err != nil {
		return nil, errorsmod.Wrap(types.ErrInvalidOpenVerify, "infer receipt is unavailable")
	}
	base, _, err := deriveChallengeFunding(req.TaskId, infer.GeneratedTokenCount, budget, params)
	if err != nil {
		return nil, errorsmod.Wrap(types.ErrInvalidOpenVerify, err.Error())
	}
	if audit.ReauditRequested {
		round, found := anchorChallengeRound(audit)
		if !found || audit.ReauditOpener != opener {
			return nil, errorsmod.Wrap(types.ErrInvalidOpenVerify, "conflicting challenge round replay")
		}
		size := uint32(len(round.Members))
		if size == 0 {
			size = m.k.anchorChallengeRoundSize(ctx, audit, params)
		}
		quote, total, ok := anchorChallengeQuote(req.TaskId, round.PanelRound, base, size)
		if !ok || maxDebit < total {
			return nil, errorsmod.Wrap(types.ErrInvalidOpenVerify, "replay max_total_debit is below the frozen total lock")
		}
		roundID, err := anchorChallengeRoundID(sdkCtx.ChainID(), core.AcceptedTaskHash, round.PanelRound)
		if err != nil {
			return nil, errorsmod.Wrap(types.ErrInvariantBroken, err.Error())
		}
		return &types.MsgOpenChallengeRoundResponse{
			TaskId: append([]byte(nil), req.TaskId...), VerifyRound: round.PanelRound, RoundId: roundID[:],
			Funding: quote, Status: shared.MutationStatusV1_MUTATION_STATUS_V1_NOOP,
		}, nil
	}
	if _, open := anchorPanelOpenRound(audit); open || audit.ResultHeight != 0 || !isAnchorDecision(audit.ProvisionalVerdict) ||
		height < audit.ProvisionalHeight || height >= audit.PublicationEndHeight {
		return nil, errorsmod.Wrap(types.ErrInvalidOpenVerify, "the audit has no published panel verdict open to a challenge")
	}
	size := m.k.anchorChallengeRoundSize(ctx, audit, params)
	if size == 0 {
		return nil, errorsmod.Wrap(types.ErrInvalidOpenVerify, "no challenge Verifiers can be assigned to this task")
	}
	panelRound := anchorPanelFirstRound + uint32(len(audit.PanelRounds))
	quote, total, ok := anchorChallengeQuote(req.TaskId, panelRound, base, size)
	if !ok {
		return nil, errorsmod.Wrap(types.ErrInvariantBroken, "challenge total lock overflows")
	}
	if maxDebit < total {
		return nil, errorsmod.Wrap(types.ErrInvalidOpenVerify, "max_total_debit is below the derived total lock")
	}
	denom := m.k.hubKeeper.GetHubParams(sdkCtx).BusinessDenom
	if denom == "" {
		return nil, errorsmod.Wrap(types.ErrInvariantBroken, "business denomination is unavailable")
	}
	if m.k.bankKeeper.GetBalance(ctx, sdk.AccAddress(openerBytes), denom).Amount.LT(sdkmath.NewIntFromUint64(total)) {
		return nil, errorsmod.Wrap(types.ErrInvalidOpenVerify, "opener balance is below the derived total lock")
	}
	roundID, err := anchorChallengeRoundID(sdkCtx.ChainID(), core.AcceptedTaskHash, panelRound)
	if err != nil {
		return nil, errorsmod.Wrap(types.ErrInvariantBroken, err.Error())
	}
	clock, err := freezeAnchorPanelSelectionClock(height, params.Challenge)
	if err != nil {
		return nil, errorsmod.Wrap(types.ErrInvalidOpenVerify, "challenge round clock is unusable")
	}
	closeDeadline, overflow := checkedHeightAdd(clock.AssignmentDeadlineHeight, params.Verification.AnchorPanelVoteWindowBlocks)
	if overflow {
		return nil, errorsmod.Wrap(types.ErrInvalidOpenVerify, "challenge round clock is unusable")
	}

	cacheCtx, write := sdkCtx.CacheContext()
	cache := sdk.WrapSDKContext(cacheCtx)
	if total > 0 {
		coins := sdk.NewCoins(sdk.NewCoin(denom, sdkmath.NewIntFromUint64(total)))
		if err := m.k.bankKeeper.SendCoinsFromAccountToModule(cache, sdk.AccAddress(openerBytes), shared.TaskChallengeEffectModuleName, coins); err != nil {
			return nil, err
		}
	}
	audit.ReauditRequested = true
	audit.ReauditOpener = opener
	audit.ReauditFee = strconv.FormatUint(total, 10)
	if err := emitTypedEvent(cache, &types.EventChallengeRoundOpened{
		TaskId: append([]byte(nil), req.TaskId...), VerifyRound: panelRound, Opener: opener,
		PrevRoundFactsHash: make([]byte, types.Hash32Len), Bond: quote.ChallengeOpenBond,
		VerifierBudget: quote.VerifierBudget, RoundCloseDeadlineHeight: closeDeadline,
	}); err != nil {
		return nil, err
	}
	if err := m.k.openAnchorPanelRound(cache, taskKey, &audit, types.AnchorPanelRoundKindV1_ANCHOR_PANEL_ROUND_KIND_V1_REAUDIT, height); err != nil {
		return nil, err
	}
	if n := len(audit.PanelRounds); n > 0 && audit.PanelRounds[n-1].ClosedHeight == 0 {
		audit.PanelRounds[n-1].PanelFee = strconv.FormatUint(mustAmountValue(quote.VerifierBudget), 10)
	}
	if err := m.k.AnchorAudit.Set(cache, taskKey, audit); err != nil {
		return nil, err
	}
	write()
	return &types.MsgOpenChallengeRoundResponse{
		TaskId: append([]byte(nil), req.TaskId...), VerifyRound: panelRound, RoundId: roundID[:],
		Funding: quote, Status: shared.MutationStatusV1_MUTATION_STATUS_V1_APPLIED,
	}, nil
}

// anchorChallengeOutcome names how a closed challenge round relates to the
// published verdict.
func anchorChallengeOutcome(provisional types.AnchorVerdictV1, round types.AnchorPanelRoundState) shared.RoundOutcomeV1 {
	switch {
	case len(round.Members) == 0:
		return shared.RoundOutcomeV1_ROUND_OUTCOME_V1_UNAVAILABLE
	case isAnchorDecision(round.Result) && round.Result == provisional:
		return shared.RoundOutcomeV1_ROUND_OUTCOME_V1_CONCURRED
	case isAnchorDecision(round.Result) && isAnchorDecision(provisional):
		return shared.RoundOutcomeV1_ROUND_OUTCOME_V1_DIVERGED
	case len(round.Votes) == 0:
		return shared.RoundOutcomeV1_ROUND_OUTCOME_V1_EXPIRED
	default:
		return shared.RoundOutcomeV1_ROUND_OUTCOME_V1_UNRESOLVED
	}
}

func anchorChallengeTaskVerdict(result types.AnchorVerdictV1) types.TaskVerdict {
	switch result {
	case types.AnchorVerdictV1_ANCHOR_VERDICT_V1_PASS:
		return types.TaskVerdict_TASK_VERDICT_PASS
	case types.AnchorVerdictV1_ANCHOR_VERDICT_V1_REJECT:
		return types.TaskVerdict_TASK_VERDICT_FAIL
	default:
		return types.TaskVerdict_TASK_VERDICT_NO_CONSENSUS
	}
}

// resolveAnchorChallengeFunding spends the opener's lock when the challenge
// round closes: a slot fee to every challenge Verifier that revealed, the
// unspent slot fees back to the opener, and the bond returned or slashed by
// the outcome. After a DIVERGED round the audit keeps, in reaudit_fee, the
// slot fees the opener paid; settlement repays them from what is slashed.
func (k Keeper) resolveAnchorChallengeFunding(ctx context.Context, taskKey types.TaskKey, audit *types.AnchorAuditState, round types.AnchorPanelRoundState, height uint64) error {
	outcome := anchorChallengeOutcome(audit.ProvisionalVerdict, round)
	total, err := strconv.ParseUint(audit.ReauditFee, 10, 64)
	if err != nil {
		total = 0
	}
	audit.ReauditFee = "0"
	if err := emitTypedEvent(ctx, &types.EventVerificationRoundClosed{
		TaskId: append([]byte(nil), audit.TaskId...), VerifyRound: round.PanelRound,
		XRoundOutcome: &types.EventVerificationRoundClosed_RoundOutcome{RoundOutcome: outcome},
		Verdict:       anchorChallengeTaskVerdict(round.Result), RoundFactsHash: make([]byte, types.Hash32Len),
		RoundEffectRoot: make([]byte, types.Hash32Len), ClosedHeight: height,
	}); err != nil {
		return err
	}
	if total == 0 || audit.ReauditOpener == "" {
		return nil
	}
	bond, inconclusiveBps := uint64(0), uint32(0)
	if params, err := k.ParamsForTask(ctx, taskKey); err == nil {
		if value, err := shared.ParseAmount(params.Challenge.ChallengeOpenBond); err == nil {
			bond = value
		}
		inconclusiveBps = params.Challenge.ChallengeInconclusiveBondSlashBps
	} else {
		// Without the task's parameters nothing can be slashed: the whole lock
		// goes back to the opener.
		return k.sendChallengeFundsToAccount(ctx, audit.ReauditOpener, total)
	}
	if bond > total {
		bond = total
	}
	budget := total - bond
	paid := uint64(0)
	if n := uint64(len(round.Members)); n != 0 {
		slot := budget / n
		for _, member := range round.Members {
			if _, revealed := anchorPanelVoteOf(round, member); !revealed || slot == 0 {
				continue
			}
			if err := k.sendChallengeFundsToAccount(ctx, member, slot); err != nil {
				return err
			}
			paid += slot
		}
	}
	bondSlash := uint64(0)
	switch outcome {
	case shared.RoundOutcomeV1_ROUND_OUTCOME_V1_DIVERGED:
		audit.ReauditFee = strconv.FormatUint(paid, 10)
	case shared.RoundOutcomeV1_ROUND_OUTCOME_V1_CONCURRED:
		bondSlash = bond
	default:
		bondSlash, _ = mulDivFloorRound(bond, uint64(inconclusiveBps), uint64(types.BasisPointsMaximum))
		if bondSlash > bond {
			bondSlash = bond
		}
	}
	if err := k.sendChallengeFundsToAccount(ctx, audit.ReauditOpener, total-paid-bondSlash); err != nil {
		return err
	}
	if bondSlash == 0 {
		return nil
	}
	_, err = k.anchorChallengeHubEffect(ctx, *audit, round.PanelRound, shared.RoundEconomicEffectV1{
		EffectKind:      shared.RoundEconomicEffectKindV1_ROUND_ECONOMIC_EFFECT_KIND_V1_TREASURY_RESIDUAL,
		RequestedAmount: shared.NewAmount(bondSlash),
	}, shared.Duty_DUTY_UNSPECIFIED, bondSlash, nil, height)
	return err
}

// anchorChallengeHubEffect applies one Hub-owned effect of the challenge round
// through the Hub's round-effect entry and returns the pool left after it.
func (k Keeper) anchorChallengeHubEffect(
	ctx context.Context,
	audit types.AnchorAuditState,
	panelRound uint32,
	effect shared.RoundEconomicEffectV1,
	duty shared.Duty,
	pool uint64,
	evidenceDigest []byte,
	height uint64,
) (uint64, error) {
	taskKey := types.NewTaskKey(audit.TaskId)
	core, err := k.TaskCore.Get(ctx, taskKey)
	if err != nil {
		return pool, err
	}
	roundID, err := anchorChallengeRoundID(sdkChainID(ctx), core.AcceptedTaskHash, panelRound)
	if err != nil {
		return pool, err
	}
	effect.AppliedAmount, effect.UnfilledAmount = shared.NewAmount(0), shared.NewAmount(0)
	effect.Status = shared.RoundEconomicEffectStatusV1_ROUND_ECONOMIC_EFFECT_STATUS_V1_PENDING
	receipt, err := k.hubKeeper.ApplyRoundEconomicEffect(ctx, hubtypes.RoundEconomicEffectApplyRequest{
		SessionID: core.SessionId, TaskID: taskKey, RoundID: roundID[:], VerifyRound: anchorChallengeEffectRound,
		Duty: duty, Effect: effect, EffectPoolBalance: shared.NewAmount(pool),
		EvidenceDigest: evidenceDigest, Height: height,
	})
	if err != nil {
		return pool, err
	}
	left, err := shared.ParseAmount(receipt.EffectPoolBalance)
	if err != nil {
		return pool, err
	}
	return left, nil
}

// applyAnchorChallengeDivergence applies, at the task's settlement, what a
// DIVERGED challenge round means for the members that revealed the overturned
// verdict: the round-divergence fault and the challenge slash of their task
// liability. What is slashed first repays the slot fees the opener paid, and
// the rest goes to the treasury. A member whose reservation is no longer held
// is passed over, and a step the Hub refuses is left out: neither holds up the
// settlement of the task.
func (k Keeper) applyAnchorChallengeDivergence(
	ctx context.Context,
	inputs settlementInputs,
	rows []types.TaskFailureClassState,
	height uint64,
) []taskRoleFaultRecord {
	if inputs.Anchor == nil || !isAnchorPanelAudit(*inputs.Anchor) || len(rows) == 0 {
		return nil
	}
	audit := *inputs.Anchor
	round, found := anchorChallengeRound(audit)
	voters := anchorOverturnedVoters(audit)
	if !found || len(voters) == 0 {
		return nil
	}
	row := rows[0]
	for _, candidate := range rows {
		if candidate.VerifyRound == inputs.EffectiveRound {
			row = candidate
		}
	}
	if len(row.EvidenceDigest) != types.Hash32Len {
		return nil
	}
	params, err := k.ParamsForTask(ctx, types.NewTaskKey(audit.TaskId))
	if err != nil {
		return nil
	}
	slashBps := logprobChallengeSlashBps(params, shared.DutyVerifier, params.Challenge.ChallengeFaultSlashBps)
	type subject struct {
		operator string
		key      []byte
	}
	subjects := make([]subject, 0, len(voters))
	for _, voter := range voters {
		key, err := types.CanonicalOperatorAddressBytes("effect source", voter)
		if err != nil {
			continue
		}
		subjects = append(subjects, subject{operator: voter, key: key})
	}
	sort.SliceStable(subjects, func(a, b int) bool { return bytes.Compare(subjects[a].key, subjects[b].key) < 0 })

	if inputs.AnchorSlashWithheld || k.anchorBrakeEngaged(ctx, params, inputs.Core.ModelId, height) {
		// Per-model brake: while the model's period is tripped, or the
		// Worker's slash of this task was withheld, nothing is applied to the
		// overturned members. Their task liability is released with the
		// settlement, so the effect cannot be applied later either.
		return nil
	}

	var faults []taskRoleFaultRecord
	pool := uint64(0)
	// The Hub refuses a slash effect with index 0.
	index := uint32(1)
	for _, item := range subjects {
		reservation, err := k.hubKeeper.GetTaskLiabilityReservation(ctx, audit.TaskId, shared.DutyVerifier, item.operator)
		if err != nil || reservation.Status != hubtypes.TaskLiabilityStatusReserved {
			continue
		}
		fact := hubtypes.TaskRoleFaultFact{
			SessionID: append([]byte(nil), inputs.Core.SessionId...), TaskID: append([]byte(nil), inputs.Core.TaskId...),
			OperatorAddress: item.operator, Duty: shared.DutyVerifier, FaultType: hubtypes.FaultTypeRoundDivergence,
			ClassificationSource: shared.FailureClassificationSource_FAILURE_CLASSIFICATION_SOURCE_VERIFICATION_ROUND,
			EvidenceDigest:       append([]byte(nil), row.EvidenceDigest...), SlashBps: 0, Height: height,
		}
		// The Hub's round-effect entry records the round-divergence fault
		// itself before it slashes. With nothing to slash the fault is
		// recorded directly.
		if requested, ok := mulDivFloorRound(reservation.ReservedAmount, uint64(slashBps), uint64(types.BasisPointsMaximum)); ok && requested != 0 {
			cacheCtx, write := sdk.UnwrapSDKContext(ctx).CacheContext()
			left, err := k.anchorChallengeHubEffect(sdk.WrapSDKContext(cacheCtx), audit, round.PanelRound, shared.RoundEconomicEffectV1{
				EffectIndex:     index,
				EffectKind:      shared.RoundEconomicEffectKindV1_ROUND_ECONOMIC_EFFECT_KIND_V1_SERVICE_SLASH,
				XSourceAddress:  &shared.RoundEconomicEffectV1_SourceAddress{SourceAddress: item.operator},
				RequestedAmount: shared.NewAmount(requested),
			}, shared.DutyVerifier, pool, row.EvidenceDigest, height)
			if err != nil {
				continue
			}
			write()
			pool = left
			index++
		}
		cacheCtx, write := sdk.UnwrapSDKContext(ctx).CacheContext()
		applied, err := k.hubKeeper.ApplyTaskRoleFault(sdk.WrapSDKContext(cacheCtx), fact)
		if err != nil {
			continue
		}
		write()
		faults = append(faults, taskRoleFaultRecord{
			faultID: append([]byte(nil), applied.FaultId...), operatorAddress: applied.OperatorAddress,
			duty: applied.Duty, faultClass: applied.FaultClass,
			classificationSource: applied.ClassificationSource,
			evidenceDigest:       append([]byte(nil), applied.EvidenceDigest...),
			jailDelta:            applied.JailDelta, status: applied.Status,
		})
	}
	if pool == 0 {
		return faults
	}
	if recovery, err := strconv.ParseUint(audit.ReauditFee, 10, 64); err == nil && recovery != 0 && audit.ReauditOpener != "" {
		cacheCtx, write := sdk.UnwrapSDKContext(ctx).CacheContext()
		left, err := k.anchorChallengeHubEffect(sdk.WrapSDKContext(cacheCtx), audit, round.PanelRound, shared.RoundEconomicEffectV1{
			EffectIndex:         index,
			EffectKind:          shared.RoundEconomicEffectKindV1_ROUND_ECONOMIC_EFFECT_KIND_V1_OPENER_COST_RECOVERY,
			XDestinationAddress: &shared.RoundEconomicEffectV1_DestinationAddress{DestinationAddress: audit.ReauditOpener},
			RequestedAmount:     shared.NewAmount(recovery),
		}, shared.Duty_DUTY_UNSPECIFIED, pool, nil, height)
		if err == nil {
			write()
			pool = left
			index++
		}
	}
	if pool != 0 {
		cacheCtx, write := sdk.UnwrapSDKContext(ctx).CacheContext()
		if _, err := k.anchorChallengeHubEffect(sdk.WrapSDKContext(cacheCtx), audit, round.PanelRound, shared.RoundEconomicEffectV1{
			EffectIndex:     index,
			EffectKind:      shared.RoundEconomicEffectKindV1_ROUND_ECONOMIC_EFFECT_KIND_V1_TREASURY_RESIDUAL,
			RequestedAmount: shared.NewAmount(pool),
		}, shared.Duty_DUTY_UNSPECIFIED, pool, nil, height); err == nil {
			write()
		}
	}
	return faults
}
