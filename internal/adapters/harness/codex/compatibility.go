package codex

// Version pins the CLI release and its bundled App Server schema. It is also the
// AR compatibility identifier for this snapshot, not an upstream wire SemVer.
const Version = "0.180.0"

// LinuxAMD64SHA256 identifies the exact executable used by the local CDX-001
// protocol probe. This is not an OCI digest or ARM64 qualification.
const LinuxAMD64SHA256 = "046cfe6da4cb02263537141873d63f8a7b457062aabc4a47d99a08c37ccec51b"

// SchemaSHA256 pins the stable (non-experimental) JSON schema export. The probe
// hashes sorted relative paths, a NUL separator, and each file's original bytes.
const SchemaSHA256 = "00a7d1e78871509b605639efc9b52a2d88fff93179cdaa03180399ccb563aa7d"

// LinuxARM64SHA256 pins the executable from the checksum-verified
// aarch64 musl archive packaged by Dockerfile.codex.
const LinuxARM64SHA256 = "d18547f82cd1c96d6610efd397cf313a64da3803bc2ee037fe20002ff65d624e"

// PinnedSHA256 returns the checksum-verified Linux Codex executable digest for
// the requested architecture.
func PinnedSHA256(arch string) (string, bool) {
	switch arch {
	case "amd64":
		return LinuxAMD64SHA256, true
	case "arm64":
		return LinuxARM64SHA256, true
	default:
		return "", false
	}
}
