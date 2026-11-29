package keeper

import (
	"context"
	"crypto/sha256"
	"encoding/binary"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	hubtypes "github.com/TrueOpen/node/x/hub/types"
	shared "github.com/TrueOpen/node/x/shared/types"
	"github.com/TrueOpen/node/x/task/types"
)

// Audit standing of a panel Verifier: what the chain remembers about an
// operator's panel duty and what that does to its eligibility for the next
// panel. Three rules, each off while its parameters are zero:
//
//   - Allowance. The value of the tasks an operator was drawn for inside the
//     current allowance window, plus the task at hand, times
//     anchor_verifier_bond_multiple, must not exceed its effective bond. An
//     operator with no history is admitted by its bond alone.
//   - Missed votes. A member that had the whole vote window and cast no vote,
//     or cast UNAVAILABLE while every other member judged the material, missed
//     the round. Misses are counted once per settlement period. Each time the
//     count of periods with a miss inside anchor_verifier_miss_window_blocks
//     reaches another multiple of anchor_verifier_miss_trigger_count the
//     operator sits out one whole settlement period, starting at the next
//     period boundary.
//   - Wrong votes. Only one case exists: a re-audit overturned the published
//     verdict. The members of the earlier rounds that voted the overturned
//     value are deactivated (drawn for no further panel) and, when the task
//     settles, slashed anchor_verifier_wrong_vote_slash_bps of their bond; the
//     account that paid for the re-audit receives anchor_reaudit_reward_bps
//     of what each slash took. A vote on the minority side of a round that
//     no re-audit overturned costs nothing.
//
// From the anchor_verifier_miss_slash_from_trigger-th suspension inside the
// window, a suspension also slashes anchor_verifier_miss_slash_bps (no jail).
//
// A miss or a deactivation touches the Verifier alone. Nothing here is read as
// a statement about the Worker.

func (k Keeper) verifierStanding(ctx context.Context, operator string) (types.VerifierAuditStandingState, []byte, error) {
	raw, err := k.sessionAddressToStore("verifier_operator_address", operator)
	if err != nil {
		return types.VerifierAuditStandingState{}, nil, err
	}
	standing, err := k.VerifierAuditStanding.Get(ctx, raw)
	if err != nil && !errIsNotFound(err) {
		return types.VerifierAuditStandingState{}, nil, err
	}
	if standing.OperatorAddress == "" {
		standing = types.VerifierAuditStandingState{OperatorAddress: operator, AuditedValue: shared.NewAmount(0)}
	}
	return standing, raw, nil
}

// verifierAuditedValue is the value an operator was drawn for inside the
// allowance window that contains height. Windows are consecutive spans of
// window blocks; a standing last touched in an earlier span counts nothing.
func verifierAuditedValue(standing types.VerifierAuditStandingState, window, height uint64) uint64 {
	if window == 0 || standing.UpdatedHeight/window != height/window {
		return 0
	}
	value, err := shared.ParseAmount(standing.AuditedValue)
	if err != nil {
		return 0
	}
	return value
}

// verifierSuspended reports whether the operator sits out the settlement
// period that contains height: the one period before suspended_until_period.
func verifierSuspended(standing types.VerifierAuditStandingState, periodBlocks, height uint64) bool {
	return periodBlocks != 0 && standing.SuspendedUntilPeriod != 0 && height/periodBlocks+1 == standing.SuspendedUntilPeriod
}

// anchorVerifierStandingAllows applies the standing rules to an operator that
// is otherwise eligible for a panel of the task. A standing that cannot be
// read admits nobody.
func (k Keeper) anchorVerifierStandingAllows(ctx context.Context, operator string, orderValue, effectiveBond, height uint64, params types.TaskParamsV1) bool {
	standing, _, err := k.verifierStanding(ctx, operator)
	if err != nil || standing.Deactivated {
		return false
	}
	v := params.Verification
	if verifierSuspended(standing, v.BatchSettlementPeriodBlocks, height) {
		return false
	}
	if v.AnchorVerifierBondMultiple == 0 {
		return true
	}
	audited, overflow := checkedAddUint64(verifierAuditedValue(standing, v.AnchorVerifierAllowanceWindowBlocks, height), orderValue)
	if overflow {
		return false
	}
	required, overflow := checkedMulUint64(audited, uint64(v.AnchorVerifierBondMultiple))
	return !overflow && required <= effectiveBond
}

// noteAnchorPanelDrawn adds the task's value to the allowance use of every
// drawn member.
func (k Keeper) noteAnchorPanelDrawn(ctx context.Context, taskKey types.TaskKey, members []string, height uint64, params types.TaskParamsV1) error {
	window := params.Verification.AnchorVerifierAllowanceWindowBlocks
	if params.Verification.AnchorVerifierBondMultiple == 0 || window == 0 {
		return nil
	}
	core, err := k.TaskCore.Get(ctx, taskKey)
	if err != nil {
		return nil
	}
	orderValue, err := shared.ParseAmount(core.OrderValue)
	if err != nil {
		return nil
	}
	for _, member := range members {
		standing, raw, err := k.verifierStanding(ctx, member)
		if err != nil {
			continue
		}
		used, overflow := checkedAddUint64(verifierAuditedValue(standing, window, height), orderValue)
		if overflow {
			used = ^uint64(0)
		}
		standing.AuditedValue = shared.NewAmount(used)
		standing.UpdatedHeight = height
		if err := k.VerifierAuditStanding.Set(ctx, raw, standing); err != nil {
			return err
		}
	}
	return nil
}

// noteAnchorPanelMisses records the misses of a round that just closed. A
// member that cast no vote is counted only when the round ran to its vote
// deadline: a round decided early by the other members did not give it the
// whole window.
func (k Keeper) noteAnchorPanelMisses(ctx context.Context, taskKey types.TaskKey, round types.AnchorPanelRoundState, height uint64, params types.TaskParamsV1) error {
	v := params.Verification
	if v.BatchSettlementPeriodBlocks == 0 || v.AnchorVerifierMissTriggerCount == 0 || v.AnchorVerifierMissWindowBlocks == 0 {
		return nil
	}
	ranOut := round.VoteDeadlineHeight != 0 && height > round.VoteDeadlineHeight
	period := height / v.BatchSettlementPeriodBlocks
	for _, member := range anchorPanelMissedMembers(round) {
		if _, voted := anchorPanelVoteOf(round, member); !voted && !ranOut {
			continue
		}
		standing, raw, err := k.verifierStanding(ctx, member)
		if err != nil {
			continue
		}
		kept := make([]uint64, 0, len(standing.MissedPeriods)+1)
		listed := false
		for _, missed := range standing.MissedPeriods {
			if missed > period || (period-missed)*v.BatchSettlementPeriodBlocks >= v.AnchorVerifierMissWindowBlocks {
				continue
			}
			kept = append(kept, missed)
			listed = listed || missed == period
		}
		if !listed {
			kept = append(kept, period)
		}
		standing.MissedPeriods = kept
		triggers := uint32(len(kept)) / v.AnchorVerifierMissTriggerCount
		if !listed && triggers > standing.MissTriggersInWindow {
			// One whole period out, from the next period boundary.
			standing.SuspendedUntilPeriod = period + 2
			if v.AnchorVerifierMissSlashFromTrigger != 0 && triggers >= v.AnchorVerifierMissSlashFromTrigger && v.AnchorVerifierMissSlashBps != 0 {
				k.applyAnchorVerifierMissFault(ctx, taskKey, round.PanelRound, member, period, v.AnchorVerifierMissSlashBps, height)
			}
		}
		standing.MissTriggersInWindow = triggers
		if standing.UpdatedHeight == 0 {
			standing.UpdatedHeight = height
		}
		if err := k.VerifierAuditStanding.Set(ctx, raw, standing); err != nil {
			return err
		}
	}
	return nil
}

// anchorOverturnedVoters lists the members whose vote a re-audit overturned:
// the audit is final on a re-audit's decision and they voted the opposite in
// an earlier round. Nothing else makes a vote wrong: not a minority vote in a
// round that stood, not a verdict that comes from a missed deadline, an
// expired late window, unavailable material or no conclusion.
func anchorOverturnedVoters(state types.AnchorAuditState) []string {
	if state.ResultHeight == 0 || !isAnchorDecision(state.TaskVerdict) ||
		state.ResultSource != types.AnchorResultSourceV1_ANCHOR_RESULT_SOURCE_V1_REAUDIT {
		return nil
	}
	return anchorPanelWrongVoters(state.PanelRounds, state.TaskVerdict)
}

// anchorVerifierFaultDigest frames the facts a panel Verifier's fault is
// recorded on: the task, the panel round (zero for an overturned vote, which
// is a fact of the whole audit), the operator and the period.
func anchorVerifierFaultDigest(chainID, domain string, taskID []byte, panelRound uint32, operator string, period uint64) []byte {
	h := sha256.New()
	h.Write([]byte(domain))
	h.Write([]byte(chainID))
	h.Write(taskID)
	var buf [12]byte
	binary.BigEndian.PutUint32(buf[:4], panelRound)
	binary.BigEndian.PutUint64(buf[4:], period)
	h.Write(buf[:])
	h.Write([]byte(operator))
	return h.Sum(nil)
}

// applyAnchorVerifierMissFault slashes a Verifier whose missed periods reached
// a slashing trigger. It runs where a round closes, so a slash the Hub cannot
// apply (no bond left, an unreadable task) is logged and dropped: it must
// never keep the round from closing.
func (k Keeper) applyAnchorVerifierMissFault(ctx context.Context, taskKey types.TaskKey, panelRound uint32, member string, period uint64, bps uint32, height uint64) {
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	core, err := k.TaskCore.Get(ctx, taskKey)
	if err != nil {
		return
	}
	cacheCtx, write := sdkCtx.CacheContext()
	_, _, err = k.hubKeeper.ApplyPanelVerifierFault(sdk.WrapSDKContext(cacheCtx), hubtypes.TaskRoleFaultFact{
		SessionID: append([]byte(nil), core.SessionId...), TaskID: append([]byte(nil), core.TaskId...),
		OperatorAddress: member, Duty: shared.DutyVerifier, FaultType: hubtypes.FaultTypeAnchorVerifierMissed,
		ClassificationSource: shared.FailureClassificationSource_FAILURE_CLASSIFICATION_SOURCE_DEADLINE,
		EvidenceDigest:       anchorVerifierFaultDigest(sdkCtx.ChainID(), "TRUEOPEN_ANCHOR_VERIFIER_MISSED_V1", core.TaskId, panelRound, member, period),
		SlashBps:             bps, Height: height,
	})
	if err != nil {
		sdkCtx.Logger().Error("missed-vote slash of a panel Verifier was not applied", "operator", member, "err", err)
		return
	}
	write()
}

// applyAnchorWrongVoteFaults slashes, at the task's settlement, the members
// whose vote a re-audit overturned, and pays the account that asked for the
// re-audit its share of each slash. It returns the applied faults for the
// task's fault summary. withheld leaves the slashes to the per-model brake.
// A slash the Hub cannot apply is logged and dropped: a Verifier's missing
// bond must never keep the task from settling.
func (k Keeper) applyAnchorWrongVoteFaults(ctx context.Context, inputs settlementInputs, params types.TaskParamsV1, height uint64) []hubtypes.RoleFaultState {
	v := params.Verification
	if inputs.Anchor == nil || v.AnchorVerifierWrongVoteSlashBps == 0 {
		return nil
	}
	var applied []hubtypes.RoleFaultState
	for _, member := range anchorOverturnedVoters(*inputs.Anchor) {
		fact := anchorWrongVoteFact(sdkChainID(ctx), inputs.Core.SessionId, inputs.Core.TaskId, member, v.AnchorVerifierWrongVoteSlashBps, height)
		if inputs.AnchorSlashWithheld {
			// The per-model brake withheld the rejection this slash derives
			// from: the slash waits with it, or is dropped with it.
			if err := k.withholdAnchorVerifierSlash(ctx, params, inputs.Core.ModelId, fact, height); err != nil {
				sdk.UnwrapSDKContext(ctx).Logger().Error("wrong-vote slash of a panel Verifier could not be withheld", "operator", member, "err", err)
			}
			continue
		}
		if state, ok := k.applyOneAnchorWrongVoteFault(ctx, fact, inputs.Anchor.ReauditOpener, v.AnchorReauditRewardBps); ok {
			applied = append(applied, state)
		}
	}
	return applied
}

func anchorWrongVoteFact(chainID string, sessionID, taskID []byte, member string, bps uint32, height uint64) hubtypes.TaskRoleFaultFact {
	return hubtypes.TaskRoleFaultFact{
		SessionID: append([]byte(nil), sessionID...), TaskID: append([]byte(nil), taskID...),
		OperatorAddress: member, Duty: shared.DutyVerifier, FaultType: hubtypes.FaultTypeAnchorVerifierWrongVote,
		ClassificationSource: shared.FailureClassificationSource_FAILURE_CLASSIFICATION_SOURCE_SETTLEMENT,
		EvidenceDigest:       anchorVerifierFaultDigest(chainID, "TRUEOPEN_ANCHOR_VERIFIER_WRONG_VOTE_V1", taskID, 0, member, 0),
		SlashBps:             bps, Height: height,
	}
}

// applyOneAnchorWrongVoteFault slashes one overturned voter and pays the
// re-audit opener its share. It reports false when the Hub refused the slash.
func (k Keeper) applyOneAnchorWrongVoteFault(ctx context.Context, fact hubtypes.TaskRoleFaultFact, opener string, rewardBps uint32) (hubtypes.RoleFaultState, bool) {
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	cacheCtx, write := sdkCtx.CacheContext()
	cache := sdk.WrapSDKContext(cacheCtx)
	state, taken, err := k.hubKeeper.ApplyPanelVerifierFault(cache, fact)
	if err == nil && taken != 0 && opener != "" {
		if reward, ok := mulDivFloorRound(taken, uint64(rewardBps), uint64(types.BasisPointsMaximum)); ok && reward != 0 {
			_, err = k.hubKeeper.PayTreasuryShare(cache, opener, reward)
		}
	}
	if err != nil {
		sdkCtx.Logger().Error("wrong-vote slash of a panel Verifier was not applied", "operator", fact.OperatorAddress, "err", err)
		return hubtypes.RoleFaultState{}, false
	}
	write()
	return state, true
}

// noteAnchorPanelWrongVotes deactivates the members whose vote a re-audit
// overturned. It is safe to repeat.
func (k Keeper) noteAnchorPanelWrongVotes(ctx context.Context, taskKey types.TaskKey, state types.AnchorAuditState) error {
	wrong := anchorOverturnedVoters(state)
	if len(wrong) == 0 {
		return nil
	}
	params, err := k.ParamsForTask(ctx, taskKey)
	if err != nil || params.Verification.AnchorVerifierWrongVoteSlashBps == 0 {
		return nil
	}
	for _, member := range wrong {
		standing, raw, err := k.verifierStanding(ctx, member)
		if err != nil || standing.Deactivated {
			continue
		}
		standing.Deactivated = true
		if standing.UpdatedHeight == 0 {
			standing.UpdatedHeight = state.ResultHeight
		}
		if err := k.VerifierAuditStanding.Set(ctx, raw, standing); err != nil {
			return err
		}
	}
	return nil
}

var _ hubtypes.AuditDeactivationGate = Keeper{}

// AuditCapabilityDeactivated reports whether the operator was deactivated as
// a panel Verifier. The Hub reads it to refuse a new audit-capability
// declaration and to report the capability as it is in effect.
func (k Keeper) AuditCapabilityDeactivated(ctx context.Context, operatorAddress string) (bool, error) {
	_, operator, err := k.canonicalAddress("operator_address", operatorAddress)
	if err != nil {
		return false, nil
	}
	standing, _, err := k.verifierStanding(ctx, operator)
	return standing.Deactivated, err
}

// VerifierAuditStanding returns an operator's audit standing and the value its
// current bond lets it audit per allowance window.
func (q queryServer) VerifierAuditStanding(ctx context.Context, req *types.QueryVerifierAuditStandingRequest) (*types.QueryVerifierAuditStandingResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "verifier audit standing request is required")
	}
	rawOperator, operator, err := q.k.canonicalAddress("operator_address", req.OperatorAddress)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	standing, _, err := q.k.verifierStanding(ctx, operator)
	if err != nil {
		return nil, err
	}
	params, err := q.k.Params.Get(ctx)
	if err != nil {
		return nil, err
	}
	height, err := currentBlockHeight(ctx)
	if err != nil {
		return nil, err
	}
	// What is reported is the use inside the current window.
	standing.AuditedValue = shared.NewAmount(verifierAuditedValue(standing, params.Verification.AnchorVerifierAllowanceWindowBlocks, height))
	out := &types.QueryVerifierAuditStandingResponse{Standing: standing, AllowanceLimit: shared.NewAmount(0)}
	if multiple := uint64(params.Verification.AnchorVerifierBondMultiple); multiple != 0 {
		if bond, found := q.k.hubKeeper.GetServiceBond(sdk.UnwrapSDKContext(ctx), sdk.AccAddress(rawOperator), 1); found {
			out.AllowanceLimit = shared.NewAmount(bond.EffectiveActiveBond / multiple)
		}
	}
	return out, nil
}
