package keeper

import (
	"bytes"
	"context"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	shared "github.com/TrueOpen/node/x/shared/types"
	"github.com/TrueOpen/node/x/task/types"
)

// challengeLedger is a bank that keeps balances by account or module name, so
// a test can follow every unit of the opener's lock.
type challengeLedger struct {
	types.BankKeeper
	balances map[string]int64
}

func (l *challengeLedger) move(from, to string, amount uint64) {
	if l == nil || amount == 0 {
		return
	}
	l.balances[from] -= int64(amount)
	l.balances[to] += int64(amount)
}

func (l *challengeLedger) GetBalance(_ context.Context, address sdk.AccAddress, denom string) sdk.Coin {
	return sdk.NewCoin(denom, sdkmath.NewInt(max(l.balances[address.String()], 0)))
}

func (l *challengeLedger) SendCoinsFromAccountToModule(ctx context.Context, from sdk.AccAddress, module string, coins sdk.Coins) error {
	l.move(from.String(), module, coins[0].Amount.Uint64())
	return l.BankKeeper.SendCoinsFromAccountToModule(ctx, from, module, coins)
}

func (l *challengeLedger) SendCoinsFromModuleToAccount(ctx context.Context, module string, to sdk.AccAddress, coins sdk.Coins) error {
	l.move(module, to.String(), coins[0].Amount.Uint64())
	return l.BankKeeper.SendCoinsFromModuleToAccount(ctx, module, to, coins)
}

const (
	challengeBond     = uint64(1_000)
	challengeBalance  = int64(5_000)
	challengeSlashBps = uint32(2_000)
)

func challengeOpener() string { return sdk.AccAddress(bytes.Repeat([]byte{0xd1}, 20)).String() }

// withChallengeLedger puts the ledger bank under the fixture and funds the
// opener.
func (f *anchorPanelFixture) withChallengeLedger() *challengeLedger {
	ledger := &challengeLedger{BankKeeper: f.keeper.bankKeeper, balances: map[string]int64{challengeOpener(): challengeBalance}}
	f.keeper.bankKeeper = ledger
	f.server = msgServer{k: f.keeper}
	f.hubState.ledger = ledger
	return ledger
}

func (f *anchorPanelFixture) challengeMsg(opener string, maxDebit uint64) *types.MsgOpenChallengeRound {
	return &types.MsgOpenChallengeRound{TaskId: f.taskID, OpenerAddress: opener, MaxTotalDebit: shared.NewAmount(maxDebit)}
}

// openChallenge opens the challenge round of the published verdict one block
// after it was published.
func (f *anchorPanelFixture) openChallenge(t *testing.T, opener string) *types.MsgOpenChallengeRoundResponse {
	t.Helper()
	audit := f.reload(t)
	response, err := f.server.OpenChallengeRound(f.at(int64(audit.ProvisionalHeight+1)), f.challengeMsg(opener, 1<<40))
	require.NoError(t, err)
	return response
}

// newChallengeFixture is a panel fixture whose task freezes a challenge bond,
// an inconclusive bond slash of 25% and a challenge slash of 20%.
func newChallengeFixture(t *testing.T, candidates int, tune ...func(*types.TaskParamsV1)) (*anchorPanelFixture, *challengeLedger) {
	t.Helper()
	f := newTunedAnchorPanelFixture(t, 4_000, candidates, func(p *types.TaskParamsV1) {
		p.Challenge.ChallengeOpenBond = shared.NewAmount(challengeBond)
		p.Challenge.ChallengeInconclusiveBondSlashBps = 2_500
		p.Challenge.ChallengeFaultSlashBps = challengeSlashBps
		for _, step := range tune {
			step(p)
		}
	}, func(base *anchorOnlyFixture) {
		// 10 tokens at this price are worth 300, the verify share 75, a slot 25.
		budget, err := base.keeper.TaskBudget.Get(base.ctx, base.taskKey)
		require.NoError(t, err)
		budget.PriceBid = shared.NewAmount(batchPrice)
		require.NoError(t, base.keeper.TaskBudget.Set(base.ctx, base.taskKey, budget))
		base.priceTokens = batchPrice
	})
	f.openAndProveSampled(t, f.audit)
	f.reload(t)
	return f, f.withChallengeLedger()
}
