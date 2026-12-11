package attest

import (
	"os"
	"strings"
	"testing"

	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

// The fixtures are real: the attestation bundle GitHub served for the abacus v0.18.0 linux/amd64 archive (made by
// .github/workflows/release.yml at refs/tags/v0.18.0), and the Sigstore public-good trusted root. Verification is
// offline (the bundle carries its transparency log entry and signed certificate timestamp).
const (
	digest = "6a61eae33fd223dcd068c2c31c8f11aa89aa869f625c87338a0ad50144f1be73"
	tag    = "v0.18.0"
)

func fixtures(t *testing.T) (root.TrustedMaterial, []byte) {
	t.Helper()
	rb, err := os.ReadFile("testdata/trusted_root.json")
	if err != nil {
		t.Fatal(err)
	}
	tr, err := root.NewTrustedRootFromJSON(rb)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("testdata/bundle-0.18.0-linux-amd64.json")
	if err != nil {
		t.Fatal(err)
	}
	return tr, b
}

func TestVerifyAcceptsTheReleaseWorkflowsAttestation(t *testing.T) {
	tr, b := fixtures(t)
	if err := Verify(tr, b, digest, tag); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyRefuses(t *testing.T) {
	tr, b := fixtures(t)
	other := strings.Repeat("ab", 32)
	cases := map[string]struct {
		bundle  []byte
		digest  string
		tag     string
		wantErr string
	}{
		"another file's digest":      {b, other, tag, "does not verify"},
		"another release tag":        {b, digest, "v0.19.0", "does not verify"},
		"a tag that only prefixes":   {b, digest, "v0.18", "does not verify"},
		"not a sha256":               {b, "zz", tag, "not a sha256"},
		"not a bundle":               {[]byte(`{"hello":1}`), digest, tag, "not valid"},
		"a changed signed payload":   {[]byte(strings.Replace(string(b), `"payload":"`, `"payload":"AAAA`, 1)), digest, tag, ""},
		"a changed certificate":      {[]byte(strings.Replace(string(b), `"rawBytes":"`, `"rawBytes":"AAAA`, 1)), digest, tag, ""},
		"a changed transparency log": {[]byte(strings.Replace(string(b), `"logIndex":"`, `"logIndex":"9`, 1)), digest, tag, ""},
	}
	for name, c := range cases {
		err := Verify(tr, c.bundle, c.digest, c.tag)
		if err == nil || !strings.Contains(err.Error(), c.wantErr) {
			t.Errorf("%s: err = %v, want one containing %q", name, err, c.wantErr)
		}
	}
}

// The workflow identity is pinned: a bundle from the same issuer for another repository's workflow is refused. The
// fixture's real identity is checked against a different expected one by editing the package-level pin.
func TestVerifyPinsTheWorkflowIdentity(t *testing.T) {
	tr, b := fixtures(t)
	saved := Workflow
	defer func() { Workflow = saved }()
	Workflow = "someone-else/abacus/.github/workflows/release.yml"
	if err := Verify(tr, b, digest, tag); err == nil {
		t.Fatal("a certificate for another workflow must not verify")
	}
	Workflow = "andrew-bierman/abacus/.github/workflows/other.yml"
	if err := Verify(tr, b, digest, tag); err == nil {
		t.Fatal("a certificate for another workflow file must not verify")
	}
}

func TestVerifyProvenanceRequiresSLSAV1(t *testing.T) {
	if err := verifyProvenance(&verify.VerificationResult{}); err == nil || !strings.Contains(err.Error(), "no statement") {
		t.Fatalf("missing statement: got %v, want a missing statement error", err)
	}

	_, raw := fixtures(t)
	var b bundle.Bundle
	if err := b.UnmarshalJSON(raw); err != nil {
		t.Fatal(err)
	}
	envelope, err := b.Envelope()
	if err != nil {
		t.Fatal(err)
	}
	statement, err := envelope.Statement()
	if err != nil {
		t.Fatal(err)
	}
	for _, predicate := range []string{"", "https://slsa.dev/provenance/v0.2"} {
		statement.PredicateType = predicate
		err := verifyProvenance(&verify.VerificationResult{Statement: statement})
		if err == nil || !strings.Contains(err.Error(), "predicate type") {
			t.Errorf("predicate %q: got %v, want a predicate type error", predicate, err)
		}
	}
}
