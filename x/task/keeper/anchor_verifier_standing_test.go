package keeper

import (
	"testing"

	"github.com/stretchr/testify/require"

	shared "github.com/TrueOpen/node/x/shared/types"
	"github.com/TrueOpen/node/x/task/types"
)

const (
	standingWindow = uint64(5_000)
)

func standingParams(params *types.TaskParamsV1) {
	lateParams(lateFreeCount)(params)
	v := &params.Verification
	v.AnchorVerifierBondMultiple = 7
	v.AnchorVerifierAllowanceWindowBlocks = standingWindow
}

// newStandingFixture stages a proved panel audit with every standing rule on.
func newStandingFixture(t *testing.T, candidates int) *anchorPanelFixture {
	t.Helper()
	f := newTunedAnchorPanelFixture(t, 4_000, candidates, standingParams)
	f.openAndProveSampled(t, f.audit)
	f.reload(t)
	return f
}

func (f *anchorPanelFixture) standing(t *testing.T, operator string) types.VerifierAuditStandingState {
	t.Helper()
	response, err := (queryServer{k: f.keeper}).VerifierAuditStanding(f.ctx, &types.QueryVerifierAuditStandingRequest{OperatorAddress: operator})
	require.NoError(t, err)
	return response.Standing
}

func (f *anchorPanelFixture) standingRows(t *testing.T) int {
	t.Helper()
	rows, err := collectMapValues(f.ctx, f.keeper.VerifierAuditStanding)
	require.NoError(t, err)
	return len(rows)
}

// Being drawn uses the operator's allowance by the value of the task; the bond
// must cover the multiple of what it audits inside one allowance window, and a
// new window starts from nothing.
func TestVerifierAllowanceBoundsWhatABondAudits(t *testing.T) {
	f := newStandingFixture(t, 6)
	round := f.assign(t)
	const orderValue = uint64(800)
	for _, member := range round.Members {
		require.Equal(t, shared.NewAmount(orderValue), f.standing(t, member).AuditedValue)
	}
	response, err := (queryServer{k: f.keeper}).VerifierAuditStanding(f.ctx, &types.QueryVerifierAuditStandingRequest{OperatorAddress: round.Members[0]})
	require.NoError(t, err)
	require.Equal(t, shared.NewAmount(1_000_000/7), response.AllowanceLimit)

	member, fresh := round.Members[0], f.worker
	height := round.AssignmentHeight
	allows := func(operator string, bond, at uint64) bool {
		return f.keeper.anchorVerifierStandingAllows(f.ctx, operator, orderValue, bond, at, f.params)
	}
	require.True(t, allows(fresh, 7*orderValue, height), "an operator with no history is admitted by its bond alone")
	require.False(t, allows(fresh, 7*orderValue-1, height))
	require.True(t, allows(member, 14*orderValue, height))
	require.False(t, allows(member, 14*orderValue-1, height), "the task it already audits counts")
	nextWindow := (height/standingWindow + 1) * standingWindow
	require.True(t, allows(member, 7*orderValue, nextWindow), "a new window starts from nothing")

	off := f.params
	off.Verification.AnchorVerifierBondMultiple = 0
	require.True(t, f.keeper.anchorVerifierStandingAllows(f.ctx, member, orderValue, 1, height, off), "without a multiple there is no allowance rule")
}

// A vote on the minority side of a round that stood costs nothing: the
// member is neither deactivated nor slashed. Only a re-audit that overturns a
// verdict makes a vote wrong.
func TestMinorityVoteInAStandingRoundCostsNothing(t *testing.T) {
	f := newStandingFixture(t, 6)
	round := f.assign(t)
	f.castVotes(t, round, round.AssignmentHeight+1, voteReject, votePass, votePass)
	audit := f.reload(t)
	f.sweep(t, audit.PublicationEndHeight)
	settlement, err := f.settleNow(t, audit.PublicationEndHeight+1)
	require.NoError(t, err)
	f.requireAuditedPaid(t, settlement)
	require.Empty(t, f.hubState.verifierFaults)
	require.Equal(t, 3, f.standingRows(t), "only the allowance use is recorded")
}

// With the standing parameters at zero nothing is recorded and nobody is kept
// out; standings are part of the exported state.
func TestStandingIsOffByDefaultAndIsExported(t *testing.T) {
	f := newProvedAnchorLateFixture(t, 4_000, 7)
	round := f.assign(t)
	f.castVotes(t, round, round.AssignmentHeight+1, voteReject, votePass, votePass)
	f.sweep(t, f.reload(t).PublicationEndHeight)
	require.Zero(t, f.standingRows(t))
	require.True(t, f.keeper.anchorVerifierStandingAllows(f.ctx, round.Members[0], 1, 0, 1, f.params))

	g := newStandingFixture(t, 6)
	round = g.assign(t)
	exported, err := collectMapValues(g.ctx, g.keeper.VerifierAuditStanding)
	require.NoError(t, err)
	require.Len(t, exported, 3)
	require.NoError(t, g.keeper.VerifierAuditStanding.Clear(g.ctx, nil))
	genesis := types.GenesisState{Params: g.params, VerifierAuditStandings: exported}
	require.NoError(t, g.keeper.initGenesisAnchor(g.ctx, genesis))
	require.Equal(t, shared.NewAmount(800), g.standing(t, round.Members[0]).AuditedValue)
	require.ErrorContains(t, g.keeper.initGenesisAnchor(g.ctx, genesis), "duplicate")
}

// overturn publishes verdict, has a challenge round of other members decide the
// opposite, and settles the task. It returns the first round and the opener.
func (f *anchorPanelFixture) overturn(t *testing.T, published types.AnchorVerdictV1) (types.AnchorPanelRoundState, string) {
	t.Helper()
	audit := f.publish(t, published)
	first := audit.PanelRounds[0]
	opener := challengeOpener()
	if f.hubState.ledger == nil {
		f.withChallengeLedger()
	}
	_, err := f.server.OpenChallengeRound(f.at(int64(audit.ProvisionalHeight+1)), f.challengeMsg(opener, 1_000))
	require.NoError(t, err)
	reaudit := f.assign(t)
	opposite := votePass
	if published == votePass {
		opposite = voteReject
	}
	f.castVotes(t, reaudit, reaudit.AssignmentHeight+1, opposite, opposite)
	audit = f.reload(t)
	require.Equal(t, opposite, audit.TaskVerdict)
	_, err = f.settleNow(t, audit.ResultHeight+1)
	require.NoError(t, err)
	return first, opener
}
