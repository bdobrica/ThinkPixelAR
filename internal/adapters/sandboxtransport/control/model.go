package control

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
)

// ModelCapability carries one model-only bearer key in the authenticated START
// command. It never uses the Kubernetes bootstrap projection.
const ModelCapability = "execution-model-key.v1"

var modelKey = regexp.MustCompile(`^sk-[a-f0-9]{32}$`)

func ValidModelKey(raw []byte) bool { return modelKey.Match(raw) }

func ModelStartDigest(config, handle string, key []byte) string {
	h := sha256.New()
	h.Write([]byte(ModelCapability + "\x00" + config + "\x00" + handle + "\x00"))
	h.Write(key)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}
