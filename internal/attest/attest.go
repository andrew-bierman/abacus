// Package attest verifies a GitHub build provenance attestation (a Sigstore bundle) for a release file, pinned to
// this repository's release workflow. `abacus update` uses it so a download is trusted because the release workflow
// built it, not only because a checksum next to it matches.
package attest

import (
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/tuf"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

const (
	// Issuer is the OIDC issuer of GitHub Actions workflow identities.
	Issuer = "https://token.actions.githubusercontent.com"
	Repo   = "andrew-bierman/abacus"

	// ProvenancePredicate is the predicate type required for release attestations.
	ProvenancePredicate = "https://slsa.dev/provenance/v1"
)

// Workflow is the one workflow that may produce a release: its certificate identity is
// https://github.com/<Workflow>@refs/tags/<tag>. A variable only so a test can pin another identity.
var Workflow = Repo + "/.github/workflows/release.yml"

// ReleaseIdentity is the certificate identity for the release workflow at tag.
func ReleaseIdentity(tag string) string {
	return "https://github.com/" + Workflow + "@refs/tags/" + tag
}

// PublicGoodRoot loads the Sigstore public-good trusted root through TUF (the root of trust is embedded in
// sigstore-go, the rest is fetched from tuf-repo-cdn.sigstore.dev). Nothing is cached on disk.
func PublicGoodRoot() (root.TrustedMaterial, error) {
	opts := tuf.DefaultOptions()
	opts.DisableLocalCache = true
	tr, err := root.FetchTrustedRootWithOptions(opts)
	if err != nil {
		return nil, fmt.Errorf("cannot load the Sigstore trusted root: %v", err)
	}
	return tr, nil
}

// Verify checks that bundleJSON is a valid Sigstore bundle, signed by a certificate whose workflow identity is this
// repository's release workflow at refs/tags/<tag>, with a transparency log entry and a signed certificate
// timestamp. Its SLSA v1 provenance statement must list the sha256 digest (64 hex characters) as a subject.
func Verify(trusted root.TrustedMaterial, bundleJSON []byte, sha256Hex, tag string) error {
	digest, err := hex.DecodeString(sha256Hex)
	if err != nil || len(digest) != 32 {
		return fmt.Errorf("%q is not a sha256 digest", sha256Hex)
	}
	var b bundle.Bundle
	if err := b.UnmarshalJSON(bundleJSON); err != nil {
		return fmt.Errorf("the attestation bundle is not valid: %v", err)
	}
	id, err := verify.NewShortCertificateIdentity(Issuer, "", ReleaseIdentity(tag), "")
	if err != nil {
		return err
	}
	v, err := verify.NewVerifier(trusted, verify.WithSignedCertificateTimestamps(1), verify.WithTransparencyLog(1), verify.WithObserverTimestamps(1))
	if err != nil {
		return err
	}
	result, err := v.Verify(&b, verify.NewPolicy(verify.WithArtifactDigest("sha256", digest), verify.WithCertificateIdentity(id)))
	if err != nil {
		return fmt.Errorf("the attestation does not verify: %v", err)
	}
	return verifyProvenance(result)
}

func verifyProvenance(result *verify.VerificationResult) error {
	if result.Statement == nil {
		return errors.New("the verified attestation has no statement")
	}
	if predicate := result.Statement.GetPredicateType(); predicate != ProvenancePredicate {
		return fmt.Errorf("the verified attestation has predicate type %q, want %q", predicate, ProvenancePredicate)
	}
	return nil
}

// ErrNone says a release file has no attestation at all (as opposed to one that fails to verify).
var ErrNone = errors.New("no attestation")
