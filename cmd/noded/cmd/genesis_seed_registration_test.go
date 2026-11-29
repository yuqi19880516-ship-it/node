package cmd

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"

	shared "github.com/TrueOpen/node/x/shared/types"
)

// A seeded Profile keeps the registration hash of its anchor evidence
// requirement, so panel assignments of its tasks carry it.
func TestGenesisSeedKeepsTheRegistrationHash(t *testing.T) {
	const registration = "0x2222222222222222222222222222222222222222222222222222222222222222"
	model := newGenesisSeedTestModel("")
	schema := &model.Profile.VerificationProfile.EvidenceSchema
	schema.RequiredInferEvidence = append(schema.RequiredInferEvidence, genesisSeedEvidenceRequirement{
		EvidenceKind: "WORKER_ANCHOR_OPENING", CommitmentSchemaVersion: shared.WorkerAnchorCommitmentSchemaVersionV1,
		MaxEncodedSizeBytes: 16 << 20, RegistrationHash: registration,
	})
	projection, err := genesisSeedProjection(model.Profile, bytes.Repeat([]byte{0x33}, 32))
	require.NoError(t, err)
	requirements := projection.VerificationProfile.EvidenceSchema.RequiredInferEvidence
	require.Len(t, requirements, 3)
	require.Equal(t, bytes.Repeat([]byte{0x22}, 32), requirements[2].RegistrationHash)
	require.Empty(t, requirements[0].RegistrationHash)
	require.Equal(t, requirements[2].RegistrationHash, shared.AnchorRegistrationHash(projection.VerificationProfile.EvidenceSchema))

	schema.RequiredInferEvidence[2].RegistrationHash = "0x22"
	_, err = genesisSeedProjection(model.Profile, bytes.Repeat([]byte{0x33}, 32))
	require.Error(t, err, "a malformed hash is refused, not dropped")
}
