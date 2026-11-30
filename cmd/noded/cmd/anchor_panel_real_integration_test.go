package cmd

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"testing"

	"cosmossdk.io/collections"
	"cosmossdk.io/log"
	sdkmath "cosmossdk.io/math"
	abci "github.com/cometbft/cometbft/abci/types"
	cryptoenc "github.com/cometbft/cometbft/crypto/encoding"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/stretchr/testify/require"

	nodeapp "github.com/TrueOpen/node/app"
	nodeante "github.com/TrueOpen/node/app/ante"
	hubtypes "github.com/TrueOpen/node/x/hub/types"
	shared "github.com/TrueOpen/node/x/shared/types"
	taskkeeper "github.com/TrueOpen/node/x/task/keeper"
	tasktypes "github.com/TrueOpen/node/x/task/types"
)

const (
	realPanelChainID = "panel-real-keepers"
	realDenom        = "uusdc"
)

type realOperator struct {
	address string
	priv    *secp256k1.PrivKey
}

func newRealOperator(index int) realOperator {
	secret := sha256.Sum256([]byte(fmt.Sprintf("panel-real-operator-%d", index)))
	priv := secp256k1.GenPrivKeyFromSecret(secret[:])
	return realOperator{address: sdk.AccAddress(hubtypes.ServicePubKeyAddress(priv.PubKey().(*secp256k1.PubKey))).String(), priv: priv}
}

type realPanelChain struct {
	t         *testing.T
	app       *nodeapp.App
	valHash   []byte
	height    int64
	operators []realOperator
	builders  []string
	modelID   []byte
	user      sdk.AccAddress
	proposer  []byte
	vrfKey    ed25519.PrivateKey
	// singleBuilder leaves the cross-module check out of requireSound: that
	// check expects exactly three Task Builders on every task with a receipt.
	singleBuilder bool
	// facts are the candidate facts frozen by the last accepted hand-raises.
	facts map[string]tasktypes.TaskCandidateFactState
}

func bootRealPanelChain(t *testing.T, operators int, builders ...int) *realPanelChain {
	t.Helper()
	database := dbm.NewMemDB()
	t.Cleanup(func() { _ = database.Close() })
	application := nodeapp.New(log.NewNopLogger(), database, nil, true,
		simtestutil.AppOptionsMap{flags.FlagHome: t.TempDir()}, baseapp.SetChainID(realPanelChainID))
	validatorSet, err := simtestutil.CreateRandomValidatorSet()
	require.NoError(t, err)
	userKey := secp256k1.GenPrivKey()
	userAccount := authtypes.NewBaseAccount(userKey.PubKey().Address().Bytes(), userKey.PubKey(), 0, 0)
	appState, err := simtestutil.GenesisStateWithValSet(application.AppCodec(), application.DefaultGenesis(), validatorSet,
		[]authtypes.GenesisAccount{userAccount}, banktypes.Balance{
			Address: userAccount.GetAddress().String(),
			Coins: sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, sdkmath.NewInt(100_000_000_000_000)),
				sdk.NewCoin("uusdc", sdkmath.NewInt(10_000_000_000))),
		})
	require.NoError(t, err)
	appStateJSON, err := json.Marshal(appState)
	require.NoError(t, err)
	genesisDocument, err := json.Marshal(map[string]any{"chain_id": realPanelChainID, "initial_height": "1", "app_state": json.RawMessage(appStateJSON)})
	require.NoError(t, err)

	seed, err := readGenesisSeed(filepath.Join("..", "..", "..", "config", "localnet_genesis_seed.json"))
	require.NoError(t, err)
	// The single validator proposes every block and signs its beacon with a
	// VRF key that the genesis registers for it.
	vrfPub, vrfPriv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	proposer := validatorSet.Validators[0].Address.Bytes()
	seed.VrfKeys = append(seed.VrfKeys, genesisSeedVrfKey{
		ParticipantType: shared.ParticipantType_PARTICIPANT_TYPE_VALIDATOR.String(),
		OperatorAddress: sdk.AccAddress(proposer).String(), VrfPubkey: hex.EncodeToString(vrfPub),
	})
	chain := &realPanelChain{t: t, app: application, valHash: validatorSet.Hash(), user: userAccount.GetAddress(), proposer: proposer, vrfKey: vrfPriv}
	template := seed.CortexNodes[0]
	seed.CortexNodes = nil
	for i := 0; i < operators; i++ {
		operator := newRealOperator(i)
		chain.operators = append(chain.operators, operator)
		node := template
		node.OperatorAddress, node.ServiceAddress = operator.address, operator.address
		node.ServicePubKey = hex.EncodeToString(operator.priv.PubKey().Bytes())
		seed.CortexNodes = append(seed.CortexNodes, node)
	}
	seed.Models[0].ProposerAddress = chain.operators[0].address
	if len(builders) == 1 {
		seed.Builders = seed.Builders[:builders[0]]
	}
	for _, builder := range seed.Builders {
		chain.builders = append(chain.builders, builder.Address)
	}
	seed.Models[0].Profile.PricingProfile.VerifyRatioBps = realVerifyRatio
	schema := &seed.Models[0].Profile.VerificationProfile.EvidenceSchema
	schema.RequiredInferEvidence = append(schema.RequiredInferEvidence, genesisSeedEvidenceRequirement{
		EvidenceKind: "WORKER_ANCHOR_OPENING", CommitmentSchemaVersion: 2, MaxEncodedSizeBytes: 16 << 20,
		RegistrationHash: "0x" + hex.EncodeToString(bytes.Repeat([]byte{0x5e}, 32)),
	})
	seededDocument, err := applyGenesisSeed(application.AppCodec(), genesisDocument, seed)
	require.NoError(t, err)
	var decoded struct {
		AppState json.RawMessage `json:"app_state"`
	}
	require.NoError(t, json.Unmarshal(seededDocument, &decoded))
	decoded.AppState = tuneRealPanelGenesis(t, application, decoded.AppState)
	_, err = application.InitChain(&abci.RequestInitChain{ChainId: realPanelChainID, ConsensusParams: simtestutil.DefaultConsensusParams, AppStateBytes: decoded.AppState})
	require.NoError(t, err)
	chain.modelID, err = genesisSeedModelID(realPanelChainID, seed.Models[0])
	require.NoError(t, err)
	chain.advance(6)
	return chain
}

// advance runs n full blocks through the application: PreBlock, BeginBlock,
// EndBlock of every module, then Commit.
func (c *realPanelChain) advance(n int) {
	c.t.Helper()
	for i := 0; i < n; i++ {
		c.block(c)
	}
}

// block runs one block. The proposer's beacon input is read from the committed
// state of source: the chain itself, or, for the first block after an import,
// the chain the state was exported from (the imported state is committed only
// with that block).
func (c *realPanelChain) block(source *realPanelChain) {
	c.t.Helper()
	{
		input, err := source.app.HubKeeper.BeaconVRFInputBytes(source.ctx(), uint64(c.height+1), c.proposer)
		require.NoError(c.t, err)
		proof, randomness, err := nodeante.Prove(c.vrfKey, input)
		require.NoError(c.t, err)
		sentinel, err := nodeapp.EncodeBeaconSentinel(&hubtypes.BeaconCarrier{
			Height: uint64(c.height + 1), RandomnessHex: hex.EncodeToString(randomness), ProofHex: hex.EncodeToString(proof),
			ProposerConsensusAddress: sdk.ConsAddress(c.proposer).String(), SourceTag: hubtypes.BeaconSourceProposerVRFV1,
			ProofCodec: nodeante.BeaconProofCodecECVRFEdwards25519SHA512ELL2V1,
		})
		require.NoError(c.t, err)
		c.height++
		hash := sha256.Sum256([]byte(fmt.Sprintf("block-%d", c.height)))
		_, err = c.app.FinalizeBlock(&abci.RequestFinalizeBlock{
			Height: c.height, Hash: hash[:], NextValidatorsHash: c.valHash, ProposerAddress: c.proposer, Txs: [][]byte{sentinel},
		})
		require.NoError(c.t, err)
		_, err = c.app.Commit()
		require.NoError(c.t, err)
	}
}

// ctx is a context of the block being built on top of the last commit; what a
// message handler writes through it is committed with the next block.
func (c *realPanelChain) ctx() sdk.Context {
	return c.app.NewUncachedContext(false, cmtproto.Header{ChainID: realPanelChainID, Height: c.height + 1})
}

// tuneRealPanelGenesis sets the task parameters the panel audit needs and
// gives every seeded Cortex node the audit capability. Both go through the
// modules' own genesis validation at InitChain.
func tuneRealPanelGenesis(t *testing.T, application *nodeapp.App, raw json.RawMessage) json.RawMessage {
	t.Helper()
	cdc := application.AppCodec()
	var state map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &state))

	var task tasktypes.GenesisState
	require.NoError(t, cdc.UnmarshalJSON(state[tasktypes.ModuleName], &task))
	v := &task.Params.Verification
	v.AnchorAuditMode = tasktypes.AnchorAuditModePanel
	v.AnchorPanelSize, v.AnchorPanelThreshold = 3, 2
	v.AnchorPanelVoteWindowBlocks = realVoteWindow
	v.AnchorPublicationWindowBlocks = realPublication
	v.AnchorLateWindowBlocks = realLateWindow
	v.BatchSettlementPeriodBlocks = realBatchPeriod
	v.AnchorTimeoutRollingWindowBlocks = 10_000
	v.AnchorTimeoutFreeCount = 2
	v.AnchorListWindowBlocks = 20
	v.AnchorPositionBeaconBlocks = 4
	v.AnchorOpenWindowBlocks = 20
	v.AnchorProofWindowBlocks = 30
	v.AnchorVerdictWindowBlocks = 30
	v.AnchorAuditMinRateBps = 10_000
	v.ResultRevealMissingSlashBps = realRevealMissingSlashBps
	task.Params.Fee.MaintenanceRateBps = realMaintenance
	c := &task.Params.Challenge
	c.ChallengeOpenBond = shared.NewAmount(realChallengeBond)
	c.ChallengeInconclusiveBondSlashBps = 2_500
	c.ChallengeFaultSlashBps = realChallengeSlashBps
	c.HandraiseWindowBlocks = 10
	// The candidate window takes every eligible operator, so a test can look
	// at any operator's frozen weight.
	task.Params.Weights.VerifierCandidateWindowMin = task.Params.Weights.VerifierCandidateWindowMax
	require.NoError(t, task.Params.Validate())
	state[tasktypes.ModuleName] = cdc.MustMarshalJSON(&task)

	var hub hubtypes.GenesisState
	require.NoError(t, cdc.UnmarshalJSON(state[hubtypes.ModuleName], &hub))
	require.NotEmpty(t, hub.ModelCapabilities)
	for i := range hub.ModelCapabilities {
		hub.ModelCapabilities[i].AuditCapability = true
	}
	state[hubtypes.ModuleName] = cdc.MustMarshalJSON(&hub)
	out, err := json.Marshal(state)
	require.NoError(t, err)
	return out
}

const (
	realVoteWindow            = uint64(20)
	realPublication           = uint64(30)
	realLateWindow            = uint64(60)
	realBatchPeriod           = uint64(100_000)
	realRevealMissingSlashBps = uint32(1_000)
	realChallengeBond         = uint64(50_000)
	realChallengeSlashBps     = uint32(500)
)

const (
	realPriceBid     = uint64(3_000_000_000) // 3,000 per generated token
	realMaxTokens    = uint64(20)
	realGenerated    = uint64(10)
	realPrompt       = uint64(5)
	realVerifyRatio  = uint32(2_500)
	realMaintenance  = uint32(500)
	realReserved     = uint64(80_000)
	realSessionFunds = uint64(1_000_000)
)

type realTask struct {
	id      []byte
	key     tasktypes.TaskKey
	worker  realOperator
	session []byte
}

// deliver runs fn on the state of the block being built and keeps its writes
// only if it succeeds, as a transaction would.
func (c *realPanelChain) deliver(fn func(ctx sdk.Context) error) error {
	ctx, write := c.ctx().CacheContext()
	if err := fn(ctx); err != nil {
		return err
	}
	write()
	return nil
}

func (c *realPanelChain) must(fn func(ctx sdk.Context) error) {
	c.t.Helper()
	require.NoError(c.t, c.deliver(fn))
}

func (c *realPanelChain) msgs() tasktypes.MsgServer {
	return taskkeeper.NewMsgServerImpl(c.app.TaskKeeper)
}

// openSession creates a funded session through the real handler.
func (c *realPanelChain) openSession() []byte {
	c.t.Helper()
	var id []byte
	c.must(func(ctx sdk.Context) error {
		response, err := c.msgs().CreateSession(ctx, &tasktypes.MsgCreateSession{
			SignerAddress: c.user.String(), InitialBuilder: c.builders[0], InitialDeposit: shared.NewAmount(realSessionFunds),
		})
		if err != nil {
			return err
		}
		id = response.SessionId
		return nil
	})
	return id
}

// seedDispatchedTask writes what the acceptance of a dispatch record leaves
// for a task of the seeded model won by worker: the Hub references and the
// Worker's liability reservation are taken through the Hub keeper, the task
// rows are written as applyDispatchRecord writes them. The dispatch record
// itself (order signature, Builder VRF proof, ticket) is not produced.
func (c *realPanelChain) seedDispatchedTask(session []byte, sequence uint64, worker realOperator) *realTask {
	c.t.Helper()
	t := c.t
	id := sha256.Sum256([]byte(fmt.Sprintf("panel-real-task-%x-%d", session, sequence)))
	task := &realTask{id: id[:], key: tasktypes.NewTaskKey(id[:]), worker: worker, session: session}
	c.must(func(ctx sdk.Context) error {
		height := uint64(ctx.BlockHeight())
		hub, tk := c.app.HubKeeper, c.app.TaskKeeper
		params, err := tk.Params.Get(ctx)
		require.NoError(t, err)
		profile, ok := hub.GetProfileState(ctx, c.modelID, 1)
		require.True(t, ok)
		pool, err := hub.CurrentCandidatePool.Get(ctx)
		require.NoError(t, err)
		slot, err := hub.ReadOperatorCandidateSlot(ctx, worker.address)
		require.NoError(t, err)
		workerAddr := sdk.MustAccAddressFromBech32(worker.address)
		workerMax := realMaxTokens * realPriceBid / 1_000_000
		verifyMax := workerMax * uint64(realVerifyRatio) / 10_000
		orderValue := workerMax + verifyMax
		bond, ok := hub.GetServiceBond(ctx, workerAddr, orderValue)
		require.True(t, ok)
		capability, ok := hub.GetModelCapability(ctx, workerAddr, c.modelID)
		require.True(t, ok)
		support, ok := hub.GetModelSupport(ctx, workerAddr, c.modelID)
		require.True(t, ok)

		created, err := hub.AcquireCandidatePoolTaskRef(ctx, task.id, pool.SnapshotId, height)
		require.NoError(t, err)
		require.True(t, created)
		_, err = hub.ReserveTaskLiabilityFromFrozenFact(ctx, hubtypes.FrozenFactLiabilityRequest{
			TaskID: task.id, CandidatePoolSnapshotID: pool.SnapshotId, OperatorAddress: worker.address, Duty: shared.DutyWorker,
			OrderValue: orderValue, Slot: slot.Slot, SlotVersion: slot.SlotVersion, RequiredTaskLiability: bond.RequiredTaskLiability,
			ActiveBondSnapshot: bond.EffectiveActiveBond, AvailableBondSnapshot: bond.AvailableBond, MinStakeSnapshot: profile.MinStake,
			BondVersionSnapshot: bond.BondVersion, CapabilityVersionSnapshot: capability.CapabilityVersion,
			SupportVersionSnapshot: support.SupportVersion, ModelID: c.modelID, ProfileVersion: 1, Height: height,
		})
		require.NoError(t, err)
		builderSet, err := hub.BuilderSet.Get(ctx, 1)
		require.NoError(t, err)
		created, err = hub.AcquireBuilderSetTaskRef(ctx, task.id, builderSet.BuilderSetId, builderSet.BuilderSetHash, height)
		require.NoError(t, err)
		require.True(t, created)
		require.NoError(t, hub.AcquireParameterBucketTaskRef(ctx, shared.BucketKind_BUCKET_KIND_TIMEOUT, hubtypes.DefaultParameterBucketKey, 1, height))
		require.NoError(t, tk.TaskBucketRef.Set(ctx,
			tasktypes.NewTaskBucketRefKey(task.key, int32(shared.BucketKind_BUCKET_KIND_TIMEOUT), hubtypes.DefaultParameterBucketKey),
			tasktypes.TaskBucketRefState{TaskId: task.id, BucketKind: shared.BucketKind_BUCKET_KIND_TIMEOUT,
				BucketKey: hubtypes.DefaultParameterBucketKey, Version: 1, AcquiredHeight: height}))

		bucket, err := hub.GetParameterBucketVersion(ctx, shared.BucketKind_BUCKET_KIND_TIMEOUT, hubtypes.DefaultParameterBucketKey, 1)
		require.NoError(t, err)
		inferTimeout := uint64(0)
		for _, entry := range bucket.TimeoutEntries.Entries {
			if realMaxTokens <= entry.UpperWorkUnitsInclusive {
				inferTimeout = entry.TimeoutBlocks
				break
			}
		}
		require.NotZero(t, inferTimeout)
		core := tasktypes.TaskCoreState{
			TaskId: task.id, SessionId: session, ModelId: c.modelID, ProfileVersion: 1, UserAddress: c.user.String(),
			OrderSequence: sequence, AcceptedTaskHash: realHash("task-hash", task.id), OrderValue: shared.NewAmount(orderValue),
			AcceptedInputHash: realHash("input", task.id), AcceptedOrderOpeningHash: realHash("order-opening", task.id),
			TaskType:                        shared.TaskType_TASK_TYPE_CHAT,
			EvidenceRetentionBlocksSnapshot: params.Evidence.MaxEvidenceRetentionBlocks,
			TaskPhase:                       tasktypes.TaskPhase_TASK_PHASE_INFER_PENDING, ReceiptStatus: tasktypes.ReceiptStatus_RECEIPT_STATUS_NONE,
			AssignmentStatus:                 tasktypes.AssignmentStatus_ASSIGNMENT_STATUS_WORKER_RECORDED,
			VerificationStatus:               tasktypes.VerificationStatus_VERIFICATION_STATUS_NONE,
			ObjectiveForgerySlashBpsSnapshot: hub.GetHubParams(ctx).ObjectiveForgerySlashBps,
			FinalityStatus:                   shared.TaskFinalityStatusV1_TASK_FINALITY_STATUS_V1_PENDING,
			SettlementStatus:                 tasktypes.SettlementStatus_SETTLEMENT_STATUS_NONE, CreatedHeight: height, UpdatedHeight: height,
		}
		require.NoError(t, tk.TaskCore.Set(ctx, task.key, core))
		require.NoError(t, tk.PinTaskParams(ctx, task.key))
		verification := profile.ExecutionSnapshot.VerificationProfile
		require.NoError(t, tk.WriteTaskAssignment(ctx, task.key, tasktypes.TaskAssignmentState{
			TaskId: task.id, WinnerWorker: worker.address, InferDeadlineHeight: height + inferTimeout, WinnerConfirmHeight: height,
			InferTimeoutBlocks: inferTimeout, WorkerInferTimeoutSlashBps: params.Verification.WorkerInferTimeoutSlashBps,
			CandidatePoolSnapshotId: pool.SnapshotId, CandidatePoolHash: pool.PoolHash,
			ProfileExecutionSnapshotHash: profile.ExecutionSnapshotHash, JudgmentFunctionVersion: verification.JudgmentFunctionVersion,
			EvidenceSchemaHash: verification.EvidenceSchemaHash, CanonicalEncodingVersion: verification.CanonicalEncodingVersion,
			GenerationParamsDigest: realHash("generation-params", task.id), MetricAggregateProofVersion: verification.MetricAggregateProofVersion,
			ChallengeOpenWindowBlocksSnapshot: profile.ChallengeOpenWindowBlocks, ResultRevealMissingSlashBps: params.Verification.ResultRevealMissingSlashBps,
			MinStakeSnapshot: shared.NewAmount(profile.MinStake), RecordHeight: height,
			DispatchRecordHash: realHash("dispatch-record", task.id), DispatchTicketHash: realHash("dispatch-ticket", task.id),
		}))
		// The Worker's batch of the period, as joinWorkerBatch writes it.
		period := height / realBatchPeriod
		batchKey := collections.Join(tasktypes.AddrKey(workerAddr), period)
		batch, err := tk.WorkerBatch.Get(ctx, batchKey)
		if err != nil {
			batch = tasktypes.WorkerBatchState{OperatorAddress: worker.address, Period: period, Status: tasktypes.WorkerBatchStatusV1_WORKER_BATCH_STATUS_V1_OPEN,
				WorkerDue: shared.NewAmount(0), ForfeitedAmount: shared.NewAmount(0)}
			require.NoError(t, tk.WorkerBatchCloseIndex.Set(ctx, collections.Join3((period+1)*realBatchPeriod, tasktypes.AddrKey(workerAddr), period)))
		}
		batch.TaskCount++
		batch.OpenTaskCount++
		require.NoError(t, tk.WorkerBatch.Set(ctx, batchKey, batch))
		require.NoError(t, tk.WorkerBatchTaskIndex.Set(ctx, collections.Join3(tasktypes.AddrKey(workerAddr), period, task.key)))
		require.NoError(t, tk.WorkerBatchTask.Set(ctx, task.key, tasktypes.WorkerBatchTaskState{
			OperatorAddress: worker.address, Period: period, TaskId: task.id, WorkerNet: shared.NewAmount(0)}))

		builders := append([]string(nil), c.builders...)
		membersHash, err := tasktypes.SelectedTaskBuildersHash(realPanelChainID, task.id, builderSet.BuilderSetId, builderSet.BuilderSetHash, builders)
		require.NoError(t, err)
		require.NoError(t, tk.StoreTaskBuilderSelection(ctx, task.key, tasktypes.TaskBuilderSelectionState{
			TaskId: task.id, BuilderSetId: builderSet.BuilderSetId, BuilderSetHash: builderSet.BuilderSetHash,
			SelectedTaskBuilders: builders, SelectedTaskBuilderCount: uint32(len(builders)), SelectedTaskBuildersHash: membersHash,
			BodyStatus: shared.StoredBodyStatus_STORED_BODY_STATUS_ACTIVE, CreatedHeight: height,
		}))
		// Each Task Builder's objective-evidence responsibility, as
		// acquireTaskBuilderEvidenceResponsibilities takes it.
		for _, builder := range builders {
			key, err := hub.GetCurrentServiceKey(ctx, shared.ParticipantTypeBuilder, builder)
			require.NoError(t, err)
			_, err = hub.AcquireBusObjectiveEvidenceResponsibility(ctx, shared.BusObjectiveEvidenceResponsibilityV1{
				SchemaVersion: 1, BuilderOperator: builder, SessionId: session, TaskId: task.id,
				ServiceAuthorizationNonce: key.AuthorizationNonce,
			})
			require.NoError(t, err)
		}
		require.NoError(t, tk.TaskBudget.Set(ctx, task.key, tasktypes.TaskBudgetState{
			TaskId: task.id, FeeRuleVersion: params.Fee.FeeRuleVersion,
			OriginalReservedAmount: shared.NewAmount(realReserved), ReservedAmount: shared.NewAmount(realReserved),
			TxFeeReserveRemaining: shared.NewAmount(realReserved - orderValue), GasReimbursedTotal: shared.NewAmount(0),
			BudgetStatus: tasktypes.TaskBudgetStatus_TASK_BUDGET_STATUS_RESERVED, PriceBid: shared.NewAmount(realPriceBid),
			WorkerMax: shared.NewAmount(workerMax), VerifyMax: shared.NewAmount(verifyMax),
			VerifyRatioBpsSnapshot: profile.PricingProfile.VerifyRatioBps, MaxOutputTokens: realMaxTokens,
			MaintenanceRateBpsSnapshot: params.Fee.MaintenanceRateBps, FeePolicyVersionSnapshot: params.Fee.FeePolicyVersion,
			MaxReimbursableFeePerGasSnapshot: tasktypes.FeePerGasRateV1{Numerator: params.Fee.MaxReimbursableFeePerGasNumerator, Denominator: params.Fee.MaxReimbursableFeePerGasDenominator},
			MaxReimbursementPerTxSnapshot:    params.Fee.MaxReimbursementPerTx, MaxReimbursementPerTaskSnapshot: params.Fee.MaxReimbursementPerTask,
		}))
		sessionKey := tasktypes.NewSessionStoreKey(session)
		require.NoError(t, tk.OrderSequence.Set(ctx, tasktypes.NewOrderSequenceStateKey(sessionKey, sequence), tasktypes.OrderSequenceState{
			SessionId: session, OrderSequence: sequence, Status: tasktypes.OrderSequenceStatus_ORDER_SEQUENCE_STATUS_CONSUMED,
			TaskId: task.id, ConsumedHeight: height,
		}))
		stream, err := tk.ReadStream(ctx, sessionKey)
		require.NoError(t, err)
		frozen, err := shared.ParseAmount(stream.FrozenTotal)
		require.NoError(t, err)
		stream.FrozenTotal = shared.NewAmount(frozen + realReserved)
		stream.NextExpectedSequence = sequence + 1
		stream.OpenPendingCount++
		stream.LastActiveHeight, stream.LastRecordHeight = height, height
		require.NoError(t, tk.WriteStream(ctx, sessionKey, stream))
		// The retained dispatch record, with the shape of a record whose one
		// attempt the winner accepted. Its Builder VRF proof is a placeholder:
		// the chain checks it at admission, which this seeding stands in for.
		workerRaw, builderRaw := []byte(workerAddr), []byte(sdk.MustAccAddressFromBech32(c.builders[0]))
		member := map[string]any{"candidate_pool_snapshot_id": pool.SnapshotId, "slot": slot.Slot, "slot_version": slot.SlotVersion, "operator_address": workerRaw}
		recordHash, ticketHash := realHash("dispatch-record", task.id), realHash("dispatch-ticket", task.id)
		require.NoError(t, setStoreRow(ctx, tk.DispatchRecord, task.key, map[string]any{
			"task_id": task.id, "dispatch_record_hash": recordHash, "dispatch_ticket_hash": ticketHash, "builder_address": builderRaw,
			"reference_height": height, "candidate_pool_snapshot_id": pool.SnapshotId, "vrf_epoch": 1, "earliest_submit_height": height,
			"vrf_output": realHash("vrf-output", task.id), "vrf_proof": make([]byte, 80), "randomness_scheme": 1,
			"rounds": []any{map[string]any{"dispatch_round": 0, "handraise_root_digest": realHash("handraise-root", task.id),
				"roster_hash": realHash("roster", task.id), "attempts": []any{map[string]any{
					"dispatch_ticket_hash": ticketHash, "rank": 0, "member": member, "outcome": 1, "reject_digest_or_zero32": make([]byte, 32)}}}},
			"winner_round": 0, "sticky_run_count": 1, "sticky_snapshot": map[string]any{}, "winner": member, "recorded_height": height,
			"accepted_entry_digest": realHash("entry", task.id), "claim_window_close_height": height,
			"service_authorization_nonce": 1, "bound_change_height": 1,
		}))
		require.NoError(t, tk.DispatchRecordByHash.Set(ctx, recordHash, task.id))
		require.NoError(t, tk.DispatchRecordPrune.Set(ctx, tasktypes.NewDeadlineIndexKey(height+params.Dispatch.DispatchRecordRetentionBlocks, task.key)))
		require.NoError(t, tk.InferDeadlineIndex.Set(ctx, tasktypes.NewDeadlineIndexKey(height+inferTimeout, task.key)))
		require.NoError(t, tk.AddWorkerActiveTaskIndex(ctx, worker.address, task.id))
		return nil
	})
	return task
}

// setStoreRow writes a row of a store whose value type is internal to its
// module, from the row's field names.
func setStoreRow[K, V any](ctx sdk.Context, table collections.Map[K, V], key K, fields map[string]any) error {
	raw, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	var value V
	if err := json.Unmarshal(raw, &value); err != nil {
		return err
	}
	return table.Set(ctx, key, value)
}

func realHash(label string, seed []byte) []byte {
	sum := sha256.Sum256(append([]byte(label), seed...))
	return sum[:]
}

func (c *realPanelChain) sign(operator realOperator, digest [32]byte) []byte {
	c.t.Helper()
	signature, err := hubtypes.SignSecp256k1DigestForTest(operator.priv, digest[:])
	require.NoError(c.t, err)
	return signature
}

func (c *realPanelChain) nonce(ctx sdk.Context, operator realOperator) uint64 {
	node, ok := c.app.HubKeeper.GetCortexNode(ctx, sdk.MustAccAddressFromBech32(operator.address))
	require.True(c.t, ok)
	return node.ServiceAuthorizationNonce
}

// submitReceipt sends the Worker's signed receipt through the real handler.
func (c *realPanelChain) submitReceipt(task *realTask) {
	c.t.Helper()
	c.must(func(ctx sdk.Context) error {
		core, err := c.app.TaskKeeper.TaskCore.Get(ctx, task.key)
		require.NoError(c.t, err)
		assignment, err := c.app.TaskKeeper.ReadTaskAssignment(ctx, task.key)
		require.NoError(c.t, err)
		receipt := tasktypes.InferReceiptV3{
			SchemaVersion: 3, ChainId: realPanelChainID, TaskId: task.id, TaskHash: core.AcceptedTaskHash,
			WorkerOperatorAddress: task.worker.address, ServiceAuthorizationNonce: c.nonce(ctx, task.worker),
			GenerationParamsDigest: assignment.GenerationParamsDigest, OutputHash: realHash("output", task.id), OutputSizeBytes: 4,
			RequiredEvidenceCommitments: []tasktypes.EvidenceCommitmentV1{
				{EvidenceKind: shared.EvidenceKind_EVIDENCE_KIND_WORKER_VALUE_OPENING, EvidenceHashOrRoot: realHash("values", task.id), EncodedSizeBytes: 100},
				{EvidenceKind: shared.EvidenceKind_EVIDENCE_KIND_WORKER_TOKEN_OPENING, EvidenceHashOrRoot: realHash("tokens", task.id),
					EncodedSizeBytes: 8 + 4*(realPrompt+realGenerated)},
				{EvidenceKind: shared.EvidenceKind_EVIDENCE_KIND_WORKER_ANCHOR_OPENING, EvidenceHashOrRoot: realHash("anchor", task.id), EncodedSizeBytes: 64},
			},
			ExpiryHeight: uint64(ctx.BlockHeight()) + 50, GeneratedTokenCount: realGenerated, OutputLeafCount: 2,
			OutputKeyCommitment: make([]byte, 32), WorkerTokenKeyCommitment: make([]byte, 32),
			WorkerValueKeyCommitment: make([]byte, 32), CiphertextOutputRoot: make([]byte, 32),
			DispatchTicketHash: assignment.DispatchTicketHash,
		}
		digest, err := tasktypes.InferReceiptSigningDigest(receipt)
		require.NoError(c.t, err)
		receipt.ServiceSignature = c.sign(task.worker, digest)
		_, err = c.msgs().SubmitInferReceipt(ctx, &tasktypes.MsgSubmitInferReceipt{SubmitterAddress: task.worker.address, Receipt: receipt})
		return err
	})
}

func (c *realPanelChain) audit(task *realTask) (tasktypes.AnchorAuditState, bool) {
	state, err := c.app.TaskKeeper.AnchorAudit.Get(c.ctx(), task.key)
	return state, err == nil
}

func (c *realPanelChain) mustAudit(task *realTask) tasktypes.AnchorAuditState {
	c.t.Helper()
	state, ok := c.audit(task)
	require.True(c.t, ok, "the task has no audit row")
	return state
}

// advanceUntil runs blocks until done reports true, at most limit blocks.
func (c *realPanelChain) advanceUntil(limit int, what string, done func() bool) {
	c.t.Helper()
	for i := 0; i < limit; i++ {
		if done() {
			return
		}
		c.advance(1)
	}
	require.True(c.t, done(), "%s did not happen within %d blocks (height %d)", what, limit, c.height)
}

func (c *realPanelChain) operator(address string) realOperator {
	c.t.Helper()
	for _, operator := range c.operators {
		if operator.address == address {
			return operator
		}
	}
	c.t.Fatalf("unknown operator %s", address)
	return realOperator{}
}

// toSelectedAudit takes a dispatched task through the Worker's receipt to the
// block in which the first beacon selected it for audit.
func (c *realPanelChain) toSelectedAudit(task *realTask) tasktypes.AnchorAuditState {
	c.t.Helper()
	c.advance(1)
	c.submitReceipt(task)
	c.advanceUntil(400, "audit selection", func() bool { _, ok := c.audit(task); return ok })
	state := c.mustAudit(task)
	require.True(c.t, state.Selected)
	require.Equal(c.t, tasktypes.AnchorAuditModePanel, state.AuditMode)
	return state
}

// postList records the Worker's commitment list (two-step sampling) and waits
// for the positions drawn from the following beacons.
func (c *realPanelChain) postListAndDraw(task *realTask) tasktypes.AnchorAuditState {
	c.t.Helper()
	rows := realPrompt + realGenerated - 1
	c.must(func(ctx sdk.Context) error {
		_, err := c.msgs().SubmitAnchorCommitmentList(ctx, &tasktypes.MsgSubmitAnchorCommitmentList{
			TaskId: task.id, ListHash: realHash("list", task.id), ListSizeBytes: 32 * rows,
			ListUri: "https://da.example/list", SubmitterAddress: task.worker.address,
		})
		return err
	})
	c.advanceUntil(400, "position draw", func() bool { return len(c.mustAudit(task).Positions) > 0 })
	return c.mustAudit(task)
}

func (c *realPanelChain) open(task *realTask) {
	c.t.Helper()
	state := c.mustAudit(task)
	c.must(func(ctx sdk.Context) error {
		_, err := c.msgs().SubmitAnchorOpening(ctx, &tasktypes.MsgSubmitAnchorOpening{
			TaskId: task.id, Positions: state.Positions, OpeningHash: realHash("opening", task.id), OpeningSizeBytes: 10,
			OpeningUri: "https://da.example/o", AnchorCommitUri: "https://da.example/c", SubmitterAddress: task.worker.address,
		})
		return err
	})
}

func (c *realPanelChain) prove(task *realTask, location string) error {
	return c.deliver(func(ctx sdk.Context) error {
		_, err := c.msgs().SubmitAnchorProof(ctx, &tasktypes.MsgSubmitAnchorProof{
			TaskId: task.id, OpeningHash: realHash("opening", task.id), ProofHash: realHash("proof", task.id), ProofSizeBytes: 5,
			ProofUri: "https://da.example/" + location, EpochManifestHash: realHash("manifest", task.id),
			EpochManifestUri: "https://da.example/m", SubmitterAddress: task.worker.address,
		})
		return err
	})
}

func (c *realPanelChain) lastRound(task *realTask) tasktypes.AnchorPanelRoundState {
	c.t.Helper()
	state := c.mustAudit(task)
	require.NotEmpty(c.t, state.PanelRounds)
	return state.PanelRounds[len(state.PanelRounds)-1]
}

// staffRound takes the open panel round from its candidate window to its drawn
// members: every window member raises its hand with its own service signature,
// relayed by a Task Builder, and the draw runs in EndBlock on the real beacon.
func (c *realPanelChain) staffRound(task *realTask) tasktypes.AnchorPanelRoundState {
	c.t.Helper()
	open := c.lastRound(task)
	require.Zero(c.t, open.ClosedHeight, "the round must be open")
	query := taskkeeper.NewQueryServerImpl(c.app.TaskKeeper)
	var window *tasktypes.QueryVerifierCandidateWindowResponse
	c.advanceUntil(100, "candidate window", func() bool {
		response, err := query.VerifierCandidateWindow(c.ctx(), &tasktypes.QueryVerifierCandidateWindowRequest{TaskId: task.id, VerifyRound: open.PanelRound})
		if err != nil || response.Window.Status != tasktypes.VerifierCandidateWindowStatusV1_VERIFIER_CANDIDATE_WINDOW_STATUS_V1_READY {
			return false
		}
		window = response
		return true
	})
	c.must(func(ctx sdk.Context) error {
		receipt, err := c.app.TaskKeeper.ReadInferReceipt(ctx, task.key)
		require.NoError(c.t, err)
		var raises []tasktypes.VerifierHandraiseV1
		members := append([]tasktypes.VerifierCandidateWindowMemberState(nil), window.Members...)
		sort.Slice(members, func(i, j int) bool { return members[i].Slot < members[j].Slot })
		for _, member := range members {
			operator := c.operator(member.OperatorAddress)
			raise := tasktypes.VerifierHandraiseV1{
				SchemaVersion: tasktypes.VerifierHandraiseSchemaVersionV1, ChainId: realPanelChainID, TaskId: task.id,
				VerifyRound: open.PanelRound, InferReceiptHash: receipt.InferReceiptHash, OutputHash: receipt.OutputHash,
				ModelId: c.modelID, ProfileVersion: 1,
				Member: tasktypes.CandidateMemberRefV1{
					CandidatePoolSnapshotId: window.Window.CandidatePoolSnapshotId, Slot: member.Slot,
					SlotVersion: member.SlotVersion, OperatorAddress: member.OperatorAddress,
				},
				Duty: shared.Duty_DUTY_VERIFIER, ServiceAuthorizationNonce: c.nonce(ctx, operator),
				ExpiryHeight: window.Window.HandraiseCloseHeight,
			}
			digest, err := tasktypes.VerifierHandraiseSigningDigest(raise)
			require.NoError(c.t, err)
			raise.ServiceSignature = c.sign(operator, digest)
			raises = append(raises, raise)
		}
		_, err = c.msgs().SubmitVerifierHandraises(ctx, &tasktypes.MsgSubmitVerifierHandraises{
			TaskId: task.id, Handraises: raises, SubmitterAddress: c.builders[0],
		})
		return err
	})
	selection, err := c.app.TaskKeeper.AnchorPanelSelection.Get(c.ctx(), task.key)
	require.NoError(c.t, err)
	c.facts = map[string]tasktypes.TaskCandidateFactState{}
	for _, raw := range selection.Facts {
		var fact tasktypes.TaskCandidateFactState
		require.NoError(c.t, fact.Unmarshal(raw))
		c.facts[fact.OperatorAddress] = fact
	}
	c.advanceUntil(100, "panel draw", func() bool {
		round := c.lastRound(task)
		return len(round.Members) > 0 || round.ClosedHeight != 0
	})
	return c.lastRound(task)
}

func (c *realPanelChain) revealMsg(ctx sdk.Context, task *realTask, round tasktypes.AnchorPanelRoundState, member string, verdict tasktypes.AnchorVerdictV1) tasktypes.ResultReceiptV3 {
	c.t.Helper()
	state := c.mustAudit(task)
	proofVerdict := tasktypes.ProofVerdictResultV1{OpeningHash: state.OpeningHash, ProofHash: state.WorkerProofHash, Verdict: verdict}
	if verdict != tasktypes.AnchorVerdictV1_ANCHOR_VERDICT_V1_UNAVAILABLE {
		for i, position := range state.Positions {
			positionVerdict := tasktypes.AnchorVerdictV1_ANCHOR_VERDICT_V1_PASS
			if verdict == tasktypes.AnchorVerdictV1_ANCHOR_VERDICT_V1_REJECT && i == 0 {
				positionVerdict = tasktypes.AnchorVerdictV1_ANCHOR_VERDICT_V1_REJECT
			}
			proofVerdict.Verdicts = append(proofVerdict.Verdicts, tasktypes.AnchorPositionVerdictV1{Position: position, Verdict: positionVerdict})
		}
	}
	root, err := tasktypes.ProofVerdictResultDigest(realPanelChainID, task.id, round.PanelRound, member, proofVerdict)
	require.NoError(c.t, err)
	assignment, err := c.app.TaskKeeper.ReadTaskAssignment(ctx, task.key)
	require.NoError(c.t, err)
	zero := make([]byte, 32)
	operator := c.operator(member)
	receipt := tasktypes.ResultReceiptV3{
		SchemaVersion: tasktypes.ResultReceiptSchemaVersionV3, ChainId: realPanelChainID, TaskId: task.id,
		VerifyRound: round.PanelRound, VerifierOperatorAddress: member, ServiceAuthorizationNonce: c.nonce(ctx, operator),
		GenerationParamsDigest: assignment.GenerationParamsDigest, MetricRoot: zero, AggregateProofHash: zero,
		VerifierEvidenceBundleHash: zero, VerifierEvidenceKeyCommitment: zero,
		Salt: realHash(fmt.Sprintf("salt-%d-%s", round.PanelRound, member), task.id), ExpiryHeight: round.VoteDeadlineHeight,
		VerifierValueRoot: root[:], ProofVerdict: &proofVerdict,
	}
	digest, err := tasktypes.ResultReceiptSigningDigest(receipt)
	require.NoError(c.t, err)
	receipt.ServiceSignature = c.sign(operator, digest)
	return receipt
}

func (c *realPanelChain) commitMsg(ctx sdk.Context, task *realTask, round tasktypes.AnchorPanelRoundState, member string, verdict tasktypes.AnchorVerdictV1) tasktypes.VerifyCommitV1 {
	c.t.Helper()
	receipt := c.revealMsg(ctx, task, round, member, verdict)
	core, err := c.app.TaskKeeper.TaskCore.Get(ctx, task.key)
	require.NoError(c.t, err)
	hash, err := tasktypes.ResultCommitmentHash(realPanelChainID, task.id, core.AcceptedTaskHash, round.PanelRound, member, receipt.VerifierValueRoot, receipt.Salt)
	require.NoError(c.t, err)
	operator := c.operator(member)
	commit := tasktypes.VerifyCommitV1{
		SchemaVersion: 1, ChainId: realPanelChainID, TaskId: task.id, VerifyRound: round.PanelRound,
		VerifierOperatorAddress: member, ServiceAuthorizationNonce: c.nonce(ctx, operator), CommitHash: hash[:],
		ExpiryHeight: round.VoteDeadlineHeight,
	}
	digest, err := tasktypes.VerifyCommitSigningDigest(commit)
	require.NoError(c.t, err)
	commit.ServiceSignature = c.sign(operator, digest)
	return commit
}

func (c *realPanelChain) commit(task *realTask, round tasktypes.AnchorPanelRoundState, member string, verdict tasktypes.AnchorVerdictV1) error {
	return c.deliver(func(ctx sdk.Context) error {
		_, err := c.msgs().SubmitVerifyCommit(ctx, &tasktypes.MsgSubmitVerifyCommit{
			Commit: c.commitMsg(ctx, task, round, member, verdict), SubmitterAddress: member,
		})
		return err
	})
}

func (c *realPanelChain) reveal(task *realTask, round tasktypes.AnchorPanelRoundState, member string, verdict tasktypes.AnchorVerdictV1) error {
	return c.deliver(func(ctx sdk.Context) error {
		_, err := c.msgs().SubmitVerifyResult(ctx, &tasktypes.MsgSubmitVerifyResult{
			Receipt: c.revealMsg(ctx, task, round, member, verdict), SubmitterAddress: member,
		})
		return err
	})
}

// requireSound checks every registered invariant of the two modules, the
// cross-module references and the bank's own invariants.
func (c *realPanelChain) requireSound() {
	c.t.Helper()
	ctx := c.ctx()
	for _, check := range c.app.HubKeeper.InvariantChecks() {
		require.NoErrorf(c.t, check.Check(ctx), "hub invariant %s", check.Name)
	}
	for _, check := range c.app.TaskKeeper.InvariantChecks() {
		require.NoErrorf(c.t, check.Check(ctx), "task invariant %s", check.Name)
	}
	if !c.singleBuilder {
		require.NoError(c.t, c.app.EnsureCrossModuleReferences(ctx))
	}
	// The bank: the supply of the business denom equals the sum of all balances.
	total := sdkmath.ZeroInt()
	c.app.BankKeeper.IterateAllBalances(ctx, func(_ sdk.AccAddress, coin sdk.Coin) bool {
		if coin.Denom == realDenom {
			total = total.Add(coin.Amount)
		}
		return false
	})
	require.Equal(c.t, c.app.BankKeeper.GetSupply(ctx, realDenom).Amount.String(), total.String(), "bank supply and balances disagree")
}

func (c *realPanelChain) balance(address string) uint64 {
	return c.app.BankKeeper.GetBalance(c.ctx(), sdk.MustAccAddressFromBech32(address), realDenom).Amount.Uint64()
}

func (c *realPanelChain) bond(address string) hubtypes.ServiceBondSnapshot {
	c.t.Helper()
	bond, ok := c.app.HubKeeper.GetServiceBond(c.ctx(), sdk.MustAccAddressFromBech32(address), 1)
	require.True(c.t, ok)
	return bond
}

var (
	realPass        = tasktypes.AnchorVerdictV1_ANCHOR_VERDICT_V1_PASS
	realReject      = tasktypes.AnchorVerdictV1_ANCHOR_VERDICT_V1_REJECT
	realUnavailable = tasktypes.AnchorVerdictV1_ANCHOR_VERDICT_V1_UNAVAILABLE
)

// newProvedRealTask boots a chain, dispatches one task to the first operator
// and takes it to its first staffed panel round: receipt, selection, list,
// position draw, opening and proof, candidate window, hand-raises, draw.
func newProvedRealTask(t *testing.T) (*realPanelChain, *realTask, tasktypes.AnchorPanelRoundState) {
	t.Helper()
	c := bootRealPanelChain(t, 12)
	task, round := c.provedTask(c.openSession(), 1)
	return c, task, round
}

// provedTask dispatches the session's next task to the first operator and
// takes it to its first staffed panel round.
func (c *realPanelChain) provedTask(session []byte, sequence uint64) (*realTask, tasktypes.AnchorPanelRoundState) {
	t := c.t
	t.Helper()
	task := c.seedDispatchedTask(session, sequence, c.operators[0])
	c.toSelectedAudit(task)
	c.postListAndDraw(task)
	c.open(task)
	c.advance(1)
	require.NoError(t, c.prove(task, "p"))
	c.advance(1)
	round := c.staffRound(task)
	require.Len(t, round.Members, 3)
	for _, member := range round.Members {
		require.Equal(t, hubtypes.TaskLiabilityStatusReserved, c.reservation(task, member).Status, "a drawn member holds the Verifier liability")
	}
	c.requireSound()
	return task, round
}

func (c *realPanelChain) settlement(task *realTask) (tasktypes.TaskSettlementState, bool) {
	state, err := c.app.TaskKeeper.ReadTaskSettlement(c.ctx(), task.key)
	return state, err == nil
}

func (c *realPanelChain) reservation(task *realTask, operator string) hubtypes.TaskLiabilityReservationSnapshot {
	c.t.Helper()
	duty := shared.DutyVerifier
	if operator == task.worker.address {
		duty = shared.DutyWorker
	}
	snapshot, err := c.app.HubKeeper.GetTaskLiabilityReservation(c.ctx(), task.id, duty, operator)
	require.NoError(c.t, err)
	return snapshot
}

func (c *realPanelChain) jailCount(operator, role string) uint64 {
	c.t.Helper()
	jail, err := c.app.HubKeeper.GetJail(c.ctx(), operator, role)
	require.NoError(c.t, err)
	return jail.JailCount
}

// earned is the task fee the Hub holds as claimable for operator.
func (c *realPanelChain) earned(operator string) uint64 {
	c.t.Helper()
	earnings, err := c.app.HubKeeper.Earnings.Get(c.ctx(), operator)
	if err != nil {
		return 0
	}
	amount, err := strconv.ParseUint(earnings.ClaimableTaskFee, 10, 64)
	require.NoError(c.t, err)
	return amount
}

func (c *realPanelChain) supply() string {
	return c.app.BankKeeper.GetSupply(c.ctx(), realDenom).Amount.String()
}

func (c *realPanelChain) faults(task *realTask) map[string]string {
	c.t.Helper()
	out := map[string]string{}
	iter, err := c.app.HubKeeper.RoleFault.Iterate(c.ctx(), nil)
	require.NoError(c.t, err)
	defer iter.Close()
	for ; iter.Valid(); iter.Next() {
		stored, err := iter.Value()
		require.NoError(c.t, err)
		fault, err := c.app.HubKeeper.ProjectRoleFaultStore(stored)
		require.NoError(c.t, err)
		if bytes.Equal(fault.TaskId, task.id) {
			out[fault.OperatorAddress] = fault.FaultClass.String()
		}
	}
	return out
}

// toFinalVerdict runs blocks until the audit has its final verdict.
func (c *realPanelChain) toFinalVerdict(task *realTask) tasktypes.AnchorAuditState {
	c.t.Helper()
	c.advanceUntil(600, "final verdict", func() bool { return c.mustAudit(task).ResultHeight != 0 })
	return c.mustAudit(task)
}

// settle sends MsgSettleTask from the first Task Builder.
func (c *realPanelChain) settle(task *realTask) tasktypes.TaskSettlementState {
	c.t.Helper()
	c.must(func(ctx sdk.Context) error {
		_, err := c.msgs().SettleTask(ctx, &tasktypes.MsgSettleTask{TaskId: task.id, SubmitterAddress: c.builders[0]})
		return err
	})
	c.advance(1)
	settlement, ok := c.settlement(task)
	require.True(c.t, ok)
	return settlement
}

func (c *realPanelChain) commitAll(task *realTask, round tasktypes.AnchorPanelRoundState, verdict tasktypes.AnchorVerdictV1, members ...string) {
	c.t.Helper()
	for _, member := range members {
		require.NoError(c.t, c.commit(task, round, member, verdict))
	}
	c.advance(1)
}

func (c *realPanelChain) revealAll(task *realTask, round tasktypes.AnchorPanelRoundState, verdict tasktypes.AnchorVerdictV1, members ...string) {
	c.t.Helper()
	for _, member := range members {
		require.NoError(c.t, c.reveal(task, round, member, verdict))
	}
	c.advance(1)
}

// pastCommitDeadline runs blocks until the round no longer accepts commits.
func (c *realPanelChain) pastCommitDeadline(round tasktypes.AnchorPanelRoundState) {
	c.t.Helper()
	deadline := round.VoteDeadlineHeight - realVoteWindow/2
	for uint64(c.height) < deadline {
		c.advance(1)
	}
}

const (
	realWorkerGross = realGenerated * realPriceBid / 1_000_000
	realSeatGross   = realWorkerGross * uint64(realVerifyRatio) / 10_000 / 3
)

func realNet(gross uint64) uint64 { return gross - gross*uint64(realMaintenance)/10_000 }

// (a) Three members commit and reveal PASS: the verdict is PASS, the Worker's
// price goes to its batch, each seat is paid, every reservation is released.
func TestRealPanelThreePassPaysSeatsAndReleasesReservations(t *testing.T) {
	c, task, round := newProvedRealTask(t)
	supply := c.supply()
	c.commitAll(task, round, realPass, round.Members...)
	c.revealAll(task, round, realPass, round.Members...)
	state := c.mustAudit(task)
	require.Equal(t, realPass, state.ProvisionalVerdict)
	c.requireSound()

	final := c.toFinalVerdict(task)
	require.Equal(t, realPass, final.TaskVerdict)
	settlement := c.settle(task)
	require.Equal(t, tasktypes.TaskVerdict_TASK_VERDICT_PASS, settlement.Verdict)
	require.Equal(t, shared.NewAmount(realWorkerGross), settlement.WorkerGross)
	require.Equal(t, shared.NewAmount(realNet(realWorkerGross)), settlement.WorkerNet)
	require.Equal(t, uint32(3), settlement.VerifierPayoutCount)
	for _, member := range round.Members {
		require.Equal(t, realNet(realSeatGross), c.earned(member), "a seat is paid")
		require.Equal(t, hubtypes.TaskLiabilityStatusReleased, c.reservation(task, member).Status)
		require.Zero(t, c.bond(member).ReservedLiability)
	}
	require.Equal(t, hubtypes.TaskLiabilityStatusReleased, c.reservation(task, task.worker.address).Status)
	require.Empty(t, c.faults(task))
	batch, err := c.app.TaskKeeper.WorkerBatch.Get(c.ctx(), collections.Join(tasktypes.AddrKey(sdk.MustAccAddressFromBech32(task.worker.address)), uint64(0)))
	require.NoError(t, err)
	require.Equal(t, shared.NewAmount(realNet(realWorkerGross)), batch.WorkerDue, "the Worker's net waits in its batch")
	require.Equal(t, supply, c.supply())
	c.requireSound()
}

// (b) One member sends nothing: the other two decide, the silent member takes
// verifier_miss (jail count +1, no stake taken, no seat fee) and its weight in
// the next draw is halved. The Worker is paid and untouched.
func TestRealPanelSilentMemberTakesVerifierMiss(t *testing.T) {
	c := bootRealPanelChain(t, 12)
	session := c.openSession()
	task, round := c.provedTask(session, 1)
	supply := c.supply()
	voters, silent := round.Members[:2], round.Members[2]
	bondBefore := c.bond(silent).ActiveBond
	c.commitAll(task, round, realPass, voters...)
	c.pastCommitDeadline(round)
	c.advance(1)
	c.revealAll(task, round, realPass, voters...)
	require.Equal(t, realPass, c.mustAudit(task).ProvisionalVerdict, "two of three decide")

	require.Equal(t, realPass, c.toFinalVerdict(task).TaskVerdict)
	settlement := c.settle(task)
	require.Equal(t, tasktypes.TaskVerdict_TASK_VERDICT_PASS, settlement.Verdict)
	require.Equal(t, shared.NewAmount(realNet(realWorkerGross)), settlement.WorkerNet)
	require.Equal(t, uint32(2), settlement.VerifierPayoutCount)
	for _, member := range voters {
		require.Equal(t, realNet(realSeatGross), c.earned(member))
		require.Zero(t, c.jailCount(member, hubtypes.ServiceBondRoleVerifier))
	}
	require.Zero(t, c.earned(silent), "a member that revealed nothing is not paid")
	require.Equal(t, uint64(1), c.jailCount(silent, hubtypes.ServiceBondRoleVerifier))
	require.Equal(t, bondBefore, c.bond(silent).ActiveBond, "verifier_miss takes no stake")
	require.Zero(t, c.bond(silent).ReservedLiability)
	require.Equal(t, map[string]string{silent: shared.FaultKind_FAULT_KIND_TIMEOUT.String()}, c.faults(task))
	require.Zero(t, c.jailCount(task.worker.address, hubtypes.ServiceBondRoleWorker))
	require.Equal(t, supply, c.supply())
	c.requireSound()

	// The next draw: the silent member's weight is half that of a member with
	// the same bond and no fault.
	c.provedTask(session, 2)
	missed, ok := c.facts[silent]
	require.True(t, ok, "the silent member is still a candidate")
	clean, ok := c.facts[voters[0]]
	require.True(t, ok)
	require.Equal(t, shared.CandidateJailFactorPPM(1), missed.CandidateJailFactorSnapshotPpm)
	require.Equal(t, shared.CandidateJailFactorPPM(0), clean.CandidateJailFactorSnapshotPpm)
	require.Equal(t, clean.CandidateWeight/2, missed.CandidateWeight)
	c.requireSound()
}

// (c) A member commits and does not reveal: commit_no_result, its slash leaves
// the member's bond, the other two decide.
func TestRealPanelCommitWithoutRevealIsSlashed(t *testing.T) {
	c, task, round := newProvedRealTask(t)
	voters, mute := round.Members[:2], round.Members[2]
	bondBefore := c.bond(mute).ActiveBond
	c.commitAll(task, round, realPass, round.Members...)
	c.revealAll(task, round, realPass, voters...)
	require.Zero(t, c.lastRound(task).ClosedHeight, "the round waits for the member that can still reveal")
	c.advanceUntil(60, "round close", func() bool { return c.lastRound(task).ClosedHeight != 0 })
	require.Equal(t, realPass, c.mustAudit(task).ProvisionalVerdict)

	require.Equal(t, realPass, c.toFinalVerdict(task).TaskVerdict)
	settlement := c.settle(task)
	require.Equal(t, uint32(2), settlement.VerifierPayoutCount)
	require.Equal(t, shared.NewAmount(realNet(realWorkerGross)), settlement.WorkerNet)
	bondAfter := c.bond(mute).ActiveBond
	require.Less(t, bondAfter, bondBefore, "the commit_no_result slash leaves the bond")
	require.Equal(t, uint64(1), c.jailCount(mute, hubtypes.ServiceBondRoleVerifier))
	require.Zero(t, c.earned(mute))
	require.Equal(t, map[string]string{mute: shared.FaultKind_FAULT_KIND_TIMEOUT.String()}, c.faults(task))
	require.Zero(t, c.jailCount(task.worker.address, hubtypes.ServiceBondRoleWorker))
	c.requireSound()
	c.restart().requireSound()
}

// (d) Nobody commits: no decision. The task settles as unverified: the user
// is refunded in full, nobody is paid, the three members take verifier_miss,
// and the Worker is not faulted, not paused and not counted.
func TestRealPanelNoDecisionRefundsAndLeavesTheWorkerAlone(t *testing.T) {
	c, task, round := newProvedRealTask(t)
	supply := c.supply()
	workerBond := c.bond(task.worker.address)
	c.advanceUntil(60, "round close", func() bool { return c.lastRound(task).ClosedHeight != 0 })
	final := c.mustAudit(task)
	require.NotZero(t, final.ResultHeight, "one round without a decision ends the audit")
	require.Equal(t, tasktypes.AnchorVerdictV1_ANCHOR_VERDICT_V1_NO_VERDICT, final.TaskVerdict)

	settlement := c.settle(task)
	require.Equal(t, tasktypes.TaskVerdict_TASK_VERDICT_NO_CONSENSUS, settlement.Verdict)
	require.Equal(t, tasktypes.TaskFailureClass_TASK_FAILURE_CLASS_INSUFFICIENT_VERIFIER, settlement.FailureClass)
	require.Equal(t, shared.NewAmount(0), settlement.WorkerNet)
	require.Zero(t, settlement.VerifierPayoutCount)
	require.Equal(t, shared.NewAmount(realReserved), settlement.RefundAmount)
	faults := c.faults(task)
	require.Len(t, faults, 3)
	for _, member := range round.Members {
		require.Equal(t, shared.FaultKind_FAULT_KIND_TIMEOUT.String(), faults[member])
		require.Equal(t, uint64(1), c.jailCount(member, hubtypes.ServiceBondRoleVerifier))
		require.Zero(t, c.earned(member))
	}
	after := c.bond(task.worker.address)
	require.Equal(t, workerBond.ActiveBond, after.ActiveBond)
	require.False(t, after.DispatchPaused)
	require.Zero(t, after.ReservedLiability)
	require.Zero(t, c.jailCount(task.worker.address, hubtypes.ServiceBondRoleWorker))
	_, err := c.app.TaskKeeper.WorkerTimeoutLedger.Get(c.ctx(), tasktypes.AddrKey(sdk.MustAccAddressFromBech32(task.worker.address)))
	require.Error(t, err, "the Worker's timeout ledger has no entry")
	stream, err := c.app.TaskKeeper.ReadStream(c.ctx(), tasktypes.NewSessionStoreKey(task.session))
	require.NoError(t, err)
	require.Equal(t, shared.NewAmount(realSessionFunds), stream.Balance, "the user's session holds its full deposit again")
	require.Equal(t, supply, c.supply())
	c.requireSound()
	c.restart().requireSound()
}

// (e) Three members reveal REJECT: the Worker takes the anchor fault and its
// batch of the period is forfeited.
func TestRealPanelRejectFaultsTheWorkerAndForfeitsItsBatch(t *testing.T) {
	c, task, round := newProvedRealTask(t)
	workerBond := c.bond(task.worker.address).ActiveBond
	c.commitAll(task, round, realReject, round.Members...)
	c.revealAll(task, round, realReject, round.Members...)
	require.Equal(t, realReject, c.mustAudit(task).ProvisionalVerdict)
	require.Equal(t, realReject, c.toFinalVerdict(task).TaskVerdict)
	settlement := c.settle(task)
	require.Equal(t, shared.NewAmount(0), settlement.WorkerNet)
	after := c.bond(task.worker.address).ActiveBond
	require.Less(t, after, workerBond, "the anchor fault's slash leaves the Worker's bond")
	require.Equal(t, uint64(1), c.jailCount(task.worker.address, hubtypes.ServiceBondRoleWorker))
	batch, err := c.app.TaskKeeper.WorkerBatch.Get(c.ctx(), collections.Join(tasktypes.AddrKey(sdk.MustAccAddressFromBech32(task.worker.address)), uint64(0)))
	require.NoError(t, err)
	require.Equal(t, tasktypes.WorkerBatchStatusV1_WORKER_BATCH_STATUS_V1_FORFEITED_CHEAT, batch.Status)
	for _, member := range round.Members {
		require.Equal(t, realNet(realSeatGross), c.earned(member), "the members that judged are paid")
		require.Zero(t, c.jailCount(member, hubtypes.ServiceBondRoleVerifier))
	}
	c.requireSound()
	c.restart().requireSound()
}

// openChallenge has the session's user open the challenge round of the
// published verdict and staffs it. It returns the round and what was locked.
func (c *realPanelChain) openChallenge(task *realTask) (tasktypes.AnchorPanelRoundState, uint64) {
	c.t.Helper()
	before := c.balance(c.user.String())
	c.must(func(ctx sdk.Context) error {
		_, err := c.msgs().OpenChallengeRound(ctx, &tasktypes.MsgOpenChallengeRound{
			TaskId: task.id, OpenerAddress: c.user.String(), MaxTotalDebit: shared.NewAmount(1 << 40),
		})
		return err
	})
	c.advance(1)
	locked := before - c.balance(c.user.String())
	round := c.staffRound(task)
	require.Len(c.t, round.Members, 3)
	return round, locked
}

func (c *realPanelChain) treasury() uint64 {
	return c.app.BankKeeper.GetBalance(c.ctx(), authtypes.NewModuleAddress(hubtypes.TreasuryModuleName), realDenom).Amount.Uint64()
}

// (f1) A challenge that reaches the published verdict again: the verdict
// stands, the challenge members are paid their slot fee from the opener's
// funds, the opener's bond goes to the treasury.
func TestRealPanelChallengeConcurred(t *testing.T) {
	c, task, round := newProvedRealTask(t)
	supply := c.supply()
	c.commitAll(task, round, realPass, round.Members...)
	c.revealAll(task, round, realPass, round.Members...)
	require.Equal(t, realPass, c.mustAudit(task).ProvisionalVerdict)

	openerBefore, treasuryBefore := c.balance(c.user.String()), c.treasury()
	challenge, locked := c.openChallenge(task)
	require.Equal(t, realChallengeBond+3*realSeatGross, locked, "the bond and three slot fees are locked")
	require.Equal(t, round.PanelRound+1, challenge.PanelRound)
	for _, member := range challenge.Members {
		require.NotContains(t, round.Members, member, "a challenge member sat on no earlier round")
		require.Equal(t, hubtypes.TaskLiabilityStatusReserved, c.reservation(task, member).Status)
	}
	c.requireSound()
	paidBefore := map[string]uint64{}
	for _, member := range challenge.Members {
		paidBefore[member] = c.balance(member) + c.earned(member)
	}
	c.commitAll(task, challenge, realPass, challenge.Members...)
	c.revealAll(task, challenge, realPass, challenge.Members...)
	final := c.toFinalVerdict(task)
	require.Equal(t, realPass, final.TaskVerdict)
	for _, member := range challenge.Members {
		require.Equal(t, paidBefore[member]+realSeatGross, c.balance(member)+c.earned(member), "a challenge member is paid its slot fee")
	}
	require.Equal(t, openerBefore-realChallengeBond-3*realSeatGross, c.balance(c.user.String()), "the opener paid the bond and the slot fees")
	require.Equal(t, treasuryBefore+realChallengeBond, c.treasury(), "the bond of a concurred challenge goes to the treasury")

	settlement := c.settle(task)
	require.Equal(t, tasktypes.TaskVerdict_TASK_VERDICT_PASS, settlement.Verdict)
	require.Equal(t, shared.NewAmount(realNet(realWorkerGross)), settlement.WorkerNet)
	require.Empty(t, c.faults(task))
	for _, member := range append(append([]string(nil), round.Members...), challenge.Members...) {
		require.Equal(t, hubtypes.TaskLiabilityStatusReleased, c.reservation(task, member).Status)
	}
	for _, member := range round.Members {
		require.Equal(t, realNet(realSeatGross), c.earned(member))
	}
	require.Equal(t, supply, c.supply())
	c.requireSound()
}

// (f2) A challenge that reaches the opposite verdict: the verdict is replaced,
// the members that revealed the overturned verdict take the round-divergence
// fault with a slash that leaves their bonds, the opener gets its bond and its
// slot fees back, and the Worker takes the anchor fault once.
func TestRealPanelChallengeDiverged(t *testing.T) {
	c, task, round := newProvedRealTask(t)
	supply := c.supply()
	c.commitAll(task, round, realPass, round.Members...)
	c.revealAll(task, round, realPass, round.Members...)
	require.Equal(t, realPass, c.mustAudit(task).ProvisionalVerdict)

	openerBefore := c.balance(c.user.String())
	workerBond := c.bond(task.worker.address).ActiveBond
	bonds := map[string]uint64{}
	for _, member := range round.Members {
		bonds[member] = c.bond(member).ActiveBond
	}
	challenge, _ := c.openChallenge(task)
	c = c.restart() // a challenge round in flight survives export and import
	c.requireSound()
	paidBefore := map[string]uint64{}
	for _, member := range challenge.Members {
		paidBefore[member] = c.balance(member) + c.earned(member)
	}
	c.commitAll(task, challenge, realReject, challenge.Members...)
	c.revealAll(task, challenge, realReject, challenge.Members...)
	final := c.toFinalVerdict(task)
	require.Equal(t, realReject, final.TaskVerdict, "the challenge replaced the published verdict")
	require.Equal(t, openerBefore-3*realSeatGross, c.balance(c.user.String()), "the bond is back; the slot fees wait for the slashes")
	c.requireSound()

	settlement := c.settle(task)
	require.Equal(t, shared.NewAmount(0), settlement.WorkerNet)
	faults := c.faults(task)
	for _, member := range round.Members {
		after := c.bond(member).ActiveBond
		require.Less(t, after, bonds[member], "the divergence slash leaves the overturned member's bond")
		require.Equal(t, uint64(1), c.jailCount(member, hubtypes.ServiceBondRoleVerifier))
		require.Zero(t, c.earned(member), "an overturned member is not paid its seat")
		require.Contains(t, faults, member)
	}
	for _, member := range challenge.Members {
		require.Equal(t, paidBefore[member]+realSeatGross, c.balance(member)+c.earned(member))
		require.NotContains(t, faults, member)
		require.Zero(t, c.jailCount(member, hubtypes.ServiceBondRoleVerifier))
	}
	require.Equal(t, openerBefore, c.balance(c.user.String()), "the slashes repaid the opener's slot fees")
	require.Contains(t, faults, task.worker.address)
	require.Len(t, faults, 4, "the three overturned members and the Worker, nobody else")
	require.Equal(t, uint64(1), c.jailCount(task.worker.address, hubtypes.ServiceBondRoleWorker), "the Worker is faulted once")
	require.Equal(t, workerBond-workerBond/4, c.bond(task.worker.address).ActiveBond)
	require.Equal(t, supply, c.supply())
	c.requireSound()
	// The state a node holds after a diverged challenge loads again.
	c.restart().requireSound()
}

// (g) Two members reveal UNAVAILABLE: the Worker gets its late window and is
// paused; it submits again, a late round of other Verifiers judges the proof,
// and the task is paid. The members that revealed are released when the late
// window opens.
func TestRealPanelUnavailableOpensTheLatePathAndALateRound(t *testing.T) {
	c, task, round := newProvedRealTask(t)
	supply := c.supply()
	c.commitAll(task, round, realUnavailable, round.Members...)
	c.revealAll(task, round, realUnavailable, round.Members...)
	state := c.mustAudit(task)
	require.Equal(t, tasktypes.AnchorLateStateV1_ANCHOR_LATE_STATE_V1_AWAITING_LATE, state.LateState)
	require.Zero(t, state.ResultHeight, "the audit is not final")
	require.True(t, c.bond(task.worker.address).DispatchPaused, "the Worker is paused while it owes the material")
	for _, member := range round.Members {
		require.Equal(t, hubtypes.TaskLiabilityStatusReleased, c.reservation(task, member).Status)
	}
	c.requireSound()

	require.NoError(t, c.prove(task, "late"))
	c.advance(1)
	require.Equal(t, tasktypes.AnchorLateStateV1_ANCHOR_LATE_STATE_V1_LATE_SUBMITTED, c.mustAudit(task).LateState)
	require.False(t, c.bond(task.worker.address).DispatchPaused, "the pause ends with the late submission")
	late := c.staffRound(task)
	require.Len(t, late.Members, 3)
	require.Equal(t, round.PanelRound+1, late.PanelRound)
	for _, member := range late.Members {
		require.NotContains(t, round.Members, member)
	}
	c.requireSound()
	c.commitAll(task, late, realPass, late.Members...)
	c.revealAll(task, late, realPass, late.Members...)
	require.Equal(t, realPass, c.toFinalVerdict(task).TaskVerdict)
	settlement := c.settle(task)
	require.Equal(t, tasktypes.TaskVerdict_TASK_VERDICT_PASS, settlement.Verdict)
	require.Equal(t, shared.NewAmount(realNet(realWorkerGross)), settlement.WorkerNet)
	require.Empty(t, c.faults(task), "a timeout inside the free count faults nobody")
	workerBond := c.bond(task.worker.address)
	require.Zero(t, workerBond.ReservedLiability)
	require.Equal(t, uint64(1_000_000_000), workerBond.ActiveBond)
	ledger, err := c.app.TaskKeeper.WorkerTimeoutLedger.Get(c.ctx(), tasktypes.AddrKey(sdk.MustAccAddressFromBech32(task.worker.address)))
	require.NoError(t, err)
	require.Len(t, ledger.Heights, 1, "the timeout is counted once")
	for _, member := range late.Members {
		require.Equal(t, realNet(realSeatGross), c.earned(member))
	}
	require.Equal(t, supply, c.supply())
	c.requireSound()
	c.restart().requireSound()
}

// restart exports the committed state as a genesis document and boots a fresh
// application from it: validation of every module's genesis, InitGenesis, and
// the cross-module check of InitChain all run on the exported rows.
func (c *realPanelChain) restart() *realPanelChain {
	c.t.Helper()
	exported, err := c.app.ExportAppStateAndValidators(false, nil, nil)
	require.NoError(c.t, err)
	database := dbm.NewMemDB()
	c.t.Cleanup(func() { _ = database.Close() })
	application := nodeapp.New(log.NewNopLogger(), database, nil, true,
		simtestutil.AppOptionsMap{flags.FlagHome: c.t.TempDir()}, baseapp.SetChainID(realPanelChainID))
	validators := make([]abci.ValidatorUpdate, 0, len(exported.Validators))
	for _, validator := range exported.Validators {
		key, err := cryptoenc.PubKeyToProto(validator.PubKey)
		require.NoError(c.t, err)
		validators = append(validators, abci.ValidatorUpdate{PubKey: key, Power: validator.Power})
	}
	_, err = application.InitChain(&abci.RequestInitChain{
		ChainId: realPanelChainID, ConsensusParams: simtestutil.DefaultConsensusParams, AppStateBytes: exported.AppState,
		InitialHeight: c.height + 1, Validators: validators,
	})
	require.NoError(c.t, err)
	next := *c
	next.app = application
	// The imported state is committed with the first block.
	next.block(c)
	return &next
}

// (h) A chain is exported and imported while a panel round is in its commit
// phase and again in its reveal phase; the round then completes on the
// imported state and the task settles as on the original chain.
func TestRealPanelRoundSurvivesExportAndImport(t *testing.T) {
	c, task, round := newProvedRealTask(t)
	require.NoError(t, c.commit(task, round, round.Members[0], realPass))
	c.advance(1)

	c = c.restart() // commit phase: one commit accepted, two outstanding
	c.requireSound()
	for _, member := range round.Members {
		require.Equal(t, hubtypes.TaskLiabilityStatusReserved, c.reservation(task, member).Status)
	}
	c.commitAll(task, round, realPass, round.Members[1:]...)
	require.NoError(t, c.reveal(task, round, round.Members[0], realPass))
	c.advance(1)

	c = c.restart() // reveal phase: one verdict revealed, two outstanding
	c.requireSound()
	c.revealAll(task, round, realPass, round.Members[1:]...)
	require.Equal(t, realPass, c.mustAudit(task).ProvisionalVerdict)

	c = c.restart() // publication period
	c.requireSound()
	require.Equal(t, realPass, c.toFinalVerdict(task).TaskVerdict)
	settlement := c.settle(task)
	require.Equal(t, tasktypes.TaskVerdict_TASK_VERDICT_PASS, settlement.Verdict)
	require.Equal(t, shared.NewAmount(realNet(realWorkerGross)), settlement.WorkerNet)
	require.Equal(t, uint32(3), settlement.VerifierPayoutCount)
	for _, member := range round.Members {
		require.Equal(t, realNet(realSeatGross), c.earned(member))
		require.Equal(t, hubtypes.TaskLiabilityStatusReleased, c.reservation(task, member).Status)
	}
	require.Empty(t, c.faults(task))
	c.requireSound()

	c = c.restart() // after settlement
	c.requireSound()
}

// A chain with a single registered Builder forms the task's Task Builder group
// of that one Builder, and a panel audit runs to its settlement with it: the
// hand-raises, and the commits and results in the batch messages, are relayed
// by the one Builder. The keepers set no minimum above one. The application's
// cross-module check, which runs at InitChain and at node start, expects
// exactly three Task Builders on a task with a receipt: such a chain runs, but
// a node of it does not start again while such a task is retained.
func TestRealPanelRunsWithASingleBuilder(t *testing.T) {
	c := bootRealPanelChain(t, 12, 1)
	c.singleBuilder = true
	require.Len(t, c.builders, 1)
	set, err := c.app.HubKeeper.BuilderSet.Get(c.ctx(), 1)
	require.NoError(t, err)
	require.Equal(t, uint32(1), set.ActiveBuilderCount)
	task, round := c.provedTask(c.openSession(), 1)
	selection, err := c.app.TaskKeeper.GetTaskBuilderSelection(c.ctx(), task.key)
	require.NoError(t, err)
	require.Equal(t, c.builders, selection.SelectedTaskBuilders)
	require.ErrorContains(t, c.app.EnsureCrossModuleReferences(c.ctx()), "Builder duty selection is not active and complete",
		"the cross-module check expects three Task Builders while the task is retained with its receipt")

	for _, member := range round.Members {
		member := member
		c.must(func(ctx sdk.Context) error {
			commit := c.commitMsg(ctx, task, round, member, realPass)
			_, err := c.msgs().BatchSubmitVerifyCommit(ctx, &tasktypes.MsgBatchSubmitVerifyCommit{
				Commits: []tasktypes.VerifyCommitV1{commit}, SubmitterAddress: c.builders[0],
			})
			return err
		})
	}
	c.advance(1)
	for _, member := range round.Members {
		member := member
		c.must(func(ctx sdk.Context) error {
			_, err := c.msgs().BatchSubmitVerifyResult(ctx, &tasktypes.MsgBatchSubmitVerifyResult{
				Receipts: []tasktypes.ResultReceiptV3{c.revealMsg(ctx, task, round, member, realPass)}, SubmitterAddress: c.builders[0],
			})
			return err
		})
	}
	c.advance(1)
	require.Equal(t, realPass, c.toFinalVerdict(task).TaskVerdict)
	settlement := c.settle(task)
	require.Equal(t, tasktypes.TaskVerdict_TASK_VERDICT_PASS, settlement.Verdict)
	require.Equal(t, uint32(3), settlement.VerifierPayoutCount)
	c.requireSound()
}
