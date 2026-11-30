package types_test

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/cosmos/cosmos-sdk/types/bech32"
	"github.com/stretchr/testify/require"

	"github.com/TrueOpen/node/x/task/types"
)

// Fixed vectors of what a panel member signs and commits to on a panel round.
// The off-chain Verifier and the Worker service recompute the same values;
// INTERFACE_CONTRACT 20.13a lists the inputs.
func TestPanelRoundCommitAndRevealVectors(t *testing.T) {
	chain, task, round, verifier, result := proofVerdictVector()
	require.Equal(t, panelVectorVerifier, verifier)
	// The digests bind the 20 address bytes, not the string: the same vector
	// holds under the chain's own address prefix.
	chainForm, err := bech32.ConvertAndEncode("trueopen", bytes.Repeat([]byte{0x22}, 20))
	require.NoError(t, err)
	require.Equal(t, panelVectorVerifierChainPrefix, chainForm)
	taskHash := bytes.Repeat([]byte{0x55}, 32)
	salt := make([]byte, 32)
	for i := range salt {
		salt[i] = byte(i + 1)
	}
	valueRoot, err := types.ProofVerdictResultDigest(chain, task, round, verifier, result)
	require.NoError(t, err)

	commitHash, err := types.ResultCommitmentHash(chain, task, taskHash, round, verifier, valueRoot[:], salt)
	require.NoError(t, err)
	require.Equal(t, panelVectorCommitHash, hex.EncodeToString(commitHash[:]))

	commitDigest, err := types.VerifyCommitSigningDigest(types.VerifyCommitV1{
		SchemaVersion: 1, ChainId: chain, TaskId: task, VerifyRound: round, VerifierOperatorAddress: verifier,
		ServiceAuthorizationNonce: 7, CommitHash: commitHash[:], ExpiryHeight: 1000,
	})
	require.NoError(t, err)
	require.Equal(t, panelVectorCommitSigningDigest, hex.EncodeToString(commitDigest[:]))

	zero := make([]byte, 32)
	revealDigest, err := types.ResultReceiptSigningDigest(types.ResultReceiptV3{
		SchemaVersion: 3, ChainId: chain, TaskId: task, VerifyRound: round, VerifierOperatorAddress: verifier,
		ServiceAuthorizationNonce: 7, GenerationParamsDigest: bytes.Repeat([]byte{0x66}, 32),
		MetricRoot: zero, AggregateProofHash: zero, VerifierEvidenceBundleHash: zero,
		VerifierEvidenceManifestSizeBytes: 0, Salt: salt, ExpiryHeight: 1000,
		VerifierValueRoot: valueRoot[:], MetricLeafCount: 0, VerifierEvidenceKeyCommitment: zero,
		ProofVerdict: &result,
	})
	require.NoError(t, err)
	require.Equal(t, panelVectorRevealSigningDigest, hex.EncodeToString(revealDigest[:]))
}

const (
	panelVectorVerifier            = "cosmos1yg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zwqjy6c"
	panelVectorVerifierChainPrefix = "trueopen1yg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zvdrad2"
	panelVectorCommitHash          = "f411fcc63d0d0f3ea0425abcddbef17e747d8670b96ebb0f8e83c691d04ecf14"
	panelVectorCommitSigningDigest = "6a19b647e400d75f6a132767eb11abbbbcd233a4b1bf3eecc101ded2f9c2634c"
	panelVectorRevealSigningDigest = "f7d55e59732f3a49e7f126e7585860bcc392c0296f4e27bea0c8da8e8c744d6a"
)
