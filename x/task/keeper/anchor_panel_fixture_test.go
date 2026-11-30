package keeper

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	hubtypes "github.com/TrueOpen/node/x/hub/types"
	shared "github.com/TrueOpen/node/x/shared/types"
	"github.com/TrueOpen/node/x/task/types"
)

// panelHubState is the mutable Hub view of the panel tests.
type panelHubState struct {
	// slots maps a candidate-pool slot to its operator.
	slots map[uint32]string
	// notAudit, stale, lowBond, waiting, tombstoned switch one eligibility leg
	// off for an operator.
	notAudit, stale, lowBond, waiting, tombstoned map[string]bool
	// score overrides an operator's performance score (ppm).
	score map[string]uint64
	// duties counts pending stage duties per operator.
	duties map[string]int
	// beaconRefs counts beacon references per height.
	beaconRefs map[uint64]int
	// noBeacon withholds the beacon of a height.
	noBeacon   map[int64]bool
	separation bool
	badSig     map[string]bool
	// paused holds the dispatch pause reasons per operator.
	paused map[string]uint32
	// verifierFaults records the Verifier-duty faults applied through the
	// Hub's task role fault entry, in order.
	verifierFaults []hubtypes.TaskRoleFaultFact
	// reservations is the Verifier liability per operator; reserveRequests
	// records what was asked; noReserve makes the Hub refuse an operator's
	// reservation; required is the liability a bond snapshot reports.
	reservations    map[string]hubtypes.LiabilityStatus
	reserveRequests []hubtypes.FrozenFactLiabilityRequest
	noReserve       map[string]bool
	required        uint64
	// faultRefused makes the Hub refuse an operator's Verifier-duty fault.
	faultRefused map[string]bool
	// effects records the round effects applied through the Hub's
	// round-effect entry, in order; ledger, when set, moves their money.
	effects []hubtypes.RoundEconomicEffectApplyRequest
	ledger  *challengeLedger
}

// panelHubStub adds a populated candidate pool and audit-capable operators to
// the anchor-only Hub view.
type panelHubStub struct {
	anchorOnlyHubStub
	state *panelHubState
}

func (s panelHubStub) GetBeaconForDomain(ctx sdk.Context, domain string, height int64) (hubtypes.BeaconSnapshot, bool) {
	if s.state.noBeacon[height] {
		return hubtypes.BeaconSnapshot{}, false
	}
	return s.anchorOnlyHubStub.GetBeaconForDomain(ctx, domain, height)
}

func (s panelHubStub) AcquireBeaconConsumerRef(_ context.Context, height uint64, _ hubtypes.BeaconConsumerKind, _ string) error {
	s.state.beaconRefs[height]++
	return nil
}

func (s panelHubStub) ReleaseBeaconConsumerRef(_ context.Context, height uint64, _ hubtypes.BeaconConsumerKind, _ string) error {
	s.state.beaconRefs[height]--
	return nil
}

func (s panelHubStub) SetWorkerDispatchPause(_ context.Context, operator string, reason uint32, paused bool) (uint32, bool, error) {
	before := s.state.paused[operator]
	after := before &^ reason
	if paused {
		after = before | reason
	}
	s.state.paused[operator] = after
	return after, after != before, nil
}

// SettleWorkerQuota accepts the quota release of a settled task: the panel
// tests run with a settlement period and no quota.
func (panelHubStub) SettleWorkerQuota(context.Context, string, uint64, uint64, uint64, uint64) error {
	return nil
}

func (s panelHubStub) ReserveTaskLiabilityFromFrozenFact(_ context.Context, request hubtypes.FrozenFactLiabilityRequest) (hubtypes.TaskLiabilityReservationState, error) {
	if s.state.noReserve[request.OperatorAddress] || request.RequiredTaskLiability == 0 || request.Duty != shared.DutyVerifier {
		return hubtypes.TaskLiabilityReservationState{}, context.Canceled
	}
	s.state.reserveRequests = append(s.state.reserveRequests, request)
	s.state.reservations[request.OperatorAddress] = hubtypes.TaskLiabilityStatusReserved
	return hubtypes.TaskLiabilityReservationState{
		TaskId: request.TaskID, OperatorAddress: request.OperatorAddress, Duty: request.Duty,
		ReservedAmount: request.RequiredTaskLiability, Status: hubtypes.TaskLiabilityStatusReserved,
	}, nil
}

func (s panelHubStub) GetTaskLiabilityReservation(_ context.Context, taskID []byte, duty shared.Duty, operator string) (hubtypes.TaskLiabilityReservationSnapshot, error) {
	status, ok := s.state.reservations[operator]
	if !ok || duty != shared.DutyVerifier {
		return hubtypes.TaskLiabilityReservationSnapshot{}, context.Canceled
	}
	return hubtypes.TaskLiabilityReservationSnapshot{
		TaskID: taskID, OperatorAddress: operator, Duty: duty, ReservedAmount: s.state.required, Status: status,
	}, nil
}

func (s panelHubStub) ReleaseTaskLiability(_ context.Context, _ []byte, _ shared.Duty, operator string, _ uint64) error {
	if s.state.reservations[operator] == hubtypes.TaskLiabilityStatusReserved {
		s.state.reservations[operator] = hubtypes.TaskLiabilityStatusReleased
	}
	return nil
}

func (s panelHubStub) ReleaseTaskLiabilities(context.Context, string, string, uint64) error {
	for operator, status := range s.state.reservations {
		if status == hubtypes.TaskLiabilityStatusReserved {
			s.state.reservations[operator] = hubtypes.TaskLiabilityStatusReleased
		}
	}
	return nil
}

// ApplyTaskRoleFault keeps the Verifier-duty faults apart from the Worker's and
// closes the faulted reservation, as the Hub does.
func (s panelHubStub) ApplyTaskRoleFault(ctx context.Context, fact hubtypes.TaskRoleFaultFact) (hubtypes.RoleFaultState, error) {
	if fact.Duty != shared.DutyVerifier {
		return s.anchorOnlyHubStub.ApplyTaskRoleFault(ctx, fact)
	}
	for _, recorded := range s.state.verifierFaults {
		if recorded.OperatorAddress == fact.OperatorAddress && recorded.FaultType == fact.FaultType {
			// The same fault again: the Hub returns the recorded one.
			return stubAppliedRoleFault(fact), nil
		}
	}
	if s.state.faultRefused[fact.OperatorAddress] || s.state.reservations[fact.OperatorAddress] != hubtypes.TaskLiabilityStatusReserved {
		return hubtypes.RoleFaultState{}, context.Canceled
	}
	s.state.reservations[fact.OperatorAddress] = hubtypes.TaskLiabilityStatusSlashed
	s.state.verifierFaults = append(s.state.verifierFaults, fact)
	return stubAppliedRoleFault(fact), nil
}

func (s panelHubStub) AcquirePendingStageDuty(_ context.Context, operator string) error {
	s.state.duties[operator]++
	return nil
}

func (s panelHubStub) ReleasePendingStageDuty(_ context.Context, operator string) error {
	s.state.duties[operator]--
	return nil
}

func (s panelHubStub) GetCandidatePoolLayout(context.Context, []byte) (uint32, uint32, uint32, bool) {
	return s.pool.SlotCapacity, uint32(len(s.poolBitmap)), 1, true
}

func (s panelHubStub) ResolveCandidatePoolMember(_ context.Context, _ []byte, slot uint32) (hubtypes.CandidatePoolMemberState, hubtypes.CandidateSlotBindingState, error) {
	operator, ok := s.state.slots[slot]
	if !ok {
		return hubtypes.CandidatePoolMemberState{}, hubtypes.CandidateSlotBindingState{}, context.Canceled
	}
	binding := bytes.Repeat([]byte{byte(0x80 + slot)}, types.Hash32Len)
	return hubtypes.CandidatePoolMemberState{Slot: slot, SlotVersion: 1, OperatorAddress: operator, BindingHash: binding},
		hubtypes.CandidateSlotBindingState{Slot: slot, SlotVersion: 1, OperatorAddress: operator, BindingHash: binding}, nil
}

func (panelHubStub) GetModelStatus(sdk.Context, []byte) hubtypes.ModelStatus {
	return hubtypes.ModelStatusActive
}
func (panelHubStub) IsProfileFrozen(sdk.Context, []byte, uint32) bool { return false }
func (s panelHubStub) GetNodeTombstone(_ sdk.Context, address sdk.AccAddress) bool {
	return s.state.tombstoned[address.String()]
}
func (panelHubStub) GetNodeJailStatus(sdk.Context, sdk.AccAddress, string) hubtypes.JailStatus {
	return hubtypes.JailStatusNone
}

func (s panelHubStub) GetModelCapability(_ sdk.Context, address sdk.AccAddress, modelID []byte) (hubtypes.ModelCapabilitySnapshot, bool) {
	operator := address.String()
	snapshot := hubtypes.ModelCapabilitySnapshot{
		OperatorAddress: operator, ModelID: modelID, CapabilityVersion: 1, AuditCapability: !s.state.notAudit[operator],
		// An operator that is not audit capable is a plain Verifier.
		VerificationCapability: s.state.notAudit[operator],
	}
	if s.state.waiting[operator] {
		snapshot.AuditEffectiveFromEpoch = 1 << 40
	}
	return snapshot, true
}

func (s panelHubStub) GetModelSupport(_ sdk.Context, address sdk.AccAddress, modelID []byte) (hubtypes.ModelSupportSnapshot, bool) {
	operator := address.String()
	fresh := uint64(1 << 40)
	if s.state.stale[operator] {
		fresh = 0
	}
	return hubtypes.ModelSupportSnapshot{
		OperatorAddress: operator, ModelID: modelID, DeclaredSupport: true, SupportFreshUntilEpoch: fresh, SupportVersion: 1,
	}, true
}

func (s panelHubStub) GetServiceBond(_ sdk.Context, address sdk.AccAddress, _ uint64) (hubtypes.ServiceBondSnapshot, bool) {
	bond := uint64(1_000_000)
	if s.state.lowBond[address.String()] {
		bond = 0
	}
	return hubtypes.ServiceBondSnapshot{
		OperatorAddress: address.String(), Status: hubtypes.ServiceBondStatusActive,
		ActiveBond: bond, EffectiveActiveBond: bond, AvailableBond: bond, BondVersion: 1,
		RequiredTaskLiability: s.state.required,
	}, true
}

func (s panelHubStub) GetRoleScoringSnapshot(_ sdk.Context, address sdk.AccAddress, _ string) (hubtypes.RoleScoringSnapshot, error) {
	score := uint64(hubtypes.PerformanceScoreDefaultPpm)
	if override, ok := s.state.score[address.String()]; ok {
		score = override
	}
	return hubtypes.RoleScoringSnapshot{PerformanceScorePpm: score, PerformanceVersion: hubtypes.PerformanceScoreMethodVersionV1}, nil
}

func (panelHubStub) GetCortexNode(_ sdk.Context, address sdk.AccAddress) (hubtypes.CortexNodeSnapshot, bool) {
	return hubtypes.CortexNodeSnapshot{
		OperatorAddress: address.String(), ServiceAuthorizationNonce: 7, ServiceKeyStatus: hubtypes.ServiceKeyStatusActive,
	}, true
}

func (s panelHubStub) VerifyCurrentCortexServiceDigest(_ context.Context, operator string, _, _ []byte, _ uint64) error {
	if s.state.badSig[operator] {
		return context.Canceled
	}
	return nil
}

func (s panelHubStub) GetHubParams(ctx sdk.Context) hubtypes.HubParamsSnapshot {
	params := s.anchorOnlyHubStub.GetHubParams(ctx)
	params.MinValidatorSeparation = s.state.separation
	return params
}

// ApplyRoundEconomicEffect does the Hub's pool arithmetic: a service slash
// credits the pool, the opener's recovery and the treasury residual debit it.
func (s panelHubStub) ApplyRoundEconomicEffect(_ context.Context, req hubtypes.RoundEconomicEffectApplyRequest) (hubtypes.RoundEconomicEffectApplyReceipt, error) {
	requested, _ := shared.ParseAmount(req.Effect.RequestedAmount)
	pool, _ := shared.ParseAmount(req.EffectPoolBalance)
	if req.VerifyRound != types.ChallengeVerifyRoundV1 || len(req.RoundID) != types.Hash32Len {
		return hubtypes.RoundEconomicEffectApplyReceipt{}, context.Canceled
	}
	applied := requested
	switch req.Effect.EffectKind {
	case shared.RoundEconomicEffectKindV1_ROUND_ECONOMIC_EFFECT_KIND_V1_SERVICE_SLASH:
		// The Hub refuses a slash effect with index 0.
		if req.Effect.EffectIndex == 0 || len(req.EvidenceDigest) != types.Hash32Len || s.state.faultRefused[req.Effect.GetSourceAddress()] {
			return hubtypes.RoundEconomicEffectApplyReceipt{}, context.Canceled
		}
		if s.state.reservations[req.Effect.GetSourceAddress()] != hubtypes.TaskLiabilityStatusReserved {
			return hubtypes.RoundEconomicEffectApplyReceipt{}, context.Canceled
		}
		// The Hub records the round-divergence fault before it slashes.
		s.state.reservations[req.Effect.GetSourceAddress()] = hubtypes.TaskLiabilityStatusSlashed
		s.state.verifierFaults = append(s.state.verifierFaults, hubtypes.TaskRoleFaultFact{
			TaskID: req.TaskID, OperatorAddress: req.Effect.GetSourceAddress(), Duty: req.Duty,
			FaultType: hubtypes.FaultTypeRoundDivergence, EvidenceDigest: req.EvidenceDigest, Height: req.Height,
		})
		pool += applied
		s.state.ledger.move("bond/"+req.Effect.GetSourceAddress(), shared.TaskChallengeEffectModuleName, applied)
	case shared.RoundEconomicEffectKindV1_ROUND_ECONOMIC_EFFECT_KIND_V1_OPENER_COST_RECOVERY:
		applied = min(requested, pool)
		pool -= applied
		s.state.ledger.move(shared.TaskChallengeEffectModuleName, req.Effect.GetDestinationAddress(), applied)
	case shared.RoundEconomicEffectKindV1_ROUND_ECONOMIC_EFFECT_KIND_V1_TREASURY_RESIDUAL:
		applied = min(requested, pool)
		pool -= applied
		s.state.ledger.move(shared.TaskChallengeEffectModuleName, hubtypes.TreasuryModuleName, applied)
	default:
		return hubtypes.RoundEconomicEffectApplyReceipt{}, context.Canceled
	}
	s.state.effects = append(s.state.effects, req)
	return hubtypes.RoundEconomicEffectApplyReceipt{
		EffectIndex: req.Effect.EffectIndex, EffectKind: req.Effect.EffectKind,
		RequestedAmount: req.Effect.RequestedAmount, AppliedAmount: shared.NewAmount(applied),
		UnfilledAmount: shared.NewAmount(requested - applied), EffectPoolBalance: shared.NewAmount(pool),
	}, nil
}

type anchorPanelFixture struct {
	*anchorOnlyFixture
	hubState   *panelHubState
	candidates []string // audit-capable operators, by ascending slot
	audit      types.AnchorAuditState
}

const (
	panelVoteWindow  = uint64(20)
	panelPublication = uint64(50)
)

// newAnchorPanelFixture stages an anchor-only task under the panel audit mode
// with `candidates` audit-capable operators in the task's candidate pool next
// to the Worker, and takes it to the recorded proof: the first panel round is
// open.
func newAnchorPanelFixture(t *testing.T, bond uint64, candidates int) *anchorPanelFixture {
	t.Helper()
	f := newAnchorPanelFixtureBeforeProof(t, bond, candidates)
	f.openAndProveSampled(t, f.audit)
	f.reload(t)
	return f
}

func newAnchorPanelFixtureBeforeProof(t *testing.T, bond uint64, candidates int) *anchorPanelFixture {
	t.Helper()
	return newTunedAnchorPanelFixture(t, bond, candidates, func(*types.TaskParamsV1) {})
}

// newTunedAnchorPanelFixture is newAnchorPanelFixtureBeforeProof with the
// task's parameters adjusted by tune before the task freezes them.
func newTunedAnchorPanelFixture(t *testing.T, bond uint64, candidates int, tune func(*types.TaskParamsV1), prepare ...func(*anchorOnlyFixture)) *anchorPanelFixture {
	t.Helper()
	return newAnchorPanelFixtureWithSchema(t, bond, candidates, shared.WorkerAnchorCommitmentSchemaVersionV1, tune, prepare...)
}

// newAnchorPanelFixtureWithSchema is newTunedAnchorPanelFixture with the
// commitment schema version of the Profile's anchor requirement chosen by the
// caller: version 2 is sampled in two steps.
func newAnchorPanelFixtureWithSchema(t *testing.T, bond uint64, candidates int, schemaVersion uint32, tune func(*types.TaskParamsV1), prepare ...func(*anchorOnlyFixture)) *anchorPanelFixture {
	t.Helper()
	base := newAnchorOnlyFixtureWithSchema(t, bond, true, schemaVersion)
	state := &panelHubState{
		slots: map[uint32]string{0: base.worker}, notAudit: map[string]bool{}, stale: map[string]bool{}, lowBond: map[string]bool{},
		waiting: map[string]bool{}, tombstoned: map[string]bool{}, score: map[string]uint64{}, duties: map[string]int{},
		beaconRefs: map[uint64]int{}, noBeacon: map[int64]bool{}, badSig: map[string]bool{}, paused: map[string]uint32{},
		reservations: map[string]hubtypes.LiabilityStatus{}, noReserve: map[string]bool{}, required: 10_000,
	}
	f := &anchorPanelFixture{anchorOnlyFixture: base, hubState: state}
	base.hub.pool.SlotCapacity = 16
	base.hub.poolBitmap = make([]byte, 2)
	base.hub.poolBitmap[0] |= 1
	for i := 0; i < candidates; i++ {
		slot := uint32(i + 1)
		operator := sdk.AccAddress(bytes.Repeat([]byte{byte(0x40 + i)}, 20)).String()
		state.slots[slot] = operator
		f.candidates = append(f.candidates, operator)
		base.hub.poolBitmap[slot/8] |= 1 << (slot % 8)
	}
	base.hub.pool.ActiveCount = uint32(candidates + 1)
	base.keeper.hubKeeper = panelHubStub{anchorOnlyHubStub: base.keeper.hubKeeper.(anchorOnlyHubStub), state: state}
	base.server = msgServer{k: base.keeper}

	base.params.Verification.AnchorAuditMode = types.AnchorAuditModePanel
	base.params.Verification.AnchorPanelSize = 3
	base.params.Verification.AnchorPanelThreshold = 2
	base.params.Verification.AnchorPanelVoteWindowBlocks = panelVoteWindow
	base.params.Verification.AnchorPublicationWindowBlocks = panelPublication
	tune(&base.params)
	require.NoError(t, base.params.Validate())
	require.NoError(t, base.keeper.Params.Set(base.ctx, base.params))
	// What a test needs in place before the Worker's receipt is accepted.
	for _, step := range prepare {
		step(base)
	}

	base.submitReceipt(t)
	f.audit = base.sampleRound(t)
	// The task's own verification round holds beacon references of its own
	// until cleanup; only the panel's are counted from here.
	for height := range state.beaconRefs {
		delete(state.beaconRefs, height)
	}
	require.True(t, f.audit.Selected)
	require.Equal(t, types.AnchorAuditModePanel, f.audit.AuditMode)
	return f
}

func (f *anchorPanelFixture) reload(t *testing.T) types.AnchorAuditState {
	t.Helper()
	audit, err := f.keeper.AnchorAudit.Get(f.ctx, f.taskKey)
	require.NoError(t, err)
	f.audit = audit
	return audit
}

func (f *anchorPanelFixture) round(t *testing.T) types.AnchorPanelRoundState {
	t.Helper()
	audit := f.reload(t)
	require.NotEmpty(t, audit.PanelRounds)
	return audit.PanelRounds[len(audit.PanelRounds)-1]
}

// sweep runs the panel queue at height and returns how many audits it visited.
func (f *anchorPanelFixture) sweep(t *testing.T, height uint64) uint64 {
	t.Helper()
	visited, err := f.keeper.processAnchorPanelDue(f.at(int64(height)), height, 10)
	require.NoError(t, err)
	return visited
}

func (f *anchorPanelFixture) selection(t *testing.T) anchorPanelSelection {
	t.Helper()
	selection, found, err := f.keeper.loadAnchorPanelSelection(f.ctx, f.taskKey)
	require.NoError(t, err)
	require.True(t, found, "the open round must have a working selection row")
	return selection
}

func (f *anchorPanelFixture) dueHeight(t *testing.T) uint64 {
	t.Helper()
	height, err := f.keeper.AnchorPanelDueHeight.Get(f.ctx, f.taskKey)
	require.NoError(t, err)
	return height
}

// handraises builds the signed hand-raises of the given window members.
func (f *anchorPanelFixture) handraises(t *testing.T, selection anchorPanelSelection, operators ...string) []types.VerifierHandraiseV1 {
	t.Helper()
	receipt, err := f.keeper.ReadInferReceipt(f.ctx, f.taskKey)
	require.NoError(t, err)
	core, err := f.keeper.TaskCore.Get(f.ctx, f.taskKey)
	require.NoError(t, err)
	wanted := map[string]bool{}
	for _, operator := range operators {
		wanted[operator] = true
	}
	var out []types.VerifierHandraiseV1
	members := append([]types.VerifierCandidateWindowMemberState(nil), selection.Members...)
	for slot := uint32(0); slot < 16; slot++ {
		for _, member := range members {
			if member.Slot != slot || (len(operators) != 0 && !wanted[member.OperatorAddress]) {
				continue
			}
			out = append(out, types.VerifierHandraiseV1{
				SchemaVersion: types.VerifierHandraiseSchemaVersionV1, ChainId: sdkChainID(f.ctx), TaskId: f.taskID,
				VerifyRound: selection.PanelRound, InferReceiptHash: receipt.InferReceiptHash, OutputHash: receipt.OutputHash,
				ModelId: core.ModelId, ProfileVersion: core.ProfileVersion,
				Member: types.CandidateMemberRefV1{
					CandidatePoolSnapshotId: selection.Window.CandidatePoolSnapshotId, Slot: member.Slot,
					SlotVersion: member.SlotVersion, OperatorAddress: member.OperatorAddress,
				},
				Duty: shared.Duty_DUTY_VERIFIER, ServiceAuthorizationNonce: f.hub.nonce,
				ExpiryHeight: selection.Window.HandraiseCloseHeight, ServiceSignature: make([]byte, 64),
			})
		}
	}
	return out
}

// assign takes the open round from its opening to its drawn panel: the window
// is materialized, every window member raises its hand through a Builder, and
// the panel is drawn. It returns the round with its members.
func (f *anchorPanelFixture) assign(t *testing.T) types.AnchorPanelRoundState {
	t.Helper()
	selection := f.selection(t)
	require.Equal(t, uint64(1), f.sweep(t, selection.Window.WindowRandomnessHeight))
	selection = f.selection(t)
	require.Equal(t, types.VerifierCandidateWindowStatusV1_VERIFIER_CANDIDATE_WINDOW_STATUS_V1_READY, selection.Window.Status)
	_, err := f.server.SubmitVerifierHandraises(f.at(int64(selection.Window.HandraiseCloseHeight)), &types.MsgSubmitVerifierHandraises{
		TaskId: f.taskID, Handraises: f.handraises(t, selection), SubmitterAddress: f.builders[0],
	})
	require.NoError(t, err)
	require.Equal(t, uint64(1), f.sweep(t, selection.Window.SelectionRandomnessHeight))
	round := f.round(t)
	require.Len(t, round.Members, 3)
	require.Equal(t, selection.Window.SelectionRandomnessHeight, round.AssignmentHeight)
	require.Equal(t, round.AssignmentHeight+panelVoteWindow, round.VoteDeadlineHeight)
	return round
}

func (f *anchorPanelFixture) voteMsg(round types.AnchorPanelRoundState, member string, verdict types.AnchorVerdictV1) *types.MsgSubmitAnchorPanelVote {
	msg := &types.MsgSubmitAnchorPanelVote{
		TaskId: f.taskID, PanelRound: round.PanelRound, OpeningHash: f.audit.OpeningHash, ProofHash: f.audit.WorkerProofHash,
		Verdict: verdict, VerifierOperatorAddress: member, SubmitterAddress: member,
	}
	if verdict != types.AnchorVerdictV1_ANCHOR_VERDICT_V1_UNAVAILABLE {
		for i, position := range f.audit.Positions {
			positionVerdict := types.AnchorVerdictV1_ANCHOR_VERDICT_V1_PASS
			if verdict == types.AnchorVerdictV1_ANCHOR_VERDICT_V1_REJECT && i == 0 {
				positionVerdict = types.AnchorVerdictV1_ANCHOR_VERDICT_V1_REJECT
			}
			msg.Verdicts = append(msg.Verdicts, types.AnchorPositionVerdictV1{Position: position, Verdict: positionVerdict})
		}
	}
	return msg
}

// panelVoteOutcome is what casting verdicts left of the round.
type panelVoteOutcome struct {
	RoundResult types.AnchorVerdictV1
	RoundClosed bool
	// Height is the height the verdicts were revealed at.
	Height uint64
}

// commitDeadline is the last height a member of round may commit at.
func (f *anchorPanelFixture) commitDeadline(t *testing.T, round types.AnchorPanelRoundState) uint64 {
	t.Helper()
	params, err := f.keeper.ParamsForTask(f.ctx, types.NewTaskKey(f.taskID))
	require.NoError(t, err)
	return round.VoteDeadlineHeight - anchorPanelRevealWindow(params)
}

// panelSalt is the salt a member commits with in round.
func panelSalt(round types.AnchorPanelRoundState, member string) []byte {
	salt := sha256.Sum256([]byte(fmt.Sprintf("salt/%d/%s", round.PanelRound, member)))
	return salt[:]
}

// resultMsg is the receipt with which member reveals the verdict voteMsg
// describes.
func (f *anchorPanelFixture) resultMsg(t *testing.T, round types.AnchorPanelRoundState, member string, verdict types.AnchorVerdictV1) types.ResultReceiptV3 {
	t.Helper()
	vote := f.voteMsg(round, member, verdict)
	proofVerdict := types.ProofVerdictResultV1{
		OpeningHash: vote.OpeningHash, ProofHash: vote.ProofHash, Verdict: verdict, Verdicts: vote.Verdicts,
	}
	root, err := types.ProofVerdictResultDigest(sdkChainID(f.ctx), f.taskID, round.PanelRound, member, proofVerdict)
	require.NoError(t, err)
	assignment, err := f.keeper.ReadTaskAssignment(f.ctx, types.NewTaskKey(f.taskID))
	require.NoError(t, err)
	zero := make([]byte, types.Hash32Len)
	return types.ResultReceiptV3{
		SchemaVersion: types.ResultReceiptSchemaVersionV3, ChainId: sdkChainID(f.ctx), TaskId: f.taskID,
		VerifyRound: round.PanelRound, VerifierOperatorAddress: member, ServiceAuthorizationNonce: 7,
		GenerationParamsDigest: assignment.GenerationParamsDigest, MetricRoot: zero, AggregateProofHash: zero,
		VerifierEvidenceBundleHash: zero, VerifierEvidenceKeyCommitment: zero,
		Salt: panelSalt(round, member), ExpiryHeight: 1 << 40, ServiceSignature: bytes.Repeat([]byte{7}, 64),
		VerifierValueRoot: root[:], ProofVerdict: &proofVerdict,
	}
}

// commitMsg is the commit that resultMsg opens.
func (f *anchorPanelFixture) commitMsg(t *testing.T, round types.AnchorPanelRoundState, member string, verdict types.AnchorVerdictV1) types.VerifyCommitV1 {
	t.Helper()
	receipt := f.resultMsg(t, round, member, verdict)
	core, err := f.keeper.TaskCore.Get(f.ctx, types.NewTaskKey(f.taskID))
	require.NoError(t, err)
	hash, err := types.ResultCommitmentHash(sdkChainID(f.ctx), f.taskID, core.AcceptedTaskHash, round.PanelRound, member,
		receipt.VerifierValueRoot, receipt.Salt)
	require.NoError(t, err)
	return types.VerifyCommitV1{
		SchemaVersion: 1, ChainId: sdkChainID(f.ctx), TaskId: f.taskID, VerifyRound: round.PanelRound,
		VerifierOperatorAddress: member, ServiceAuthorizationNonce: 7, CommitHash: hash[:], ExpiryHeight: 1 << 40,
		ServiceSignature: bytes.Repeat([]byte{9}, 64),
	}
}

// commit sends member's commit of verdict at height.
func (f *anchorPanelFixture) commit(t *testing.T, round types.AnchorPanelRoundState, member string, verdict types.AnchorVerdictV1, height uint64) error {
	t.Helper()
	_, err := f.server.SubmitVerifyCommit(f.at(int64(height)), &types.MsgSubmitVerifyCommit{
		Commit: f.commitMsg(t, round, member, verdict), SubmitterAddress: member,
	})
	return err
}

// reveal sends member's result revealing verdict at height.
func (f *anchorPanelFixture) reveal(t *testing.T, round types.AnchorPanelRoundState, member string, verdict types.AnchorVerdictV1, height uint64) error {
	t.Helper()
	_, err := f.server.SubmitVerifyResult(f.at(int64(height)), &types.MsgSubmitVerifyResult{
		Receipt: f.resultMsg(t, round, member, verdict), SubmitterAddress: member,
	})
	return err
}

// castVotes has the first len(verdicts) members commit their verdict at height
// and reveal it: at height when every member takes part (the reveal phase
// starts with the last commit), otherwise in the block after the commit
// deadline. The round closes with the last reveal.
func (f *anchorPanelFixture) castVotes(t *testing.T, round types.AnchorPanelRoundState, height uint64, verdicts ...types.AnchorVerdictV1) *panelVoteOutcome {
	t.Helper()
	for i, verdict := range verdicts {
		require.NoError(t, f.commit(t, round, round.Members[i], verdict, height))
	}
	revealAt := height
	if len(verdicts) < len(round.Members) {
		revealAt = f.commitDeadline(t, round) + 1
	}
	for i, verdict := range verdicts {
		require.NoError(t, f.reveal(t, round, round.Members[i], verdict, revealAt))
	}
	audit := f.reload(t)
	outcome := &panelVoteOutcome{Height: revealAt}
	for _, stored := range audit.PanelRounds {
		if stored.PanelRound == round.PanelRound {
			outcome.RoundResult, outcome.RoundClosed = stored.Result, stored.ClosedHeight != 0
		}
	}
	return outcome
}

// requireNoPanelWork asserts that nothing of the panel's working state is left.
func (f *anchorPanelFixture) requireNoPanelWork(t *testing.T) {
	t.Helper()
	audit := f.reload(t)
	has, err := f.keeper.anchorPanelHasWork(f.ctx, f.taskKey, audit)
	require.NoError(t, err)
	require.False(t, has, "a final audit keeps no panel working row or index")
	for operator, count := range f.hubState.duties {
		require.Zerof(t, count, "pending stage duty of %s must be released", operator)
	}
	for height, count := range f.hubState.beaconRefs {
		require.Zerof(t, count, "beacon reference at %d must be released", height)
	}
}

var (
	votePass        = types.AnchorVerdictV1_ANCHOR_VERDICT_V1_PASS
	voteReject      = types.AnchorVerdictV1_ANCHOR_VERDICT_V1_REJECT
	voteUnavailable = types.AnchorVerdictV1_ANCHOR_VERDICT_V1_UNAVAILABLE
	noVerdict       = types.AnchorVerdictV1_ANCHOR_VERDICT_V1_NO_VERDICT
)

// requireAuditedPaid asserts the settlement of a task that a panel judged and
// did not reject: the Worker is paid its own price in full and is not
// faulted. The verify share of such a task is the panel's, not the Worker's.
func (f *anchorPanelFixture) requireAuditedPaid(t *testing.T, settlement types.TaskSettlementState) {
	t.Helper()
	require.Equal(t, types.TaskVerdict_TASK_VERDICT_PASS, settlement.Verdict)
	gross := anchorOnlyGenerated * f.priceTokens / 1_000_000
	require.Equal(t, shared.NewAmount(gross), settlement.WorkerGross, "the Worker is paid its price, without the verify share")
	maintenance := gross * uint64(f.maintenance) / 10_000
	require.Equal(t, shared.NewAmount(gross-maintenance), settlement.WorkerNet)
	require.Empty(t, *f.faults, "an honest Worker is never faulted")
}

// requireUnverifiedRefunded asserts the settlement of a task whose panel
// audit reached no decision: the task fails without a fault, the Worker and
// the panel members are paid nothing, and the user gets its reservation back.
func (f *anchorPanelFixture) requireUnverifiedRefunded(t *testing.T, settlement types.TaskSettlementState) {
	t.Helper()
	require.Equal(t, types.TaskVerdict_TASK_VERDICT_NO_CONSENSUS, settlement.Verdict)
	require.Equal(t, types.TaskFailureClass_TASK_FAILURE_CLASS_INSUFFICIENT_VERIFIER, settlement.FailureClass)
	require.Equal(t, shared.NewAmount(0), settlement.WorkerGross)
	require.Equal(t, shared.NewAmount(0), settlement.WorkerNet)
	require.Zero(t, settlement.VerifierPayoutCount)
	require.Equal(t, shared.NewAmount(f.reserved), settlement.RefundAmount)
	require.Empty(t, *f.faults, "no decision is nobody's fault: the Worker is not penalised")
}
