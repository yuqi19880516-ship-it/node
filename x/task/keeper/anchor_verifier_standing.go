package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	shared "github.com/TrueOpen/node/x/shared/types"
	"github.com/TrueOpen/node/x/task/types"
)

// Audit allowance of a panel Verifier. The value of the tasks an operator was
// drawn for inside the current allowance window, plus the task at hand, times
// anchor_verifier_bond_multiple, must not exceed its effective bond. An
// operator with no history is admitted by its bond alone. The rule is off
// while anchor_verifier_bond_multiple is zero.
//
// Only audited_value and updated_height of VerifierAuditStandingState are
// read and written. What a panel Verifier risks for a missing commit or a
// missing result is the Hub fault of a verification round, taken against the
// liability reserved for it at assignment (anchor_panel_liability.go).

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

// anchorVerifierStandingAllows applies the allowance to an operator that is
// otherwise eligible for a panel of the task. A standing that cannot be read
// admits nobody.
func (k Keeper) anchorVerifierStandingAllows(ctx context.Context, operator string, orderValue, effectiveBond, height uint64, params types.TaskParamsV1) bool {
	standing, _, err := k.verifierStanding(ctx, operator)
	if err != nil {
		return false
	}
	v := params.Verification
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
		// The row holds the allowance use and nothing else.
		standing = types.VerifierAuditStandingState{
			OperatorAddress: standing.OperatorAddress, AuditedValue: shared.NewAmount(used), UpdatedHeight: height,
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

// VerifierAuditStanding returns an operator's allowance use inside the current
// window and the value its current bond lets it audit per window. The other
// fields of the standing are not kept and are reported empty.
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
	standing = types.VerifierAuditStandingState{
		OperatorAddress: operator, UpdatedHeight: standing.UpdatedHeight,
		AuditedValue: shared.NewAmount(verifierAuditedValue(standing, params.Verification.AnchorVerifierAllowanceWindowBlocks, height)),
	}
	out := &types.QueryVerifierAuditStandingResponse{Standing: standing, AllowanceLimit: shared.NewAmount(0)}
	if multiple := uint64(params.Verification.AnchorVerifierBondMultiple); multiple != 0 {
		if bond, found := q.k.hubKeeper.GetServiceBond(sdk.UnwrapSDKContext(ctx), sdk.AccAddress(rawOperator), 1); found {
			out.AllowanceLimit = shared.NewAmount(bond.EffectiveActiveBond / multiple)
		}
	}
	return out, nil
}
