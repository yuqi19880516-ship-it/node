package keeper_test

import (
	"bytes"
	"sort"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/gogoproto/proto"
	"github.com/stretchr/testify/require"

	tasktypes "github.com/TrueOpen/node/x/task/types"
)

// An export taken while a panel round of an anchor audit is in its commit
// phase, in its reveal phase, or while a challenge round of the published
// verdict is in flight validates, imports into an empty store and exports back
// to the same bytes, and the import puts the audit back on the panel queue.
func TestPanelRoundInFlightSurvivesGenesisRoundTrip(t *testing.T) {
	members := func(seed byte) []string {
		out := make([]string, 3)
		for i := range out {
			out[i] = sdk.AccAddress(bytes.Repeat([]byte{seed + byte(i)}, 20)).String()
		}
		return out
	}
	for _, phase := range []string{"commit", "reveal", "challenge"} {
		t.Run(phase, func(t *testing.T) {
			f := initFixture(t)
			chainID := genesisChainID(f)
			input, _ := anchorOnlyHeldGenesisV1(t, chainID)
			taskID := input.TaskCores[0].TaskId
			audit := &input.AnchorAudits[0]
			drawnAt := audit.SampleHeight + 10
			audit.AuditMode = tasktypes.AnchorAuditModePanel
			audit.OpeningHash, audit.OpeningHeight = repeatByte(0x0c), audit.SampleHeight+2
			audit.WorkerProofHash, audit.WorkerProofHeight = repeatByte(0x0d), audit.SampleHeight+3
			first := tasktypes.AnchorPanelRoundState{
				PanelRound: 2, Kind: tasktypes.AnchorPanelRoundKindV1_ANCHOR_PANEL_ROUND_KIND_V1_INITIAL,
				OpenHeight: audit.WorkerProofHeight, AssignmentHeight: drawnAt, VoteDeadlineHeight: drawnAt + 20,
				Members: members(0x61), SelectedVerifiersHash: repeatByte(0x62), PanelFee: "0",
			}
			audit.PanelRound = 2
			commit := func(round uint32, member string, height uint64) tasktypes.CommitState {
				key, err := tasktypes.DeriveCommitKey(chainID, taskID, round, member)
				require.NoError(t, err)
				return tasktypes.CommitState{
					CommitKey: key[:], TaskId: taskID, VerifyRound: round, VerifierOperatorAddress: member,
					CommitHash: repeatByte(0x98), CommitSigningDigest: repeatByte(0x99), SignatureDigest: repeatByte(0x9a),
					CommitHeight: height, Status: tasktypes.CommitStatusV1_COMMIT_STATUS_V1_ACCEPTED,
				}
			}
			result := func(c tasktypes.CommitState, index uint32, height uint64) tasktypes.ResultReceiptState {
				return tasktypes.ResultReceiptState{
					CommitKey: c.CommitKey, TaskId: taskID, VerifyRound: c.VerifyRound,
					VerifierOperatorAddress: c.VerifierOperatorAddress, SelectedVerifierIndex: index, AcceptedHeight: height,
					ProofVerdict: &tasktypes.ProofVerdictResultV1{
						OpeningHash: audit.OpeningHash, ProofHash: audit.WorkerProofHash,
						Verdict: tasktypes.AnchorVerdictV1_ANCHOR_VERDICT_V1_PASS,
					},
				}
			}
			vote := func(member string, height uint64) tasktypes.AnchorPanelVoteState {
				return tasktypes.AnchorPanelVoteState{
					VerifierOperatorAddress: member, Verdict: tasktypes.AnchorVerdictV1_ANCHOR_VERDICT_V1_PASS, Height: height,
				}
			}
			switch phase {
			case "commit":
				input.Commits = []tasktypes.CommitState{commit(2, first.Members[0], drawnAt+1)}
				audit.PanelRounds = []tasktypes.AnchorPanelRoundState{first}
			case "reveal":
				for _, member := range first.Members {
					input.Commits = append(input.Commits, commit(2, member, drawnAt+1))
				}
				input.ResultReceipts = []tasktypes.ResultReceiptState{result(input.Commits[0], 0, drawnAt+2)}
				first.Votes = []tasktypes.AnchorPanelVoteState{vote(first.Members[0], drawnAt+2)}
				audit.PanelRounds = []tasktypes.AnchorPanelRoundState{first}
			case "challenge":
				for index, member := range first.Members {
					c := commit(2, member, drawnAt+1)
					input.Commits = append(input.Commits, c)
					input.ResultReceipts = append(input.ResultReceipts, result(c, uint32(index), drawnAt+2))
					first.Votes = append(first.Votes, vote(member, drawnAt+2))
				}
				first.Result, first.ClosedHeight = tasktypes.AnchorVerdictV1_ANCHOR_VERDICT_V1_PASS, drawnAt+2
				audit.ProvisionalVerdict, audit.ProvisionalHeight = first.Result, first.ClosedHeight
				audit.PublicationEndHeight = first.ClosedHeight + 50
				second := tasktypes.AnchorPanelRoundState{
					PanelRound: 3, Kind: tasktypes.AnchorPanelRoundKindV1_ANCHOR_PANEL_ROUND_KIND_V1_REAUDIT,
					OpenHeight: drawnAt + 5, AssignmentHeight: drawnAt + 8, VoteDeadlineHeight: drawnAt + 28,
					Members: members(0x71), SelectedVerifiersHash: repeatByte(0x72), PanelFee: "25",
				}
				audit.PanelRound = 3
				audit.ReauditOpener = sdk.AccAddress(bytes.Repeat([]byte{0xd1}, 20)).String()
				audit.ReauditFee = "75"
				input.Commits = append(input.Commits, commit(3, second.Members[0], drawnAt+9))
				audit.PanelRounds = []tasktypes.AnchorPanelRoundState{first, second}
			}
			// Genesis lists both tables in key order.
			sort.Slice(input.Commits, func(a, b int) bool { return bytes.Compare(input.Commits[a].CommitKey, input.Commits[b].CommitKey) < 0 })
			sort.Slice(input.ResultReceipts, func(a, b int) bool {
				return bytes.Compare(input.ResultReceipts[a].CommitKey, input.ResultReceipts[b].CommitKey) < 0
			})
			require.NoError(t, input.Validate())
			require.NoError(t, f.keeper.InitGenesis(f.ctx, *input))

			taskKey := tasktypes.NewTaskKey(taskID)
			due, err := f.keeper.AnchorPanelDueHeight.Get(f.ctx, taskKey)
			require.NoError(t, err, "the import puts the audit back on the panel queue")
			queued, err := f.keeper.AnchorPanelDueIndex.Has(f.ctx, tasktypes.NewDeadlineIndexKey(due, taskKey))
			require.NoError(t, err)
			require.True(t, queued)

			exported, err := f.keeper.ExportGenesis(f.ctx)
			require.NoError(t, err)
			require.True(t, proto.Equal(input, exported), "the panel queue is derived state and is not exported")
			require.NoError(t, exported.Validate())
			restarted := initFixture(t)
			require.NoError(t, restarted.keeper.InitGenesis(restarted.ctx, *exported))
			again, err := restarted.keeper.ExportGenesis(restarted.ctx)
			require.NoError(t, err)
			require.True(t, proto.Equal(exported, again))
		})
	}
}
