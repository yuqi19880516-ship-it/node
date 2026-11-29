package keeper

import (
	"bytes"
	"context"

	"cosmossdk.io/collections"
	errorsmod "cosmossdk.io/errors"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/TrueOpen/node/x/task/types"
)

// SubmitAnchorPanelVote is refused. A member of a panel round commits and
// reveals its proof verdict with MsgSubmitVerifyCommit and
// MsgSubmitVerifyResult, as a Verifier of a verification round does.
func (m msgServer) SubmitAnchorPanelVote(_ context.Context, req *types.MsgSubmitAnchorPanelVote) (*types.MsgSubmitAnchorPanelVoteResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "anchor panel vote request is required")
	}
	return nil, errorsmod.Wrap(types.ErrInvalidAssignment,
		"a panel verdict is committed with MsgSubmitVerifyCommit and revealed with MsgSubmitVerifyResult")
}

// RequestAnchorReaudit is refused. A published panel verdict is challenged
// with MsgOpenChallengeRound, the message that opens the challenge round of a
// verification round.
func (m msgServer) RequestAnchorReaudit(context.Context, *types.MsgRequestAnchorReaudit) (*types.MsgRequestAnchorReauditResponse, error) {
	return nil, errorsmod.Wrap(types.ErrInvalidAssignment,
		"a panel verdict is challenged with MsgOpenChallengeRound; MsgRequestAnchorReaudit is not accepted")
}

// AnchorPanelAssignments pages over the open panel rounds an operator is a
// member of, with everything it needs to vote.
func (q queryServer) AnchorPanelAssignments(ctx context.Context, req *types.QueryAnchorPanelAssignmentsRequest) (*types.QueryAnchorPanelAssignmentsResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "anchor panel assignments request is required")
	}
	if len(req.StartAfter) != 0 && len(req.StartAfter) != types.Hash32Len {
		return nil, status.Error(codes.InvalidArgument, "start_after must be 32 bytes")
	}
	raw, err := q.k.sessionAddressToStore("verifier_operator_address", req.VerifierOperatorAddress)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	_, operator, err := q.k.canonicalAddress("verifier_operator_address", req.VerifierOperatorAddress)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	limit := anchorPageLimit(req.Limit)
	rng := collections.NewPrefixedPairRange[types.AddrKey, types.Hash32Key](raw)
	if len(req.StartAfter) == types.Hash32Len {
		rng = rng.StartExclusive(types.NewTaskKey(req.StartAfter))
	}
	iter, err := q.k.AnchorPanelMemberIndex.Iterate(ctx, rng)
	if err != nil {
		return nil, err
	}
	defer iter.Close()
	out := &types.QueryAnchorPanelAssignmentsResponse{}
	var last []byte
	for ; iter.Valid(); iter.Next() {
		if len(out.Assignments) >= limit {
			out.Next = append([]byte(nil), last...)
			break
		}
		key, err := iter.Key()
		if err != nil {
			return nil, err
		}
		taskKey := key.K2()
		last = taskKey
		audit, err := q.k.AnchorAudit.Get(ctx, taskKey)
		if err != nil {
			continue
		}
		index, open := anchorPanelOpenRound(audit)
		if !open || !anchorPanelMember(audit.PanelRounds[index], operator) {
			continue
		}
		round := audit.PanelRounds[index]
		assignment := types.AnchorPanelAssignmentV1{
			TaskId: append([]byte(nil), audit.TaskId...), PanelRound: round.PanelRound, Kind: round.Kind,
			AssignmentHeight: round.AssignmentHeight, VoteDeadlineHeight: round.VoteDeadlineHeight, Audit: audit,
		}
		if core, err := q.k.TaskCore.Get(ctx, taskKey); err == nil && bytes.Equal(core.TaskId, audit.TaskId) {
			assignment.ModelId = append([]byte(nil), core.ModelId...)
			assignment.ProfileVersion = core.ProfileVersion
			assignment.RegistrationHash = q.k.AnchorRegistrationHash(ctx, core.ModelId, core.ProfileVersion)
		}
		out.Assignments = append(out.Assignments, assignment)
	}
	return out, nil
}

// AnchorAuditsUnderReview pages over the audits whose provisional verdict is
// published and not final yet.
func (q queryServer) AnchorAuditsUnderReview(ctx context.Context, req *types.QueryAnchorAuditsUnderReviewRequest) (*types.QueryAnchorAuditsUnderReviewResponse, error) {
	if req == nil {
		req = &types.QueryAnchorAuditsUnderReviewRequest{}
	}
	if len(req.StartAfter) != 0 && len(req.StartAfter) != types.Hash32Len {
		return nil, status.Error(codes.InvalidArgument, "start_after must be 32 bytes")
	}
	limit := anchorPageLimit(req.Limit)
	var rng collections.Ranger[types.TaskKey]
	if len(req.StartAfter) == types.Hash32Len {
		rng = new(collections.Range[types.TaskKey]).StartExclusive(types.NewTaskKey(req.StartAfter))
	}
	iter, err := q.k.AnchorUnderReviewIndex.Iterate(ctx, rng)
	if err != nil {
		return nil, err
	}
	defer iter.Close()
	out := &types.QueryAnchorAuditsUnderReviewResponse{}
	var last []byte
	for ; iter.Valid(); iter.Next() {
		if len(out.Audits) >= limit {
			out.Next = append([]byte(nil), last...)
			break
		}
		taskKey, err := iter.Key()
		if err != nil {
			return nil, err
		}
		last = taskKey
		audit, err := q.k.AnchorAudit.Get(ctx, taskKey)
		if err != nil || audit.ResultHeight != 0 {
			continue
		}
		out.Audits = append(out.Audits, audit)
	}
	return out, nil
}

// anchorPanelCandidateWindow answers the candidate-window query for a panel
// round that is choosing its members: the frozen window header and, once the
// window beacon has ranked it, its members in rank order. It reports
// found=false when the task has no working row for that round (the round was
// drawn or closed, or the task has no panel audit), so the caller falls back to
// the verification rounds.
func (q *queryServer) anchorPanelCandidateWindow(ctx context.Context, taskKey types.TaskKey, panelRound uint32) (*types.QueryVerifierCandidateWindowResponse, bool, error) {
	selection, found, err := q.k.loadAnchorPanelSelection(ctx, taskKey)
	if err != nil {
		return nil, true, status.Error(codes.Internal, "panel selection row is unreadable")
	}
	if !found || selection.PanelRound != panelRound {
		return nil, false, nil
	}
	if selection.Window.Status != types.VerifierCandidateWindowStatusV1_VERIFIER_CANDIDATE_WINDOW_STATUS_V1_READY {
		return nil, true, status.Error(codes.FailedPrecondition, "verifier candidate window is not materialized")
	}
	caps, err := q.queryCaps(ctx)
	if err != nil {
		return nil, true, err
	}
	response := &types.QueryVerifierCandidateWindowResponse{Window: selection.Window, Members: selection.Members}
	if response.Members == nil {
		response.Members = []types.VerifierCandidateWindowMemberState{}
	}
	if uint64(response.Size()) > caps.responseSize {
		return nil, true, status.Error(codes.ResourceExhausted, "verifier candidate window exceeds the response byte cap")
	}
	return response, true, nil
}

func anchorPageLimit(requested uint32) int {
	limit := int(requested)
	if limit <= 0 {
		limit = anchorPendingDefaultLimit
	}
	if limit > anchorPendingMaxLimit {
		limit = anchorPendingMaxLimit
	}
	return limit
}
