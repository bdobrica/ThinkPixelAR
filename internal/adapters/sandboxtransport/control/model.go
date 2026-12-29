package control

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
)

// ModelCapability carries one model-only bearer key in the authenticated START
// command. It never uses the Kubernetes bootstrap projection.
const ModelCapability = "execution-model-key.v1"

// MCPCapability carries the model key followed by a separate MCP bearer token.
// Both credentials have fixed lengths and the payload stays on the START frame.
const MCPCapability = "execution-mcp-key.v1"

const modelKeyBytes = len("sk-") + 32

var (
	modelKey = regexp.MustCompile(`^sk-(budget-)?[a-f0-9]{32}$`)
	mcpToken = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
)

func ValidModelKey(raw []byte) bool { return modelKey.Match(raw) }
func ValidMCPToken(raw []byte) bool { return mcpToken.Match(raw) }

func SplitMCPStart(raw []byte) (model, tool []byte, ok bool) {
	if len(raw) != modelKeyBytes+43 {
		return nil, nil, false
	}
	model, tool = raw[:modelKeyBytes], raw[modelKeyBytes:]
	return model, tool, ValidModelKey(model) && ValidMCPToken(tool)
}

func ModelStartDigest(config, handle string, key []byte) string {
	return startCredentialDigest(ModelCapability, config, handle, key)
}

func MCPStartDigest(config, handle string, payload []byte) string {
	return startCredentialDigest(MCPCapability, config, handle, payload)
}

func startCredentialDigest(schema, config, handle string, payload []byte) string {
	h := sha256.New()
	h.Write([]byte(schema + "\x00" + config + "\x00" + handle + "\x00"))
	h.Write(payload)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}
