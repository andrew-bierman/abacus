package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"

	"github.com/andrew-bierman/abacus/internal/attest"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/sigstore/sigstore-go/pkg/root"
)

const maxAttestationBytes = 8 << 20

// verifyAttestation refuses the update (non-zero) unless the downloaded archive's build provenance attestation
// verifies against this repository's release workflow at tag. A release with no attestation is refused too, with
// the explicit way to install it on the checksum alone.
func verifyAttestation(ctx context.Context, src UpdateSource, d Deps, tag, name, file, sha string) int {
	bundles, err := src.attestations(ctx, sha)
	switch {
	case errors.Is(err, attest.ErrNone):
		return failf(d, core.CodeRefused, "update: %s has no build attestation (releases before 0.14.0 have none); nothing was changed.\nTo install it on the sha256 check alone, run: abacus update --checksum-only --version %s\n", tag, tag)
	case err != nil:
		// The attestations API could not answer. gh can verify the same attestation itself when it is installed.
		gh := src.GH
		if gh == nil {
			gh = ghAttestationVerify
		}
		if ghErr := gh(ctx, file, tag); ghErr == nil {
			fmt.Fprintf(d.Out, "Verified the build attestation with gh (%s, release workflow, %s).\n", name, tag)
			return core.ExitOK
		}
		return failf(d, core.CodeFailed, "update: cannot check the build attestation (%v); nothing was changed.\nTry again later, or install on the sha256 check alone with --checksum-only.\n", err)
	}
	verify := src.Verify
	if verify == nil {
		verify = liveVerify()
	}
	var first error
	for _, b := range bundles {
		if err := verify(b, sha, tag); err == nil {
			fmt.Fprintf(d.Out, "Verified the build attestation: %s was built by the release workflow of %s at %s.\n", name, updateRepo, tag)
			return core.ExitOK
		} else if first == nil {
			first = err
		}
	}
	return failf(d, core.CodeFailed, "update: the build attestation for %s does not verify (%v); nothing was changed.\nThis file was not shown to be built by the release workflow of %s at %s. --checksum-only does not override a failed verification.\n", name, first, updateRepo, tag)
}

// liveVerify loads the Sigstore public-good trusted root once, on first use.
func liveVerify() func([]byte, string, string) error {
	var (
		tm   root.TrustedMaterial
		err  error
		done bool
	)
	return func(b []byte, sha, tag string) error {
		if !done {
			done = true
			tm, err = attest.PublicGoodRoot()
		}
		if err != nil {
			return err
		}
		return attest.Verify(tm, b, sha, tag)
	}
}

// attestations asks GitHub for the attestation bundles of a file by its digest. The endpoint is public for a
// public repository, so no token is needed. attest.ErrNone means there are none.
func (s UpdateSource) attestations(ctx context.Context, sha string) ([][]byte, error) {
	base := s.APIURL
	if base == "" {
		base = "https://api.github.com"
	}
	u := fmt.Sprintf("%s/repos/%s/attestations/sha256:%s?per_page=30", base, updateRepo, sha)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := s.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach the attestations service: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, attest.ErrNone
	}
	if err := statusError(resp); err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the attestations service answered %s", resp.Status)
	}
	var doc struct {
		Attestations []struct {
			Bundle json.RawMessage `json:"bundle"`
		} `json:"attestations"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAttestationBytes)).Decode(&doc); err != nil {
		return nil, fmt.Errorf("the attestations answer is not readable: %v", err)
	}
	var out [][]byte
	for _, a := range doc.Attestations {
		if len(a.Bundle) > 0 {
			out = append(out, a.Bundle)
		}
	}
	if len(out) == 0 {
		return nil, attest.ErrNone
	}
	return out, nil
}

// ghAttestationVerify runs `gh attestation verify` pinned to the release workflow and tag.
func ghAttestationVerify(ctx context.Context, file, tag string) error {
	gh, err := exec.LookPath("gh")
	if err != nil {
		return errors.New("gh is not installed")
	}
	out, err := exec.CommandContext(ctx, gh, "attestation", "verify", file, "--repo", updateRepo,
		"--cert-identity", attest.ReleaseIdentity(tag), "--source-ref", "refs/tags/"+tag,
		"--predicate-type", attest.ProvenancePredicate).CombinedOutput()
	if err != nil {
		return fmt.Errorf("gh attestation verify failed: %s", core.Sanitize(string(out)))
	}
	return nil
}
