package keeper

import (
	"testing"

	"github.com/stretchr/testify/require"

	shared "github.com/TrueOpen/node/x/shared/types"
	"github.com/TrueOpen/node/x/task/types"
)

// newPricedStandingFixture is the standing fixture with a task price large
// enough for seat fees, as a batch fixture so that credits can be read.
func newPricedStandingFixture(t *testing.T, candidates int) *batchFixture {
	t.Helper()
	panel := newTunedAnchorPanelFixture(t, 4_000, candidates, standingParams, func(base *anchorOnlyFixture) {
		budget, err := base.keeper.TaskBudget.Get(base.ctx, base.taskKey)
		require.NoError(t, err)
		budget.PriceBid = shared.NewAmount(batchPrice)
		require.NoError(t, base.keeper.TaskBudget.Set(base.ctx, base.taskKey, budget))
		base.priceTokens = batchPrice
	})
	panel.openAndProveSampled(t, panel.audit)
	panel.reload(t)
	return &batchFixture{anchorPanelFixture: panel}
}

// A member whose vote a re-audit overturned is not paid for that round, in
// either direction of the overturn; its seat stays with the user's refund. A
// member that cast no vote is not paid either; its seat goes to the treasury.
// The re-audit panel of an overturn is paid nothing either: its fee is the
// opener's, and an overturn returns that fee.
func TestOverturnedAndSilentMembersAreNotPaidTheirSeat(t *testing.T) {
	for _, published := range []types.AnchorVerdictV1{votePass, voteReject} {
		f := newPricedStandingFixture(t, 9)
		first, _ := f.overturn(t, published)
		require.Zero(t, f.credited(first.Members[0]), "an overturned voter is not paid for the round")
		require.Zero(t, f.credited(first.Members[1]))
		require.Zero(t, f.credited(first.Members[2]), "a member that cast no vote is not paid")
		settlement, err := f.keeper.ReadTaskSettlement(f.ctx, f.taskKey)
		require.NoError(t, err)
		require.Zero(t, settlement.VerifierPayoutCount)
		reaudit := f.reload(t).PanelRounds[1]
		require.Zero(t, f.credited(reaudit.Members[0]), "the opener's fee went back to it, so the re-audit panel is paid nothing")

		// Of the round's three seats only the silent member's is spent (to the
		// treasury); the two overturned seats are left in the refund.
		spent := batchSeat
		if published == voteReject {
			spent += batchGross // the re-audit cleared the Worker: it is paid
		}
		require.Equal(t, shared.NewAmount(f.reserved-spent), settlement.RefundAmount)
	}
}

// The payout rule as a function: an overturned voter's seat is not spent.
func TestPanelPayoutsLeaveOutOverturnedVoters(t *testing.T) {
	round := feeRound(true, true, true)
	overturned := map[string]bool{round.Members[0]: true, round.Members[1]: true}
	payouts, _, net, maintenance, err := appendAnchorPanelPayouts(nil, []types.AnchorPanelRoundState{round}, overturned, 75, 500, 0, 0, 0, 1_000)
	require.NoError(t, err)
	require.Len(t, payouts, 1)
	require.Equal(t, round.Members[2], payouts[0].OperatorAddress)
	require.Equal(t, uint64(24), net)
	require.Equal(t, uint64(1), maintenance, "nothing of the overturned seats is spent")
}
