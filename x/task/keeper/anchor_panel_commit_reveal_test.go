package keeper

import (
	"bytes"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	hubtypes "github.com/TrueOpen/node/x/hub/types"
	shared "github.com/TrueOpen/node/x/shared/types"
	"github.com/TrueOpen/node/x/task/types"
)

func (f *anchorPanelFixture) commitRow(t *testing.T, round types.AnchorPanelRoundState, member string) (types.CommitState, bool) {
	t.Helper()
	key, err := types.DeriveCommitKey(sdkChainID(f.ctx), f.taskID, round.PanelRound, member)
	require.NoError(t, err)
	state, found, err := f.keeper.getCommitStateIfExists(f.ctx, types.NewCommitKey(key[:]))
	require.NoError(t, err)
	return state, found
}

func (f *anchorPanelFixture) resultRow(t *testing.T, round types.AnchorPanelRoundState, member string) (types.ResultReceiptState, bool) {
	t.Helper()
	key, err := types.DeriveCommitKey(sdkChainID(f.ctx), f.taskID, round.PanelRound, member)
	require.NoError(t, err)
	state, found, err := f.keeper.getResultReceiptStateIfExists(f.ctx, types.NewCommitKey(key[:]))
	require.NoError(t, err)
	return state, found
}

func (f *anchorPanelFixture) clock(t *testing.T, round types.AnchorPanelRoundState, height uint64) anchorPanelClock {
	t.Helper()
	params, err := f.keeper.ParamsForTask(f.ctx, f.taskKey)
	require.NoError(t, err)
	clock, err := f.keeper.anchorPanelRoundClock(f.ctx, f.taskID, f.round(t), params, height)
	require.NoError(t, err)
	_ = round
	return clock
}

// The three members commit, the reveal phase starts with the last commit, they
// reveal, and the round closes with the last reveal: the verdict two of them
// revealed is published. The rows are those of a verification round.
func TestPanelRoundIsCommitThenReveal(t *testing.T) {
	for _, verdict := range []types.AnchorVerdictV1{votePass, voteReject} {
		f := newAnchorPanelFixture(t, 4_000, 6)
		round := f.assign(t)
		at := round.AssignmentHeight + 2
		commitDeadline := f.commitDeadline(t, round)
		require.Equal(t, round.VoteDeadlineHeight-10, commitDeadline, "the reveal window is deadlines.reveal_window_blocks")

		require.ErrorContains(t, f.reveal(t, round, round.Members[0], verdict, at), "not accepting verifier results",
			"no result in the commit phase")
		for index, member := range round.Members {
			require.NoError(t, f.commit(t, round, member, verdict, at))
			clock := f.clock(t, round, at)
			require.Equal(t, uint32(index+1), clock.Commits)
			require.Equal(t, index == 2, clock.revealing(), "the reveal phase starts with the last commit")
			if index == 0 {
				require.ErrorContains(t, f.reveal(t, round, member, verdict, at), "not accepting verifier results",
					"no result while a member may still commit")
			}
		}
		clock := f.clock(t, round, at)
		require.Equal(t, at+10, clock.RevealDeadline)
		require.Equal(t, clock.RevealDeadline+1, f.dueHeight(t))
		require.Empty(t, f.round(t).Votes, "a commit shows no verdict")

		third := voteUnavailable
		require.NoError(t, f.commit(t, round, round.Members[2], verdict, at), "the same commit again changes nothing")
		require.ErrorContains(t, f.commit(t, round, round.Members[2], third, at), "conflicting verify commit replay")
		require.ErrorContains(t, f.reveal(t, round, round.Members[2], third, at+1), "does not open verifier commitment",
			"a result must open the member's commit")

		require.NoError(t, f.reveal(t, round, round.Members[0], verdict, at+1))
		require.NoError(t, f.reveal(t, round, round.Members[1], verdict, at+1))
		open := f.round(t)
		require.Zero(t, open.ClosedHeight, "two equal verdicts do not close the round while the third member can reveal")
		require.Len(t, open.Votes, 2)
		require.NoError(t, f.reveal(t, round, round.Members[2], verdict, at+2))
		closed := f.round(t)
		require.Equal(t, at+2, closed.ClosedHeight)
		require.Equal(t, verdict, closed.Result)
		audit := f.reload(t)
		require.Equal(t, verdict, audit.ProvisionalVerdict)

		commit, found := f.commitRow(t, round, round.Members[0])
		require.True(t, found)
		require.Equal(t, at, commit.CommitHeight)
		receipt, found := f.resultRow(t, round, round.Members[0])
		require.True(t, found)
		require.NotNil(t, receipt.ProofVerdict)
		require.Equal(t, verdict, receipt.ProofVerdict.Verdict)
		require.Equal(t, commit.GetVerifierValueRoot(), receipt.VerifierValueRoot)
		require.Equal(t, uint32(0), receipt.SelectedVerifierIndex)

		require.NoError(t, f.reveal(t, round, round.Members[0], verdict, at+3), "the same result again is answered after the round closed")
		require.ErrorContains(t, f.commit(t, round, round.Members[0], third, at+3), "conflicting verify commit replay")
		require.Empty(t, *f.faults)
	}
}

// What a commit and a result are refused for.
func TestPanelCommitAndRevealRules(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	round := f.assign(t)
	at := round.AssignmentHeight + 1
	member := round.Members[0]
	outsider := ""
	for _, candidate := range f.candidates {
		if !anchorPanelMember(round, candidate) {
			outsider = candidate
		}
	}
	commit := func(height uint64, mutate func(*types.MsgSubmitVerifyCommit)) error {
		msg := &types.MsgSubmitVerifyCommit{Commit: f.commitMsg(t, round, member, votePass), SubmitterAddress: member}
		mutate(msg)
		_, err := f.server.SubmitVerifyCommit(f.at(int64(height)), msg)
		return err
	}
	for name, test := range map[string]struct {
		mutate func(*types.MsgSubmitVerifyCommit)
		want   string
	}{
		"not a member": {func(m *types.MsgSubmitVerifyCommit) {
			m.Commit.VerifierOperatorAddress, m.SubmitterAddress = outsider, outsider
		}, "not selected for this round"},
		"the Worker": {func(m *types.MsgSubmitVerifyCommit) {
			m.Commit.VerifierOperatorAddress, m.SubmitterAddress = f.worker, f.worker
		}, "not selected for this round"},
		"not its service": {func(m *types.MsgSubmitVerifyCommit) { m.SubmitterAddress = f.builders[0] }, "invalid signature"},
		"another chain":   {func(m *types.MsgSubmitVerifyCommit) { m.Commit.ChainId = "other" }, "envelope is invalid"},
		"stale nonce":     {func(m *types.MsgSubmitVerifyCommit) { m.Commit.ServiceAuthorizationNonce = 6 }, "authorization nonce"},
		"expired":         {func(m *types.MsgSubmitVerifyCommit) { m.Commit.ExpiryHeight = at - 1 }, "expired"},
		"short hash":      {func(m *types.MsgSubmitVerifyCommit) { m.Commit.CommitHash = []byte{1} }, "envelope is invalid"},
	} {
		require.ErrorContains(t, commit(at, test.mutate), test.want, name)
	}
	f.hubState.badSig[member] = true
	require.ErrorContains(t, commit(at, func(*types.MsgSubmitVerifyCommit) {}), "invalid signature")
	f.hubState.badSig[member] = false
	require.Error(t, commit(at, func(m *types.MsgSubmitVerifyCommit) { m.Commit.VerifyRound = 3 }), "a round the audit has not opened")
	require.ErrorContains(t, commit(round.AssignmentHeight-1, func(*types.MsgSubmitVerifyCommit) {}), "not accepting verifier commits")
	commitDeadline := f.commitDeadline(t, round)
	require.ErrorContains(t, commit(commitDeadline+1, func(*types.MsgSubmitVerifyCommit) {}), "commit deadline has passed")
	_, found := f.commitRow(t, round, member)
	require.False(t, found, "a refused commit writes nothing")
	require.NoError(t, commit(commitDeadline, func(*types.MsgSubmitVerifyCommit) {}), "the deadline height itself is open")
	require.NoError(t, f.commit(t, round, round.Members[1], votePass, commitDeadline))

	reveal := func(height uint64, mutate func(*types.ResultReceiptV3)) error {
		receipt := f.resultMsg(t, round, member, votePass)
		mutate(&receipt)
		_, err := f.server.SubmitVerifyResult(f.at(int64(height)), &types.MsgSubmitVerifyResult{Receipt: receipt, SubmitterAddress: member})
		return err
	}
	require.ErrorContains(t, reveal(commitDeadline, func(*types.ResultReceiptV3) {}), "not accepting verifier results",
		"the third member may still commit")
	revealAt := commitDeadline + 1
	for name, test := range map[string]struct {
		mutate func(*types.ResultReceiptV3)
		want   string
	}{
		"no proof verdict":     {func(r *types.ResultReceiptV3) { r.ProofVerdict = nil }, "envelope is invalid"},
		"a logprob commitment": {func(r *types.ResultReceiptV3) { r.MetricRoot = bytes32(1) }, "no logprob commitments"},
		"a logprob metric":     {func(r *types.ResultReceiptV3) { r.MetricSummary.FiniteCount = 1 }, "no logprob metrics"},
		"another salt":         {func(r *types.ResultReceiptV3) { r.Salt = bytes32(3) }, "does not open verifier commitment"},
		"another proof":        {func(r *types.ResultReceiptV3) { r.ProofVerdict.ProofHash = bytes32(0xee) }, "different opening or proof"},
		"another opening":      {func(r *types.ResultReceiptV3) { r.ProofVerdict.OpeningHash = bytes32(0xee) }, "different opening or proof"},
		"missing positions": {func(r *types.ResultReceiptV3) {
			r.ProofVerdict.Verdicts = r.ProofVerdict.Verdicts[:1]
		}, "exactly the"},
		"verdict not in the root": {func(r *types.ResultReceiptV3) {
			r.ProofVerdict.Verdict = voteUnavailable
			r.ProofVerdict.Verdicts = nil
		}, "not the digest of the proof verdict"},
		"another task parameter digest": {func(r *types.ResultReceiptV3) { r.GenerationParamsDigest = bytes32(9) }, "generation_params_digest"},
	} {
		require.ErrorContains(t, reveal(revealAt, test.mutate), test.want, name)
	}
	_, err := f.server.SubmitVerifyResult(f.at(int64(revealAt)), &types.MsgSubmitVerifyResult{
		Receipt: f.resultMsg(t, round, round.Members[2], votePass), SubmitterAddress: round.Members[2],
	})
	require.ErrorContains(t, err, "accepted verifier commit is required", "a member that did not commit cannot reveal")
	require.ErrorContains(t, reveal(round.VoteDeadlineHeight+1, func(*types.ResultReceiptV3) {}), "reveal deadline has passed")
	require.Empty(t, f.round(t).Votes, "a refused result writes nothing")

	_, err = f.server.SubmitAnchorPanelVote(f.at(int64(revealAt)), f.voteMsg(round, member, votePass))
	require.ErrorContains(t, err, "MsgSubmitVerifyCommit", "the plain vote is refused")

	require.NoError(t, reveal(round.VoteDeadlineHeight, func(*types.ResultReceiptV3) {}), "the deadline height itself is open")
	require.Zero(t, f.round(t).ClosedHeight, "the other committed member can still reveal")
	require.NoError(t, f.reveal(t, round, round.Members[1], votePass, round.VoteDeadlineHeight))
	closed := f.round(t)
	require.Equal(t, round.VoteDeadlineHeight, closed.ClosedHeight, "all members that committed have revealed")
	require.Equal(t, votePass, closed.Result)
	require.ErrorContains(t, f.reveal(t, round, round.Members[2], votePass, round.VoteDeadlineHeight), "not accepting verifier results")
}

// Fewer than two commits at the commit deadline: the round is closed without a
// decision in the next block. The task ends unverified and is refunded; the
// Worker is not punished and not paused.
func TestPanelRoundWithTooFewCommitsEndsWithoutADecision(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	round := f.assign(t)
	require.NoError(t, f.commit(t, round, round.Members[0], votePass, round.AssignmentHeight+1))
	commitDeadline := f.commitDeadline(t, round)
	require.Zero(t, f.sweep(t, commitDeadline))
	require.Equal(t, uint64(1), f.sweep(t, commitDeadline+1))
	audit := f.reload(t)
	require.Equal(t, commitDeadline+1, audit.PanelRounds[0].ClosedHeight)
	require.Equal(t, noVerdict, audit.PanelRounds[0].Result)
	require.Equal(t, noVerdict, audit.TaskVerdict)
	require.Len(t, audit.PanelRounds, 1)
	require.ErrorContains(t, f.reveal(t, round, round.Members[0], votePass, commitDeadline+2), "not accepting verifier results")
	settlement, err := f.settleNow(t, audit.ResultHeight+1)
	require.NoError(t, err)
	f.requireUnverifiedRefunded(t, settlement)
	require.Empty(t, *f.faults)
	require.Zero(t, f.hubState.paused[f.worker])

	facts, err := f.keeper.anchorPanelDeadlineFacts(f.ctx, f.taskID, audit.PanelRounds[0], f.params)
	require.NoError(t, err)
	require.Len(t, facts.VerifierFacts, 3)
	require.Equal(t, uint32(1), facts.AcceptedCommitCount)
	require.Equal(t, hubtypes.FaultTypeCommitNoResult, facts.VerifierFacts[0].FaultType)
	require.Equal(t, hubtypes.FaultTypeVerifierMiss, facts.VerifierFacts[1].FaultType)
	require.Equal(t, hubtypes.FaultTypeVerifierMiss, facts.VerifierFacts[2].FaultType)
}

// A member that committed and does not reveal holds the round open to its
// reveal deadline; the two revealed verdicts then decide. The member is
// classified as a commit without result, the others not at all.
func TestCommittedMemberThatDoesNotRevealIsWaitedFor(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	round := f.assign(t)
	at := round.AssignmentHeight + 1
	for _, member := range round.Members {
		require.NoError(t, f.commit(t, round, member, votePass, at))
	}
	require.NoError(t, f.reveal(t, round, round.Members[0], votePass, at))
	require.NoError(t, f.reveal(t, round, round.Members[1], votePass, at))
	revealDeadline := f.clock(t, round, at).RevealDeadline
	require.Equal(t, at+10, revealDeadline)
	require.Zero(t, f.sweep(t, revealDeadline))
	require.ErrorContains(t, f.reveal(t, round, round.Members[2], votePass, revealDeadline+1), "reveal deadline has passed")
	require.Equal(t, uint64(1), f.sweep(t, revealDeadline+1))
	closed := f.round(t)
	require.Equal(t, revealDeadline+1, closed.ClosedHeight)
	require.Equal(t, votePass, closed.Result)
	facts, err := f.keeper.anchorPanelDeadlineFacts(f.ctx, f.taskID, closed, f.params)
	require.NoError(t, err)
	require.Equal(t, uint32(3), facts.AcceptedCommitCount)
	require.Equal(t, uint32(2), facts.AcceptedResultCount)
	require.Empty(t, facts.VerifierFacts[0].FaultType)
	require.Empty(t, facts.VerifierFacts[1].FaultType)
	require.Equal(t, hubtypes.FaultTypeCommitNoResult, facts.VerifierFacts[2].FaultType)
	require.Empty(t, *f.faults, "nothing here is the Worker's")
}

// Three different revealed verdicts are no decision; so are two commits whose
// verdicts differ.
func TestRevealedVerdictsBelowTheThresholdAreNoDecision(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	round := f.assign(t)
	response := f.castVotes(t, round, round.AssignmentHeight+1, votePass, voteReject, voteUnavailable)
	require.True(t, response.RoundClosed)
	require.Equal(t, noVerdict, response.RoundResult)
	require.Equal(t, noVerdict, f.reload(t).TaskVerdict)

	g := newAnchorPanelFixture(t, 4_000, 6)
	round = g.assign(t)
	response = g.castVotes(t, round, round.AssignmentHeight+1, votePass, voteReject)
	require.True(t, response.RoundClosed)
	require.Equal(t, noVerdict, response.RoundResult)
	require.Empty(t, *g.faults)
}

// A selected Task Builder relays the members' commits and results in batches.
func TestPanelCommitsAndResultsAreRelayedByABuilder(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	round := f.assign(t)
	at := round.AssignmentHeight + 1
	commits := make([]types.VerifyCommitV1, 0, 3)
	receipts := make([]types.ResultReceiptV3, 0, 3)
	for _, member := range round.Members {
		commits = append(commits, f.commitMsg(t, round, member, voteReject))
		receipts = append(receipts, f.resultMsg(t, round, member, voteReject))
	}
	_, err := f.server.BatchSubmitVerifyCommit(f.at(int64(at)), &types.MsgBatchSubmitVerifyCommit{Commits: commits, SubmitterAddress: round.Members[0]})
	require.Error(t, err, "a member is not a Task Builder")
	response, err := f.server.BatchSubmitVerifyCommit(f.at(int64(at)), &types.MsgBatchSubmitVerifyCommit{Commits: commits, SubmitterAddress: f.builders[0]})
	require.NoError(t, err)
	require.Len(t, response.Results, 3)
	results, err := f.server.BatchSubmitVerifyResult(f.at(int64(at)), &types.MsgBatchSubmitVerifyResult{Receipts: receipts, SubmitterAddress: f.builders[0]})
	require.NoError(t, err)
	require.Len(t, results.Results, 3)
	for _, item := range results.Results {
		require.Equal(t, shared.MutationStatusV1_MUTATION_STATUS_V1_APPLIED, item.Status)
	}
	closed := f.round(t)
	require.Equal(t, at, closed.ClosedHeight)
	require.Equal(t, voteReject, closed.Result)
	again, err := f.server.BatchSubmitVerifyResult(f.at(int64(at+1)), &types.MsgBatchSubmitVerifyResult{Receipts: receipts, SubmitterAddress: f.builders[0]})
	require.NoError(t, err)
	require.Equal(t, shared.MutationStatusV1_MUTATION_STATUS_V1_NOOP, again.Results[0].Status)
}

// A verification round of the logprob flow takes no proof verdict.
func TestLogprobResultCarriesNoProofVerdict(t *testing.T) {
	receipt := types.ResultReceiptV3{
		SchemaVersion: types.ResultReceiptSchemaVersionV3, ChainId: "chain", TaskId: bytes32(1), VerifyRound: 1,
		VerifierOperatorAddress: sdk.AccAddress(bytes.Repeat([]byte{0x31}, 20)).String(), GenerationParamsDigest: bytes32(2), MetricRoot: bytes32(3),
		AggregateProofHash: bytes32(4), VerifierEvidenceBundleHash: bytes32(5), VerifierEvidenceManifestSizeBytes: 1,
		Salt: bytes32(6), ExpiryHeight: 9, ServiceSignature: bytes.Repeat([]byte{1}, 64),
	}
	require.NoError(t, validateVerifyResultEnvelope("chain", 1, receipt))
	receipt.ProofVerdict = &types.ProofVerdictResultV1{OpeningHash: bytes32(7), ProofHash: bytes32(8), Verdict: votePass}
	require.ErrorContains(t, validateVerifyResultEnvelope("chain", 1, receipt), "only on an anchor-audit panel round")
}

// The commit and result rows of a panel round are exported, pass the genesis
// validation without a stored Verifier assignment, and the round goes on from
// them on the same clock after an import.
func TestPanelRoundRowsAreExportedAndValidated(t *testing.T) {
	for _, revealing := range []bool{false, true} {
		f := newAnchorPanelFixture(t, 4_000, 6)
		round := f.assign(t)
		at := round.AssignmentHeight + 1
		members := round.Members[:2]
		if revealing {
			members = round.Members
		}
		for _, member := range members {
			require.NoError(t, f.commit(t, round, member, votePass, at))
		}
		if revealing {
			require.NoError(t, f.reveal(t, round, round.Members[0], votePass, at))
		}
		commits, err := f.keeper.exportCommits(f.ctx)
		require.NoError(t, err)
		require.Len(t, commits, len(members))
		receipts, err := f.keeper.exportResultReceipts(f.ctx)
		require.NoError(t, err)
		audit := f.reload(t)
		for _, commit := range commits {
			require.True(t, types.AnchorPanelMemberOf([]types.AnchorAuditState{audit}, commit.TaskId, commit.VerifyRound, commit.VerifierOperatorAddress))
			require.False(t, types.AnchorPanelMemberOf([]types.AnchorAuditState{audit}, commit.TaskId, commit.VerifyRound+1, commit.VerifierOperatorAddress))
			require.False(t, types.AnchorPanelMemberOf(nil, commit.TaskId, commit.VerifyRound, commit.VerifierOperatorAddress))
		}
		if revealing {
			require.Len(t, receipts, 1)
			require.NotNil(t, receipts[0].ProofVerdict, "the revealed verdict is part of the exported row")
		} else {
			require.Empty(t, receipts)
		}

		// Import: the derived rows are rebuilt; the rows of the round are the
		// exported ones, so its clock is unchanged.
		before := f.clock(t, round, at)
		require.NoError(t, f.keeper.retireAnchorPanelWork(f.ctx, f.taskKey, audit))
		require.NoError(t, f.keeper.rebuildAnchorPanelIndexes(f.at(int64(at)), f.taskKey, audit))
		require.Equal(t, uint64(1), f.sweep(t, at))
		require.Equal(t, before, f.clock(t, round, at))
		require.Zero(t, f.round(t).ClosedHeight)
		if revealing {
			require.Equal(t, before.RevealDeadline+1, f.dueHeight(t))
			require.NoError(t, f.reveal(t, round, round.Members[1], votePass, at+1))
			require.NoError(t, f.reveal(t, round, round.Members[2], votePass, at+1))
		} else {
			require.Equal(t, before.CommitDeadline+1, f.dueHeight(t))
			require.NoError(t, f.commit(t, round, round.Members[2], votePass, at+1))
			for _, member := range round.Members {
				require.NoError(t, f.reveal(t, round, member, votePass, at+1))
			}
		}
		require.Equal(t, votePass, f.round(t).Result)
	}
}

// Cleanup removes the commit and result rows of the audit's panel rounds.
func TestPanelRoundRowsAreCleanedUp(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	audit := f.publish(t, votePass)
	_, err := f.settleNow(t, audit.PublicationEndHeight)
	require.NoError(t, err)
	commits, err := f.keeper.exportCommits(f.ctx)
	require.NoError(t, err)
	require.NotEmpty(t, commits)
	core := mustCore(t, f.anchorOnlyFixture)
	cleanupAt := core.GetTaskFinalityHeight() + core.EvidenceRetentionBlocksSnapshot
	if cleanupAt <= audit.VerdictDeadlineHeight {
		cleanupAt = audit.VerdictDeadlineHeight + 1
	}
	for i := 0; i < 200; i++ {
		processed, err := f.keeper.processEvidenceCleanupEndBlock(f.at(int64(cleanupAt)), cleanupAt, 16)
		require.NoError(t, err)
		if processed == 0 {
			break
		}
	}
	commits, err = f.keeper.exportCommits(f.ctx)
	require.NoError(t, err)
	require.Empty(t, commits)
	receipts, err := f.keeper.exportResultReceipts(f.ctx)
	require.NoError(t, err)
	require.Empty(t, receipts)
}
