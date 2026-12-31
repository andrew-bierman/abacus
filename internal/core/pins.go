package core

// Add-on pins: the only place a downloadable tool's version, release asset and sha256
// live. They were moved here from bundled-tools.json when tools stopped being built into
// the binary; `abacus addon install` downloads exactly these assets and refuses any
// other bytes. No environment variable replaces a hash.

type AddonAsset struct {
	Asset  string `json:"asset"`
	SHA256 string `json:"sha256"`
	Member string `json:"member"`
}

type AddonPin struct {
	Name         string
	Version      string
	License      string                // SPDX id, for the SBOM
	Repo         string                // GitHub owner/repo; empty for a non-release add-on
	Private      bool                  // needs a gh login (or GH_TOKEN) to download
	Kind         string                // "release" (default), "npm" or "script"
	ScriptSHA256 string                // sha256 of the raw script file, for Kind == "script"
	ScriptPath   string                // raw file path in the repo, for Kind == "script"
	Package      string                // npm package, for Kind == "npm"
	Assets       map[string]AddonAsset // platform (os-arch) -> asset
	// Extracted is platform -> sha256 of the extracted binary member inside the
	// pinned archive. A legacy copy left by an older abacus is reused only when
	// its bytes hash to this value; the archive hash alone cannot vouch for a
	// file that was already unpacked.
	Extracted map[string]string
}

// AddonPins is every add-on abacus knows how to install. A user-built tool needs no
// entry here: set its *_path config key or ABACUS_*_BIN and it is used as-is.
var AddonPins = []AddonPin{
	{Name: "bd", Version: "1.3.4", License: "MIT", Repo: "steveyegge/beads", Assets: map[string]AddonAsset{"darwin-amd64": {Asset: "beads_1.3.4_darwin_amd64.tar.gz", SHA256: "05e713a2da8eeaba40b924184735d9a34d2da8669e4d3ac50cc716605ba10640", Member: "bd"}, "darwin-arm64": {Asset: "beads_1.3.4_darwin_arm64.tar.gz", SHA256: "b08a9c15bff80c42235f32946f94a6566a7d90944fe8afe45f3fd2f350596cdb", Member: "bd"}, "linux-amd64": {Asset: "beads_1.3.4_linux_amd64.tar.gz", SHA256: "175c26904bde3ff9168d2282ff6b56f17b17f60c22fa5acb3dacc9fb3465303a", Member: "bd"}, "linux-arm64": {Asset: "beads_1.3.4_linux_arm64.tar.gz", SHA256: "f4ee6eb3ec79bb2d7eb9d717c73efbcb6fa763cc70f726b4d055b72afdd68ad5", Member: "bd"}}, Extracted: map[string]string{"darwin-amd64": "b98484a3b99745ffc042d87b48ffd457696d50e6bab64ef181aa033dcdcf2473", "darwin-arm64": "e657e1f04aedcb4188d923d49cda1f3477aba94175eaae8c4c611fbb04f6fdb7", "linux-amd64": "9185e9798ba044b288e781f7d57f28a48f558654e94572473e49991826e69930", "linux-arm64": "dbc0ea57d30947deaaa0c53269f4e40b66a045a2c457b66f5cd111751d86ea20"}},
	{Name: "lambe", Version: "0.25.2", License: "GPL-3.0", Repo: "andrew-bierman/lambe", Assets: map[string]AddonAsset{"darwin-amd64": {Asset: "lambe_0.25.2_darwin_amd64.tar.gz", SHA256: "92d332b6f1e569640d7551176abe7fa652c4de3f489c10fce9b7194ca364ea36", Member: "lambe"}, "darwin-arm64": {Asset: "lambe_0.25.2_darwin_arm64.tar.gz", SHA256: "d6f56c4f65a3c658cbadc1d171ebeb8d000347d453aad2813eedc7face1f8977", Member: "lambe"}, "linux-amd64": {Asset: "lambe_0.25.2_linux_amd64.tar.gz", SHA256: "372156963815678a9e50dff77df3f3efe23b4d1d611dbb45d690da2206d57217", Member: "lambe"}, "linux-arm64": {Asset: "lambe_0.25.2_linux_arm64.tar.gz", SHA256: "aea0290b3cea2a650c127a9a18cee324b68874437ca5273eba8b8207ca3ce89e", Member: "lambe"}}, Extracted: map[string]string{"darwin-amd64": "37d6c63c46f2b024d526d5ce1d8c9456f5833169d28fcbcd4b3b5a68c797efbe", "darwin-arm64": "124173b12ec1ff84baa38e54f056a9451fc9de8b61e5bc4d3e785178b6ce3928", "linux-amd64": "dba73eadc25d15f1b0f980560f8325c0c378a27af814cfa0c4152b9c2efb9379", "linux-arm64": "a1b5f0686df58b83531f6d813f398d544deaac434ba150ef2b8bca815586ac6a"}},
	{Name: "beads-lease", Version: "0.3.1", License: "MIT", Repo: "andrew-bierman/beads-lease", Private: true, Assets: map[string]AddonAsset{"darwin-amd64": {Asset: "beads-lease-darwin-amd64.tar.gz", SHA256: "b4a3ace503a711df0a9406b496784dcab29dcfcff923b3f1379f512aa6738133", Member: "beads-lease-darwin-amd64"}, "darwin-arm64": {Asset: "beads-lease-darwin-arm64.tar.gz", SHA256: "b9dc4030e273702ed22605718245f01f741988d7103dd18bc9067f1b11ee1f5e", Member: "beads-lease-darwin-arm64"}, "linux-amd64": {Asset: "beads-lease-linux-amd64.tar.gz", SHA256: "ba53a532222c4fa439a6290211f0db77dda16a97b37ae1cdb9357876dddf3804", Member: "beads-lease-linux-amd64"}, "linux-arm64": {Asset: "beads-lease-linux-arm64.tar.gz", SHA256: "694f7943f0bf786fe6d5d8fa04af47a74d53b7415b3e9d525a0a2c8636c0ae8d", Member: "beads-lease-linux-arm64"}}, Extracted: map[string]string{"darwin-amd64": "e8b936e758318c701af3ccbdf9674bbf86056d43113d8ddb82d2ec3ea764d4bd", "darwin-arm64": "cc96baf2f20f8cf1bc6581f259573243018c994472f409704ff169f3c33d73b0", "linux-amd64": "a40e9af06ebc19033e234c9c70afb515b6b9fcca6887d1da8147b7f91ebb148e", "linux-arm64": "be5d765c46f3c47362d89a06087e4b85e024e184e0659e8bdbe522036068046c"}},
	{Name: "tk", Version: "0.3.2", License: "MIT", Repo: "wedow/ticket", Kind: "script", ScriptPath: "ticket", ScriptSHA256: "408f2c113ecc3bc071507593a78386f1b4cc743be6491c9e9f2627efd4d9902b"},
	{Name: "board", Version: "0.54.0", License: "Apache-2.0", Repo: "vercel/board", Kind: "npm", Package: "@vercel/board"},
	{Name: "abtop", Version: "0.5.5", License: "MIT", Repo: "graykode/abtop", Assets: map[string]AddonAsset{"darwin-amd64": {Asset: "abtop-x86_64-apple-darwin.tar.xz", SHA256: "d44923a88b3ec214b496e72a16fdb426e2f7aadc0324515c4c2fbb8e93c68a7b", Member: "abtop-x86_64-apple-darwin/abtop"}, "darwin-arm64": {Asset: "abtop-aarch64-apple-darwin.tar.xz", SHA256: "9d0b4554d1efcde099d86197edec48d6dc19e2eea3df133a960ad2ecdfe18703", Member: "abtop-aarch64-apple-darwin/abtop"}, "linux-amd64": {Asset: "abtop-x86_64-unknown-linux-gnu.tar.xz", SHA256: "ae2f264561c11751748b4a6fb254a1648d5951fb541cf6d8e074f2cf75bdedf8", Member: "abtop-x86_64-unknown-linux-gnu/abtop"}, "linux-arm64": {Asset: "abtop-aarch64-unknown-linux-gnu.tar.xz", SHA256: "4820294003933717ec5e906d9bbc475f2f751c03ed079d25eda1ebcd9e2ab58c", Member: "abtop-aarch64-unknown-linux-gnu/abtop"}}, Extracted: map[string]string{"darwin-amd64": "458c4c9da0644250f2dc6ec3c58614e909dc0c7fee7991d991a694ad723b6600", "darwin-arm64": "059b26e8cece31005dd16330aa3b3b1f5ae2f602db60ca6610d402996ea3ddda", "linux-amd64": "be98e8252e3f1e0731e23c4cb871663ae0f1d4c5b8e2cbe0b68715106c741c51", "linux-arm64": "cef750b18d2f3a48851c8c9b4095695c82e827f9de7d42df25625d8088159d09"}},
}

// AddonPin returns the pin for name, if abacus can install it.
func LookupAddonPin(name string) (AddonPin, bool) {
	for _, p := range AddonPins {
		if p.Name == name {
			return p, true
		}
	}
	return AddonPin{}, false
}

// PinnedVersions is name -> pinned version for every add-on (empty for a tool with no pin).
func PinnedVersions() map[string]string {
	out := map[string]string{}
	for _, p := range AddonPins {
		out[p.Name] = p.Version
	}
	return out
}
