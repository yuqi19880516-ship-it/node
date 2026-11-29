package keeper

import (
	"bytes"
	"testing"

	"cosmossdk.io/collections"

	"github.com/stretchr/testify/require"

	"github.com/TrueOpen/node/x/task/types"
)

// stageSibling writes the audit of another task that the same Worker proof
// covers: same proof hash, not final, with its own verdict deadline.
func (f *anchorPanelFixture) stageSibling(t *testing.T, tag byte, verdictDeadline uint64) types.TaskKey {
	t.Helper()
	siblingID := bytes.Repeat([]byte{tag}, types.Hash32Len)
	key := types.NewTaskKey(siblingID)
	sibling := types.AnchorAuditState{
		TaskId: siblingID, Sampled: true, Selected: true, AuditMode: types.AnchorAuditModePanel, WinnerWorker: f.worker,
		Positions: []uint64{1}, OpeningHash: f.audit.OpeningHash, WorkerProofHash: f.audit.WorkerProofHash,
		VerdictDeadlineHeight: verdictDeadline,
	}
	require.NoError(t, f.keeper.AnchorAudit.Set(f.ctx, key, sibling))
	require.NoError(t, f.keeper.setAnchorProofGroup(f.ctx, key, nil, sibling.WorkerProofHash))
	return key
}

// runCleanup runs evidence cleanup at height until it has nothing more to do
// there and reports whether the task's audit row and receipt are still stored.
func (f *anchorPanelFixture) runCleanup(t *testing.T, height uint64) bool {
	t.Helper()
	for i := 0; i < 200; i++ {
		processed, err := f.keeper.processEvidenceCleanupEndBlock(f.at(int64(height)), height, 16)
		require.NoError(t, err)
		if processed == 0 {
			break
		}
	}
	_, auditErr := f.keeper.AnchorAudit.Get(f.ctx, f.taskKey)
	_, receiptErr := f.keeper.ReadInferReceipt(f.ctx, f.taskKey)
	require.Equal(t, auditErr == nil, receiptErr == nil, "the audit row and the receipt are kept or removed together")
	return auditErr == nil
}

// Two tasks are proven by one Worker proof. The first passes, becomes final
// and is settled. The second has a first panel round without a conclusion and
// a re-assigned round much later. The settled task's audit row and receipt
// must still be readable then: without them no member of the later panel can
// check the shared proof. They are removed only once the second task is final.
func TestSettledTaskIsKeptWhileATaskProvenWithItIsOpen(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	audit := f.publish(t, votePass)
	f.sweep(t, audit.PublicationEndHeight)
	_, err := f.settleNow(t, audit.PublicationEndHeight+1)
	require.NoError(t, err)
	audit = f.reload(t)
	core := mustCore(t, f.anchorOnlyFixture)
	retentionEnd := core.GetTaskFinalityHeight() + core.EvidenceRetentionBlocksSnapshot

	// The task proven with it is still open long after: its own deadline lies
	// far beyond the settled task's verdict deadline and evidence retention.
	late := audit.VerdictDeadlineHeight + retentionEnd + 5_000
	sibling := f.stageSibling(t, 0x9c, late+1_000)

	require.True(t, f.runCleanup(t, retentionEnd), "inside its own panel schedule the row is kept")
	require.True(t, f.runCleanup(t, audit.VerdictDeadlineHeight+1), "past it, the open sibling keeps the row")
	require.True(t, f.runCleanup(t, late), "at the sibling's later panel round the row is still there")
	got, err := (queryServer{k: f.keeper}).AnchorAudit(f.ctx, &types.QueryAnchorAuditRequest{TaskId: f.taskID})
	require.NoError(t, err)
	require.Equal(t, audit.WorkerProofHash, got.Audit.WorkerProofHash)
	require.Equal(t, audit.Positions, got.Audit.Positions)
	require.Equal(t, audit.OpeningUri, got.Audit.OpeningUri)
	require.Equal(t, audit.WorkerProofUri, got.Audit.WorkerProofUri)
	require.Equal(t, audit.EpochManifestHash, got.Audit.EpochManifestHash)

	// The sibling becomes final: nothing needs the settled task any more.
	state, err := f.keeper.AnchorAudit.Get(f.ctx, sibling)
	require.NoError(t, err)
	state.ResultHeight = late + 1
	require.NoError(t, f.keeper.AnchorAudit.Set(f.ctx, sibling, state))
	require.False(t, f.runCleanup(t, late+2))
}

// The same holds while the sibling's verdict is only published and during
// its re-audit: a published verdict is not final.
func TestSettledTaskIsKeptThroughASiblingsPublicationAndReaudit(t *testing.T) {
	f := newAnchorPanelFixture(t, 4_000, 6)
	audit := f.publish(t, votePass)
	f.sweep(t, audit.PublicationEndHeight)
	_, err := f.settleNow(t, audit.PublicationEndHeight+1)
	require.NoError(t, err)
	audit = f.reload(t)
	core := mustCore(t, f.anchorOnlyFixture)
	after := audit.VerdictDeadlineHeight + core.GetTaskFinalityHeight() + core.EvidenceRetentionBlocksSnapshot
	sibling := f.stageSibling(t, 0x9d, after+10_000)
	state, err := f.keeper.AnchorAudit.Get(f.ctx, sibling)
	require.NoError(t, err)

	state.ProvisionalVerdict, state.ProvisionalHeight, state.PublicationEndHeight = votePass, after, after+100
	require.NoError(t, f.keeper.AnchorAudit.Set(f.ctx, sibling, state))
	require.True(t, f.runCleanup(t, after+50), "the sibling's verdict is published, not final")

	state.ReauditRequested = true
	state.PanelRounds = []types.AnchorPanelRoundState{{PanelRound: 4, Kind: types.AnchorPanelRoundKindV1_ANCHOR_PANEL_ROUND_KIND_V1_REAUDIT, OpenHeight: after + 60}}
	require.NoError(t, f.keeper.AnchorAudit.Set(f.ctx, sibling, state))
	require.True(t, f.runCleanup(t, after+500), "a re-audit of the sibling is running")

	state.ResultHeight = after + 600
	require.NoError(t, f.keeper.AnchorAudit.Set(f.ctx, sibling, state))
	require.False(t, f.runCleanup(t, after+601))
}

// A task is listed under the proof it recorded; a late submission that
// records another proof moves it; an import lists it again; audits decided by
// the validator vote are never listed and their cleanup is what it was.
func TestProofListingFollowsTheRecordedProof(t *testing.T) {
	f := newAnchorLateFixture(t, 4_000, 9)
	listed := func(hash []byte) bool {
		has, err := f.keeper.AnchorProofGroupIndex.Has(f.ctx, collections.Join(types.Hash32Key(hash), f.taskKey))
		require.NoError(t, err)
		return has
	}
	f.openAndProveSampled(t, f.audit)
	first := f.reload(t).WorkerProofHash
	require.True(t, listed(first))
	round := f.assign(t)
	f.castVotes(t, round, round.AssignmentHeight+1, voteUnavailable, voteUnavailable)
	other := bytes.Repeat([]byte{0x2d}, types.Hash32Len)
	_, err := f.server.SubmitAnchorProof(f.at(int64(round.AssignmentHeight+2)), &types.MsgSubmitAnchorProof{
		TaskId: f.taskID, OpeningHash: bytes.Repeat([]byte{0x0c}, 32), ProofHash: other, ProofSizeBytes: 5,
		ProofUri: "https://da.example/p2", EpochManifestHash: bytes.Repeat([]byte{0x0e}, 32),
		EpochManifestUri: "https://da.example/m", SubmitterAddress: f.worker,
	})
	require.NoError(t, err)
	require.False(t, listed(first))
	require.True(t, listed(other))
	require.NoError(t, f.keeper.AnchorProofGroupIndex.Clear(f.ctx, nil))
	require.NoError(t, f.keeper.rebuildAnchorPanelIndexes(f.ctx, f.taskKey, f.reload(t)))
	require.True(t, listed(other), "an import lists the audit again")

	legacy := newAnchorOnlyFixture(t, 4_000, true)
	legacy.submitReceipt(t)
	state := legacy.sampleRound(t)
	legacy.openAndProveSampled(t, state)
	groups, err := legacy.keeper.AnchorProofGroupIndex.Iterate(legacy.ctx, nil)
	require.NoError(t, err)
	require.False(t, groups.Valid(), "nothing is listed outside the panel mode")
	require.NoError(t, groups.Close())
	needed, err := legacy.keeper.anchorRowsStillNeeded(legacy.ctx, legacy.taskKey, 1)
	require.NoError(t, err)
	require.False(t, needed)
}
