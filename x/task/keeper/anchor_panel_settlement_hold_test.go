package keeper

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TrueOpen/node/x/task/types"
)

// A task whose audit a Verifier panel decides cannot be settled before the
// audit is final: not while the panel round is being staffed, in its commit
// phase, in its reveal phase, in the publication period, or while a challenge
// round runs. It settles once the audit is final.
func TestPanelAuditHoldsSettlementUntilItIsFinal(t *testing.T) {
	f, _ := newChallengeFixture(t, 9)
	held := func(phase string, height uint64) {
		t.Helper()
		_, err := f.settleNow(t, height)
		require.ErrorContains(t, err, "pending until", phase)
		core, err := f.keeper.TaskCore.Get(f.ctx, f.taskKey)
		require.NoError(t, err)
		require.Equal(t, types.SettlementStatus_SETTLEMENT_STATUS_NONE, core.SettlementStatus, phase)
	}
	open := f.round(t)
	held("panel round open, members not drawn", open.OpenHeight+1)

	round := f.assign(t)
	at := round.AssignmentHeight + 1
	held("commit phase, no commit", at)
	require.NoError(t, f.commit(t, round, round.Members[0], votePass, at))
	held("commit phase, one commit", at)
	require.NoError(t, f.commit(t, round, round.Members[1], votePass, at))
	require.NoError(t, f.commit(t, round, round.Members[2], votePass, at))
	held("reveal phase, no result", at+1)
	require.NoError(t, f.reveal(t, round, round.Members[0], votePass, at+1))
	require.NoError(t, f.reveal(t, round, round.Members[1], votePass, at+1))
	held("reveal phase, two results", at+1)
	require.NoError(t, f.reveal(t, round, round.Members[2], votePass, at+1))

	audit := f.reload(t)
	require.Equal(t, votePass, audit.ProvisionalVerdict)
	require.Zero(t, audit.ResultHeight)
	held("publication period", audit.ProvisionalHeight+1)

	f.openChallenge(t, challengeOpener())
	held("challenge round open, members not drawn", audit.ProvisionalHeight+2)
	challenge := f.assign(t)
	held("challenge round, commit phase, past the publication period", audit.PublicationEndHeight+1)
	outcome := f.castVotes(t, challenge, challenge.AssignmentHeight+1, votePass, votePass, votePass)
	require.True(t, outcome.RoundClosed)

	final := f.reload(t)
	require.NotZero(t, final.ResultHeight)
	require.Equal(t, votePass, final.TaskVerdict)
	settlement, err := f.settleNow(t, final.ResultHeight+1)
	require.NoError(t, err)
	require.Equal(t, types.TaskVerdict_TASK_VERDICT_PASS, settlement.Verdict)
}
