package keeper

import (
	"testing"

	"github.com/stretchr/testify/require"

	hubtypes "github.com/TrueOpen/node/x/hub/types"
	shared "github.com/TrueOpen/node/x/shared/types"
	"github.com/TrueOpen/node/x/task/types"
)

const (
	challengeSlot = int64(25)
	challengeLock = int64(challengeBond) + 3*challengeSlot
)

func (f *anchorPanelFixture) verifierFaultsOf(faultType string) (operators []string) {
	for _, fault := range f.hubState.verifierFaults {
		if fault.FaultType == faultType {
			operators = append(operators, fault.OperatorAddress)
		}
	}
	return operators
}

// requireWorkerRejectedOnce asserts the settlement of a final REJECT: the task
// failed, the Worker is not paid and took exactly one anchor REJECT fault.
func (f *anchorPanelFixture) requireWorkerRejectedOnce(t *testing.T, settlement types.TaskSettlementState, bond uint64) {
	t.Helper()
	require.Equal(t, types.TaskVerdict_TASK_VERDICT_FAIL, settlement.Verdict)
	require.Equal(t, shared.NewAmount(0), settlement.WorkerNet)
	require.Len(t, *f.faults, 1)
	fault := (*f.faults)[0]
	require.Equal(t, f.worker, fault.OperatorAddress)
	require.Equal(t, hubtypes.FaultTypeAnchorReject, fault.FaultType)
	require.Equal(t, anchorSlashAmount(bond, f.params.Verification.AnchorRejectSlashBps), fault.RequestedAmount)
}

func requireLedgerClosed(t *testing.T, ledger *challengeLedger) {
	t.Helper()
	require.Zero(t, ledger.balances[shared.TaskChallengeEffectModuleName], "nothing of the lock or of a slash stays in the module")
	total := int64(0)
	for _, balance := range ledger.balances {
		total += balance
	}
	require.Equal(t, challengeBalance, total, "money is only moved")
}

// The challenge of a published REJECT by Verifiers that pass the proof: the
// challenge verdict is final, the Worker is paid and not faulted, the bond is
// returned, the challenge Verifiers that revealed are paid a slot each, and
// the two members that revealed REJECT take the round-divergence fault, whose
// slash repays the opener's slot fees.
func TestChallengeOverturnsAPublishedReject(t *testing.T) {
	f, ledger := newChallengeFixture(t, 9)
	audit := f.publish(t, voteReject)
	first := audit.PanelRounds[0]
	opener := challengeOpener()

	_, err := f.server.OpenChallengeRound(f.at(int64(audit.ProvisionalHeight+1)), f.challengeMsg(opener, uint64(challengeLock-1)))
	require.ErrorContains(t, err, "below the derived total lock")
	response := f.openChallenge(t, opener)
	require.Equal(t, uint32(3), response.VerifyRound, "the next round number of the task")
	require.Equal(t, shared.MutationStatusV1_MUTATION_STATUS_V1_APPLIED, response.Status)
	require.Equal(t, shared.NewAmount(challengeBond), response.Funding.ChallengeOpenBond)
	require.Equal(t, shared.NewAmount(uint64(challengeSlot)), response.Funding.ChallengeSlotFee)
	require.Equal(t, uint32(3), response.Funding.ChallengeVerifierCount)
	require.Equal(t, shared.NewAmount(uint64(challengeLock)), response.Funding.TotalLock)
	require.Equal(t, challengeLock, ledger.balances[shared.TaskChallengeEffectModuleName])

	replay, err := f.server.OpenChallengeRound(f.at(int64(audit.ProvisionalHeight+2)), f.challengeMsg(opener, 1<<40))
	require.NoError(t, err)
	require.Equal(t, shared.MutationStatusV1_MUTATION_STATUS_V1_NOOP, replay.Status)
	require.Equal(t, response.RoundId, replay.RoundId)
	_, err = f.server.OpenChallengeRound(f.at(int64(audit.ProvisionalHeight+2)), f.challengeMsg(f.operators[1], 1<<40))
	require.ErrorContains(t, err, "conflicting challenge round replay", "a verdict has one challenge round")
	require.Equal(t, challengeLock, ledger.balances[shared.TaskChallengeEffectModuleName], "a replay locks nothing")

	challenge := f.assign(t)
	require.Equal(t, types.AnchorPanelRoundKindV1_ANCHOR_PANEL_ROUND_KIND_V1_REAUDIT, challenge.Kind)
	for _, member := range challenge.Members {
		require.NotContains(t, first.Members, member)
		require.Equal(t, hubtypes.TaskLiabilityStatusReserved, f.hubState.reservations[member])
	}
	// The publication window ends while the challenge runs: nothing is final.
	_, err = f.settleNow(t, audit.PublicationEndHeight+1)
	require.ErrorContains(t, err, "pending until")
	f.castVotes(t, challenge, challenge.AssignmentHeight+1, votePass, votePass)

	audit = f.reload(t)
	require.Equal(t, votePass, audit.TaskVerdict)
	require.Equal(t, types.AnchorResultSourceV1_ANCHOR_RESULT_SOURCE_V1_REAUDIT, audit.ResultSource)
	require.Equal(t, voteReject, audit.ProvisionalVerdict, "the overturned verdict stays on record")
	require.Equal(t, "50", audit.ReauditFee, "the slot fees the opener may recover")
	require.Equal(t, challengeSlot, ledger.balances[challenge.Members[0]])
	require.Equal(t, challengeSlot, ledger.balances[challenge.Members[1]])
	require.Zero(t, ledger.balances[challenge.Members[2]], "no reveal, no slot fee")
	require.Equal(t, challengeBalance-2*challengeSlot, ledger.balances[opener], "bond and the unspent slot are back")
	require.Zero(t, ledger.balances[shared.TaskChallengeEffectModuleName])
	f.requireNoPanelWork(t)

	settlement, err := f.settleNow(t, audit.FinalHeight+1)
	require.NoError(t, err)
	f.requireAuditedPaid(t, settlement)
	require.Empty(t, *f.faults, "the Worker of an overturned REJECT is not faulted")
	require.ElementsMatch(t, first.Members[:2], f.verifierFaultsOf(hubtypes.FaultTypeRoundDivergence),
		"exactly the members that revealed the overturned verdict")
	require.Equal(t, challengeBalance, ledger.balances[opener], "the slashes repaid the slot fees")
	slashed := int64(2 * 10_000 * uint64(challengeSlashBps) / 10_000)
	require.Equal(t, slashed-2*challengeSlot, ledger.balances[hubtypes.TreasuryModuleName])
	require.Zero(t, ledger.balances[shared.TaskChallengeEffectModuleName])
	require.Len(t, f.hubState.effects, 4, "two slashes, the recovery, the residual")
	for _, effect := range f.hubState.effects {
		require.Equal(t, response.RoundId, effect.RoundID)
	}
}

// The challenge of a published PASS by Verifiers that reject the proof: the
// Worker takes the anchor REJECT fault once, and the members that revealed
// PASS take the round-divergence fault.
func TestChallengeOverturnsAPublishedPass(t *testing.T) {
	const bond = uint64(4_000)
	f, ledger := newChallengeFixture(t, 9)
	audit := f.publish(t, votePass)
	first := audit.PanelRounds[0]
	f.openChallenge(t, challengeOpener())
	challenge := f.assign(t)
	f.castVotes(t, challenge, challenge.AssignmentHeight+1, voteReject, voteReject, voteReject)
	audit = f.reload(t)
	require.Equal(t, voteReject, audit.TaskVerdict)
	settlement, err := f.settleNow(t, audit.FinalHeight+1)
	require.NoError(t, err)
	f.requireWorkerRejectedOnce(t, settlement, bond)
	require.ElementsMatch(t, first.Members[:2], f.verifierFaultsOf(hubtypes.FaultTypeRoundDivergence))
	require.Empty(t, f.verifierFaultsOf(hubtypes.FaultTypeCommitNoResult))
	for _, member := range challenge.Members {
		require.Equal(t, challengeSlot, ledger.balances[member])
	}
	require.Equal(t, challengeBalance, ledger.balances[challengeOpener()])
	require.Zero(t, ledger.balances[shared.TaskChallengeEffectModuleName])
}

// A challenge round that does not overturn leaves the published verdict
// standing. The opener's bond is slashed whole when the round confirms, and by
// the inconclusive share otherwise; nobody of the challenged round is faulted
// for its verdict.
func TestChallengeThatDoesNotOverturn(t *testing.T) {
	for name, tc := range map[string]struct {
		votes     []types.AnchorVerdictV1
		bondSlash int64
	}{
		"confirms":    {[]types.AnchorVerdictV1{voteReject, voteReject}, int64(challengeBond)},
		"no decision": {[]types.AnchorVerdictV1{votePass, voteReject, voteUnavailable}, int64(challengeBond) / 4},
		"unavailable": {[]types.AnchorVerdictV1{voteUnavailable, voteUnavailable}, int64(challengeBond) / 4},
	} {
		t.Run(name, func(t *testing.T) {
			const bond = uint64(4_000)
			f, ledger := newChallengeFixture(t, 9)
			f.publish(t, voteReject)
			f.openChallenge(t, challengeOpener())
			challenge := f.assign(t)
			f.castVotes(t, challenge, challenge.AssignmentHeight+1, tc.votes...)
			audit := f.reload(t)
			require.Equal(t, voteReject, audit.TaskVerdict)
			require.Equal(t, types.AnchorResultSourceV1_ANCHOR_RESULT_SOURCE_V1_VERIFIER_PANEL, audit.ResultSource)
			require.Equal(t, "0", audit.ReauditFee, "nothing is left to recover")
			paid := int64(len(tc.votes)) * challengeSlot
			require.Equal(t, challengeBalance-paid-tc.bondSlash, ledger.balances[challengeOpener()])
			require.Equal(t, tc.bondSlash, ledger.balances[hubtypes.TreasuryModuleName])
			requireLedgerClosed(t, ledger)
			settlement, err := f.settleNow(t, audit.FinalHeight+1)
			require.NoError(t, err)
			f.requireWorkerRejectedOnce(t, settlement, bond)
			require.Empty(t, f.verifierFaultsOf(hubtypes.FaultTypeRoundDivergence))
			requireLedgerClosed(t, ledger)
		})
	}
}

// Challenge Verifiers that send nothing: the published verdict stands, the
// round expires, they are not paid and take verifier_miss at settlement. The
// Worker's outcome is the published verdict's and nothing else.
func TestSilentChallengeVerifiers(t *testing.T) {
	f, ledger := newChallengeFixture(t, 9)
	f.publish(t, votePass)
	f.openChallenge(t, challengeOpener())
	challenge := f.assign(t)
	f.sweep(t, challenge.VoteDeadlineHeight+1)
	audit := f.reload(t)
	require.Equal(t, votePass, audit.TaskVerdict)
	require.Equal(t, noVerdict, audit.PanelRounds[1].Result)
	for _, member := range challenge.Members {
		require.Zero(t, ledger.balances[member])
	}
	require.Equal(t, challengeBalance-int64(challengeBond)/4, ledger.balances[challengeOpener()])
	requireLedgerClosed(t, ledger)
	settlement, err := f.settleNow(t, audit.FinalHeight+1)
	require.NoError(t, err)
	f.requireAuditedPaid(t, settlement)
	require.Empty(t, *f.faults)
	require.Subset(t, f.verifierFaultsOf(hubtypes.FaultTypeVerifierMiss), challenge.Members)
	require.Empty(t, f.verifierFaultsOf(hubtypes.FaultTypeRoundDivergence))
}

// A challenge Verifier that commits and does not reveal takes
// commit_no_result; the round is decided by the two that revealed.
func TestChallengeVerifierThatDoesNotReveal(t *testing.T) {
	f, _ := newChallengeFixture(t, 9)
	audit := f.publish(t, votePass)
	f.openChallenge(t, challengeOpener())
	challenge := f.assign(t)
	for _, member := range challenge.Members {
		require.NoError(t, f.commit(t, challenge, member, votePass, challenge.AssignmentHeight+1))
	}
	for _, member := range challenge.Members[:2] {
		require.NoError(t, f.reveal(t, challenge, member, votePass, challenge.AssignmentHeight+2))
	}
	f.sweep(t, challenge.VoteDeadlineHeight+1)
	audit = f.reload(t)
	require.Equal(t, votePass, audit.TaskVerdict)
	_, err := f.settleNow(t, audit.FinalHeight+1)
	require.NoError(t, err)
	require.Equal(t, []string{challenge.Members[2]}, f.verifierFaultsOf(hubtypes.FaultTypeCommitNoResult))
	require.Empty(t, *f.faults)
}

// With no operator left for a challenge round, or without the beacon that
// draws it, no challenge Verifiers are assigned: the published verdict stands,
// the inconclusive share of the bond is slashed and the rest of the lock goes
// back. The sweep does not fail.
func TestChallengeThatCannotBeStaffed(t *testing.T) {
	for name, candidates := range map[string]int{"too few operators": 4, "no beacon": 9} {
		t.Run(name, func(t *testing.T) {
			f, ledger := newChallengeFixture(t, candidates)
			audit := f.publish(t, votePass)
			f.openChallenge(t, challengeOpener())
			if candidates == 9 {
				selection := f.selection(t)
				f.hubState.noBeacon[int64(selection.Window.WindowRandomnessHeight)] = true
				f.hubState.noBeacon[int64(selection.Window.SelectionRandomnessHeight)] = true
				f.sweep(t, selection.Window.AssignmentDeadlineHeight+1)
			}
			audit = f.reload(t)
			require.Equal(t, votePass, audit.TaskVerdict)
			require.Empty(t, audit.PanelRounds[1].Members)
			require.Equal(t, noVerdict, audit.PanelRounds[1].Result)
			require.Equal(t, challengeBalance-int64(challengeBond)/4, ledger.balances[challengeOpener()])
			requireLedgerClosed(t, ledger)
			f.requireNoPanelWork(t)
			settlement, err := f.settleNow(t, audit.FinalHeight+1)
			require.NoError(t, err)
			f.requireAuditedPaid(t, settlement)
			require.Empty(t, *f.faults)
		})
	}
}

// A challenge round is opened only while a panel verdict is published, and
// MsgRequestAnchorReaudit is not accepted at all.
func TestChallengeIsOpenOnlyDuringPublication(t *testing.T) {
	f, ledger := newChallengeFixture(t, 9)
	opener := challengeOpener()
	_, err := f.server.OpenChallengeRound(f.at(int64(f.audit.WorkerProofHeight+1)), f.challengeMsg(opener, 1<<40))
	require.ErrorContains(t, err, "no published panel verdict")
	audit := f.publish(t, votePass)
	_, err = f.server.RequestAnchorReaudit(f.at(int64(audit.ProvisionalHeight+1)), &types.MsgRequestAnchorReaudit{
		TaskId: f.taskID, OpenerAddress: opener, MaxFee: shared.NewAmount(1 << 40),
	})
	require.ErrorContains(t, err, "MsgOpenChallengeRound")
	_, err = f.server.OpenChallengeRound(f.at(int64(audit.PublicationEndHeight)), f.challengeMsg(opener, 1<<40))
	require.ErrorContains(t, err, "no published panel verdict", "the window is closed at its end height")
	ledger.balances[opener] = challengeLock - 1
	_, err = f.server.OpenChallengeRound(f.at(int64(audit.PublicationEndHeight-1)), f.challengeMsg(opener, 1<<40))
	require.ErrorContains(t, err, "opener balance is below")
	ledger.balances[opener] = challengeLock
	_, err = f.server.OpenChallengeRound(f.at(int64(audit.PublicationEndHeight-1)), f.challengeMsg(opener, 1<<40))
	require.NoError(t, err)
	require.Zero(t, ledger.balances[opener])
}

// The challenge round never asks the Hub for more Verifier reservations than
// it holds for one task: challenge_verifier_count is lowered by the members of
// the earlier rounds that still hold one, and below a full panel no challenge
// round is opened.
func TestChallengeRoundSizeStaysWithinTheHubLimit(t *testing.T) {
	f, _ := newChallengeFixture(t, 9, func(p *types.TaskParamsV1) { p.Challenge.ChallengeVerifierCount = 7 })
	params, err := f.keeper.ParamsForTask(f.ctx, f.taskKey)
	require.NoError(t, err)
	audit := types.AnchorAuditState{TaskId: f.taskID, AuditMode: types.AnchorAuditModePanel}
	held := func(members ...string) {
		audit.PanelRounds = append(audit.PanelRounds, types.AnchorPanelRoundState{Members: members})
		for _, member := range members {
			f.hubState.reservations[member] = hubtypes.TaskLiabilityStatusReserved
		}
	}
	require.Equal(t, uint32(7), f.keeper.anchorChallengeRoundSize(f.ctx, audit, params))
	held(f.candidates[0], f.candidates[1], f.candidates[2])
	require.Equal(t, uint32(5), f.keeper.anchorChallengeRoundSize(f.ctx, audit, params))
	held(f.candidates[3], f.candidates[4], f.candidates[5])
	require.Zero(t, f.keeper.anchorChallengeRoundSize(f.ctx, audit, params), "two seats are not a panel")
	// A round a late submission followed released the members that revealed.
	f.hubState.reservations[f.candidates[0]] = hubtypes.TaskLiabilityStatusReleased
	f.hubState.reservations[f.candidates[1]] = hubtypes.TaskLiabilityStatusReleased
	require.Equal(t, uint32(4), f.keeper.anchorChallengeRoundSize(f.ctx, audit, params))
	f.hubState.reservations[f.candidates[2]] = hubtypes.TaskLiabilityStatusSlashed
	require.Equal(t, uint32(4), f.keeper.anchorChallengeRoundSize(f.ctx, audit, params), "a slashed reservation still counts")

	// End to end: five challenge Verifiers next to the three of the first round.
	for operator := range f.hubState.reservations {
		delete(f.hubState.reservations, operator)
	}
	f.publish(t, votePass)
	response := f.openChallenge(t, challengeOpener())
	require.Equal(t, uint32(5), response.Funding.ChallengeVerifierCount)
	require.Equal(t, shared.NewAmount(challengeBond+5*uint64(challengeSlot)), response.Funding.TotalLock)
	reserved := 0
	for _, status := range f.hubState.reservations {
		if status == hubtypes.TaskLiabilityStatusReserved {
			reserved++
		}
	}
	require.Equal(t, 3, reserved)
}

// A challenge in flight survives a rebuild of the panel indexes, as after an
// import: the round is still found by the sweep and closes as it would have.
func TestChallengeInFlightSurvivesIndexRebuild(t *testing.T) {
	f, ledger := newChallengeFixture(t, 9)
	f.publish(t, voteReject)
	f.openChallenge(t, challengeOpener())
	challenge := f.assign(t)
	require.NoError(t, f.keeper.AnchorPanelDueIndex.Clear(f.ctx, nil))
	require.NoError(t, f.keeper.rebuildAnchorPanelIndexes(f.ctx, f.taskKey, f.reload(t)))
	f.castVotes(t, challenge, challenge.AssignmentHeight+1, votePass, votePass, votePass)
	audit := f.reload(t)
	require.Equal(t, votePass, audit.TaskVerdict)
	require.Equal(t, challengeBalance-3*challengeSlot, ledger.balances[challengeOpener()])
	_, err := f.settleNow(t, audit.FinalHeight+1)
	require.NoError(t, err)
	requireLedgerClosed(t, ledger)
}

// The Hub refusing a step of the divergence effect does not hold up the
// settlement: the task settles, the refused member is passed over.
func TestRefusedDivergenceEffectDoesNotBlockSettlement(t *testing.T) {
	f, ledger := newChallengeFixture(t, 9)
	audit := f.publish(t, voteReject)
	first := audit.PanelRounds[0]
	f.openChallenge(t, challengeOpener())
	challenge := f.assign(t)
	f.castVotes(t, challenge, challenge.AssignmentHeight+1, votePass, votePass, votePass)
	f.hubState.faultRefused = map[string]bool{first.Members[0]: true}
	audit = f.reload(t)
	settlement, err := f.settleNow(t, audit.FinalHeight+1)
	require.NoError(t, err)
	f.requireAuditedPaid(t, settlement)
	require.Equal(t, []string{first.Members[1]}, f.verifierFaultsOf(hubtypes.FaultTypeRoundDivergence))
	require.Equal(t, challengeBalance, ledger.balances[challengeOpener()], "one slash covers the slot fees")
	require.Zero(t, ledger.balances[shared.TaskChallengeEffectModuleName])
}

// Rows that are gone on the challenge path never stop the sweep or the
// settlement and never reach an honest Worker. The selection row of the
// challenge round disappears before the draw: the round ends without members
// and the published PASS stands. The commit rows of a diverged challenge
// disappear before the settlement, and with them the reservations of the
// overturned members: the task settles on the challenge verdict, the Worker is
// paid, and no member that revealed is faulted.
func TestPrunedRowsOnTheChallengePathFaultNobodyWrongly(t *testing.T) {
	f, ledger := newChallengeFixture(t, 9)
	f.publish(t, votePass)
	f.openChallenge(t, challengeOpener())
	require.NoError(t, f.keeper.dropAnchorPanelSelection(f.ctx, f.taskKey))
	due := f.dueHeight(t)
	require.NotPanics(t, func() { f.sweep(t, due) })
	f.sweep(t, f.reload(t).PublicationEndHeight+panelVoteWindow+1)
	audit := f.reload(t)
	require.Equal(t, votePass, audit.TaskVerdict, "the published verdict stands")
	settlement, err := f.settleNow(t, audit.FinalHeight+1)
	require.NoError(t, err)
	f.requireAuditedPaid(t, settlement)
	require.Empty(t, *f.faults)
	require.Empty(t, f.verifierFaultsOf(hubtypes.FaultTypeRoundDivergence))
	require.Empty(t, f.verifierFaultsOf(hubtypes.FaultTypeCommitNoResult))
	require.Equal(t, []string{audit.PanelRounds[0].Members[2]}, f.verifierFaultsOf(hubtypes.FaultTypeVerifierMiss),
		"only the member of the first round that sent nothing")
	requireLedgerClosed(t, ledger)

	g, _ := newChallengeFixture(t, 9)
	published := g.publish(t, voteReject)
	first := published.PanelRounds[0]
	g.openChallenge(t, challengeOpener())
	challenge := g.assign(t)
	g.castVotes(t, challenge, challenge.AssignmentHeight+1, votePass, votePass, votePass)
	audit = g.reload(t)
	require.Equal(t, votePass, audit.TaskVerdict)
	for _, round := range audit.PanelRounds {
		for _, member := range round.Members {
			key, err := types.DeriveCommitKey(sdkChainID(g.ctx), g.taskID, round.PanelRound, member)
			require.NoError(t, err)
			require.NoError(t, g.keeper.CommitState.Remove(g.ctx, types.NewCommitKey(key[:])))
		}
	}
	for _, member := range first.Members {
		delete(g.hubState.reservations, member)
	}
	settlement, err = g.settleNow(t, audit.FinalHeight+1)
	require.NoError(t, err)
	g.requireAuditedPaid(t, settlement)
	require.Empty(t, *g.faults, "the Worker is not faulted")
	require.Empty(t, g.verifierFaultsOf(hubtypes.FaultTypeRoundDivergence), "no reservation, no divergence effect")
	require.Empty(t, g.verifierFaultsOf(hubtypes.FaultTypeCommitNoResult))
	for _, fault := range g.hubState.verifierFaults {
		require.NotContains(t, challenge.Members, fault.OperatorAddress, "a member that revealed is never faulted")
	}
}
