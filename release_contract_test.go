package main

import (
	"os"
	"strings"
	"testing"
)

// TestReleaseAssetContract pins the parts of the release that installers
// outside this repository depend on. Package managers download an asset by a
// name they compute from the version, check it against checksums.txt, verify
// the cosign bundle checksums.txt.sigstore.json against the identity of the
// workflow that signed it, and then run the binary they expect at the root of
// the archive. Renaming any of these breaks every install that computes it,
// and nothing in this repository would otherwise notice, so each one is
// asserted against the file that produces it.
//
// The checks read lines rather than parse YAML: the contract is the text, and
// a reformatting that keeps the meaning is cheap to update here.
func TestReleaseAssetContract(t *testing.T) {
	t.Parallel()

	goreleaser := readLines(t, ".goreleaser.yml")
	release := readLines(t, ".github/workflows/release.yml")

	for _, tc := range []struct {
		name string
		file []string
		want string
	}{
		// The asset name: sqly_1.2.3_linux_amd64.tar.gz. The version carries no
		// leading v, and the OS and arch are Go's names.
		{"project name", goreleaser, `project_name: sqly`},
		{"archive name", goreleaser, `- name_template: "{{ .ProjectName }}_{{ .Version }}_{{ .Os }}_{{ .Arch }}"`},
		{"archive format", goreleaser, `formats: [tar.gz]`},
		{"windows archive format", goreleaser, `formats: [zip]`},
		{"windows override", goreleaser, `- goos: windows`},
		// The targets every installer has an entry for.
		{"linux build", goreleaser, `- linux`},
		{"windows build", goreleaser, `- windows`},
		{"darwin build", goreleaser, `- darwin`},
		{"amd64 build", goreleaser, `- amd64`},
		{"arm64 build", goreleaser, `- arm64`},
		// The checksum file and the cosign bundle beside it.
		{"checksum file", goreleaser, `name_template: "checksums.txt"`},
		{"cosign bundle name", goreleaser, `signature: "${artifact}.sigstore.json"`},
		{"cosign signs the checksum file", goreleaser, `artifacts: checksum`},
		{"cosign writes a bundle", goreleaser, `- "--bundle=${signature}"`},
		// The certificate identity a verifier pins is
		// .github/workflows/release.yml@refs/tags/vX.Y.Z, so the signing has to
		// happen in this file, on a tag push.
		{"release runs on tags", release, `- "v*"`},
		{"release runs goreleaser", release, `args: release --clean`},
		{"release can sign keylessly", release, `id-token: write`},
		{"attestation covers the bundle", release, `dist/checksums.txt.sigstore.json`},
		{"attestation covers the checksums", release, `dist/checksums.txt`},
	} {
		if !containsLine(tc.file, tc.want) {
			t.Errorf("%s: no line %q", tc.name, tc.want)
		}
	}

	// The binary at the archive root is named after the project (sqly, or
	// sqly.exe on Windows) only while nothing overrides it: a builds[].binary
	// renames it, and wrap_in_directory or strip_binary_directory change where
	// it sits in the archive.
	for _, line := range goreleaser {
		key := strings.TrimSpace(strings.TrimPrefix(line, "- "))
		for _, forbidden := range []string{"binary:", "wrap_in_directory:", "strip_binary_directory:"} {
			if strings.HasPrefix(key, forbidden) {
				t.Errorf(".goreleaser.yml sets %q, which moves or renames the binary installers extract: %q", forbidden, line)
			}
		}
	}

	// The certificate identity names the workflow by path.
	if _, err := os.Stat(".github/workflows/release.yml"); err != nil {
		t.Errorf("the signing workflow moved: %v", err)
	}
}

// readLines returns the file's lines with surrounding whitespace removed.
func readLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // a fixed path in this repository
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSpace(line)
	}
	return lines
}

// containsLine reports whether a trimmed line equals want.
func containsLine(lines []string, want string) bool {
	for _, line := range lines {
		if line == want {
			return true
		}
	}
	return false
}
