package keeper

import (
	"context"

	"cosmossdk.io/collections"

	"github.com/TrueOpen/node/x/task/types"
)

// Retention of the rows a panel Verifier reads.
//
// A Worker proves the audited tasks of one of its epochs with one proof and
// records that proof, by the same hash, on each of them. A Verifier that
// checks the proof for one task needs the audit row and the receipt of every
// task the proof covers. The tasks reach their final verdicts at different
// times: one may be settled long before a later panel round, a late round or
// a re-audit of another begins. If the settled one were cleaned up meanwhile,
// nobody could check the proof for the other any more.
//
// So the cleanup of a task with a panel audit waits for two things:
//
//   - its own verdict deadline, which was fixed at sampling and covers the
//     whole panel schedule (rounds, publication, late window, re-audit);
//     tasks proven together were sampled close to each other, so this also
//     covers a task that records the shared proof late;
//   - every other panel audit that recorded the same proof hash being final.
//
// Both waits end on their own: every audit is final by its verdict deadline.

// anchorProofGroupScanLimit bounds the audits read for one cleanup decision.
// A proof that covers more tasks than this is protected by the verdict
// deadline wait alone beyond the first ones read.
const anchorProofGroupScanLimit = 256

// setAnchorProofGroup lists a panel audit under the proof hash it recorded,
// replacing an earlier listing when a late submission recorded another proof.
func (k Keeper) setAnchorProofGroup(ctx context.Context, taskKey types.TaskKey, previous, recorded []byte) error {
	if len(previous) == types.Hash32Len && string(previous) != string(recorded) {
		if err := k.AnchorProofGroupIndex.Remove(ctx, collections.Join(types.Hash32Key(previous), taskKey)); err != nil {
			return err
		}
	}
	if len(recorded) != types.Hash32Len {
		return nil
	}
	return k.AnchorProofGroupIndex.Set(ctx, collections.Join(types.Hash32Key(recorded), taskKey))
}

// anchorRowsStillNeeded reports whether a task's audit row and receipt may
// still be read by a panel Verifier at height: the task's own panel schedule
// has not run out, or another audit that recorded the same proof is not final.
func (k Keeper) anchorRowsStillNeeded(ctx context.Context, taskKey types.TaskKey, height uint64) (bool, error) {
	state, err := k.AnchorAudit.Get(ctx, taskKey)
	if err != nil {
		if errIsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	if !isAnchorPanelAudit(state) || !state.Selected {
		return false, nil
	}
	if height <= state.VerdictDeadlineHeight {
		return true, nil
	}
	if len(state.WorkerProofHash) != types.Hash32Len {
		return false, nil
	}
	iter, err := k.AnchorProofGroupIndex.Iterate(ctx,
		collections.NewPrefixedPairRange[types.Hash32Key, types.TaskKey](types.Hash32Key(state.WorkerProofHash)))
	if err != nil {
		return false, err
	}
	defer iter.Close()
	for visited := 0; iter.Valid() && visited < anchorProofGroupScanLimit; iter.Next() {
		visited++
		key, err := iter.Key()
		if err != nil {
			return false, err
		}
		if string(key.K2()) == string(taskKey) {
			continue
		}
		if sibling, err := k.AnchorAudit.Get(ctx, key.K2()); err == nil && sibling.ResultHeight == 0 {
			return true, nil
		}
	}
	return false, nil
}
