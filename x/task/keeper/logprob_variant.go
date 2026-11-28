package keeper

import (
	shared "github.com/TrueOpen/node/x/shared/types"
	"github.com/TrueOpen/node/x/task/types"
)

// Logprob-mode variant of the settlement and penalty rules: tasks whose
// Profile requires no anchor commitment and is verified by Verifier rounds.
//
// The one paid re-check of such a task is its challenge round, which already
// exists, can be opened once, and holds settlement for the challenge window.
// A challenge round that diverges from round one disproves the Worker (round
// one passed, the challenge failed) and the round-one Verifiers that agreed.
// Two task parameters, both zero by default, change what that costs:
//
//   - logprob_reject_slash_bps: the share of the disproved Worker's task
//     reservation that is slashed, in place of the challenge fault share; and
//     the Worker's batch of the period is forfeited as for a rejected audit.
//   - logprob_verifier_wrong_vote_slash_bps: the share slashed from each
//     disproved round-one Verifier, in place of the challenge fault share.
//
// A round that ends without consensus is unchanged: the task is refunded, the
// Worker is not paid for it and not penalised, and its batch is not forfeited.

// logprobChallengeSlashBps is the slash share of one subject a diverged
// challenge round disproved: the logprob parameter of its duty when set, the
// share frozen with the challenge funding otherwise.
func logprobChallengeSlashBps(params types.TaskParamsV1, duty shared.Duty, frozen uint32) uint32 {
	v := params.Verification
	switch {
	case duty == shared.DutyWorker && v.LogprobRejectSlashBps != 0:
		return v.LogprobRejectSlashBps
	case duty == shared.DutyVerifier && v.LogprobVerifierWrongVoteSlashBps != 0:
		return v.LogprobVerifierWrongVoteSlashBps
	}
	return frozen
}

// logprobForfeitureOf reports the batch forfeiture a settlement without an
// anchor audit causes: cheating, when the rule is on and a challenge round
// overturned a passed round one. Nothing else forfeits: not a round one that
// failed on its own, not a round without consensus, not a challenge that
// confirmed round one.
func logprobForfeitureOf(inputs settlementInputs, params types.TaskParamsV1) types.WorkerBatchStatusV1 {
	none := types.WorkerBatchStatusV1_WORKER_BATCH_STATUS_V1_UNSPECIFIED
	if params.Verification.LogprobRejectSlashBps == 0 || inputs.Anchor != nil || inputs.AnchorOnly {
		return none
	}
	if inputs.EffectiveRound != types.ChallengeVerifyRoundV1 ||
		inputs.Round1.GetVerdict() != types.TaskVerdict_TASK_VERDICT_PASS ||
		inputs.EffectiveResult.Verdict != types.TaskVerdict_TASK_VERDICT_FAIL {
		return none
	}
	return batchForfeitedCheat
}
