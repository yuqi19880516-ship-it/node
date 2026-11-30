package module

import (
	autocliv1 "cosmossdk.io/api/cosmos/autocli/v1"

	"github.com/TrueOpen/node/x/task/types"
)

// AutoCLIOptions implements the autocli.HasAutoCLIConfig interface for the Task
// module.
//
// Every entry below must name an RPC in the registered public Query/Msg service.
// AutoCLI resolves names at startup and panics on stale entries, so blocked and
// internal-only methods must not be listed.
//
// Selectors are Hash32 values (64-hex on the protobuf/REST boundary), so
// every positional task/session id is a single hex argument, not the deleted
// (session_id, task_id) pair.
func (am AppModule) AutoCLIOptions() *autocliv1.ModuleOptions {
	return &autocliv1.ModuleOptions{
		Query: &autocliv1.ServiceCommandDescriptor{
			Service: types.Query_serviceDesc.ServiceName,
			RpcCommandOptions: []*autocliv1.RpcCommandOptions{
				{RpcMethod: "DispatchRecord", Use: "dispatch-record", Short: "Queries dispatch record", PositionalArgs: []*autocliv1.PositionalArgDescriptor{}},
				{RpcMethod: "DispatchCompensationClaim", Use: "dispatch-compensation-claim [dispatch-ticket-hash]", Short: "Queries dispatch compensation claim", PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "dispatch_ticket_hash"}}},
				{RpcMethod: "DispatchWinnerIneligible", Use: "dispatch-winner-ineligible [dispatch-ticket-hash]", Short: "Queries dispatch winner ineligible", PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "dispatch_ticket_hash"}}},
				{RpcMethod: "DispatchChallenge", Use: "dispatch-challenge [challenge-id]", Short: "Queries dispatch challenge", PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "challenge_id"}}},
				{RpcMethod: "DispatchChallengesByBuilder", Use: "dispatch-challenges-by-builder [builder-address]", Short: "Queries dispatch challenges by builder", PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "builder_address"}}},
				{RpcMethod: "DispatchCompensationClaimsByBuilder", Use: "dispatch-compensation-claims-by-builder [builder-address]", Short: "Queries dispatch compensation claims by builder", PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "builder_address"}}},

				{
					RpcMethod: "Params",
					Use:       "params",
					Short:     "Shows the task module parameters",
				},
				{
					RpcMethod:      "Task",
					Use:            "task [task-id]",
					Short:          "Shows the composite view of one task",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}},
				},
				{
					RpcMethod:      "TaskStage",
					Use:            "task-stage [task-id]",
					Short:          "Shows the stage and next-deadline projection of one task",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}},
				},
				{
					RpcMethod:      "TaskAssignment",
					Use:            "task-assignment [task-id]",
					Short:          "Shows the Worker assignment projection of one task",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}},
				},
				{
					RpcMethod:      "TaskBudget",
					Use:            "task-budget [task-id]",
					Short:          "Shows the authoritative per-task accounting row",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}},
				},
				{
					RpcMethod:      "TaskBuilders",
					Use:            "task-builders [task-id]",
					Short:          "Shows the frozen Task Builder selection of one task",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}},
				},
				{
					RpcMethod:      "TaskFrozenParams",
					Use:            "task-frozen-params [task-id]",
					Short:          "Shows the parameters frozen when one task was accepted, with their version",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}},
				},
				{
					RpcMethod:      "InferReceipt",
					Use:            "infer-receipt [task-id]",
					Short:          "Shows one task's accepted inference receipt",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}},
				},
				{
					RpcMethod:      "AnchorAudit",
					Use:            "anchor-audit [task-id]",
					Short:          "Shows one task's anchor commitment audit record (ADR-0040)",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}},
				},
				{
					RpcMethod:      "AnchorVotes",
					Use:            "anchor-votes [task-id]",
					Short:          "Shows the validator votes and tally of one task's anchor audit (ADR-0040 v4)",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}},
				},
				{
					RpcMethod: "AnchorAuditsPending",
					Use:       "anchor-audits-pending",
					Short:     "Pages over sampled, selected anchor audits awaiting a final verdict (ADR-0040 v6)",
				},
				{
					RpcMethod:      "AnchorPanelAssignments",
					Use:            "anchor-panel-assignments [verifier-operator-address]",
					Short:          "Pages over the open panel rounds a Verifier is a member of and has not voted in",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "verifier_operator_address"}},
				},
				{
					RpcMethod: "AnchorAuditsUnderReview",
					Use:       "anchor-audits-under-review",
					Short:     "Pages over anchor audits with a provisional verdict that is not final yet",
				},
				{
					RpcMethod:      "WorkerLateSubmissions",
					Use:            "worker-late-submissions [worker-operator-address]",
					Short:          "Lists a Worker's audits that wait for a late opening or proof",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "worker_operator_address"}},
				},
				{
					RpcMethod:      "WorkerBatch",
					Use:            "worker-batch [operator-address] [period]",
					Short:          "Shows a Worker's settlement batch of one period",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "operator_address"}, {ProtoField: "period"}},
				},
				{
					RpcMethod:      "WorkerBatches",
					Use:            "worker-batches [operator-address]",
					Short:          "Pages over a Worker's settlement batches",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "operator_address"}},
				},
				{
					RpcMethod:      "WorkerBatchTasks",
					Use:            "worker-batch-tasks [operator-address] [period]",
					Short:          "Pages over the tasks of one settlement batch",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "operator_address"}, {ProtoField: "period"}},
				},
				{
					RpcMethod:      "VerifierAuditStanding",
					Use:            "verifier-audit-standing [operator-address]",
					Short:          "Shows a Verifier's audit allowance, missed periods and suspension",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "operator_address"}},
				},
				{
					RpcMethod:      "AnchorBrake",
					Use:            "anchor-brake [model-id]",
					Short:          "Shows the per-model audit brake of the current period",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "model_id"}},
				},
				{
					RpcMethod:      "AnchorVoteKey",
					Use:            "anchor-vote-key [validator-operator-address]",
					Short:          "Shows a validator's anchor vote delegation (ADR-0040 v6)",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "validator_operator_address"}},
				},
				{
					RpcMethod:      "VerifierCandidateWindow",
					Use:            "verifier-candidate-window [task-id] [verify-round]",
					Short:          "Shows one round's frozen verifier window",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}, {ProtoField: "verify_round"}},
				},
				{
					RpcMethod:      "VerifierAssignment",
					Use:            "verifier-assignment [task-id] [verify-round]",
					Short:          "Shows one frozen verifier assignment",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}, {ProtoField: "verify_round"}},
				},
				{
					RpcMethod:      "VerifyCommit",
					Use:            "verify-commit [task-id] [verify-round] [verifier-operator-address]",
					Short:          "Shows one verifier's commit row",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}, {ProtoField: "verify_round"}, {ProtoField: "verifier_operator_address"}},
				},
				{
					RpcMethod:      "ResultReceipt",
					Use:            "result-receipt [task-id] [verify-round] [verifier-operator-address]",
					Short:          "Shows one verifier's result credential",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}, {ProtoField: "verify_round"}, {ProtoField: "verifier_operator_address"}},
				},
				{
					RpcMethod:      "DataUnavailableReports",
					Use:            "data-unavailable-reports [task-id] [verify-round]",
					Short:          "Pages one round's verifier data-availability reports",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}, {ProtoField: "verify_round"}},
				},
				{
					RpcMethod:      "BuilderDataUnavailable",
					Use:            "builder-data-unavailable [task-id] [verify-round] [builder-operator-address]",
					Short:          "Shows one (task, round, builder) data-availability aggregate",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}, {ProtoField: "verify_round"}, {ProtoField: "builder_operator_address"}},
				},
				{
					RpcMethod:      "WorkerEvidence",
					Use:            "worker-evidence [task-id] [worker-operator-address] [seq]",
					Short:          "Shows one compact Worker objective-evidence receipt",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}, {ProtoField: "worker_operator_address"}, {ProtoField: "seq"}},
				},
				{
					RpcMethod:      "VerifierValueEvidence",
					Use:            "verifier-value-evidence [task-id] [verify-round] [target-operator-address]",
					Short:          "Pages accepted value-evidence receipts for one target and round",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}, {ProtoField: "verify_round"}, {ProtoField: "target_operator_address"}},
				},
				{
					RpcMethod:      "SettlementFacts",
					Use:            "settlement-facts [task-id]",
					Short:          "Shows one task's retained settlement facts",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}},
				},
				{
					RpcMethod:      "Settlement",
					Use:            "settlement [task-id]",
					Short:          "Shows one task's committed settlement and plan",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}},
				},
				{
					RpcMethod:      "VerificationRound",
					Use:            "verification-round [task-id] [verify-round]",
					Short:          "Shows one task verification round",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}, {ProtoField: "verify_round"}},
				},
				{
					RpcMethod:      "TaskGasReimbursements",
					Use:            "task-gas-reimbursements [task-id]",
					Short:          "Pages one task's gas reimbursement receipts",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}},
				},
				{
					RpcMethod:      "TaskFailureClass",
					Use:            "task-failure-class [task-id] [verify-round]",
					Short:          "Shows one task failure classification",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}, {ProtoField: "verify_round"}},
				},
				{
					RpcMethod:      "EvidenceCleanup",
					Use:            "evidence-cleanup [task-id]",
					Short:          "Shows the bounded cleanup progress of one task",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}},
				},
				{
					RpcMethod:      "EpochTaskSummary",
					Use:            "epoch-task-summary [epoch]",
					Short:          "Shows bounded epoch task summary progress or its dispatch receipt",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "epoch"}},
				},
				{
					RpcMethod:      "Session",
					Use:            "session [session-id]",
					Short:          "Shows one stream session",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "session_id"}},
				},
				{
					RpcMethod:      "SessionNonce",
					Use:            "session-nonce [user-address]",
					Short:          "Shows the next session nonce for one user",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "user_address"}},
				},
				{
					RpcMethod:      "SessionsByOwner",
					Use:            "sessions-by-owner [user-address]",
					Short:          "Lists active sessions for one user",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "user_address"}},
				},
				{
					RpcMethod:      "SessionTerminalSummary",
					Use:            "session-terminal-summary [session-id]",
					Short:          "Shows one collapsed session summary",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "session_id"}},
				},
				{
					RpcMethod:      "OrderSequence",
					Use:            "order-sequence [session-id] [order-sequence]",
					Short:          "Shows one order sequence audit row",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "session_id"}, {ProtoField: "order_sequence"}},
				},
				{
					RpcMethod:      "RoleActiveTasks",
					Use:            "role-active-tasks [operator-address] [duty]",
					Short:          "Lists active tasks for one Worker or Verifier",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "operator_address"}, {ProtoField: "duty"}},
				},
			},
		},
		Tx: &autocliv1.ServiceCommandDescriptor{
			Service:              types.Msg_serviceDesc.ServiceName,
			EnhanceCustomCommand: true,
			RpcCommandOptions: []*autocliv1.RpcCommandOptions{
				{RpcMethod: "ClaimDispatchCompensation", Use: "claim-dispatch-compensation", Short: "Submits ClaimDispatchCompensation"},
				{RpcMethod: "RebutDispatchCompensation", Use: "rebut-dispatch-compensation", Short: "Submits RebutDispatchCompensation"},
				{RpcMethod: "ChallengeDispatchOmission", Use: "challenge-dispatch-omission", Short: "Submits ChallengeDispatchOmission"},
				{RpcMethod: "ChallengeDispatchDraw", Use: "challenge-dispatch-draw", Short: "Submits ChallengeDispatchDraw"},
				{RpcMethod: "ChallengeDispatchSkip", Use: "challenge-dispatch-skip", Short: "Submits ChallengeDispatchSkip"},
				{RpcMethod: "ReportDispatchRosterUnavailable", Use: "report-dispatch-roster-unavailable", Short: "Submits ReportDispatchRosterUnavailable"},
				{RpcMethod: "ChallengeDispatchDoubleDispatch", Use: "challenge-dispatch-double-dispatch", Short: "Submits ChallengeDispatchDoubleDispatch"},
				{RpcMethod: "RespondDispatchChallenge", Use: "respond-dispatch-challenge", Short: "Submits RespondDispatchChallenge"},
				{RpcMethod: "DepositSession", Use: "deposit-session", Short: "Submits DepositSession"},
				{RpcMethod: "WithdrawSession", Use: "withdraw-session", Short: "Submits WithdrawSession"},

				{
					RpcMethod: "UpdateTaskParams",
					Skip:      true, // authority gated
				},
				{
					RpcMethod: "CreateSession",
					Use:       "create-session",
					Short:     "Create a user-owned session with a chain-generated session id",
				},
				{
					RpcMethod: "UpdateSessionKey", Use: "update-session-key [session-id]",
					Short:          "Set or clear the session signing key using the owner's wallet",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "session_id"}},
				},
				{
					RpcMethod:      "CancelOrder",
					Use:            "cancel-order [session-id] [order-sequence]",
					Short:          "Cancel the next unused order sequence without moving funds",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "session_id"}, {ProtoField: "order_sequence"}},
				},
				{
					RpcMethod: "RecordDispatch",
					Use:       "record-dispatch",
					Short:     "Record signed dispatch or register a delayed Session takeover",
				},
				{
					RpcMethod: "SubmitInferReceipt",
					Use:       "submit-infer-receipt",
					Short:     "Submit the winner Worker's inference receipt",
				},
				{
					RpcMethod: "SubmitVerifierHandraises",
					Use:       "submit-verifier-handraises",
					Short:     "Submit an Open Verify verifier handraise proposal",
				},
				{
					RpcMethod: "ReportDataUnavailable",
					Use:       "report-data-unavailable",
					Short:     "Record one selected Verifier's data-availability report",
				},
				{
					RpcMethod: "SubmitAnchorOpening",
					Use:       "submit-anchor-opening",
					Short:     "Record the winner Worker's anchor opening hash for the sampled positions (ADR-0040)",
				},
				{
					RpcMethod: "SubmitAnchorProof",
					Use:       "submit-anchor-proof",
					Short:     "Record the winner Worker's proof package over its anchor opening (ADR-0040 v2)",
				},
				{
					RpcMethod: "SubmitAnchorCommitmentList",
					Use:       "submit-anchor-commitment-list",
					Short:     "Record the winner Worker's commitment-list hash for a task selected by two-step anchor sampling",
				},
				{
					RpcMethod: "SubmitAnchorAuditResult",
					Use:       "submit-anchor-audit-result",
					Short:     "Record a selected Verifier's advisory anchor audit verdicts (ADR-0040 v1)",
				},
				{
					RpcMethod: "SubmitAnchorValidatorVote",
					Use:       "submit-anchor-validator-vote",
					Short:     "Record a bonded validator's verdict on the Worker's anchor proof; final at 2/3 of the voting power (ADR-0040 v4)",
				},
				{
					RpcMethod: "RegisterAnchorVoteKey",
					Use:       "register-anchor-vote-key",
					Short:     "Delegate a validator's anchor votes to a hot vote address; signed by the operator account (ADR-0040 v6)",
				},
				{
					RpcMethod: "SubmitAnchorPanelVote",
					Use:       "submit-anchor-panel-vote",
					Short:     "Refused: a panel Verifier commits its proof verdict with submit-verify-commit and reveals it with submit-verify-result",
				},
				{
					RpcMethod: "RequestAnchorReaudit",
					Use:       "request-anchor-reaudit",
					Short:     "Not accepted: a published panel verdict is challenged with open-challenge-round",
				},
				{
					RpcMethod: "ReleaseAnchorBrake",
					Use:       "release-anchor-brake",
					Short:     "Apply or discard the effects a tripped per-model audit brake withheld; signed by the governance authority",
				},
				{
					RpcMethod:      "SubmitBuilderEvidence",
					Use:            "submit-builder-evidence [submitter-address]",
					Short:          "Submit one typed objective Builder evidence object",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "submitter_address"}},
				},
				{
					RpcMethod:      "SubmitWorkerEvidence",
					Use:            "submit-worker-evidence [submitter-address]",
					Short:          "Submit one strict objective Worker evidence object",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "submitter_address"}},
				},
				{
					RpcMethod:      "SubmitVerifierValueEvidence",
					Use:            "submit-verifier-value-evidence [submitter-address]",
					Short:          "Submits a bounded committed value contradiction",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "submitter_address"}},
				},
				{
					RpcMethod: "SubmitVerifyCommit",
					Use:       "submit-verify-commit",
					Short:     "Submit one verifier commit",
				},
				{
					RpcMethod: "BatchSubmitVerifyCommit",
					Use:       "batch-submit-verify-commit",
					Short:     "Submit a bounded batch of verifier commits",
				},
				{
					RpcMethod: "SubmitVerifyResult",
					Use:       "submit-verify-result",
					Short:     "Submit one verifier result receipt",
				},
				{
					RpcMethod: "BatchSubmitVerifyResult",
					Use:       "batch-submit-verify-result",
					Short:     "Submit a bounded batch of verifier result receipts",
				},
				{
					RpcMethod: "OpenChallengeRound",
					Use:       "open-challenge-round",
					Short:     "Open the funded challenge round of a task (verification round 2, or the challenge of a published panel verdict)",
				},
				{
					RpcMethod:      "SettleTask",
					Use:            "settle-task [task-id]",
					Short:          "Settle one task through the single ordinary settlement contract",
					PositionalArgs: []*autocliv1.PositionalArgDescriptor{{ProtoField: "task_id"}},
				},
				{
					// The single failure and expiry entry point.
					// The locator is a four-branch oneof, so it stays a flag.
					RpcMethod: "SweepDeadline",
					Use:       "sweep-deadline",
					Short:     "Trigger one already-expired deterministic sweep (the only failure/expiry entry)",
				},
			},
		},
	}
}
