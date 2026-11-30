package keeper

import (
	"bytes"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/gogoproto/proto"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/TrueOpen/node/x/task/types"
)

func (f *anchorPanelFixture) queryCommit(height uint64, round uint32, member string) (*types.QueryVerifyCommitResponse, error) {
	return (&queryServer{k: f.keeper}).VerifyCommit(f.at(int64(height)), &types.QueryVerifyCommitRequest{
		TaskId: f.taskID, VerifyRound: round, VerifierOperatorAddress: member,
	})
}

func (f *anchorPanelFixture) queryResult(height uint64, round uint32, member string) (*types.QueryResultReceiptResponse, error) {
	return (&queryServer{k: f.keeper}).ResultReceipt(f.at(int64(height)), &types.QueryResultReceiptRequest{
		TaskId: f.taskID, VerifyRound: round, VerifierOperatorAddress: member,
	})
}

// typedEventsOf runs fn on a context with its own event manager and returns
// the typed events of type T it emitted.
func typedEventsOf[T proto.Message](t *testing.T, ctx sdk.Context, fn func(sdk.Context) error) []T {
	t.Helper()
	ctx = ctx.WithEventManager(sdk.NewEventManager())
	require.NoError(t, fn(ctx))
	var out []T
	for _, event := range ctx.EventManager().Events() {
		typed, err := sdk.ParseTypedEvent(abciEvent(event))
		if err != nil {
			continue
		}
		if match, ok := typed.(T); ok {
			out = append(out, match)
		}
	}
	return out
}

// A member of a panel round reads the round's state by query alone: its own
// and the other members' commit rows, from which the reveal phase and its
// deadline follow, and its result row. The events of the round name the panel
// round, not the task's own verification round.
func TestPanelRoundStateIsReadableByQuery(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	round := f.assign(t)
	require.Equal(t, uint32(2), round.PanelRound)
	at := round.AssignmentHeight + 2
	commitDeadline := f.commitDeadline(t, round)
	reveal := round.VoteDeadlineHeight - commitDeadline

	// What Query/Task serves while the panel round runs: the task's own
	// round-1 assignment, with no Verifier and no reveal deadline. The panel
	// round is not in it.
	view, err := (&queryServer{k: f.keeper}).Task(f.at(int64(at)), &types.QueryTaskRequest{TaskId: f.taskID})
	require.NoError(t, err)
	active := view.Task.GetActive()
	require.NotNil(t, active, "the task is served as an active task")
	require.Equal(t, types.TaskPhase_TASK_PHASE_SETTLING, active.Core.TaskPhase)
	require.Equal(t, types.VerificationStatus_VERIFICATION_STATUS_VERIFICATION_PASSED, active.Core.VerificationStatus)
	require.NotNil(t, active.Round1VerifierAssignment)
	require.Equal(t, uint32(1), active.Round1VerifierAssignment.VerifyRound)
	require.Empty(t, active.Round1VerifierAssignment.SelectedVerifiers, "the formal Verifier set of an anchor task is empty")
	require.Zero(t, active.Round1VerifierAssignment.SelectedVerifierCount)
	require.Zero(t, active.Round1VerifierAssignment.RevealDeadlineHeight)
	require.Nil(t, active.Round2VerifierAssignment, "the panel round, although numbered 2, is not served as a Verifier assignment")

	// Commit phase: no row yet.
	_, err = f.queryCommit(at, round.PanelRound, round.Members[0])
	require.Equal(t, codes.NotFound, status.Code(err))
	_, err = f.queryResult(at, round.PanelRound, round.Members[0])
	require.Equal(t, codes.NotFound, status.Code(err))

	accepted := typedEventsOf[*types.EventCommitAccepted](t, sdk.UnwrapSDKContext(f.at(int64(at))), func(ctx sdk.Context) error {
		_, err := f.server.SubmitVerifyCommit(ctx, &types.MsgSubmitVerifyCommit{
			Commit: f.commitMsg(t, round, round.Members[0], votePass), SubmitterAddress: round.Members[0],
		})
		return err
	})
	require.Len(t, accepted, 1)
	require.Equal(t, round.PanelRound, accepted[0].VerifyRound)
	require.Equal(t, round.Members[0], accepted[0].Verifier)

	own, err := f.queryCommit(at, round.PanelRound, round.Members[0])
	require.NoError(t, err)
	require.Equal(t, at, own.Commit.CommitHeight)
	require.Equal(t, round.PanelRound, own.Commit.VerifyRound)
	_, err = f.queryCommit(at, round.PanelRound, round.Members[1])
	require.Equal(t, codes.NotFound, status.Code(err), "a member that has not committed has no row: the round is in its commit phase")

	// The last commit starts the reveal phase. A member that missed the event
	// finds three commit rows: reveal started at the highest commit height and
	// ends reveal-window blocks later, at most at the vote deadline.
	require.NoError(t, f.commit(t, round, round.Members[1], votePass, at+1))
	var started []*types.EventRevealPhaseStarted
	var closed []*types.EventCommitDeadlineClosed
	ctx := sdk.UnwrapSDKContext(f.at(int64(at + 2))).WithEventManager(sdk.NewEventManager())
	_, err = f.server.SubmitVerifyCommit(ctx, &types.MsgSubmitVerifyCommit{
		Commit: f.commitMsg(t, round, round.Members[2], votePass), SubmitterAddress: round.Members[2],
	})
	require.NoError(t, err)
	for _, event := range ctx.EventManager().Events() {
		typed, err := sdk.ParseTypedEvent(abciEvent(event))
		if err != nil {
			continue
		}
		switch e := typed.(type) {
		case *types.EventRevealPhaseStarted:
			started = append(started, e)
		case *types.EventCommitDeadlineClosed:
			closed = append(closed, e)
		}
	}
	require.Len(t, started, 1)
	require.Equal(t, round.PanelRound, started[0].VerifyRound)
	require.Equal(t, at+2+reveal, started[0].RevealDeadlineHeight)
	require.Len(t, closed, 1)
	require.Equal(t, round.PanelRound, closed[0].VerifyRound)
	highest := uint64(0)
	for _, member := range round.Members {
		row, err := f.queryCommit(at+2, round.PanelRound, member)
		require.NoError(t, err)
		if row.Commit.CommitHeight > highest {
			highest = row.Commit.CommitHeight
		}
	}
	require.Equal(t, started[0].RevealDeadlineHeight, highest+reveal, "the reveal deadline follows from the commit rows")

	revealed := typedEventsOf[*types.EventResultAccepted](t, sdk.UnwrapSDKContext(f.at(int64(at+3))), func(ctx sdk.Context) error {
		_, err := f.server.SubmitVerifyResult(ctx, &types.MsgSubmitVerifyResult{
			Receipt: f.resultMsg(t, round, round.Members[0], votePass), SubmitterAddress: round.Members[0],
		})
		return err
	})
	require.Len(t, revealed, 1)
	require.Equal(t, round.PanelRound, revealed[0].VerifyRound)
	result, err := f.queryResult(at+3, round.PanelRound, round.Members[0])
	require.NoError(t, err)
	require.NotNil(t, result.Receipt.ProofVerdict)
	require.Equal(t, votePass, result.Receipt.ProofVerdict.Verdict)
	_, err = f.queryResult(at+3, round.PanelRound, round.Members[1])
	require.Equal(t, codes.NotFound, status.Code(err))

	// A round the audit does not record is refused as before.
	_, err = f.queryCommit(at+3, 3, round.Members[0])
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	require.ErrorContains(t, err, "verify_round must be 1 or 2")
	_, err = f.queryResult(at+3, 5, round.Members[0])
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}

// After the commit deadline with a member missing, the reveal phase runs to
// the vote deadline: the commit rows that exist and the height say so.
func TestPanelRevealAfterTheCommitDeadlineIsReadableByQuery(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	round := f.assign(t)
	at := round.AssignmentHeight + 2
	commitDeadline := f.commitDeadline(t, round)
	require.NoError(t, f.commit(t, round, round.Members[0], votePass, at))
	require.NoError(t, f.commit(t, round, round.Members[1], votePass, at))
	found := 0
	for _, member := range round.Members {
		if _, err := f.queryCommit(commitDeadline+1, round.PanelRound, member); err == nil {
			found++
		}
	}
	require.Equal(t, 2, found, "fewer commit rows than members and a height above the commit deadline: reveal runs to the vote deadline")
	require.Equal(t, round.VoteDeadlineHeight, f.clock(t, round, commitDeadline+1).RevealDeadline)
	require.NoError(t, f.reveal(t, round, round.Members[0], votePass, commitDeadline+1))
	_, err := f.queryResult(commitDeadline+1, round.PanelRound, round.Members[0])
	require.NoError(t, err)
}

// A later panel round of the same audit (its number is 3) answers the same
// queries; a task without a panel audit still refuses round 3.
func TestLaterPanelRoundAnswersCommitQueriesAndOtherTasksRefuse(t *testing.T) {
	f := newProvedAnchorLateFixture(t, 4_000, 9)
	first := f.assign(t)
	outcome := f.castVotes(t, first, first.AssignmentHeight+1, voteUnavailable, voteUnavailable, voteUnavailable)
	require.True(t, outcome.RoundClosed)
	_, err := f.proveAt(outcome.Height+1, "late")
	require.NoError(t, err)
	late := f.assign(t)
	require.Equal(t, uint32(3), late.PanelRound)
	at := late.AssignmentHeight + 1
	require.NoError(t, f.commit(t, late, late.Members[0], votePass, at))
	row, err := f.queryCommit(at, 3, late.Members[0])
	require.NoError(t, err)
	require.Equal(t, uint32(3), row.Commit.VerifyRound)
	closed, err := f.queryCommit(at, 2, first.Members[0])
	require.NoError(t, err, "a closed round of the audit still answers")
	require.Equal(t, uint32(2), closed.Commit.VerifyRound)

	plain := newVerificationFixture(t)
	_, err = (&queryServer{k: plain.keeper}).VerifyCommit(plain.ctx, &types.QueryVerifyCommitRequest{
		TaskId: plain.taskID, VerifyRound: 3, VerifierOperatorAddress: plain.operators[0],
	})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	require.ErrorContains(t, err, "verify_round must be 1 or 2")
	_, err = (&queryServer{k: plain.keeper}).ResultReceipt(plain.ctx, &types.QueryResultReceiptRequest{
		TaskId: plain.taskID, VerifyRound: 3, VerifierOperatorAddress: plain.operators[0],
	})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = (&queryServer{k: plain.keeper}).VerifyCommit(plain.ctx, &types.QueryVerifyCommitRequest{
		TaskId: plain.taskID, VerifyRound: 1, VerifierOperatorAddress: plain.operators[0],
	})
	require.Equal(t, codes.NotFound, status.Code(err), "rounds 1 and 2 of a verification task answer as before")
}

func abciEvent(event sdk.Event) abci.Event { return abci.Event(event) }

// The commits and results of a panel round are accepted in the batch messages
// from the account of any selected Task Builder of the task, and from nobody
// else. A batch carries one item or more, as for a verification round; an
// empty batch is refused.
func TestPanelBatchesAreAcceptedFromAnySelectedTaskBuilder(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	round := f.assign(t)
	require.Len(t, f.builders, 2)
	at := round.AssignmentHeight + 1
	commit := func(member, submitter string) error {
		_, err := f.server.BatchSubmitVerifyCommit(f.at(int64(at)), &types.MsgBatchSubmitVerifyCommit{
			Commits: []types.VerifyCommitV1{f.commitMsg(t, round, member, votePass)}, SubmitterAddress: submitter,
		})
		return err
	}
	result := func(member, submitter string) error {
		_, err := f.server.BatchSubmitVerifyResult(f.at(int64(at)), &types.MsgBatchSubmitVerifyResult{
			Receipts: []types.ResultReceiptV3{f.resultMsg(t, round, member, votePass)}, SubmitterAddress: submitter,
		})
		return err
	}
	outsider := sdk.AccAddress(bytes.Repeat([]byte{0xb9}, 20)).String()
	require.Error(t, commit(round.Members[0], outsider), "a Builder that is not selected for the task is refused")
	require.Error(t, commit(round.Members[0], round.Members[0]), "the batch message is a Task Builder's, not the member's")
	_, found := f.commitRow(t, round, round.Members[0])
	require.False(t, found)

	require.NoError(t, commit(round.Members[0], f.builders[0]))
	require.NoError(t, commit(round.Members[1], f.builders[1]), "every selected Task Builder may relay")
	require.NoError(t, commit(round.Members[2], f.builders[1]))
	require.Error(t, result(round.Members[0], outsider))
	require.NoError(t, result(round.Members[0], f.builders[1]), "a result may come through another Builder than the commit")
	require.NoError(t, result(round.Members[1], f.builders[0]))
	require.NoError(t, result(round.Members[2], f.builders[0]))
	require.Equal(t, votePass, f.round(t).Result)

	_, err := f.server.BatchSubmitVerifyCommit(f.at(int64(at)), &types.MsgBatchSubmitVerifyCommit{SubmitterAddress: f.builders[0]})
	require.ErrorContains(t, err, "item count is outside the frozen cap")
	_, err = f.server.BatchSubmitVerifyResult(f.at(int64(at)), &types.MsgBatchSubmitVerifyResult{SubmitterAddress: f.builders[0]})
	require.Error(t, err)
}
