package keeper

import (
	"context"
	"testing"

	corestore "cosmossdk.io/core/store"

	"github.com/stretchr/testify/require"

	hubtypes "github.com/TrueOpen/node/x/hub/types"
	shared "github.com/TrueOpen/node/x/shared/types"
	"github.com/TrueOpen/node/x/task/types"
)

const (
	reserved = hubtypes.TaskLiabilityStatusReserved
	released = hubtypes.TaskLiabilityStatusReleased
	slashed  = hubtypes.TaskLiabilityStatusSlashed
)

// settlePublished takes a round's published verdict through its publication
// period and settles the task.
func (f *anchorPanelFixture) settlePublished(t *testing.T) types.TaskSettlementState {
	t.Helper()
	audit := f.reload(t)
	f.sweep(t, audit.PublicationEndHeight)
	settlement, err := f.settleNow(t, audit.PublicationEndHeight+1)
	require.NoError(t, err)
	return settlement
}

func (f *anchorPanelFixture) requireVerifierFault(t *testing.T, index int, operator, faultType string, bps uint32) {
	t.Helper()
	require.Greater(t, len(f.hubState.verifierFaults), index)
	fault := f.hubState.verifierFaults[index]
	require.Equal(t, operator, fault.OperatorAddress)
	require.Equal(t, shared.DutyVerifier, fault.Duty)
	require.Equal(t, faultType, fault.FaultType)
	require.Equal(t, bps, fault.SlashBps)
	require.Zero(t, fault.RequestedAmount)
	require.Equal(t, f.taskID, fault.TaskID)
	require.Len(t, fault.EvidenceDigest, types.Hash32Len)
	require.Equal(t, shared.FailureClassificationSource_FAILURE_CLASSIFICATION_SOURCE_SETTLEMENT, fault.ClassificationSource)
}

// Every drawn member reserves the Verifier liability at assignment, from the
// facts of its hand-raise, against its audit capability. All three reveal the
// same verdict: nobody is faulted and the reservations are released when the
// task settles.
func TestPanelMembersReserveAtAssignmentAndAreReleasedAtSettlement(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	require.Empty(t, f.hubState.reservations, "nothing is reserved before the draw")
	round := f.assign(t)
	require.Len(t, f.hubState.reserveRequests, 3)
	for i, member := range round.Members {
		request := f.hubState.reserveRequests[i]
		require.Equal(t, member, request.OperatorAddress)
		require.True(t, request.AuditPanel)
		require.Equal(t, shared.DutyVerifier, request.Duty)
		require.Equal(t, f.hubState.required, request.RequiredTaskLiability)
		require.Equal(t, member, f.hubState.slots[request.Slot], "the slot is the member's slot in the task's candidate pool")
		require.Equal(t, uint64(1), request.SlotVersion)
		require.Equal(t, round.AssignmentHeight, request.Height)
		require.Equal(t, f.taskID, request.TaskID)
		require.Equal(t, reserved, f.hubState.reservations[member])
	}
	f.castVotes(t, round, round.AssignmentHeight+1, votePass, votePass, votePass)
	settlement := f.settlePublished(t)
	f.requireAuditedPaid(t, settlement)
	require.Empty(t, f.hubState.verifierFaults)
	for _, member := range round.Members {
		require.Equal(t, released, f.hubState.reservations[member])
	}
}

// Two of three reveal the same verdict; the third sent no commit. The round
// decides, the Worker is paid and untouched, and the silent member gets
// verifier_miss with no slash through the Hub's task role fault entry.
func TestPanelMemberWithoutCommitGetsVerifierMiss(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	round := f.assign(t)
	outcome := f.castVotes(t, round, round.AssignmentHeight+1, votePass, votePass)
	require.True(t, outcome.RoundClosed)
	require.Equal(t, votePass, outcome.RoundResult)
	require.Empty(t, f.hubState.verifierFaults, "faults are applied with the task's settlement")
	settlement := f.settlePublished(t)
	f.requireAuditedPaid(t, settlement)
	require.Len(t, f.hubState.verifierFaults, 1)
	f.requireVerifierFault(t, 0, round.Members[2], hubtypes.FaultTypeVerifierMiss, 0)
	require.Equal(t, slashed, f.hubState.reservations[round.Members[2]], "the fault closes the reservation")
	require.Equal(t, released, f.hubState.reservations[round.Members[0]])
	require.Equal(t, released, f.hubState.reservations[round.Members[1]])
	require.False(t, f.workerPaused())
}

// All three commit, two reveal. The third gets commit_no_result with the
// task's frozen result_reveal_missing_slash_bps; the Worker is untouched.
func TestPanelMemberWithCommitAndNoResultGetsCommitNoResult(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	round := f.assign(t)
	at := round.AssignmentHeight + 1
	for _, member := range round.Members {
		require.NoError(t, f.commit(t, round, member, votePass, at))
	}
	require.NoError(t, f.reveal(t, round, round.Members[0], votePass, at))
	require.NoError(t, f.reveal(t, round, round.Members[1], votePass, at))
	clock := f.clock(t, round, at)
	require.Zero(t, f.round(t).ClosedHeight, "the third member can still reveal")
	f.sweep(t, clock.RevealDeadline+1)
	require.Equal(t, votePass, f.round(t).Result)
	assignment, err := f.keeper.ReadTaskAssignment(f.ctx, f.taskKey)
	require.NoError(t, err)
	assignment.ResultRevealMissingSlashBps = 300
	require.NoError(t, f.keeper.WriteTaskAssignment(f.ctx, f.taskKey, assignment))
	settlement := f.settlePublished(t)
	f.requireAuditedPaid(t, settlement)
	require.Len(t, f.hubState.verifierFaults, 1)
	f.requireVerifierFault(t, 0, round.Members[2], hubtypes.FaultTypeCommitNoResult, assignment.ResultRevealMissingSlashBps)
}

// Nobody commits: the task ends unverified and refunded, nobody is paid, the
// Worker is not faulted, paused or counted, and each of the three members
// gets verifier_miss.
func TestSilentPanelGivesThreeVerifierMissesAndNothingToTheWorker(t *testing.T) {
	f := newProvedAnchorLateFixture(t, 4_000, 12)
	audit := f.silence(t)
	round := audit.PanelRounds[0]
	settlement, err := f.settleNow(t, audit.ResultHeight+1)
	require.NoError(t, err)
	f.requireUnverifiedRefunded(t, settlement)
	require.False(t, f.workerPaused())
	_, counted := f.ledger(t)
	require.False(t, counted)
	require.Len(t, f.hubState.verifierFaults, 3)
	for i, member := range round.Members {
		f.requireVerifierFault(t, i, member, hubtypes.FaultTypeVerifierMiss, 0)
		require.Equal(t, slashed, f.hubState.reservations[member])
	}
}

// One member commits and the other two do not: the round ends at the commit
// deadline without a reveal phase. The member that committed never had its
// turn to reveal and is not faulted; the two that did not commit missed.
func TestMemberOfARoundWithoutRevealPhaseIsNotFaultedForNoResult(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	round := f.assign(t)
	require.NoError(t, f.commit(t, round, round.Members[0], votePass, round.AssignmentHeight+1))
	f.sweep(t, f.commitDeadline(t, round)+1)
	audit := f.reload(t)
	require.Equal(t, noVerdict, audit.TaskVerdict)
	settlement, err := f.settleNow(t, audit.ResultHeight+1)
	require.NoError(t, err)
	f.requireUnverifiedRefunded(t, settlement)
	require.Len(t, f.hubState.verifierFaults, 2)
	f.requireVerifierFault(t, 0, round.Members[1], hubtypes.FaultTypeVerifierMiss, 0)
	f.requireVerifierFault(t, 1, round.Members[2], hubtypes.FaultTypeVerifierMiss, 0)
	require.Equal(t, released, f.hubState.reservations[round.Members[0]])
}

// The Hub refuses the reservation of the drawn members: the round cannot be
// formed. It has no members, the audit ends without a verdict, the task is
// refunded and nobody is faulted.
func TestPanelRoundIsNotFormedWithoutTheReservation(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	for _, candidate := range f.candidates {
		f.hubState.noReserve[candidate] = true
	}
	selection := f.selection(t)
	f.sweep(t, selection.Window.WindowRandomnessHeight)
	selection = f.selection(t)
	_, err := f.server.SubmitVerifierHandraises(f.at(int64(selection.Window.HandraiseCloseHeight)), &types.MsgSubmitVerifierHandraises{
		TaskId: f.taskID, Handraises: f.handraises(t, selection), SubmitterAddress: f.builders[0],
	})
	require.NoError(t, err)
	f.sweep(t, selection.Window.SelectionRandomnessHeight)
	audit := f.reload(t)
	require.Equal(t, noVerdict, audit.TaskVerdict)
	require.Empty(t, audit.PanelRounds[0].Members)
	require.Empty(t, f.hubState.reservations)
	settlement, err := f.settleNow(t, audit.ResultHeight+1)
	require.NoError(t, err)
	f.requireUnverifiedRefunded(t, settlement)
	require.Empty(t, f.hubState.verifierFaults)
	f.requireNoPanelWork(t)
}

// An operator whose bond has no liability available for the task is not
// eligible for the panel.
func TestPanelEligibilityNeedsTheTaskLiability(t *testing.T) {
	f := newAnchorPanelFixtureBeforeProof(t, 4_000, 6)
	f.hubState.required = 2_000_000 // above every bond
	f.openAndProveSampled(t, f.audit)
	audit := f.reload(t)
	require.Equal(t, noVerdict, audit.TaskVerdict, "no eligible operator: no panel can be formed")
	require.Empty(t, f.hubState.reservations)

	g := newAnchorPanelFixtureBeforeProof(t, 4_000, 6)
	g.hubState.required = 0
	g.openAndProveSampled(t, g.audit)
	require.Equal(t, noVerdict, g.reload(t).TaskVerdict, "a bond that reports no required liability is not eligible")
}

// A member that holds no reservation (drawn before reservations existed, or
// its row was dropped by an import) is not faulted, and the settlement goes
// through. A commit row that is gone turns a missing result into a miss
// without a slash; a member that revealed is never faulted.
func TestMissingRowsFaultNobodyWrongly(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	round := f.assign(t)
	at := round.AssignmentHeight + 1
	for _, member := range round.Members {
		require.NoError(t, f.commit(t, round, member, votePass, at))
	}
	require.NoError(t, f.reveal(t, round, round.Members[0], votePass, at))
	require.NoError(t, f.reveal(t, round, round.Members[1], votePass, at))
	f.sweep(t, f.clock(t, round, at).RevealDeadline+1)
	// Every commit row disappears before the settlement.
	for _, member := range round.Members {
		key, err := types.DeriveCommitKey(sdkChainID(f.ctx), f.taskID, round.PanelRound, member)
		require.NoError(t, err)
		require.NoError(t, f.keeper.CommitState.Remove(f.ctx, types.NewCommitKey(key[:])))
	}
	settlement := f.settlePublished(t)
	f.requireAuditedPaid(t, settlement)
	require.Len(t, f.hubState.verifierFaults, 1, "the two members that revealed are not faulted")
	f.requireVerifierFault(t, 0, round.Members[2], hubtypes.FaultTypeVerifierMiss, 0)

	g := newAnchorPanelFixture(t, 4_000, 6)
	round = g.assign(t)
	g.castVotes(t, round, round.AssignmentHeight+1, votePass, votePass)
	delete(g.hubState.reservations, round.Members[2])
	settlement = g.settlePublished(t)
	g.requireAuditedPaid(t, settlement)
	require.Empty(t, g.hubState.verifierFaults, "no reservation, no fault")
}

// Two members reveal UNAVAILABLE and the Worker gets its late window: the two
// are released at once, so that the round of the late submission and a
// re-audit fit into what the Hub admits per task. The member that sent
// nothing keeps its reservation until the task settles.
func TestRoundFollowedByALateRoundReleasesItsRevealedMembers(t *testing.T) {
	f := newProvedAnchorLateFixture(t, 4_000, 12)
	first := f.assign(t)
	f.castVotes(t, first, first.AssignmentHeight+1, voteUnavailable, voteUnavailable)
	require.NotZero(t, f.reload(t).LateDeadlineHeight)
	require.Equal(t, released, f.hubState.reservations[first.Members[0]])
	require.Equal(t, released, f.hubState.reservations[first.Members[1]])
	require.Equal(t, reserved, f.hubState.reservations[first.Members[2]])
	require.Empty(t, f.hubState.verifierFaults)
	held := 0
	for _, status := range f.hubState.reservations {
		if status == reserved {
			held++
		}
	}
	require.Equal(t, 1, held)
}

// A fault the Hub cannot apply does not hold up the settlement: the Worker is
// paid and the other faults are applied.
func TestUnappliablePanelFaultDoesNotBlockSettlement(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	round := f.assign(t)
	f.castVotes(t, round, round.AssignmentHeight+1, votePass, votePass)
	f.hubState.faultRefused = map[string]bool{round.Members[2]: true}
	settlement := f.settlePublished(t)
	f.requireAuditedPaid(t, settlement)
	require.Empty(t, f.hubState.verifierFaults)
}

// storeReserveHub records every reservation in the store reached through the
// context it is called with, as the Hub does, and refuses the call numbered
// refuseAt.
type storeReserveHub struct {
	panelHubStub
	store    corestore.KVStoreService
	calls    *int
	refuseAt int
}

func storeReserveKey(operator string) []byte { return []byte("panel-test/reserve/" + operator) }

func (s storeReserveHub) ReserveTaskLiabilityFromFrozenFact(ctx context.Context, request hubtypes.FrozenFactLiabilityRequest) (hubtypes.TaskLiabilityReservationState, error) {
	*s.calls++
	if *s.calls == s.refuseAt {
		return hubtypes.TaskLiabilityReservationState{}, context.Canceled
	}
	if err := s.store.OpenKVStore(ctx).Set(storeReserveKey(request.OperatorAddress), []byte{1}); err != nil {
		return hubtypes.TaskLiabilityReservationState{}, err
	}
	return hubtypes.TaskLiabilityReservationState{Status: hubtypes.TaskLiabilityStatusReserved}, nil
}

// The Hub takes the reservation of two drawn members and refuses the third:
// none is kept. The round is not formed, the audit ends without a verdict and
// the task is refunded.
func TestPanelReservationIsAllOrNone(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	calls := 0
	f.keeper.hubKeeper = storeReserveHub{
		panelHubStub: f.keeper.hubKeeper.(panelHubStub), store: f.keeper.storeService, calls: &calls, refuseAt: 3,
	}
	selection := f.selection(t)
	f.sweep(t, selection.Window.WindowRandomnessHeight)
	selection = f.selection(t)
	_, err := f.server.SubmitVerifierHandraises(f.at(int64(selection.Window.HandraiseCloseHeight)), &types.MsgSubmitVerifierHandraises{
		TaskId: f.taskID, Handraises: f.handraises(t, selection), SubmitterAddress: f.builders[0],
	})
	require.NoError(t, err)
	f.sweep(t, selection.Window.SelectionRandomnessHeight)
	require.Equal(t, 3, calls, "two reservations were taken before the refusal")
	audit := f.reload(t)
	require.Equal(t, noVerdict, audit.TaskVerdict)
	require.Empty(t, audit.PanelRounds[0].Members)
	store := f.keeper.storeService.OpenKVStore(f.at(int64(audit.ResultHeight + 1)))
	for _, candidate := range f.candidates {
		kept, err := store.Has(storeReserveKey(candidate))
		require.NoError(t, err)
		require.False(t, kept, "a reservation of a round that was not formed is not kept")
	}
	settlement, err := f.settleNow(t, audit.ResultHeight+1)
	require.NoError(t, err)
	f.requireUnverifiedRefunded(t, settlement)
	require.Empty(t, f.hubState.verifierFaults)
}
